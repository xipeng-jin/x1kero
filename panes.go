package main

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

const paneGap = 8 // between panes, where the divider is

// bindRef registers an element under id for focus/bounds queries and removes
// it on cleanup. If focusRef(id) was called before the element mounted, it
// focuses automatically via AutoFocus.
func (a *App) bindRef(id string, el ui.Element) ui.Element {
	if a.refs == nil {
		a.refs = map[string]ui.Element{}
	}
	a.refs[id] = el
	if a.pendingFocus == id {
		a.pendingFocus = ""
		el.AutoFocus()
	}
	ui.OnCleanup(func() {
		if a.refs[id] == el {
			delete(a.refs, id)
		}
	})
	return el
}

// paneRef returns the mounted element registered under id, if any.
func (a *App) paneRef(id string) ui.Element {
	return a.refs[id]
}

// focusRef focuses the element registered under id, or remembers it to focus
// as soon as it mounts.
func (a *App) focusRef(id string) {
	if el, ok := a.refs[id]; ok && el.Valid() {
		a.pendingFocus = ""
		el.Focus()
		return
	}
	a.pendingFocus = id
}

// focusOf returns the pane of a session the user is in.
func (a *App) focusOf(s *proto.Session) string {
	if id := a.focus[s.ID]; id != "" && s.PaneByID(id) != nil {
		return id
	}
	if p := s.FocusPane(); p != nil {
		return p.ID
	}
	return ""
}

// shownPanes returns the panes of a session the window shows, as panes
// lays them out: the zoomed one alone, or the one the user is in without
// a layout.
func shownPanes(s *proto.Session) []string {
	p := s.PaneByID(s.Zoomed)
	if p == nil && s.Layout != nil && len(s.Panes) > 1 {
		ids := make([]string, len(s.Panes))
		for i, p := range s.Panes {
			ids[i] = p.ID
		}
		return ids
	}
	if p == nil {
		p = s.FocusPane()
	}
	if p == nil {
		return nil
	}
	return []string{p.ID}
}

// setFocus moves the user into a pane, and tells kerod, which remembers it.
func (a *App) setFocus(s *proto.Session, pane string) {
	if a.focus == nil {
		a.focus = map[string]string{}
	}
	if a.focus[s.ID] == pane && s.Focus == pane {
		return
	}
	a.focus[s.ID] = pane
	s.Focus = pane
	if s.Zoomed != "" {
		s.Zoomed = pane
	}
	a.ensureTerm(pane)
	a.touch(pane)
	a.call(s.ID, "focus", proto.FocusParams{Session: s.ID, Pane: pane}, nil)
	a.syncState()
}

// focusPane gives the keyboard to a pane, and remembers which pane has
// it: a pane that goes away takes the keyboard with it (#390).
func (a *App) focusPane(id string) {
	a.keyPane = id
	a.focusRef(id)
}

// focusGone gives the keyboard to the pane the user is in, when the pane
// that had it is gone: a pane whose program exited, and that kerod closed,
// takes the keyboard with it (#390).
func (a *App) focusGone() {
	// The panes that are gone leave the focus to the pane that took their
	// place: kerod's, which the app follows.
	for i := range a.st.Sessions {
		s := &a.st.Sessions[i]
		id := a.focus[s.ID]
		if id == "" || s.PaneByID(id) != nil {
			continue
		}
		if p := s.FocusPane(); p != nil {
			a.focus[s.ID] = p.ID
		} else {
			delete(a.focus, s.ID)
		}
	}
	if a.keyPane == "" || a.paneAlive(a.keyPane) {
		return
	}
	// The keyboard the pane that is gone had goes to the pane the user is
	// in now.
	a.keyPane = ""
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.focusPane(id)
		}
	}
}

// paneAlive tells whether a pane is one the app knows.
func (a *App) paneAlive(id string) bool {
	for i := range a.st.Sessions {
		if a.st.Sessions[i].PaneByID(id) != nil {
			return true
		}
	}
	return false
}

// focusTerminal gives the keyboard to the pane the user is in.
func (a *App) focusTerminal() {
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.focusPane(id)
		}
		a.claimShown()
	}
}

// keepsFocus tells whether a drag should leave the keyboard in the pane
// the user is in. A browser's page cannot hold it while a button is
// down: given the keyboard back, it takes the mouse capture with it, and
// the drag ends (#394). So the drag gives the keyboard up, and
// restoreFocus gives it back when the drag is over.
func (a *App) keepsFocus() bool {
	s := a.session(a.selected)
	if s == nil {
		return true
	}
	id := a.focusOf(s)
	return id == "" || !a.isBrowser(id)
}

// restoreFocus gives the pane the user is in the keyboard a drag took.
func (a *App) restoreFocus() {
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.focusRef(id)
		}
	}
}

func (a *App) handlePressDown(key string) {
	a.pressHandle = key
	a.pressHandleSignal().Set(key)
}

func (a *App) handlePressUp(key string) {
	if a.pressHandle != key {
		return
	}
	a.pressHandle = ""
	a.pressHandleSignal().Set("")
	if !a.keepsFocus() {
		a.restoreFocus()
	}
}

// layoutShapeKey describes the structural topology of a session's panes
// without ratios, titles, focus, or hover state, so DynamicOn only remounts
// panes when splits are added/removed/reordered/zoomed or a pane's kind changes.
func layoutShapeKey(s *proto.Session) string {
	if s == nil {
		return ""
	}
	multi := len(s.Panes) > 1
	if z := s.PaneByID(s.Zoomed); z != nil || s.Layout == nil || !multi {
		p := z
		if p == nil {
			p = s.FocusPane()
		}
		if p == nil {
			return ""
		}
		return "single:" + p.ID + ":" + strconv.Itoa(int(p.PaneKind())) + ":" + boolTag(multi)
	}
	var b strings.Builder
	var walk func(l *proto.Layout)
	walk = func(l *proto.Layout) {
		if l == nil {
			return
		}
		if l.Leaf() {
			p := s.PaneByID(l.Pane)
			kind := ""
			if p != nil {
				kind = strconv.Itoa(int(p.PaneKind()))
			}
			b.WriteString("L(")
			b.WriteString(l.Pane)
			b.WriteByte(':')
			b.WriteString(kind)
			b.WriteByte(')')
			return
		}
		if l.Row {
			b.WriteString("R(")
		} else {
			b.WriteString("C(")
		}
		walk(l.A)
		b.WriteByte(',')
		walk(l.B)
		b.WriteByte(')')
	}
	walk(s.Layout)
	return b.String()
}

