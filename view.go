package main

import (
	"fmt"
	"maps"
	"math"
	"path"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/proto"

	"kero/locales"
)

const (
	// barMid is the line the title bar's contents center on: the traffic
	// lights, the sidebar's buttons, the panes' headers. topBar is the
	// sidebar's title bar, centered on it, and headerH a header of a card,
	// which starts cardGap down, centered on it too.
	barMid  = 30
	topBar  = 2 * barMid
	headerH = 2 * (barMid - cardGap)
	cardGap = 8 // around the card
	rowH    = 34
	rowH2   = 48 // a detailed row, of two lines
	// rowInset is where a sidebar row's text starts: a session's name and
	// its group's.
	rowInset = 12
)

// chrome is where the sidebar's animation puts things, in whole pixels so
// that edges stay crisp. Each is rounded once, from one progress quantized
// to the sidebar's pixels, so that they move together: rounded apart,
// they would step at different frames, and a title, their sum, would
// shake by a pixel as the spring settles.
type chrome struct {
	shown     float32 // the sidebar's progress, 0 hidden to 1 shown
	sideW     float32 // the sidebar's width as shown
	mainPad   float32 // the left padding of the cards' column
	headerPad float32 // the left padding of the header at the left edge
}

// buttonsLeft places the sidebar's buttons that the header holds while
// the sidebar hides, in the header's coordinates, so that they stay where
// they are in the window, after the traffic lights, as the card slides.
func (ch chrome) buttonsLeft(bar ui.TitleBar) float32 {
	return lead(bar) - (ch.sideW + ch.mainPad)
}

// lead is where the sidebar's buttons start in the window, with the sidebar
// shown or not: after the traffic lights on macOS; elsewhere inside the
// card's edge, which they come over as the sidebar hides.
func lead(bar ui.TitleBar) float32 {
	if ownControls {
		return bar.Left + 2*cardGap
	}
	return bar.Left + cardGap
}

var sidebarMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}

func chromeFor(progress, width float32, bar ui.TitleBar) chrome {
	round := func(v float32) float32 { return float32(math.Round(float64(v))) }
	w := round(width * min(max(progress, 0), 1))
	s := w / width
	pad := round(cardGap * (1 - s))
	// Where the header's title starts in the window, rounded once: after
	// the traffic lights and the sidebar's buttons with the sidebar
	// hidden, 16 into the card with it shown.
	hidden, shown := lead(bar)+16+60, width+16
	x := round(hidden + (shown-hidden)*s)
	return chrome{shown: s, sideW: w, mainPad: pad, headerPad: x - w - pad}
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func (a *App) view() {
	c := ui.Current()
	a.watchWindowThemes()

	// Deliver toasts queued by app logic or background goroutines.
	ui.Watch(a.toastSignal().Get, func(msg, _ string) {
		if msg != "" {
			c.Toast(msg)
			a.pendingToast = ""
			a.toastSignal().Set("")
		}
	})
	a.shortcuts()

	// Periodically advance "time ago" labels in the sidebar.
	agoTick := ui.NewSignal(0)
	var cancelAgo func()
	var scheduleAgo func()
	scheduleAgo = func() {
		cancelAgo = c.After(20*time.Second, func() {
			agoTick.Set(agoTick.Peek() + 1)
			scheduleAgo()
		})
	}
	scheduleAgo()
	ui.OnCleanup(func() {
		if cancelAgo != nil {
			cancelAgo()
		}
	})

	// Schedule unsaved backup whenever editor/viewer state changes.
	ui.WatchFunc(func() struct{} {
		a.editorsSignal().Get()
		a.sideFilesSignal().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		a.backupEdits()
	}, nil)
	ui.OnCleanup(func() {
		if a.side.backup.cancel != nil {
			a.side.backup.cancel()
			a.side.backup.cancel = nil
		}
	})

	barReader := c.TitleBar()
	sizeReader := c.Size()

	// A curve, not a spring: a spring's long tail crawls under a pixel a
	// frame, which whole pixels turn into hops and holds, a shake as it
	// settles. This one lands in about 13 frames, moving in every one.
	sideProgress := ui.AnimateTo(func() float32 {
		return b2f(!a.prefsSt().Get().SidebarHidden)
	}, sidebarMotion)
	chromeMemo := ui.NewMemo(func() chrome {
		return chromeFor(sideProgress.Get(), a.prefsSt().Get().SidebarWidth, barReader.Get())
	})
	ui.Watch(chromeMemo.Get, func(ch, _ chrome) {
		a.chrome = ch
	})

	// In a window too narrow for the right sidebar beside the cards, it gets
	// out of their way, coming back as the window widens, unless shown anyway.
	crowdedMemo := ui.NewMemo(func() bool {
		p := a.prefsSt().Get()
		winW := sizeReader.Get().Width
		leftW := float32(0)
		if !p.SidebarHidden {
			leftW = p.SidebarWidth
		}
		return winW > 0 && winW-leftW-a.rightWidth() < minCards
	})
	ui.Watch(crowdedMemo.Get, func(crowded, _ bool) {
		a.side.crowded = crowded
		if !crowded {
			a.side.forced = false
		}
		a.syncSide()
	})
	rightProgress := ui.AnimateTo(func() float32 {
		p := a.prefsSt().Get()
		crowded := crowdedMemo.Get()
		forced := a.side.forcedSignal().Get()
		return b2f(p.Side != "" && (!crowded || forced))
	}, sidebarMotion)
	rightWMemo := ui.NewMemo(func() float32 {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.loadedSignal().Get()
		a.prefsSt().Get()
		p := rightProgress.Get()
		if a.workSession() == nil {
			return 0
		}
		rw := a.rightWidth()
		return float32(math.Round(float64(rw * min(max(p, 0), 1))))
	})
	rightPadMemo := ui.NewMemo(func() float32 {
		a.prefsSt().Get()
		right := rightWMemo.Get()
		rw := a.rightWidth()
		if rw <= 0 {
			return cardGap
		}
		return float32(math.Round(float64(cardGap * (1 - right/rw))))
	})
	rowWMemo := ui.NewMemo(func() float32 {
		winW := sizeReader.Get().Width
		ch := chromeMemo.Get()
		right := rightWMemo.Get()
		rpad := rightPadMemo.Get()
		return winW - ch.sideW - right - ch.mainPad - rpad
	})
	ui.Watch(func() [3]float32 {
		return [3]float32{rightWMemo.Get(), rightPadMemo.Get(), rowWMemo.Get()}
	}, func(v, _ [3]float32) {
		a.side.barW, a.side.edge, a.side.rowW = v[0], v[1], v[2]
		a.side.barWSignal().Set(v[0])
	})

	row := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch))
	backdrop(row)
	row.Children(func() {
		fileDragOver := ui.NewSignal(false)
		canDropFiles := func() bool {
			h := a.local()
			hst := h.statusSignal().Get()
			p := a.prefsSt().Get()
			cf := a.confirmSignal().Get()
			return hst.conn == connReady && hst.hasClient && !p.SidebarHidden &&
				!a.palOpenSignal().Get() && !a.pickerOpenSignal().Get() && (cf == nil || !cf.open)
		}
		side := ui.Row().Style(
			style.Width(func() style.Length { return style.Px(chromeMemo.Get().sideW) }),
			style.NoShrink(true),
			style.Align(style.Stretch),
			style.Overflow(style.ClipX),
			style.Dynamic(func() style.Attr {
				if fileDragOver.Get() && canDropFiles() {
					return style.Background(paletteFor().accent.Alpha(0.08))
				}
				return style.Attr{}
			}),
		)
		onFileDragOver := func(over bool) {
			fileDragOver.Set(over && canDropFiles())
		}
		onFileDrop := func(files []string) {
			fileDragOver.Set(false)
			if len(files) == 0 || !canDropFiles() {
				return
			}
			h := a.local()
			go a.openProjectDirs(h, h.cl, slices.Clone(files), true)
		}
		ui.Watch(canDropFiles, func(ok, _ bool) {
			if ok {
				side.OnFileDragOver(onFileDragOver)
				side.OnFileDrop(onFileDrop)
			} else {
				side.OnFileDragOver(nil)
				side.OnFileDrop(nil)
			}
		})
		var dropBorderCol style.Color
		var dropBorderOn bool
		ui.Effect(func() {
			dropBorderOn = fileDragOver.Get() && canDropFiles()
			dropBorderCol = paletteFor().accent.Alpha(0.55)
			side.Repaint()
		})
		side.Draw(func(p *ui.Painter, r ui.Rect) {
			if dropBorderOn {
				p.Border(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}, dropBorderCol, 1, 8)
			}
		})
		side.Children(func() {
			ui.Column().Style(
				style.Width(func() style.Length {
					return style.Px(a.prefsSt().Get().SidebarWidth)
				}),
				style.NoShrink(true),
				style.MarginLeft(func() float32 {
					return chromeMemo.Get().sideW - a.prefsSt().Get().SidebarWidth
				}),
				style.Opacity(func() float32 {
					return 0.4 + 0.6*chromeMemo.Get().shown
				}),
			).Children(func() { a.sidebar(barReader, agoTick) })
		})

		main := ui.Column().Style(
			style.Grow(1),
			style.MinWidth(0),
			style.PaddingTop(cardGap),
			style.PaddingBottom(cardGap),
			style.PaddingRight(rightPadMemo.Get),
			style.PaddingLeft(func() float32 { return chromeMemo.Get().mainPad }),
		).DragWindow()
		main.Children(func() {
			ui.Show(func() bool { return chromeMemo.Get().shown > 0.01 }, func() {
				a.resizeHandle()
			})
			a.card(barReader, chromeMemo.Get, rowWMemo.Get)
		})

		ui.Show(func() bool {
			a.stateSt().Get()
			a.selectedSignal().Get()
			a.loadedSignal().Get()
			return rightWMemo.Get() > 0 && a.workSession() != nil
		}, func() {
			// Its content stays at its width as it slides in from the
			// window's edge.
			ui.Row().Key("right").Style(
				style.Width(func() style.Length { return style.Px(rightWMemo.Get()) }),
				style.NoShrink(true),
				style.Align(style.Stretch),
				style.Overflow(style.ClipX),
			).Children(func() {
				ui.Column().Style(
					style.Width(func() style.Length {
						a.prefsSt().Get()
						return style.Px(a.rightWidth())
					}),
					style.NoShrink(true),
					style.Align(style.Stretch),
					style.Opacity(func() float32 {
						a.prefsSt().Get()
						rw := a.rightWidth()
						if rw <= 0 {
							return 1
						}
						return 0.4 + 0.6*rightWMemo.Get()/rw
					}),
				).Children(func() { a.rightSidebar() })
			})
			// Over the cards and the sidebar both, which would take the
			// pointer from it on either side of their edge.
			a.rightHandle(rightWMemo.Get)
		})
	})

	a.mainControls(rightPadMemo.Get)

	// A page staged for a screenshot takes the window's size, under its
	// content, which hides it: at no opacity, it paints no hole there.
	ui.For(a.stagedWebsSignal(), func(id string) string { return id }, func(id string) {
		e := a.webs[id]
		if e == nil || e.view == nil {
			return
		}
		ui.Box().Key("staged-"+id).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Align(style.Stretch), style.Opacity(0)).Children(func() {
			ui.WebView(e.view).Key("web").Style(style.Grow(1))
		})
	})

	a.paletteView()
	a.pickerView()
	a.confirmView()
	a.worktreeView()
}

// resizeHandle is the sidebar's edge, which a drag moves.
func (a *App) resizeHandle() {
	// A drag leaves the keyboard in the pane the user is in, unless that
	// pane is a browser: its page cannot hold it while the button is down.
	ui.DynamicOn(func() bool {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		a.pressHandleSignal().Get()
		return a.keepsFocus()
	}, func(keep bool) {
		h := ui.Box().Key("resize").Style(style.Position(style.Absolute), style.Left(-4), style.Top(0), style.Bottom(0), style.Width(9), style.Cursor(style.CursorResizeColumn))
		if keep {
			h.KeepFocus()
		}
		a.onWidthDrag(h, widthDrag{
			handle: "resize",
			grow:   1,
			reset:  func() { a.prefs.SidebarWidth = defaultSidebar },
			start:  func() float32 { return a.prefs.SidebarWidth },
			live:   &a.sideDrag,
			set:    func(w float32) { a.prefs.SidebarWidth = min(max(w, minSidebar), maxSidebar) },
		})
	})
}

// widthDrag is how a sidebar's edge moves its width (onWidthDrag).
type widthDrag struct {
	handle  string           // for handlePressDown/Up; "" for an edge that takes no keyboard
	grow    float32          // 1 where a drag rightward widens, -1 where it narrows
	reset   func()           // a double click's: the default width
	start   func() float32   // the width as a drag begins
	live    *float32         // the width the pointer puts, past its bounds, while dragged; 0 after
	set     func(w float32)  // stores w, within its bounds
	pressed *ui.Signal[bool] // true while the button is down, if not nil
}

// onWidthDrag has h move a width as d says: a double click resets it, a
// drag moves it with the pointer, and letting go saves it.
func (a *App) onWidthDrag(h ui.Element, d widthDrag) {
	var dragging bool
	var startX, startW float32
	h.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			if d.handle != "" {
				a.handlePressDown(d.handle)
			}
			if d.pressed != nil {
				d.pressed.Set(true)
			}
			if ev.Clicks == 2 {
				d.reset()
				a.savePrefs()
				a.syncPrefs()
				return
			}
			dragging, startX, startW = true, ev.Window.X, d.start()
			*d.live = startW
		case ui.PointerMove:
			if !dragging {
				return
			}
			*d.live = startW + d.grow*(ev.Window.X-startX)
			d.set(*d.live)
			a.syncPrefs()
		case ui.PointerRelease, ui.PointerCancel:
			if d.pressed != nil {
				d.pressed.Set(false)
			}
			if dragging {
				dragging = false
				*d.live = 0
				a.savePrefs()
				a.syncPrefs()
			}
			if d.handle != "" {
				a.handlePressUp(d.handle)
			}
		}
	})
}

// iconButton is a quiet square button with an icon, as in a toolbar.
func iconButton(key string, svg *ui.SVG, label string, fn func()) {
	iconButtonFunc(key, func() *ui.SVG { return svg }, func() string { return label }, fn)
}

func iconButtonFunc(key string, svg func() *ui.SVG, label func() string, fn func()) {
	b := ui.ButtonBase().Key(key).Style(
		style.Width(28),
		style.Height(26),
		style.NoShrink(true),
		style.Radius(6),
		style.Align(style.Center),
		style.Justify(style.Center),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.TextColor(pal.textMuted),
				style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
				style.Pressed(style.Background(pal.rowHover.Alpha(0.12))),
			)
		}),
	).Label(label).Tooltip(label)
	b.Children(func() { ui.Icon(svg).Style(style.Width(16), style.Height(16)) })
	if fn != nil {
		b.OnClick(fn)
	}
}

// pointerTooltip shows s as el's tooltip, as Element.Tooltip does, but
// where macOS shows its tooltips: below the pointer where it came to rest,
// clear of the arrow, rather than centered above el, which a long row
// puts far from where the user looks.
func pointerTooltip[V ui.StringValue](el ui.Element, s V) {
	const below = 18 // the arrow's height, from its tip
	el.Description(s)
	// Making nothing in the tip keeps the theme's look; only its padding is kero's.
	ui.TooltipBase(el, s, func(tip ui.Element) { tip.Style(style.Padding(5, 8)) })
	el.TooltipAtPointer().TooltipPlacement(ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: below})
}

func kbd(keys string) {
	ui.Text(keys).Style(style.FontSize(11), style.TextColor(cTextMuted), style.Padding(1, 5), style.Radius(4), style.Background(cKbd), style.SingleLine(true))
}

// --- the sidebar ---

type sidebarSlot struct {
	kind      string // "host" or "group"
	host      *host
	groupKey  string
	projectID string
}