func boolTag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// layoutAtPath finds the split node at path ("a", "b", ...) in a session's layout.
func layoutAtPath(l *proto.Layout, path string) *proto.Layout {
	cur := l
	for i := 0; i < len(path) && cur != nil; i++ {
		if path[i] == 'a' {
			cur = cur.A
		} else {
			cur = cur.B
		}
	}
	return cur
}

// panes shows a session's panes in their layout: the zoomed one alone.
// right reports whether they reach the window's right edge, which the side
// panel takes while it shows.
func (a *App) panes(barReader ui.Reader[ui.TitleBar], chromeFn func() chrome, sid string, right func() bool) {
	ui.DynamicOn(func() string {
		a.stateSt().Get()
		return layoutShapeKey(a.session(sid))
	}, func(_ string) {
		s := a.session(sid)
		if s == nil {
			return
		}
		multi := len(s.Panes) > 1
		if z := s.PaneByID(s.Zoomed); z != nil || s.Layout == nil || !multi {
			p := z
			if p == nil {
				p = s.FocusPane()
			}
			if p != nil {
				a.paneCard(barReader, chromeFn, sid, p.ID, true, true, right, multi)
			}
			return
		}
		a.layoutNode(barReader, chromeFn, sid, s.Layout, "", true, true, right)
	})
}

func (a *App) layoutNode(barReader ui.Reader[ui.TitleBar], chromeFn func() chrome, sid string, l *proto.Layout, path string, top, left bool, right func() bool) {
	if l.Leaf() {
		a.paneCard(barReader, chromeFn, sid, l.Pane, top, left, right, true)
		return
	}
	ratioOf := func() float32 {
		a.stateSt().Get()
		a.layoutDragSignal().Get()
		s := a.session(sid)
		if s == nil {
			return 0.5
		}
		node := layoutAtPath(s.Layout, path)
		if node == nil || node.Ratio <= 0 || node.Ratio >= 1 {
			return 0.5
		}
		return float32(node.Ratio)
	}
	key := "split-" + sid + path
	var box ui.Element
	if l.Row {
		box = ui.Row().Key(key)
	} else {
		box = ui.Column().Key(key)
	}
	box.Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch))
	a.bindRef(key, box)
	box.Children(func() {
		var rightA func() bool
		if !l.Row {
			rightA = right
		}
		ui.Column().Key("a").Style(
			style.Grow(ratioOf),
			style.Basis(0),
			style.MinWidth(0),
			style.MinHeight(0),
			style.Align(style.Stretch),
		).Children(func() {
			a.layoutNode(barReader, chromeFn, sid, l.A, path+"a", top, left, rightA)
		})
		a.divider(sid, path, l.Row, key)
		ui.Column().Key("b").Style(
			style.Grow(func() float32 { return 1 - ratioOf() }),
			style.Basis(0),
			style.MinWidth(0),
			style.MinHeight(0),
			style.Align(style.Stretch),
		).Children(func() {
			a.layoutNode(barReader, chromeFn, sid, l.B, path+"b", top && l.Row, left && !l.Row, right)
		})
	})
}

// divider is the gap between two panes, which a drag moves.
func (a *App) divider(sid, path string, isRow bool, key string) {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)

	ui.DynamicOn(func() bool {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		a.pressHandleSignal().Get()
		return a.keepsFocus()
	}, func(keep bool) {
		var d ui.Element
		if isRow {
			d = ui.Box().Key("div").Style(style.NoShrink(true), style.Width(paneGap), style.Cursor(style.CursorResizeColumn))
		} else {
			d = ui.Box().Key("div").Style(style.NoShrink(true), style.Height(paneGap), style.Cursor(style.CursorResizeRow))
		}
		if keep {
			d.KeepFocus()
		}
		d.OnHover(func(in bool) { hovered.Set(in) })

		var showGrip bool
		var gripCol style.Color
		ui.Effect(func() {
			showGrip = hovered.Get() || pressed.Get()
			gripCol = paletteFor().textFaint.Alpha(0.7)
			d.Repaint()
		})
		d.Draw(func(p *ui.Painter, r ui.Rect) {
			if !showGrip {
				return
			}
			if isRow {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, gripCol, 1.5)
			} else {
				p.Fill(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + r.H/2 - 1.5, W: 36, H: 3}, gripCol, 1.5)
			}
		})

		var dragging bool
		var startPos float32
		var startRatio float64
		d.OnPointer(func(ev ui.PointerEvent) {
			s := a.session(sid)
			if s == nil {
				return
			}
			l := layoutAtPath(s.Layout, path)
			if l == nil {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				pressed.Set(true)
				a.handlePressDown(key)
				if ev.Clicks == 2 {
					l.Ratio = 0.5
					a.saveLayout(s)
					a.syncLayoutDrag()
					return
				}
				dragging = true
				if isRow {
					startPos = ev.Window.X
				} else {
					startPos = ev.Window.Y
				}
				r := l.Ratio
				if r <= 0 || r >= 1 {
					r = 0.5
				}
				startRatio = r
				a.layoutDrag.session, a.layoutDrag.split, a.layoutDrag.ratio = sid, key, r
			case ui.PointerMove:
				if !dragging {
					return
				}
				b := a.paneRef(key).Bounds()
				size, delta := b.W-paneGap, ev.Window.X-startPos
				if !isRow {
					size, delta = b.H-paneGap, ev.Window.Y-startPos
				}
				if size > 0 {
					a.layoutDrag.ratio = startRatio + float64(delta/size)
					l.Ratio = math.Min(math.Max(a.layoutDrag.ratio, proto.MinRatio), proto.MaxRatio)
					a.syncLayoutDrag()
				}
			case ui.PointerRelease, ui.PointerCancel:
				pressed.Set(false)
				if dragging {
					dragging = false
					a.layoutDrag.session, a.layoutDrag.split = "", ""
					a.saveLayout(s)
					a.syncLayoutDrag()
				}
				a.handlePressUp(key)
			}
		})
	})
}