func (a *App) sidebar(barReader ui.Reader[ui.TitleBar], agoTick *ui.Signal[int]) {
	ui.Row().Style(
		style.Height(topBar),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Gap(2),
		style.PaddingRight(12),
		style.PaddingLeft(func() float32 { return lead(barReader.Get()) }),
	).DragWindow().Children(func() {
		// After the traffic lights on macOS, at the right; elsewhere the
		// window controls are at the right, and the buttons at the left,
		// where they stay as the sidebar hides (chrome.buttonsLeft).
		if runtime.GOOS == "darwin" {
			ui.Spacer()
		}
		iconButtonFunc("hide-sidebar", func() *ui.SVG { return sidebarIcon }, func() string {
			return a.tipLive(locales.SidebarHide(), "sidebar.toggle")
		}, a.toggleSidebar)
		iconButtonFunc("new-session", func() *ui.SVG { return plusIcon }, func() string {
			return a.tipLive(locales.ActionNewSession(), "session.new")
		}, func() { a.newSession("") })
	})
	// The space between and below the rows moves the window, as the top
	// bar does, and a double click there starts a session, as ⌘T does.
	list := ui.ScrollView().Key("sessions").Style(style.Grow(1), style.Padding(0, 10, 16, 10)).DragWindow()
	list.OnWindowDoubleClick(func() {
		a.newSession("")
	})
	list.Children(func() {
		isSelected := ui.NewSelector(a.selectedSignal())
		slotsMemo := ui.NewMemoFunc(func() []sidebarSlot {
			a.stateSt().Get()
			hosts := a.hostsSignal().Get()
			for _, h := range hosts {
				h.statusSignal().Get()
			}
			var slots []sidebarSlot
			if local := a.local(); local.loaded {
				for _, g := range a.hostGroups(local) {
					slots = append(slots, sidebarSlot{
						kind:      "group",
						host:      local,
						groupKey:  g.key(),
						projectID: g.project.ID,
					})
				}
			}
			for _, h := range hosts[1:] {
				if a.hostNeedsRow(h) {
					slots = append(slots, sidebarSlot{kind: "host", host: h})
				}
				for _, g := range a.hostGroups(h) {
					slots = append(slots, sidebarSlot{
						kind:      "group",
						host:      h,
						groupKey:  g.key(),
						projectID: g.project.ID,
					})
				}
			}
			return slots
		}, slices.Equal)

		sessionIndexMemo := ui.NewMemoFunc(func() map[string]int {
			a.stateSt().Get()
			a.prefsSt().Get()
			a.selectedSignal().Get()
			hosts := a.hostsSignal().Get()
			for _, h := range hosts {
				h.statusSignal().Get()
			}
			idx := map[string]int{}
			n := 0
			addHost := func(h *host) {
				for _, g := range a.hostGroups(h) {
					collapsed := a.prefs.Collapsed[g.key()]
					for _, s := range g.sessions {
						if !collapsed || s.ID == a.selected {
							n++
							idx[s.ID] = n
						}
					}
				}
			}
			if local := a.local(); local.loaded {
				addHost(local)
			}
			for _, h := range hosts[1:] {
				addHost(h)
			}
			return idx
		}, maps.Equal)

		ui.For(slotsMemo, func(sl sidebarSlot) string {
			return sl.kind + ":" + sl.host.name + ":" + sl.groupKey
		}, func(sl sidebarSlot) {
			isFirst := func() bool {
				slots := slotsMemo.Get()
				return len(slots) > 0 && slots[0] == sl
			}
			if sl.kind == "host" {
				a.hostLine(sl.host, isFirst)
				return
			}
			isFirstOfHost := func() bool {
				for _, other := range slotsMemo.Get() {
					if other.kind == "group" && other.host == sl.host {
						return other.groupKey == sl.groupKey
					}
				}
				return false
			}
			a.groupView(sl.host, sl.projectID, sl.groupKey, isFirst, isFirstOfHost, isSelected, sessionIndexMemo, agoTick)
		})

		ui.Show(func() bool {
			st := a.stateSt().Get()
			hosts := a.hostsSignal().Get()
			localSt := a.local().statusSignal().Get()
			return localSt.loaded && len(st.Sessions) == 0 && localSt.conn == connReady && len(hosts) == 1
		}, func() {
			ui.Text(locales.SidebarNoSessions()).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.Padding(8, 10))
		})

		ui.Show(func() bool {
			return a.setSt().Get().SessionHistory
		}, func() {
			a.endedSections(agoTick)
		})
	})
	a.sidebarFooter()
}

func (a *App) findGroup(h *host, projectID, groupKey string) (group, bool) {
	for _, g := range a.hostGroups(h) {
		if g.key() == groupKey && g.project.ID == projectID {
			return g, true
		}
	}
	return group{host: h, project: proto.Project{ID: projectID}}, false
}

func (a *App) groupView(h *host, projectID, groupKey string, isFirst, isFirstOfHost func() bool, isSelected *ui.Selector[string], sessionIndexMemo *ui.Memo[map[string]int], agoTick *ui.Signal[int]) {
	// The group, its header and its rows, takes a project dragged to
	// another place: a line shows where it would go.
	moving := ui.NewSignal(false)
	op := ui.AnimateTo(func() float32 { return 1 - 0.6*b2f(moving.Get()) }, ui.Animation{Duration: 120 * time.Millisecond})

	grp := ui.Column().Key("group-"+groupKey).Style(style.NoShrink(true), style.Opacity(op.Get))
	a.projectTarget(grp, h, projectID)
	grp.Children(func() {
		a.groupBody(h, projectID, groupKey, isFirst, isFirstOfHost, moving, isSelected, sessionIndexMemo, agoTick)
		a.insertionLine(h, projectID, isFirst)
	})
}