// paneCard is a pane: a card with a header and the terminal. top, left and
// right tell that it touches the window's edges, where the header drags
// the window, keeps clear of the traffic lights on macOS, and keeps room
// for the window controls elsewhere (controlsRoom).
func (a *App) paneCard(barReader ui.Reader[ui.TitleBar], chromeFn func() chrome, sid, pid string, top, left bool, right func() bool, multi bool) {
	s := a.session(sid)
	if s == nil {
		return
	}
	p := s.PaneByID(pid)
	if p == nil {
		return
	}
	kind := p.PaneKind()

	focusedFn := func() bool {
		a.stateSt().Get()
		a.focusSignal().Get()
		cur := a.session(sid)
		return cur != nil && a.focusOf(cur) == pid
	}
	dimsFn := func() bool {
		dim := a.setSt().Get().DimUnfocused
		return multi && kind != proto.BrowserPane && dim
	}
	bgColor := ui.AnimateColorTo(func() style.Color {
		pal := paletteFor()
		if dimsFn() && !focusedFn() {
			return pal.cardDim
		}
		return pal.card
	}, ui.Animation{Duration: 140 * time.Millisecond})

	hoveredSig := ui.NewSignal(false)
	draggingSig := ui.NewSignal(false)
	zoneSig := ui.NewSignal(zoneNone)

	// Spring in newly arrived panes via style.Enter, and shrink slightly while dragged.
	arrived := a.arrived[pid]
	if arrived {
		c := ui.Current()
		c.Post(func() { delete(a.arrived, pid) })
	}
	dragSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond, Bounce: 0.18}}
	scaleAnim := ui.AnimateTo(func() float32 {
		if draggingSig.Get() {
			return 0.985
		}
		return 1
	}, dragSpring)
	opAnim := ui.AnimateTo(func() float32 {
		if draggingSig.Get() {
			return 0.55
		}
		return 1
	}, dragSpring)

	card := ui.Column().Key("pane-"+pid).Style(
		style.Grow(1),
		style.Basis(0),
		style.MinWidth(0),
		style.MinHeight(0),
		style.Radius(14),
		style.Overflow(style.Clip),
		style.Background(bgColor.Get),
		style.Scale(scaleAnim.Get),
		style.Opacity(opAnim.Get),
	)
	if arrived {
		card.Style(
			style.Enter(style.Scale(0.94), style.Opacity(0.3)),
			ui.Animate(&ui.Transition{Animation: dragSpring, Pose: true, Opacity: true}),
		)
	}
	paned(card)
	a.bindRef("card-"+pid, card)

	card.OnHover(func(in bool) {
		hoveredSig.Set(in)
		if !in && a.hoverPane == pid {
			a.hoverPane = ""
		}
	})
	card.OnPointerMove(func(x, y float32) {
		if a.set.FocusFollowsMouse && multi {
			b := card.Bounds()
			at := [2]float32{b.X + x, b.Y + y}
			moved := at != a.hoverAt
			a.hoverAt = at
			if hoveredSig.Peek() && a.hoverPane != pid {
				a.hoverPane = pid
				if cur := a.session(sid); cur != nil && moved && a.focusOf(cur) != pid {
					a.setFocus(cur, pid)
					a.focusPane(pid)
				}
			}
		}
	})
	// The card takes presses: one on its padding, beside the terminal,
	// focuses the pane, rather than going on to what drags the window.
	card.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
				a.setFocus(cur, pid)
				a.focusPane(pid)
			}
		}
	})

	// Another pane dragged over this one: where it would go.
	if multi {
		card.OnDragOver(func(d paneDrag, over bool) {
			if d.session != sid || d.pane == pid {
				return
			}
			if !over {
				zoneSig.Set(zoneNone)
			}
		})
		card.OnDragMove(func(d paneDrag, at ui.Point) {
			if d.session != sid || d.pane == pid {
				return
			}
			b := card.Bounds()
			z := zoneAt((at.X-b.X)/max(b.W, 1), (at.Y-b.Y)/max(b.H, 1))
			a.lastZone = z
			zoneSig.Set(z)
		})
		card.OnDrop(func(d paneDrag, at ui.Point) {
			if d.session != sid || d.pane == pid {
				return
			}
			b := card.Bounds()
			drop := zoneAt((at.X-b.X)/max(b.W, 1), (at.Y-b.Y)/max(b.H, 1))
			if drop == zoneNone {
				drop = a.lastZone
			}
			zoneSig.Set(zoneNone)
			a.movePane(sid, d.pane, pid, drop)
		})
	}

	f := paneFrame{
		barReader: barReader,
		chromeFn:  chromeFn,
		top:       top,
		left:      left,
		right:     right,
		multi:     multi,
		focused:   focusedFn,
		hovered:   hoveredSig.Get,
		dragging:  draggingSig,
		card:      card,
	}

	veilOp := ui.AnimateTo(func() float32 {
		if dimsFn() && !focusedFn() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 160 * time.Millisecond})

	card.Children(func() {
		switch kind {
		case proto.BrowserPane:
			// A browser's address bar is its header.
			a.paneBrowser(sid, pid, f)
		case proto.EditorPane:
			a.paneEditor(sid, pid, f)
		default:
			a.paneHeader(sid, pid, f)
			a.paneTerminal(sid, pid)
		}
		ui.Show(dimsFn, func() {
			// The panes the user is not in fade, text and all.
			ui.Box().Key("veil").Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Background(palColor(func(pal *palette) style.Color { return pal.veil })),
				style.Opacity(veilOp.Get),
			).PassThrough(true)
		})
		ui.Show(func() bool { return zoneSig.Get() != zoneNone }, func() {
			a.dropPreview(zoneSig)
		})
	})
}

// paneDrag is a pane dragged by its title to another place.
type paneDrag struct{ session, pane string }

// dropZone is where a pane dropped on another goes: beside it, on a side,
// or in its place, which the other takes (swap).
type dropZone int

const (
	zoneNone dropZone = iota
	zoneLeft
	zoneRight
	zoneUp
	zoneDown
	zoneSwap
)

// zoneAt returns the zone under the pointer, at u, v of a pane (0 to 1):
// its middle swaps, else the nearest edge.
func zoneAt(u, v float32) dropZone {
	if u > 0.3 && u < 0.7 && v > 0.3 && v < 0.7 {
		return zoneSwap
	}
	best, zone := u, zoneLeft
	for _, e := range []struct {
		d float32
		z dropZone
	}{{1 - u, zoneRight}, {v, zoneUp}, {1 - v, zoneDown}} {
		if e.d < best {
			best, zone = e.d, e.z
		}
	}
	return zone
}

func (z dropZone) side() string {
	return [...]string{"", "left", "right", "up", "down", ""}[z]
}