func (a *App) groupBody(h *host, projectID, groupKey string, isFirst, isFirstOfHost func() bool, moving *ui.Signal[bool], isSelected *ui.Selector[string], sessionIndexMemo *ui.Memo[map[string]int], agoTick *ui.Signal[int]) {
	id, key := projectID, groupKey
	groupOf := func() group {
		a.stateSt().Get()
		g, _ := a.findGroup(h, id, key)
		return g
	}
	collapsedFn := func() bool {
		return a.prefsSt().Get().Collapsed[key]
	}
	renamingFn := func() bool {
		rp := a.renamingProjectSignal().Get()
		return id != "" && rp == id
	}
	hoveredSig := ui.NewSignal(false)

	hdr := ui.Row().Key("project-"+key).Role(ui.RoleListItem).Expanded(func() bool { return !collapsedFn() }).Style(
		style.Height(28),
		style.MarginTop(func() float32 {
			if isFirst() {
				return 2
			}
			return 18
		}),
		style.MarginBottom(3),
		style.Gap(6),
		style.Align(style.Center),
		style.Radius(6),
		style.Dynamic(func() style.Attr {
			pal := paletteFor()
			// Its name starts where its sessions' names do (sessionRow), past the
			// edge a row keeps in dark mode.
			inset := float32(rowInset)
			if pal.dark {
				inset++
			}
			if moving.Get() {
				return style.Of(style.Padding(0, 6, 0, inset), style.Background(pal.popover))
			}
			return style.Padding(0, 6, 0, inset)
		}),
	)
	hdr.OnHover(func(in bool) { hoveredSig.Set(in) })
	// Dragged, the header takes its project to another place among its
	// host's: a chip of it follows the pointer, and its group fades where
	// it was.
	if id != "" {
		ui.Watch(func() bool {
			a.stateSt().Get()
			rp := a.renamingProjectSignal().Get()
			return rp != id && len(a.hostProjects(h)) > 1
		}, func(canDrag, _ bool) {
			if canDrag {
				hdr.Drag(projectDrag{h, id})
			} else {
				hdr.Drag(nil)
			}
		})
		hdr.OnDragging(func(d bool) {
			moving.Set(d)
			if d {
				a.projMove.host, a.projMove.id = h, id
			} else if a.projMove.id == id {
				a.projMove.host, a.projMove.id, a.projMove.at = nil, "", -1
				a.projMove.atSignal().Set(0)
			}
		})
	}
	hdr.OnClick(func() {
		if a.renamingProject != id || id == "" {
			a.toggleProject(key)
		}
	})
	pointerTooltip(hdr, func() string {
		g := groupOf()
		return h.shortDir(g.project.Dir)
	})
	hdr.ContextMenu(func(m *ui.Menu) {
		g, _ := a.findGroup(h, id, key)
		m.Item(locales.ActionNewSession()).OnClick(func() {
			a.newSessionOn(h, id)
		})
		label := locales.SidebarCollapse()
		if a.prefs.Collapsed[key] {
			label = locales.SidebarExpand()
		}
		m.Item(label).OnClick(func() {
			a.toggleProject(key)
		})
		m.Item(locales.SessionRename()).Disabled(id == "").OnClick(func() {
			a.startProjectRename(id)
		})
		a.projectMenu(m, g)
		m.Separator()
		// A remote group's menu has its host's, as the host has no header.
		if h.remote() {
			m.Submenu(h.name, func(m *ui.Menu) { a.hostMenu(m, h) })
		}
		// Close All Sessions ends the sessions the project holds, not the
		// project itself, asking first as closing the project does: what
		// runs in them ends with them.
		m.Item(locales.SidebarCloseAllSessions()).Disabled(len(g.sessions) == 0).OnClick(func() {
			name, count := g.project.Name, len(g.sessions)
			a.setConfirm(&confirmation{
				open:    true,
				title:   locales.ConfirmCloseAllSessionsTitle(name),
				detail:  locales.ConfirmCloseAllSessionsDetail(count),
				action:  locales.SidebarCloseAllSessions(),
				destroy: true,
				run:     func() { a.closeAllSessions(g) },
			})
		})
		m.Item(locales.SidebarCloseProjectMenu()).Disabled(id == "").OnClick(func() {
			name, count := g.project.Name, len(g.sessions)
			a.setConfirm(&confirmation{
				open:    true,
				title:   locales.ConfirmCloseTitle(name),
				detail:  locales.ConfirmCloseProjectDetail(count),
				action:  locales.SidebarCloseProject(),
				destroy: true,
				run:     func() { a.call(id, "project.close", proto.IDParams{ID: id}, nil) },
			})
		})
	})

	isHovered := func() bool {
		hov := hoveredSig.Get()
		return hov && a.projMove.id == ""
	}
	turn := ui.AnimateTo(func() float32 {
		return 90 * (1 - b2f(collapsedFn()))
	}, ui.Snappy)
	chevOp := ui.AnimateTo(func() float32 {
		return b2f(isHovered() || collapsedFn())
	}, ui.Animation{Duration: 120 * time.Millisecond})

	needsCount := ui.NewMemo(func() int {
		g := groupOf()
		n := 0
		for _, s := range g.sessions {
			if s.Status == proto.Waiting {
				n++
			}
		}
		return n
	})

	hdr.Children(func() {
		ui.Show(renamingFn, func() {
			bufSig := ui.NewSignal(a.renameBuf)
			in := ui.TextInputBase(bufSig)
			in.OnChange(func() { a.renameBuf = bufSig.Peek() })
			in.OnSubmit(func() {
				a.renameBuf = bufSig.Peek()
				a.commitProjectRename()
			})
			in.Key("rename").Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.FontWeight(600)).AutoFocus().Label(locales.SessionRename())
			in.OnShortcut(0, ui.KeyEscape, func() {
				a.renamingProject = ""
				a.renamingProjectSignal().Set("")
				a.focusTerminal()
			})
			in.OnFocus(func(focused bool) {
				if !focused && a.renamingProject == id {
					a.renameBuf = bufSig.Peek()
					a.commitProjectRename()
				}
			})
		}, func() {
			ui.Text(func() string { return groupOf().project.Name }).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(cTextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			if h.remote() {
				a.hostTag(h)
			}
			ui.Show(func() bool { return a.setSt().Get().SidebarCount }, func() {
				ui.Text(func() string { return itoa(len(groupOf().sessions)) }).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.FontFeatures("tnum"))
			})
			ui.Icon(chevronIcon).Style(
				style.Width(11),
				style.Height(11),
				style.TextColor(cTextFaint),
				style.Rotate(turn.Get),
				style.Opacity(chevOp.Get),
			)
			ui.Spacer()
			// A host with no row of its own tells how the app stands with it
			// here: reconnecting, or wanting an update or restart.
			if h.remote() {
				ui.Show(func() bool {
					h.statusSignal().Get()
					return isFirstOfHost() && !a.hostNeedsRow(h)
				}, func() {
					a.hostState(h)
				})
			}
			ui.Show(func() bool { return needsCount.Get() > 0 }, func() {
				ui.Text(func() string { return locales.SidebarNeedsYou(needsCount.Get()) }).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(cAttention), style.SingleLine(true))
			})
			ui.Show(isHovered, func() {
				b := ui.ButtonBase().Key("add").Style(
					style.Width(20),
					style.Height(20),
					style.Radius(5),
					style.Align(style.Center),
					style.Justify(style.Center),
					palAttr(func(pal *palette) style.Attr {
						return style.Of(
							style.TextColor(pal.textMuted),
							style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
						)
					}),
				).Label(func() string { return locales.NewSessionIn(groupOf().project.Name) }).Tooltip(locales.ActionNewSession())
				b.Children(func() { ui.Icon(plusIcon).Style(style.Width(13), style.Height(13)) })
				b.OnClick(func() {
					a.newSessionOn(h, id)
				})
			})
		})
	})

	visibleSessionIDs := ui.NewMemoFunc(func() []string {
		g := groupOf()
		if collapsedFn() {
			sel := a.selectedSignal().Get()
			for _, s := range g.sessions {
				if s.ID == sel {
					return []string{s.ID}
				}
			}
			return nil
		}
		ids := make([]string, len(g.sessions))
		for i, s := range g.sessions {
			ids[i] = s.ID
		}
		return ids
	}, slices.Equal)

	ui.For(visibleSessionIDs, func(sid string) string { return sid }, func(sid string) {
		a.sessionRow(sid, isSelected, sessionIndexMemo, agoTick)
	})
}

func (a *App) sessionRow(sid string, isSelected *ui.Selector[string], sessionIndexMemo *ui.Memo[map[string]int], agoTick *ui.Signal[int]) {
	c := ui.Current()
	selected := func() bool { return isSelected.Is(sid) }
	detailedFn := func() bool { return a.setSt().Get().SidebarRows != "compact" }
	renamingFn := func() bool { return a.renamingSignal().Get() == sid }
	sessionOf := func() *proto.Session {
		a.stateSt().Get()
		return a.session(sid)
	}

	hoveredSig := ui.NewSignal(false)
	bgColor := ui.AnimateColorTo(func() style.Color {
		pal := paletteFor()
		switch {
		case selected():
			return pal.rowSelected
		case hoveredSig.Get():
			return pal.rowHover
		default:
			return style.Transparent
		}
	}, ui.Animation{Duration: 110 * time.Millisecond})

	row := ui.Row().Key(sid).Role(ui.RoleOption).AccessSelected(selected).Style(
		style.Height(func() style.Length {
			if detailedFn() {
				return style.Px(rowH2)
			}
			return style.Px(rowH)
		}),
		style.Padding(0, 10, 0, rowInset),
		style.Gap(10),
		style.Align(style.Center),
		style.Radius(8),
		style.Margin(0, 0, 1, 0),
		style.Background(bgColor.Get),
		style.Opacity(func() float32 {
			h := a.hostOf(sid)
			st := h.statusSignal().Get()
			if h.remote() && st.conn != connReady {
				return 0.55
			}
			return 1
		}),
		palAttr(func(pal *palette) style.Attr {
			if selected() {
				return chosenAttr(pal)
			}
			if pal.dark {
				// Room for the chosen row's edge in every row, so that choosing
				// one moves no text.
				return style.Of(style.BorderWidth(1), style.BorderColor(style.Transparent))
			}
			return style.Attr{}
		}),
	)
	row.OnHover(func(in bool) { hoveredSig.Set(in) })
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			if ev.Clicks == 2 {
				a.startRename(sid)
				return
			}
			if a.selected != sid {
				a.selectSession(sid)
			}
		}
	})
	pointerTooltip(row, func() string {
		s := sessionOf()
		if s == nil {
			return ""
		}
		tip := a.hostOf(sid).shortDir(s.WorkDir())
		if s.Process != "" {
			tip = s.Process + " · " + tip
		}
		if s.Message != "" {
			tip = s.Message + "\n" + tip
		}
		if g := sessionGit(s); g != nil {
			tip += "\n" + gitSummary(g)
		}
		return tip
	})
	row.ContextMenu(func(m *ui.Menu) {
		if s := a.session(sid); s != nil {
			a.sessionMenu(m, s)
		}
	})
	row.Children(func() {
		ui.Show(renamingFn, func() {
			bufSig := ui.NewSignal(a.renameBuf)
			in := ui.TextInputBase(bufSig)
			in.OnChange(func() { a.renameBuf = bufSig.Peek() })
			in.OnSubmit(func() {
				a.renameBuf = bufSig.Peek()
				a.commitRename()
			})
			in.Key("rename").Style(style.Grow(1), style.MinWidth(0), style.FontSize(13.5)).AutoFocus().Label(locales.ActionRenameSession())
			in.OnShortcut(0, ui.KeyEscape, func() {
				a.renaming = ""
				a.renamingSignal().Set("")
				a.focusTerminal()
			})
			in.OnFocus(func(focused bool) {
				if !focused && a.renaming == sid {
					a.renameBuf = bufSig.Peek()
					a.commitRename()
				}
			})
		}, func() {
			name := func() {
				ui.Text(func() string {
					nameMode := a.setSt().Get().SessionName
					if s := sessionOf(); s != nil {
						return s.DisplayName(nameMode)
					}
					return ""
				}).Style(
					style.FontSize(13.5),
					style.SingleLine(true),
					style.Ellipsis("…"),
					style.Shrink(1),
					style.MinWidth(0),
					style.FontWeight(func() style.Weight {
						if s := sessionOf(); s != nil && s.Unread {
							return 650
						}
						return 400
					}),
					style.TextColor(func() style.Color {
						pal := paletteFor()
						if s := sessionOf(); s != nil && s.Status == proto.Exited && !s.Unread {
							return pal.textMuted
						}
						return pal.text
					}),
				)
				ui.Show(func() bool {
					s := sessionOf()
					return s != nil && len(s.Panes) > 1
				}, func() {
					a.panesToggle(sid)
				})
			}
			when := func() {
				ui.Show(func() bool {
					idx := sessionIndexMemo.Get()[sid]
					return c.Modifiers() == ui.Cmd && idx > 0 && idx <= 9
				}, func() {
					ui.Text(func() string {
						return actions.Glyphs(fmt.Sprintf("CmdOrCtrl+%d", sessionIndexMemo.Get()[sid]))
					}).Style(style.FontSize(12), style.TextColor(cTextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				}, func() {
					// The name gives way to these, never they to the name.
					ui.Text(func() string {
						agoTick.Get()
						if s := sessionOf(); s != nil {
							return ago(s.Since, c.Now())
						}
						return ""
					}).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
				})
			}
			trailing := func() {
				// Close takes the status's fixed slot, so hovering moves no text.
				ui.Box().Key("trailing").Style(style.Width(20), style.Height(20), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Show(hoveredSig.Get, func() {
						b := ui.ButtonBase().Key("close").Style(
							style.Width(20),
							style.Height(20),
							style.Radius(5),
							style.Align(style.Center),
							style.Justify(style.Center),
							palAttr(func(pal *palette) style.Attr {
								return style.Of(
									style.TextColor(pal.textMuted),
									style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
								)
							}),
						).Label(locales.ActionCloseSession()).Tooltip(locales.ActionCloseSession())
						b.Children(func() { ui.Icon(closeIcon).Style(style.Width(13), style.Height(13)) })
						b.OnPointer(func(ev ui.PointerEvent) {
							// Stop press from selecting a background session.
						})
						b.OnClick(func() {
							a.closeSession(sid, true)
						})
					}, func() {
						statusIconFunc(func() (proto.Status, bool, int) {
							if s := sessionOf(); s != nil {
								return s.Status, s.Unread, s.Progress
							}
							return "", false, -1
						}, 15)
					})
				})
			}
			ui.DynamicOn(detailedFn, func(detailed bool) {
				size := float32(14)
				if detailed {
					size = 16
				}
				paneIconFunc(func() *proto.Pane {
					if s := sessionOf(); s != nil {
						return &s.Pane
					}
					return nil
				}, size)
				if detailed {
					// The name, the time and the status over what the session is
					// at, on a line of the whole row's width, so that a long
					// branch reads as far as it can.
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							name()
							ui.Spacer()
							when()
							trailing()
						})
						ui.Text(func() string {
							s := sessionOf()
							if s == nil {
								return ""
							}
							line, _ := rowDetail(s, sessionGit(s), a.hostOf(sid).shortDir(s.WorkDir()))
							return line
						}).Style(style.FontSize(12), style.TextColor(func() style.Color {
							pal := paletteFor()
							s := sessionOf()
							if s != nil {
								if _, msg := rowDetail(s, sessionGit(s), a.hostOf(sid).shortDir(s.WorkDir())); msg {
									return pal.textMuted
								}
							}
							return pal.textFaint
						}), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
				} else {
					name()
					// A branch of its own, as an agent's in a worktree, by the name.
					// It gives way in a narrow row, down to its ellipsis, rather
					// than push the time and the status out of the row: a time
					// reads wider in some languages than in English.
					offBranchFn := func() string {
						if s := sessionOf(); s != nil {
							return offBranch(sessionGit(s))
						}
						return ""
					}
					ui.Show(func() bool { return offBranchFn() != "" }, func() {
						ui.Text(offBranchFn).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(3), style.MinWidth(0), style.MaxWidth(120))
					})
					ui.Spacer()
					when()
					trailing()
				}
			})
		})
	})

	expandedPaneIDs := ui.NewMemoFunc(func() []string {
		s := sessionOf()
		if s == nil || len(s.Panes) <= 1 || !a.prefsSt().Get().Expanded[sid] {
			return nil
		}
		ids := make([]string, len(s.Panes))
		for i := range s.Panes {
			ids[i] = s.Panes[i].ID
		}
		return ids
	}, slices.Equal)

	ui.For(expandedPaneIDs, func(pid string) string { return pid }, func(pid string) {
		a.paneRow(sid, pid, isSelected, detailedFn)
	})
}

// panesToggle is a split session's count of panes by its name, which
// shows or hides them under its row.
func (a *App) panesToggle(sid string) {
	expandedFn := func() bool {
		return a.prefsSt().Get().Expanded[sid]
	}
	labelFn := func() string {
		if expandedFn() {
			return locales.SidebarHidePanes()
		}
		return locales.SidebarShowPanes()
	}
	turn := ui.AnimateTo(func() float32 {
		return 90 * b2f(expandedFn())
	}, ui.Snappy)
	b := ui.ButtonBase().Key("panes").Style(
		style.Height(18),
		style.Padding(0, 4),
		style.Gap(2),
		style.Radius(5),
		style.Align(style.Center),
		style.NoShrink(true),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.TextColor(pal.textFaint),
				style.Hover(style.Background(pal.chip), style.TextColor(pal.text)),
			)
		}),
	).Label(labelFn).Tooltip(labelFn)
	b.OnClick(func() {
		a.toggleSessionPanes(sid)
	})
	b.Children(func() {
		ui.Text(func() string {
			a.stateSt().Get()
			if s := a.session(sid); s != nil {
				return itoa(len(s.Panes))
			}
			return ""
		}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.SingleLine(true))
		ui.Icon(chevronIcon).Style(
			style.Width(9),
			style.Height(9),
			style.Rotate(turn.Get),
		)
	})
}

// paneIconFunc renders the reactive icon for a pane in the left sidebar:
// file-type icon for Editor Panes, program/status icon for terminals and browsers.
func paneIconFunc(paneOf func() *proto.Pane, size float32) {
	ui.DynamicOn(func() bool {
		p := paneOf()
		return p != nil && p.Editor()
	}, func(isEditor bool) {
		if isEditor {
			fileIconImageFunc(func() string {
				if p := paneOf(); p != nil {
					return p.PaneName()
				}
				return ""
			}, false, nil).Style(style.Width(size), style.Height(size))
			return
		}
		ui.Icon(func() *ui.SVG {
			if p := paneOf(); p != nil {
				return programIcon(p)
			}
			return terminalIcon
		}).Style(style.Width(size), style.Height(size), style.TextColor(palColor(func(pal *palette) style.Color {
			if p := paneOf(); p != nil {
				return programColor(pal, p)
			}
			return pal.textMuted
		})), style.NoShrink(true))
	})
}