// dropPreview shows, over the pane under the pointer, the room the
// dragged pane would take, gliding from zone to zone, with what dropping
// does.
func (a *App) dropPreview(zoneSig *ui.Signal[dropZone]) {
	rectOf := func(z dropZone) [4]float32 {
		return [...][4]float32{
			zoneNone:  {0, 0, 100, 100},
			zoneLeft:  {0, 0, 50, 100},
			zoneRight: {50, 0, 50, 100},
			zoneUp:    {0, 0, 100, 50},
			zoneDown:  {0, 50, 100, 50},
			zoneSwap:  {0, 0, 100, 100},
		}[z]
	}
	spring := ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.12}}
	l := ui.AnimateTo(func() float32 { return rectOf(zoneSig.Get())[0] }, spring)
	t := ui.AnimateTo(func() float32 { return rectOf(zoneSig.Get())[1] }, spring)
	w := ui.AnimateTo(func() float32 { return rectOf(zoneSig.Get())[2] }, spring)
	h := ui.AnimateTo(func() float32 { return rectOf(zoneSig.Get())[3] }, spring)

	o := ui.Column().Key("drop").Style(
		style.Position(style.Absolute),
		style.Padding(8),
		style.Enter(style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond}, Opacity: true}),
		style.Left(func() style.Length { return style.Percent(l.Get()) }),
		style.Top(func() style.Length { return style.Percent(t.Get()) }),
		style.Width(func() style.Length { return style.Percent(w.Get()) }),
		style.Height(func() style.Length { return style.Percent(h.Get()) }),
	).PassThrough(true)
	o.Children(func() {
		room := ui.Column().Style(
			style.Grow(1),
			style.Radius(10),
			style.Align(style.Center),
			palAttr(func(pal *palette) style.Attr {
				return style.Of(
					style.Background(pal.accent.Alpha(0.10)),
					style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 28, Spread: 0, Color: pal.accent.Alpha(0.22), Inset: true}),
				)
			}),
		)
		room.Children(func() {
			// The label sits high in the room, clear of the title the
			// pointer carries through its middle.
			ui.Box().Style(style.Height(style.Percent(22)), style.NoShrink(true))
			pill := ui.Row().Style(
				style.Height(30),
				style.Padding(0, 12),
				style.Gap(7),
				style.Radius(15),
				style.Align(style.Center),
				style.Background(cAccent),
				style.TextColor(palColor(func(pal *palette) style.Color { return pal.onAccent })),
				style.Enter(style.Scale(0.9)),
				ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
			)
			floating(pill).Children(func() {
				ui.Icon(func() *ui.SVG {
					switch zoneSig.Get() {
					case zoneUp, zoneDown:
						return splitDownIcon
					case zoneSwap:
						return swapIcon
					default:
						return splitRightIcon
					}
				}).Style(style.Width(14), style.Height(14))
				ui.Text(func() string {
					switch zoneSig.Get() {
					case zoneLeft:
						return locales.PaneSplitLeft()
					case zoneRight:
						return locales.ActionSplitRight()
					case zoneUp:
						return locales.PaneSplitUp()
					case zoneDown:
						return locales.ActionSplitDown()
					case zoneSwap:
						return locales.PaneSwap()
					default:
						return ""
					}
				}).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true))
			})
		})
	})
}

// saveLayout gives a session's kerod its layout as the app shows it, in
// turn with the Editor Pane calls (callInOrder): served before a click's
// pane.editor made before it, kerod would refuse it, as the panes it
// arranges are no longer all the session's.
func (a *App) saveLayout(s *proto.Session) {
	a.callInOrder(context.Background(), a.hostOf(s.ID), "layout", proto.LayoutParams{Session: s.ID, Layout: s.Layout.Clone()}, nil, func(err error) {
		if err != nil {
			a.toast(err.Error())
		}
	})
}

// movePane puts a pane dropped on another beside it, or in its place.
func (a *App) movePane(sid, pane, target string, zone dropZone) {
	s := a.session(sid)
	if s == nil || s.Layout == nil || zone == zoneNone {
		return
	}
	if zone == zoneSwap {
		s.Layout = s.Layout.Swap(pane, target)
		a.arrived[target] = true
	} else {
		s.Layout = s.Layout.Move(pane, target, zone.side())
	}
	a.arrived[pane] = true
	s.Zoomed = ""
	a.setFocus(s, pane)
	a.focusPane(pane)
	a.saveLayout(s)
	a.pinPane(s.PaneByID(pane))
	if zone == zoneSwap {
		a.pinPane(s.PaneByID(target))
	}
	a.syncState()
}

// paneFrame is where a pane's card is and how it shows, which its header
// builds around.
type paneFrame struct {
	barReader        ui.Reader[ui.TitleBar]
	chromeFn         func() chrome
	top, left        bool
	right            func() bool
	multi            bool
	focused, hovered func() bool
	dragging         *ui.Signal[bool]
	card             ui.Element
}

// showControls tells that the header's buttons show: while the pointer is
// over the pane, or it is the one the user is in among several, and not
// while it is being dragged.
func (f paneFrame) showControls() bool {
	return (f.hovered() || f.focused() && f.multi) && !f.dragging.Get()
}

// headerStart is where a header's content starts: with the sidebar
// hidden, the header at the window's top left starts after the traffic
// lights and the sidebar's buttons, which come here.
func (a *App) headerStart(f paneFrame) float32 {
	if f.top && f.left {
		return f.chromeFn().headerPad
	}
	return 16
}

// headerParts are what a pane's kind shows in its header (paneTop): title
// in the grip the pane is dragged by, and doubleClick as it is double
// clicked; beside, after it; chips, past the stretch; tools, buttons
// before the pane's own, which are told whether those show.
type headerParts struct {
	title       func()
	doubleClick func()
	beside      func()
	chips       func()
	tools       func(show func() bool)
}

// paneTop builds a terminal's or an editor's header around what its kind
// shows (headerParts).
func (a *App) paneTop(sid, pid string, f paneFrame, parts headerParts) {
	h := ui.Row().Key("hdr").Style(
		style.Height(headerH),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Gap(8),
		style.PaddingRight(10),
		style.PaddingLeft(func() float32 { return a.headerStart(f) }),
	)
	focusThis := func() {
		if cur := a.session(sid); cur != nil && (a.focusOf(cur) != pid || a.side.focused) {
			a.side.focused = false
			a.setFocus(cur, pid)
			a.focusPane(pid)
		}
	}
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			focusThis()
		}
	})
	h.Children(func() {
		if f.top && f.left {
			a.sidebarButtons(f.barReader, f.chromeFn)
		}
		// The title is the pane's handle: dragged, it takes the pane to
		// another place in the session.
		grip := ui.Row().Key("grip").Style(
			style.Gap(8),
			style.Align(style.Center),
			style.Shrink(1),
			style.MinWidth(0),
			style.Height(28),
			style.Padding(0, 8),
			style.Margin(0, 0, 0, -8),
			style.Radius(8),
		)
		if f.multi {
			grip.Drag(paneDrag{sid, pid}).Tooltip(locales.PaneDragTip())
			grip.OnDragging(func(d bool) { f.dragging.Set(d) })
			grip.Style(style.Dynamic(func() style.Attr {
				pal := paletteFor()
				if f.dragging.Get() {
					return style.Background(pal.popover)
				}
				return style.Hover(style.Background(pal.rowHover), style.Cursor(style.CursorGrab))
			}))
		}
		grip.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 0 {
				focusThis()
				if parts.doubleClick != nil && ev.Clicks == 2 {
					parts.doubleClick()
				}
			}
		})
		grip.Children(func() { parts.title() })
		if parts.beside != nil {
			parts.beside()
		}
		// The header's empty stretch moves the window, as a title bar
		// does, and zooms it on a double click: the header around it
		// takes clicks, which focus the pane.
		gap := ui.Box().Key("drag").Style(style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch))
		if f.top {
			gap.DragWindow()
		}
		if parts.chips != nil {
			parts.chips()
		}
		// The button that shows the right sidebar sits by the pane's own,
		// as one row of buttons.
		ui.Row().Key("buttons").Style(style.NoShrink(true), style.Align(style.Center)).Children(func() {
			if parts.tools != nil {
				parts.tools(f.showControls)
			}
			a.paneControls(sid, pid, f.showControls, f.multi)
			if f.top && f.right != nil {
				ui.Show(f.right, a.showRightButton)
			}
		})
		if f.top && f.right != nil {
			ui.Show(f.right, func() { a.controlsRoom(8) })
		}
	})
}

// paneTitle is a header's title: muted in a pane the user is not in,
// among several, but not while it is dragged.
func paneTitle(title func() string, f paneFrame) ui.Element {
	size := float32(13.5)
	if !f.multi {
		size = 14
	}
	return ui.Text(title).Style(
		style.FontSize(size),
		style.FontWeight(600),
		style.SingleLine(true),
		style.Ellipsis("…"),
		style.Shrink(1),
		style.TextColor(func() style.Color {
			pal := paletteFor()
			if f.multi && !f.focused() && !f.dragging.Get() {
				return pal.textMuted
			}
			return pal.text
		}),
	)
}

// paneDir is the folder a header says, after its title.
func paneDir(dir func() string) ui.Element {
	return ui.Text(dir).Style(style.FontSize(13), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(2), style.MinWidth(0))
}

// paneHeader builds a terminal's header.
func (a *App) paneHeader(sid, pid string, f paneFrame) {
	getPane := func() *proto.Pane {
		a.stateSt().Get()
		if s := a.session(sid); s != nil {
			return s.PaneByID(pid)
		}
		return nil
	}
	titleFn := func() string {
		a.stateSt().Get()
		s := a.session(sid)
		if s == nil {
			return ""
		}
		if !f.multi {
			return s.DisplayName(a.setSt().Get().SessionName)
		}
		if p := s.PaneByID(pid); p != nil {
			return p.PaneName()
		}
		return ""
	}
	a.paneTop(sid, pid, f, headerParts{
		title: func() {
			if f.multi {
				ui.Show(func() bool {
					p := getPane()
					return p != nil && (p.Status != proto.Idle || p.Unread)
				}, func() {
					statusIconFunc(func() (proto.Status, bool, int) {
						if p := getPane(); p != nil {
							return p.Status, p.Unread, p.Progress
						}
						return proto.Idle, false, -1
					}, 13)
				}, func() {
					ui.Icon(func() *ui.SVG {
						if p := getPane(); p != nil {
							return programIcon(p)
						}
						return terminalIcon
					}).Style(style.Width(14), style.Height(14), style.TextColor(cTextFaint))
				})
			}
			name := paneTitle(titleFn, f).Style(style.MinWidth(30))
			if !f.multi {
				name.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
						a.startRename(sid)
					}
				})
			}
			// The home directory names itself "~", which the title may
			// already say; another machine's, as scp writes it: devbox:~/api.
			dirFn := func() string {
				p := getPane()
				if p == nil {
					return ""
				}
				return a.hostOf(pid).shortDir(p.WorkDir())
			}
			ui.Show(func() bool {
				p := getPane()
				if p == nil {
					return false
				}
				h := a.hostOf(pid)
				return h.shortDir(p.WorkDir()) != titleFn() || h.remote()
			}, func() {
				h := a.hostOf(pid)
				if !h.remote() {
					paneDir(dirFn)
				} else {
					ui.Row().Key("where").Style(style.Shrink(2), style.MinWidth(0), style.Align(style.Center)).Children(func() {
						ui.Text(h.name+":").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(palColor(func(pal *palette) style.Color {
							return pal.hostColor(h)
						})), style.SingleLine(true), style.NoShrink(true))
						paneDir(dirFn).Style(style.Shrink(1))
					})
				}
			})
		},
		beside: func() {
			a.gitChip(f.card, pid)
		},
		chips: func() { a.paneChips(pid, !f.multi) },
	})
}

// sidebarButtons are the sidebar's buttons, which the header at the
// window's top left holds while the sidebar hides.
func (a *App) sidebarButtons(barReader ui.Reader[ui.TitleBar], chromeFn func() chrome) {
	ui.Show(func() bool { return chromeFn().shown < 0.5 }, func() {
		ui.Row().Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Bottom(0),
			style.Align(style.Center),
			style.Gap(2),
			style.Left(func() style.Length { return style.Px(chromeFn().buttonsLeft(barReader.Get())) }),
			style.Opacity(func() float32 { return 1 - 2*chromeFn().shown }),
		).Children(func() {
			iconButtonFunc("show-sidebar", func() *ui.SVG { return sidebarIcon }, func() string {
				return a.tipLive(locales.SidebarShow(), "sidebar.toggle")
			}, a.toggleSidebar)
			iconButtonFunc("new-session-2", func() *ui.SVG { return plusIcon }, func() string {
				return a.tipLive(locales.ActionNewSession(), "session.new")
			}, func() { a.newSession("") })
		})
	})
}