// paneRowDetails returns the secondary label (branch, folder, or relative
// parent directory) and hover tooltip for a pane row in the left sidebar.
func paneRowDetails(h *host, s *proto.Session, p *proto.Pane) (where, tip string) {
	if p.Editor() {
		dir, _ := path.Split(p.Rel)
		return strings.TrimSuffix(dir, "/"), h.shortDir(p.File)
	}
	dir := h.shortDir(p.WorkDir())
	if b := offBranch(p.Git); b != "" {
		where = b
	} else if p.WorkDir() != s.WorkDir() && p.WorkDir() != "" {
		where = proto.DirName(p.WorkDir())
	}
	tip = dir
	if p.Message != "" {
		tip = p.Message + "\n" + tip
	}
	return where, tip
}

// The sizes of a pane row's icons in the left sidebar: a program's, and
// the slot its status (or an Editor Pane's unsaved dot) takes; a file's.
const (
	paneRowIcon     float32 = 13
	paneRowFileIcon float32 = 14
)

// paneRow is a pane of an expanded split session, under its row: its
// program (or file icon), its name, where it works and its status (or
// unsaved dot). A click shows the session with that pane focused.
func (a *App) paneRow(sid, pid string, isSelected *ui.Selector[string], detailedFn func() bool) {
	h := a.hostOf(sid)
	paneOf := func() (*proto.Session, *proto.Pane) {
		a.stateSt().Get()
		s := a.session(sid)
		if s == nil {
			return nil, nil
		}
		return s, s.PaneByID(pid)
	}
	focusedFn := func() bool {
		sel := isSelected.Is(sid)
		a.focusSignal().Get()
		s, _ := paneOf()
		return sel && s != nil && a.focusOf(s) == pid
	}
	row := ui.Row().Key(sid+"/"+pid).Role(ui.RoleOption).AccessSelected(focusedFn).Style(
		style.Height(28),
		style.PaddingRight(10),
		style.PaddingLeft(func() float32 {
			// The pane's program under the session's, its name under the
			// session's name.
			inset := float32(rowInset + 14 + 10)
			if detailedFn() {
				inset += 2
			}
			return inset
		}),
		style.Gap(8),
		style.Align(style.Center),
		style.Radius(7),
		style.Margin(0, 0, 1, 0),
		style.Opacity(func() float32 {
			st := h.statusSignal().Get()
			if h.remote() && st.conn != connReady {
				return 0.55
			}
			return 1
		}),
		palAttr(func(pal *palette) style.Attr {
			var attrs []style.Attr
			if pal.dark {
				attrs = append(attrs, style.BorderWidth(1), style.BorderColor(style.Transparent))
			}
			if focusedFn() {
				attrs = append(attrs, style.Background(pal.rowSelected))
			} else {
				attrs = append(attrs, style.Hover(style.Background(pal.rowHover)))
			}
			return style.Of(attrs...)
		}),
	)
	row.OnClick(func() {
		s := a.session(sid)
		if s == nil || s.PaneByID(pid) == nil {
			return
		}
		a.setFocus(s, pid)
		a.selectSession(sid)
		a.focusPane(pid)
	})
	pointerTooltip(row, func() string {
		s, p := paneOf()
		if s == nil || p == nil {
			return ""
		}
		_, tip := paneRowDetails(h, s, p)
		return tip
	})
	row.ContextMenu(func(m *ui.Menu) {
		s := a.session(sid)
		if s == nil {
			return
		}
		p := s.PaneByID(pid)
		if p == nil {
			return
		}
		if p.Editor() && p.Preview {
			m.Item(locales.PanePin()).OnClick(func() {
				if cur := a.session(sid); cur != nil {
					a.pinPane(cur.PaneByID(pid))
				}
			})
		}
		if s.Zoomed != pid {
			m.Item(locales.ActionZoomPane()).OnClick(func() {
				if cur := a.session(sid); cur != nil && cur.PaneByID(pid) != nil {
					a.zoomPane(cur, pid)
					a.selectSession(sid)
				}
			})
		}
		m.Item(locales.PaneClose()).OnClick(func() {
			a.closePane(a.session(sid), pid, true)
		})
	})
	row.Children(func() {
		isEditorFn := func() bool {
			_, p := paneOf()
			return p != nil && p.Editor()
		}
		ui.DynamicOn(isEditorFn, func(isEditor bool) {
			size := paneRowIcon
			if isEditor {
				size = paneRowFileIcon
			}
			paneIconFunc(func() *proto.Pane {
				_, p := paneOf()
				return p
			}, size)
		})
		ui.Text(func() string {
			if _, p := paneOf(); p != nil {
				return p.PaneName()
			}
			return ""
		}).Style(
			style.FontSize(12.5),
			style.SingleLine(true),
			style.Ellipsis("…"),
			style.Shrink(1),
			style.MinWidth(0),
			style.TextColor(func() style.Color {
				pal := paletteFor()
				_, p := paneOf()
				if focusedFn() || (p != nil && p.Unread) {
					return pal.text
				}
				return pal.textMuted
			}),
			style.Italic(func() bool {
				_, p := paneOf()
				return p != nil && p.Editor() && p.Preview
			}),
		)
		whereFn := func() string {
			s, p := paneOf()
			if s == nil || p == nil {
				return ""
			}
			where, _ := paneRowDetails(h, s, p)
			if where == p.PaneName() {
				return ""
			}
			return where
		}
		ui.Show(func() bool { return whereFn() != "" }, func() {
			ui.Text(whereFn).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(3), style.MinWidth(24), style.MaxWidth(100))
		})
		ui.Spacer()
		ui.Show(isEditorFn, func() {
			ui.Show(func() bool {
				a.editorsSignal().Get()
				return a.paneUnsaved(pid)
			}, func() {
				ui.Box().Style(style.Width(paneRowIcon), style.Height(paneRowIcon), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Label(locales.ViewerUnsaved()).Tooltip(locales.ViewerUnsaved()).Children(func() {
					unsavedDot()
				})
			})
		}, func() {
			statusIconFunc(func() (proto.Status, bool, int) {
				if _, p := paneOf(); p != nil {
					return p.Status, p.Unread, p.Progress
				}
				return "", false, -1
			}, paneRowIcon)
		})
	})
}

// rowDetail is the second line of a session's detailed row: its program's
// status message, else its worktree's branch and changes, else its folder,
// dir. msg tells it is a message, which reads stronger than the others.
func rowDetail(s *proto.Session, g *proto.GitInfo, dir string) (line string, msg bool) {
	if s.Message != "" {
		// A notification's text can run over lines: the row has one.
		return strings.Join(strings.Fields(s.Message), " "), true
	}
	if g != nil {
		return gitSummary(g), false
	}
	return dir, false
}

func (a *App) sessionMenu(m *ui.Menu, s *proto.Session) {
	id := s.ID
	a.menuShortcut(m.Item(locales.SessionRename()), "session.rename").OnClick(func() {
		a.startRename(id)
	})
	if s.Status == proto.Exited {
		m.Item(locales.CommonRestart()).OnClick(func() {
			a.restartSession(id)
		})
	}
	if s.Unread {
		m.Item(locales.SessionMarkRead()).OnClick(func() {
			a.call(id, "view", proto.ViewParams{ID: id}, func(error) { a.hostOf(id).viewSent = nil; a.reportView() })
		})
	}
	h := a.hostOf(id)
	m.Submenu(locales.SessionMoveToProject(), func(m *ui.Menu) {
		// A session moves among its host's projects alone.
		for _, p := range a.projectsOf(h) {
			pid := p.ID
			m.Item(p.Name).Checked(pid == s.Project).Disabled(pid == s.Project).OnClick(func() {
				a.moveSession(id, pid)
			})
		}
	})
	m.Separator()
	m.Item(locales.SessionCopyId()).OnClick(func() {
		a.copyToClipboard(id)
	})
	m.Item(locales.SessionCopyDirectory()).Disabled(s.WorkDir() == "").OnClick(func() {
		a.copyToClipboard(s.WorkDir())
	})
	m.Item(locales.SessionRevealIn(fileManager())).Disabled(s.WorkDir() == "" || h.remote()).OnClick(func() {
		a.openLink(id, s.WorkDir())
	})
	m.Separator()
	a.menuShortcut(m.Item(locales.ActionCloseSession()), "session.close").OnClick(func() {
		a.closeSession(id, true)
	})
}