// paneControls are a header's buttons acting on its pane, which show while
// the pointer is over it. A pane with edits to save, among several, keeps
// its close button showing them, as an editor's tab does.
func (a *App) paneControls(sid, pid string, show func() bool, multi bool) {
	closePane := func() { a.closePane(a.session(sid), pid, true) }
	unsavedFn := func() bool {
		a.editorsSignal().Get()
		return multi && a.paneUnsaved(pid)
	}
	op := ui.AnimateTo(func() float32 { return b2f(show()) }, ui.Animation{Duration: 120 * time.Millisecond})

	ui.Row().Key("controls").Style(style.Gap(0), style.Align(style.Center), style.Opacity(op.Get)).Children(func() {
		ui.Show(func() bool { return show() || op.Get() > 0 }, func() {
			iconButtonFunc("split-r", func() *ui.SVG { return splitRightIcon }, func() string {
				return a.tipLive(locales.ActionSplitRight(), "pane.split.right")
			}, func() { a.splitPane(a.session(sid), pid, "right") })
			iconButtonFunc("split-d", func() *ui.SVG { return splitDownIcon }, func() string {
				return a.tipLive(locales.ActionSplitDown(), "pane.split.down")
			}, func() { a.splitPane(a.session(sid), pid, "down") })
			if multi {
				zoom := func() { a.zoomPane(a.session(sid), pid) }
				iconButtonFunc("zoom", func() *ui.SVG {
					a.stateSt().Get()
					if s := a.session(sid); s != nil && s.Zoomed == pid {
						return unzoomIcon
					}
					return zoomIcon
				}, func() string {
					a.stateSt().Get()
					if s := a.session(sid); s != nil && s.Zoomed == pid {
						return a.tipLive(locales.PaneShowAll(), "pane.zoom")
					}
					return a.tipLive(locales.ActionZoomPane(), "pane.zoom")
				}, zoom)
				ui.Show(func() bool { return !unsavedFn() }, func() {
					iconButtonFunc("close", func() *ui.SVG { return closeIcon }, func() string {
						return a.tipLive(locales.PaneClose(), "pane.close")
					}, closePane)
				})
			}
		})
	})
	ui.Show(unsavedFn, func() {
		closeButton("close", func() string {
			return a.tipLive(locales.PaneClose(), "pane.close")
		}, func() bool { return true }, closePane)
	})
}

// paneChips says what the pane is doing. With several panes the title
// already leads with the status icon, so the chips go without (icon false).
func (a *App) paneChips(pid string, icon bool) {
	c := ui.Current()
	agoTick := ui.NewSignal[int64](0)
	var cancelTick func()
	ui.Watch(func() bool {
		a.stateSt().Get()
		agoTick.Get()
		p := a.paneOf(pid)
		return p != nil && p.Status == proto.Working && p.Progress < 0
	}, func(tick, _ bool) {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
		if tick {
			cancelTick = c.After(30*time.Second, func() { agoTick.Set(c.Now().UnixNano()) })
		}
	})
	ui.OnCleanup(func() {
		if cancelTick != nil {
			cancelTick()
		}
	})

	paneState := func() (proto.Status, bool, int) {
		a.stateSt().Get()
		if p := a.paneOf(pid); p != nil {
			return p.Status, p.Unread, p.Progress
		}
		return "", false, -1
	}

	ui.DynamicOn(func() string {
		a.stateSt().Get()
		p := a.paneOf(pid)
		if p == nil {
			return ""
		}
		switch p.Status {
		case proto.Waiting:
			return "waiting"
		case proto.Working:
			return "working"
		case proto.Failed:
			return "failed"
		case proto.Exited:
			return "exited"
		case proto.Idle:
			if p.Message != "" {
				return "idle-msg"
			}
		}
		return ""
	}, func(kind string) {
		switch kind {
		case "waiting":
			chip(palColor(func(pal *palette) style.Color { return pal.attnSoft }), cAttention, func() {
				if icon {
					statusIconFunc(paneState, 11)
				}
				ui.Text(func() string {
					a.stateSt().Get()
					p := a.paneOf(pid)
					if p == nil {
						return ""
					}
					if p.Message != "" {
						return p.Message
					}
					if m := map[string]string{"permission": locales.PaneNeedsPermission(), "question": locales.PaneHasQuestion(), "auth": locales.PaneNeedsSignIn()}[p.Kind]; m != "" {
						return m
					}
					return locales.StatusNeedsYou()
				}).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
			})
		case "working":
			chip(cChip, cTextMuted, func() {
				if icon {
					statusIconFunc(func() (proto.Status, bool, int) {
						st, _, prog := paneState()
						return st, false, prog
					}, 11)
				}
				ui.Text(func() string {
					a.stateSt().Get()
					agoTick.Get()
					p := a.paneOf(pid)
					if p == nil {
						return ""
					}
					label := ago(p.Since, c.Now())
					if p.Progress >= 0 {
						label = itoa(p.Progress) + "%"
					}
					if p.Message != "" {
						label = p.Message + " · " + label
					}
					return label
				}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
			})
		case "failed":
			chip(palColor(func(pal *palette) style.Color { return pal.danger.Alpha(0.1) }), cDanger, func() {
				if icon {
					statusIconFunc(func() (proto.Status, bool, int) {
						st, _, _ := paneState()
						return st, true, -1
					}, 11)
				}
				ui.Text(func() string {
					a.stateSt().Get()
					p := a.paneOf(pid)
					if p == nil || p.Message == "" {
						return locales.StatusFailed()
					}
					return p.Message
				}).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
			})
		case "exited":
			chip(palColor(func(pal *palette) style.Color { return pal.danger.Alpha(0.1) }), cDanger, func() {
				ui.Text(func() string {
					a.stateSt().Get()
					code := 0
					if p := a.paneOf(pid); p != nil {
						code = p.ExitCode
					}
					return locales.PaneExited(itoa(code))
				}).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true))
			})
			button("restart-"+pid, locales.CommonRestart(), "", false, func() {
				a.restartSession(pid)
			})
		case "idle-msg":
			chip(cChip, cTextMuted, func() {
				if icon {
					statusIconFunc(paneState, 11)
				}
				ui.Text(func() string {
					a.stateSt().Get()
					if p := a.paneOf(pid); p != nil {
						return p.Message
					}
					return ""
				}).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
			})
		}
	})

	ui.Show(func() bool {
		a.stateSt().Get()
		p := a.paneOf(pid)
		return p != nil && p.Process != "" && p.Status != proto.Exited
	}, func() {
		chip(cChip, cTextMuted, func() {
			ui.Text(func() string {
				a.stateSt().Get()
				if p := a.paneOf(pid); p != nil {
					return p.Process
				}
				return ""
			}).Style(style.FontSize(12), style.SingleLine(true))
		}).Tooltip(locales.PaneForegroundTip())
	})
}