// sidebarFooter is the sidebar's foot: the buttons for projects, the
// palette and Settings; then, at the right, what across the sessions
// wants a look, each a button going to the next session of it, and
// nothing while nothing does, or the connection to kerod while there is
// none.
func (a *App) sidebarFooter() {
	ui.Row().Style(style.Height(36), style.NoShrink(true), style.Padding(0, 12, 4, 12), style.Gap(2), style.Align(style.Center)).DragWindow().Children(func() {
		iconButtonFunc("open-project", func() *ui.SVG { return folderIcon }, func() string {
			return a.tipLive(locales.ActionOpenProject(), "project.open")
		}, a.openProject)
		iconButtonFunc("palette", func() *ui.SVG { return searchIcon }, func() string {
			return a.tipLive(locales.ActionGoToSession(), "palette.open")
		}, a.openPalette)
		iconButtonFunc("settings", func() *ui.SVG { return gearIcon }, func() string {
			return a.tipLive(locales.SettingsTitle(), "settings.open")
		}, func() { a.openSettings("") })
		ui.Spacer()
		ui.DynamicOn(func() connState {
			return a.local().statusSignal().Get().conn
		}, func(conn connState) {
			switch conn {
			case connReady:
				ui.Show(func() bool {
					a.local().statusSignal().Get()
					return a.daemonStale()
				}, a.restartChip)
				waiting := func(s *proto.Session) bool { return s.Status == proto.Waiting }
				working := func(s *proto.Session) bool { return s.Status == proto.Working }
				done := func(s *proto.Session) bool { return s.Status == proto.Idle && s.Unread }
				a.footerChip(proto.Waiting, false, waiting, cAttention, locales.FooterNeedsYou, func() string { return a.tipLive(locales.FooterGoToIt(), "session.attention") }, a.jumpToAttention)
				a.footerChip(proto.Working, false, working, cTextMuted, locales.FooterWorking, func() string { return locales.FooterGoToIt() }, nil)
				a.footerChip(proto.Idle, true, done, cTextMuted, locales.FooterDone, func() string { return locales.FooterGoToIt() }, nil)
			case connConnecting:
				a.footerNote(cTextFaint, locales.StatusConnecting())
			default:
				a.footerNote(cDanger, locales.StatusDisconnected())
			}
		})
	})
}

// footerChip counts the sessions that are, by is, as their rows' status
// icon and the count, in fg; a click goes to the next of them, by jump,
// or else after the one shown. one and many word its label and tooltip,
// as "%d session needs you". It shows nothing while none is.
func (a *App) footerChip(st proto.Status, unread bool, is func(*proto.Session) bool, fg func() style.Color, say func(int) string, hint func() string, jump func()) {
	countMemo := ui.NewMemo(func() int {
		stSnap := a.stateSt().Get()
		for _, h := range a.hostsSignal().Get() {
			if h != nil && h.remote() {
				h.statusSignal().Get()
			}
		}
		n := 0
		for i := range stSnap.Sessions {
			// A host the app lost says nothing new, as for the Dock's badge.
			if h := a.hostOf(stSnap.Sessions[i].ID); h.remote() && h.conn != connReady {
				continue
			}
			if is(&stSnap.Sessions[i]) {
				n++
			}
		}
		return n
	})
	ui.Show(func() bool { return countMemo.Get() > 0 }, func() {
		b := ui.ButtonBase().Key("chip-"+string(st)).Style(
			style.Height(24),
			style.Padding(0, 8, 0, 6),
			style.Gap(5),
			style.Radius(12),
			style.Align(style.Center),
			palAttr(func(pal *palette) style.Attr { return style.Hover(style.Background(pal.rowHover)) }),
		).Label(func() string {
			return say(countMemo.Get())
		}).Tooltip(func() string {
			return say(countMemo.Get()) + " · " + hint()
		})
		b.Children(func() {
			statusIcon(st, unread, 12)
			ui.Text(func() string { return itoa(countMemo.Get()) }).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.FontFeatures("tnum"))
		})
		b.OnClick(func() {
			if jump != nil {
				jump()
			} else {
				a.jumpTo(is)
			}
		})
	})
}

// restartChip offers to restart kerod into this version of Kero, while it
// runs another.
func (a *App) restartChip() {
	b := ui.ButtonBase().Key("chip-restart").Style(
		style.Height(24),
		style.Padding(0, 8, 0, 8),
		style.Gap(6),
		style.Radius(12),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr { return style.Hover(style.Background(pal.rowHover)) }),
	).Label(locales.CommonRestartService()).Tooltip(locales.UpdateRestartTip())
	b.Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(cAttention))
		ui.Text(locales.CommonRestartService()).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(cAttention), style.SingleLine(true))
	})
	b.OnClick(func() {
		a.offerRestart()
	})
}

// footerNote says how the connection to kerod is, by a dot.
func (a *App) footerNote(dot func() style.Color, label string) {
	ui.Row().Style(style.Gap(7), style.Padding(0, 6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
		ui.Text(label).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true)).
			Tooltip(locales.FooterServiceTip())
	})
}

// ago is how long ago a time in Unix milliseconds was, shortly, as
// proto.Ago writes it, in the language the app shows.
func ago(ms int64, now time.Time) string {
	if ms == 0 {
		return ""
	}
	d := now.Sub(time.UnixMilli(ms))
	switch {
	case d < time.Minute:
		return locales.AgoNow()
	case d < time.Hour:
		return locales.AgoMinutes(int(d / time.Minute))
	case d < 24*time.Hour:
		return locales.AgoHours(int(d / time.Hour))
	case d < 7*24*time.Hour:
		return locales.AgoDays(int(d / (24 * time.Hour)))
	}
	return locales.AgoWeeks(int(d / (7 * 24 * time.Hour)))
}

// statusIcon draws a session's status, as the sidebar shows it: a ring
// turning while it works, an amber ring when it needs the user, a filled
// check when it finished unseen, a faint check once seen.
func statusIcon(st proto.Status, unread bool, size float32) ui.Element {
	return statusIconP(st, unread, -1, size)
}

// statusIconP is statusIcon with a program's progress (OSC 7501), 0–100,
// which a working ring fills instead of turning; -1 for none.
func statusIconP(st proto.Status, unread bool, progress int, size float32) ui.Element {
	return statusIconFunc(func() (proto.Status, bool, int) { return st, unread, progress }, size)
}