type termBodyKey struct {
	term        *terminal.Terminal
	err         string
	hostWaiting bool
	hostConn    connState
	hostBusy    string
	showSpinner bool
}

func (a *App) paneTerminal(sid, pid string) {
	c := ui.Current()
	if a.terms[pid] == nil {
		a.ensureTerm(pid)
	}
	e0 := a.terms[pid]
	initSpin := e0 != nil && e0.term == nil && e0.err == "" && time.Since(e0.started) > 250*time.Millisecond
	spinReady := ui.NewSignal(initSpin)
	var cancelSpin func()
	ui.Watch(func() bool {
		ts := a.termsSignal().Get()[pid]
		return a.terms[pid] != nil && ts.term == nil && ts.err == ""
	}, func(waiting, _ bool) {
		if cancelSpin != nil {
			cancelSpin()
			cancelSpin = nil
		}
		if !waiting {
			spinReady.Set(false)
			return
		}
		e := a.terms[pid]
		if time.Since(e.started) > 250*time.Millisecond {
			spinReady.Set(true)
			return
		}
		cancelSpin = c.After(260*time.Millisecond, func() {
			spinReady.Set(true)
		})
	})
	ui.OnCleanup(func() {
		if cancelSpin != nil {
			cancelSpin()
		}
	})

	fileOver := ui.NewSignal(false)
	// The terminal fills the card under the header: its own padding
	// takes the colors of the cells beside it, so that a full-screen
	// program's background reaches the card's edges.
	body := ui.Box().Key("body").Style(style.Grow(1), style.MinHeight(0))
	// A file or folder of the Files tab dropped on the terminal: its
	// path, as a file dropped from the file manager types it.
	body.OnDragOver(func(_ fileDrag, over bool) { fileOver.Set(over) })
	body.OnDrop(func(d fileDrag, _ ui.Point) {
		fileOver.Set(false)
		a.insertPath(sid, pid, d)
	})
	body.Children(func() {
		ui.DynamicOn(func() termBodyKey {
			ts := a.termsSignal().Get()[pid]
			h := a.hostOf(pid)
			hst := h.statusSignal().Get()
			e := a.terms[pid]
			var k termBodyKey
			switch {
			case ts.term != nil:
				k.term = ts.term
			case e == nil && h.remote() && hst.conn != connReady:
				k.hostWaiting = true
				k.hostConn = hst.conn
				k.hostBusy = hst.busy
			case ts.err != "":
				k.err = ts.err
			default:
				k.showSpinner = spinReady.Get() || (e != nil && time.Since(e.started) > 250*time.Millisecond)
			}
			return k
		}, func(k termBodyKey) {
			switch {
			case k.term != nil:
				el := a.bindRef(pid, terminal.View(k.term).Key("term").Style(style.Width(style.Fill), style.Height(style.Fill)))
				checkPeek := func() {
					if link, isPath, at := k.term.HoveredLink(); isPath {
						a.imagePeek(pid, link, at, el.Bounds())
					} else if pth, ok := filePeekPath(link, a.hostOf(pid).windows()); ok {
						a.imagePeek(pid, pth, at, el.Bounds())
					} else {
						a.clearPeek(pid)
					}
				}
				el.OnPointerMove(func(_, _ float32) { checkPeek() })
				el.OnHover(func(in bool) {
					if !in {
						a.clearPeek(pid)
					} else {
						checkPeek()
					}
				})
				ui.Watch(c.Modifiers, func(_, _ ui.Modifiers) { checkPeek() })
				ui.OnCleanup(func() { a.clearPeek(pid) })
				el.OnFocus(func(focused bool) {
					if focused {
						if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
							a.setFocus(cur, pid)
						}
					}
				})
				ui.Show(func() bool {
					return a.find.paneSignal().Get() == pid
				}, func() {
					if p := a.paneOf(pid); p != nil {
						a.findBar(p, k.term)
					}
				})
			case k.hostWaiting:
				// Shown as it was, until its host is back.
				a.hostWaiting(a.hostOf(pid))
			case k.err != "":
				a.message(locales.PaneCantShow(), k.err, locales.CommonTryAgain(), func() {
					a.dropTerm(pid)
					a.ensureTerm(pid)
					a.syncState()
				})
			case k.showSpinner:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner().Label(locales.PaneAttaching()) })
			}
		})
		ui.Show(fileOver.Get, func() {
			ui.Box().Key("file-over").Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Radius(10),
				style.BorderWidth(2),
				palAttr(func(pal *palette) style.Attr {
					return style.Of(
						style.Background(pal.accent.Alpha(0.06)),
						style.BorderColor(pal.accent.Alpha(0.55)),
					)
				}),
			).PassThrough(true)
		})
	})
}

// hostWaiting is what a pane of another machine shows while it waits on
// its host: reconnecting, or why it can't, with a button to try again.
func (a *App) hostWaiting(h *host) {
	switch {
	case h.conn == connConnecting || h.busy != "":
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
			ui.Spinner()
			ui.Text(locales.HostReconnectingTo(h.name)).Style(style.FontSize(12.5), style.TextColor(cTextFaint))
		})
	default:
		a.message(a.hostProblem(h), h.err, locales.CommonTryAgain(), func() { a.reconnectHost(h) })
	}
}

// --- pane actions ---

func (a *App) splitPane(s *proto.Session, at, direction string) {
	if s == nil {
		return
	}
	if at == "" {
		at = a.focusOf(s)
	}
	a.split(s, proto.CreateParams{Split: at, Direction: direction})
}

// split makes a pane beside another, as p asks, on the session's host,
// and puts the user in it.
func (a *App) split(s *proto.Session, p proto.CreateParams) {
	if s == nil {
		return
	}
	h := a.hostOf(s.ID)
	if pane := s.PaneByID(p.Split); pane != nil && pane.PaneKind() == proto.TerminalPane {
		p.Cols, p.Rows = pane.Cols, pane.Rows
		if p.Direction == "down" || p.Direction == "up" {
			p.Rows = max(p.Rows/2, 4)
		} else {
			p.Cols = max(p.Cols/2, 10)
		}
	}
	cl := h.cl
	if cl == nil {
		return
	}
	go func() {
		var ns proto.Session
		err := cl.Call("split", p, &ns)
		a.update(func() {
			if err != nil {
				a.toast(err.Error())
				return
			}
			a.replaceSession(h, ns)
			if cur := a.session(ns.ID); cur != nil {
				if a.focus == nil {
					a.focus = map[string]string{}
				}
				a.focus[ns.ID] = ns.Focus
				a.ensureTerm(ns.Focus)
				a.touch(ns.Focus)
				if !a.isBrowser(ns.Focus) {
					// A browser takes the keyboard in its address bar, or
					// its page once it has one.
					a.focusPane(ns.Focus)
				}
			}
		})
	}()
}

// replaceSession puts a session as kerod answered into the state, before
// the state that has it comes.
func (a *App) replaceSession(h *host, ns proto.Session) {
	// Its new pane is the host's from now, as its terminal attaches there.
	a.own(h, ns)
	for i := range a.st.Sessions {
		if a.st.Sessions[i].ID == ns.ID {
			a.st.Sessions[i] = ns
			a.keepRenames(&a.st.Sessions[i])
			a.syncState()
			return
		}
	}
	a.addPending(h, ns)
	a.syncState()
}

func (a *App) closePane(s *proto.Session, pane string, ask bool) {
	a.closePaneThen(s, pane, ask, false)
}

// closePaneThen closes a pane, asking first, with ask, to save its edits,
// then what closing it asks besides. dontSave: the user said not to save
// them, which discards them as the pane closes, not before, as a question
// after may still cancel the close.
func (a *App) closePaneThen(s *proto.Session, pane string, ask, dontSave bool) {
	if s == nil {
		return
	}
	p := s.PaneByID(pane)
	if len(s.Panes) <= 1 {
		// What the user said not to save was the pane's: of a session left
		// with another pane, it says nothing.
		if dontSave && p == nil {
			return
		}
		a.closeSessionThen(s.ID, ask, dontSave)
		return
	}
	if p == nil {
		return
	}
	// An Editor Pane's edits not saved: asking first to save them, as the
	// viewer does. Its pane closes once they are, or the user says not to.
	if ask && !dontSave {
		if ts := a.editorTargets(pane); len(ts) > 0 {
			sid := s.ID
			a.askToSave(ts, func(dontSave bool) {
				a.closePaneThen(a.session(sid), pane, true, dontSave)
			})
			return
		}
	}
	if ask && a.set.ConfirmClose && p.Status != proto.Exited && p.Process != "" {
		sid := s.ID
		a.setConfirm(&confirmation{
			open:    true,
			title:   locales.ConfirmClosePaneTitle(),
			detail:  locales.ConfirmClosePaneDetail(p.Process),
			action:  locales.PaneClose(),
			destroy: true,
			run: func() {
				if s := a.session(sid); s != nil {
					a.closePaneThen(s, pane, false, dontSave)
				}
			},
		})
		return
	}
	if dontSave {
		discardAll(a.editorTargets(pane))
	}
	// The neighbor taking the room takes the focus, as kerod does.
	if a.focusOf(s) == pane && s.Layout != nil {
		for _, dir := range []string{"left", "up", "right", "down"} {
			if n := s.Layout.Neighbor(pane, dir); n != "" {
				a.focus[s.ID] = n
				break
			}
		}
	}
	s.Layout = s.Layout.Remove(pane)
	if s.Layout.Leaf() {
		s.Layout = nil
	}
	if s.Zoomed == pane {
		s.Zoomed = ""
	}
	for i := range s.Panes {
		if s.Panes[i].ID == pane {
			s.Panes = append(s.Panes[:i], s.Panes[i+1:]...)
			break
		}
	}
	a.dropTerm(pane)
	a.dropWeb(pane)
	a.dropEditor(pane)
	a.call(pane, "pane.close", proto.IDParams{ID: pane}, nil)
	a.syncState()
	a.focusTerminal()
}

func (a *App) zoomPane(s *proto.Session, pane string) {
	if s == nil || len(s.Panes) < 2 {
		return
	}
	if pane == "" {
		pane = a.focusOf(s)
	}
	if s.Zoomed == pane {
		s.Zoomed = ""
	} else {
		s.Zoomed = pane
		a.setFocus(s, pane)
	}
	a.call(s.ID, "zoom", proto.FocusParams{Session: s.ID, Pane: pane}, nil)
	a.syncState()
	a.focusPane(pane)
}

// focusDirection moves into the pane next to the focused one.
func (a *App) focusDirection(dir string) {
	s := a.session(a.selected)
	if s == nil || s.Layout == nil || s.Zoomed != "" {
		return
	}
	if n := s.Layout.Neighbor(a.focusOf(s), dir); n != "" {
		a.setFocus(s, n)
		a.focusPane(n)
	}
}

// cyclePane moves to the next or previous pane, in the layout's order.
func (a *App) cyclePane(d int) {
	s := a.session(a.selected)
	if s == nil || len(s.Panes) < 2 {
		return
	}
	order := s.Layout.Panes()
	i := 0
	for j, id := range order {
		if id == a.focusOf(s) {
			i = j
		}
	}
	n := order[(i+d+len(order))%len(order)]
	a.setFocus(s, n)
	a.focusPane(n)
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func chip(bg, fg func() style.Color, fn func()) ui.Element {
	return ui.Row().Style(style.Height(22), style.Padding(0, 9), style.Gap(6), style.Radius(11), style.Align(style.Center), style.Background(bg), style.TextColor(fg)).Children(fn)
}

// closeFocused closes what the user is in: the viewer while it has the
// keyboard, else the pane, or the session with its last pane. A program
// asking through kero do means the pane, wherever the keyboard happens to be.
func (a *App) closeFocused() {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	if a.side.focused && a.from == nil && a.viewOf(s) != nil {
		a.closeView(s)
		return
	}
	a.closePane(s, a.focusOf(s), true)
}