func statusIconFunc(state func() (proto.Status, bool, int), size float32) ui.Element {
	box := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true)).Label(func() string {
		st, unread, _ := state()
		switch {
		case st == proto.Working:
			return locales.StatusWorking()
		case st == proto.Waiting:
			return locales.StatusNeedsYou()
		case st == proto.Exited:
			return locales.StatusExited()
		case st == proto.Failed:
			return locales.StatusFailed()
		case unread:
			return locales.StatusDone()
		}
		return ""
	})
	curPal := &lightPalette
	var curSt proto.Status
	var curUnread bool
	var curProgress int
	ui.Effect(func() {
		curPal = paletteFor()
		curSt, curUnread, curProgress = state()
		box.Repaint()
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		pal := curPal
		st, unread, progress := curSt, curUnread, curProgress
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H)/2 - 1
		switch {
		case st == proto.Working && progress >= 0:
			var track ui.Path
			track.Circle(cx, cy, rad)
			p.StrokePath(&track, 1.7, pal.text.Alpha(0.13))
			// From the top, clockwise: the circle starts at 3 o'clock.
			p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, max(0.02, float32(progress)/100)), 1.7, pal.text)
			})
		case st == proto.Working:
			var track ui.Path
			track.Circle(cx, cy, rad)
			p.StrokePath(&track, 1.7, pal.text.Alpha(0.13))
			p.AnimationFrame()
			deg := float32(p.Now().UnixMilli()%1000) / 1000 * 360
			p.Transform(ui.Rotation(deg).Around(cx, cy), func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, 0.3), 1.7, pal.text)
			})
		case st == proto.Waiting:
			var ring ui.Path
			ring.Circle(cx, cy, rad)
			p.StrokePath(&ring, 1.7, pal.attention)
			p.AnimationFrame()
			pulse := float32(0.5 + 0.5*math.Sin(float64(p.Now().UnixMilli()%1600)/1600*2*math.Pi))
			var dot ui.Path
			dot.Circle(cx, cy, rad*0.42)
			p.FillPath(&dot, pal.attention.Alpha(0.65+0.35*pulse))
		case st == proto.Failed:
			var disc ui.Path
			disc.Circle(cx, cy, rad+0.5)
			col := pal.danger
			if !unread {
				col = pal.danger.Alpha(0.75)
			}
			p.FillPath(&disc, col)
			p.Line(cx, cy-rad*0.45, cx, cy+rad*0.08, 1.7, pal.onDone)
			var dot ui.Path
			dot.Circle(cx, cy+rad*0.42, 1)
			p.FillPath(&dot, pal.onDone)
		case st == proto.Exited:
			col := pal.textFaint
			if unread {
				col = pal.danger
			}
			var ring ui.Path
			ring.Circle(cx, cy, rad)
			p.StrokePath(&ring, 1.5, col)
			k := rad * 0.38
			p.Line(cx-k, cy-k, cx+k, cy+k, 1.5, col)
			p.Line(cx+k, cy-k, cx-k, cy+k, 1.5, col)
		case unread:
			var disc ui.Path
			disc.Circle(cx, cy, rad+0.5)
			p.FillPath(&disc, pal.done)
			check := (&ui.Path{}).MoveTo(cx-rad*0.42, cy+0.2).LineTo(cx-rad*0.08, cy+rad*0.36).LineTo(cx+rad*0.46, cy-rad*0.34)
			p.StrokePath(check, 1.6, pal.onDone)
		default:
			check := (&ui.Path{}).MoveTo(cx-rad*0.62, cy+0.4).LineTo(cx-rad*0.12, cy+rad*0.5).LineTo(cx+rad*0.66, cy-rad*0.46)
			p.StrokePath(check, 1.5, pal.textFaint)
		}
	})
	return box
}

// --- the card ---

// workSession is the session whose panes the window shows, nil for none:
// a message shows in their place.
func (a *App) workSession() *proto.Session {
	s := a.session(a.selected)
	if s == nil || a.hostOf(s.ID).conn == connVersion || !a.loaded {
		return nil
	}
	return s
}

type emptyCardKey struct {
	kind   string
	host   string
	detail string
}

func (a *App) card(barReader ui.Reader[ui.TitleBar], chromeFn func() chrome, rowWFn func() float32) {
	ui.DynamicOn(func() string {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.loadedSignal().Get()
		a.local().statusSignal().Get()
		if s := a.workSession(); s != nil {
			return s.ID
		}
		return ""
	}, func(sid string) {
		if sid != "" {
			withSide := func() bool {
				return a.side.viewsSignal().Get()[sid]
			}
			// Keep the panes mounted in a stable row so toggling the Diff Viewer
			// never tears down Terminal, Browser, or Editor Panes.
			row := a.bindRef("with-side", ui.Row().Key("with-side").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)))
			row.Children(func() {
				ui.Column().Key("panes").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
					a.panes(barReader, chromeFn, sid, func() bool { return !withSide() })
				})
				ui.Show(withSide, func() {
					a.sideEdge(rowWFn)
					a.viewerCard(sid, rowWFn)
				})
			})
			return
		}

		// No session: one card, for what the app has to say.
		card := paned(ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Radius(14), style.Background(cCard))).Style(style.Overflow(style.Clip))
		card.Children(func() {
			ui.Row().Style(
				style.Height(headerH),
				style.NoShrink(true),
				style.Align(style.Center),
				style.PaddingRight(10),
				style.PaddingLeft(func() float32 { return chromeFn().headerPad }),
			).DragWindow().Children(func() {
				a.sidebarButtons(barReader, chromeFn)
				ui.Text("Kero").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(cText))
				ui.Spacer()
				a.controlsRoom(0)
			})
			ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(func() emptyCardKey {
					a.stateSt().Get()
					a.selectedSignal().Get()
					loaded := a.loadedSignal().Get()
					s := a.session(a.selected)
					h := a.local()
					if s != nil {
						h = a.hostOf(s.ID)
					}
					st := h.statusSignal().Get()
					switch {
					case st.conn == connVersion && h.remote():
						return emptyCardKey{kind: "remote-version", host: h.name, detail: a.hostVersionDetail(h)}
					case st.conn == connVersion:
						return emptyCardKey{kind: "local-version"}
					case st.conn == connFailed && h.cl == nil && !h.remote():
						return emptyCardKey{kind: "failed", detail: st.err}
					case !loaded:
						return emptyCardKey{kind: "loading"}
					default:
						return emptyCardKey{kind: "empty"}
					}
				}, func(k emptyCardKey) {
					switch k.kind {
					case "remote-version":
						a.message(locales.HostVersionTitle(k.host), k.detail, locales.HostUpdateAction(k.host), func() {
							if h := a.hostNamed(k.host); h != nil {
								a.offerHostUpdate(h)
							}
						})
					case "local-version":
						a.message(locales.UpdatedTitle(), locales.UpdatedDetail(), locales.CommonRestartService(), a.restartDaemon)
					case "failed":
						h := a.local()
						a.message(locales.ConnCantReach(), k.detail, locales.CommonTryAgain(), func() { h.retries = 0; h.conn = connConnecting; a.syncState(); a.connect() })
					case "loading":
						ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Spinner().Label(locales.StatusConnectingLabel())
						})
					default:
						a.emptyState()
					}
				})
			})
		})
	})
}

func (a *App) message(title, detail, action string, fn func()) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontSize(17), style.FontWeight(600), style.TextColor(cText))
		ui.Text(detail).Style(style.FontSize(13), style.TextColor(cTextMuted), style.MaxWidth(420), style.TextAlign(style.Center), style.LineHeight(1.4))
		if action != "" {
			ui.Box().Style(style.Height(8))
			button("msg-action", action, "", true, fn)
		}
	})
}

func (a *App) emptyState() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(0), style.Padding(24)).Children(func() {
		ui.Box().Style(style.Width(52), style.Height(52), style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.Background(cChip), style.TextColor(cTextMuted), style.Margin(0, 0, 18, 0)).Children(func() {
			ui.Icon(terminalIcon).Style(style.Width(26), style.Height(26))
		})
		ui.Text(locales.EmptyTitle()).Style(style.FontSize(19), style.FontWeight(650), style.TextColor(cText))
		ui.Text(locales.EmptyDetail()).
			Style(style.FontSize(13.5), style.TextColor(cTextMuted), style.MaxWidth(380), style.TextAlign(style.Center), style.LineHeight(1.45), style.Margin(8, 0, 22, 0))
		ui.Row().Style(style.Gap(10)).Children(func() {
			button("empty-new", locales.ActionNewSession(), a.keys("session.new"), true, func() { a.newSession("") })
			button("empty-open", locales.ActionOpenProject(), a.keys("project.open"), false, a.openProject)
		})
		ui.Column().Style(style.Margin(40, 0, 0, 0), style.Padding(14, 16), style.Gap(6), style.Radius(10), style.Background(cChip), style.MaxWidth(420)).Children(func() {
			ui.Text(locales.EmptyForAgents()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(cTextMuted))
			ui.Text("kero new -n review -- claude\nkero prompt review \"run the tests and fix them\"\nkero wait review && kero read review").
				Style(style.Font("monospace"), style.FontSize(12), style.TextColor(cText), style.LineHeight(1.5)).Selectable()
		})
	})
}
