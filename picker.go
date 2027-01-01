package main

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/proto"

	"kero/locales"
)

// folderPicker lists the folders of a host, to open a project in, as the
// system's dialog does this machine's: kerod there lists them (fs.list).
type folderPicker struct {
	open bool
	host *host
	// list is the folder listed, nil while it comes, and err why it did
	// not; gen tells the listing asked for last.
	list *proto.FSList
	err  string
	gen  int
	// query filters the folders, or, as ~/… or /…, names one to go to.
	query  string
	index  int
	hidden bool
	scroll *ui.ScrollState
	reveal bool // the chosen folder scrolls into view, once
}

// pickerItem is a folder the picker offers.
type pickerItem struct {
	name, path string
	repo, up   bool
}

func (a *App) pickerOpenSignal() *ui.Signal[bool] {
	if a.pickerOpenSig == nil {
		a.pickerOpenSig = ui.NewSignal(a.picker.open)
	}
	return a.pickerOpenSig
}

func (a *App) pickerHostSignal() *ui.Signal[*host] {
	if a.pickerHostSig == nil {
		a.pickerHostSig = ui.NewSignal(a.picker.host)
	}
	return a.pickerHostSig
}

func (a *App) pickerListSignal() *ui.Signal[*proto.FSList] {
	if a.pickerListSig == nil {
		a.pickerListSig = ui.NewSignal(a.picker.list)
	}
	return a.pickerListSig
}

func (a *App) pickerErrSignal() *ui.Signal[string] {
	if a.pickerErrSig == nil {
		a.pickerErrSig = ui.NewSignal(a.picker.err)
	}
	return a.pickerErrSig
}

func (a *App) pickerQuerySignal() *ui.Signal[string] {
	if a.pickerQuerySig == nil {
		a.pickerQuerySig = ui.NewSignal(a.picker.query)
	}
	return a.pickerQuerySig
}

func (a *App) pickerHiddenSignal() *ui.Signal[bool] {
	if a.pickerHiddenSig == nil {
		a.pickerHiddenSig = ui.NewSignal(a.picker.hidden)
	}
	return a.pickerHiddenSig
}

func (a *App) pickerIndexSignal() *ui.Signal[int] {
	if a.pickerIndexSig == nil {
		a.pickerIndexSig = ui.NewSignal(a.picker.index)
	}
	return a.pickerIndexSig
}

func (a *App) pickerRevealSignal() *ui.Signal[uint64] {
	if a.pickerRevealSig == nil {
		a.pickerRevealSig = ui.NewSignal[uint64](0)
	}
	return a.pickerRevealSig
}

func (a *App) syncPicker() {
	p := &a.picker
	a.pickerHostSignal().Set(p.host)
	a.pickerListSignal().Set(p.list)
	a.pickerErrSignal().Set(p.err)
	a.pickerQuerySignal().Set(p.query)
	a.pickerHiddenSignal().Set(p.hidden)
	a.pickerIndexSignal().Set(p.index)
	if p.reveal {
		p.reveal = false
		a.pickerRevealSignal().Set(a.pickerRevealSignal().Peek() + 1)
	}
	a.pickerOpenSignal().Set(p.open)
}

// openProjectOn lists a host's folders, from its home, to open a project
// in one.
func (a *App) openProjectOn(h *host) {
	if h.cl == nil {
		a.toast(locales.HostNotConnected(h.name))
		return
	}
	gen := a.picker.gen
	a.picker = folderPicker{open: true, host: h, gen: gen, scroll: ui.NewScrollState()}
	a.syncPicker()
	a.pickerGo("~")
}

func (a *App) resetPicker() {
	gen := a.picker.gen + 1
	a.picker = folderPicker{gen: gen}
	a.syncPicker()
}

// pickerGo lists a folder of the picker's host.
func (a *App) pickerGo(dir string) {
	p := &a.picker
	p.gen++
	gen, hidden := p.gen, p.hidden
	p.err, p.query, p.index, p.reveal = "", "", 0, true
	cl := p.host.cl
	if cl == nil {
		p.err = locales.HostNotConnected(p.host.name)
		a.syncPicker()
		return
	}
	a.syncPicker()
	go func() {
		var l proto.FSList
		err := cl.Call("fs.list", proto.FSListParams{Dir: dir, Hidden: hidden}, &l)
		a.update(func() {
			if a.picker.gen != gen {
				return
			}
			if err != nil {
				a.picker.err = err.Error()
				a.syncPicker()
				return
			}
			// It shows from its first folder, whatever the last one's scroll.
			a.picker.list, a.picker.reveal = &l, true
			a.syncPicker()
		})
	}()
}

// pickerItems are the folders the picker shows: the parent, then those of
// the folder listed that the query matches.
func (a *App) pickerItems() []pickerItem { return a.pickerItemsFor(a.picker.query) }

func (a *App) pickerItemsFor(query string) []pickerItem {
	p := &a.picker
	if p.list == nil {
		return nil
	}
	var items []pickerItem
	q := strings.TrimSpace(query)
	if q == "" && p.list.Parent != "" {
		items = append(items, pickerItem{name: "..", path: p.list.Parent, up: true})
	}
	type scored struct {
		pickerItem
		score int
	}
	var found []scored
	for _, e := range p.list.Entries {
		if !e.Dir {
			continue
		}
		sc := fuzzy(q, e.Name)
		if sc < 0 {
			continue
		}
		found = append(found, scored{pickerItem{name: e.Name, path: p.host.joinPath(p.list.Dir, e.Name), repo: e.Repo}, sc})
	}
	if q != "" {
		slices.SortStableFunc(found, func(x, y scored) int { return y.score - x.score })
	}
	for _, f := range found {
		items = append(items, f.pickerItem)
	}
	return items
}

// isPathQuery tells a query that names a folder rather than filters: on
// Windows, ~\…, a share's \\server\… and a drive's C:\… too.
func isPathQuery(q string, windows bool) bool {
	if strings.HasPrefix(q, "/") || q == "~" || strings.HasPrefix(q, "~/") {
		return true
	}
	drive := len(q) >= 3 && q[1] == ':' && (q[2] == '\\' || q[2] == '/') && ('A' <= q[0] && q[0] <= 'Z' || 'a' <= q[0] && q[0] <= 'z')
	return windows && (strings.HasPrefix(q, `~\`) || strings.HasPrefix(q, `\\`) || drive)
}

func (a *App) pickerView() {
	openSig := a.pickerOpenSignal()
	var openedDir bool
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open {
			wasOpen := a.picker.open
			a.picker.open = false
			didOpen := openedDir
			openedDir = false
			if wasOpen {
				a.resetPicker()
				if !didOpen {
					a.focusTerminal()
				}
			}
		}
	})

	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		p := &a.picker
		hostSig := a.pickerHostSignal()
		listSig := a.pickerListSignal()
		errSig := a.pickerErrSignal()
		querySig := a.pickerQuerySignal()
		hiddenSig := a.pickerHiddenSignal()
		indexSig := a.pickerIndexSignal()
		revealSig := a.pickerRevealSignal()
		scroll := p.scroll
		if scroll == nil {
			scroll = ui.NewScrollState()
			p.scroll = scroll
		}

		itemsMemo := ui.NewMemoFunc(func() []pickerItem {
			listSig.Get()
			hostSig.Get()
			return a.pickerItemsFor(querySig.Get())
		}, nil)

		selectedPathMemo := ui.NewMemo(func() string {
			items := itemsMemo.Get()
			if len(items) == 0 {
				return ""
			}
			sel := min(max(indexSig.Get(), 0), len(items)-1)
			return items[sel].path
		})
		isSelected := ui.NewSelector(selectedPathMemo)

		openChosen := func() {
			items := itemsMemo.Peek()
			p.index = min(max(indexSig.Peek(), 0), max(len(items)-1, 0))
			dir := a.pickerChosen(items)
			if dir == "" {
				return
			}
			h := p.host
			openedDir = true
			p.open = false
			openSig.Set(false)
			a.resetPicker()
			a.openProjectAt(h, dir)
		}
		enterItem := func() {
			items := itemsMemo.Peek()
			q := strings.TrimSpace(querySig.Peek())
			h := p.host
			switch {
			case isPathQuery(q, h != nil && h.windows()):
				a.pickerGo(q)
			case len(items) > 0:
				idx := min(max(indexSig.Peek(), 0), len(items)-1)
				a.pickerGo(items[idx].path)
			}
		}
		move := func(delta int) {
			items := itemsMemo.Peek()
			next := min(max(indexSig.Peek()+delta, 0), max(len(items)-1, 0))
			p.index = next
			indexSig.Set(next)
			revealSig.Set(revealSig.Peek() + 1)
		}

		backdrop.Style(s.Background(cOverlay), s.Justify(s.Start), s.Padding(84, 0, 0, 0))
		panel.Key("picker").Style(
			s.Width(600),
			s.MaxHeight(500),
			s.Radius(14),
			s.Background(cPopover),
			s.Overflow(s.Clip),
		).Label(func() string {
			h := hostSig.Get()
			if h == nil {
				return ""
			}
			return locales.PickerTitle(h.label())
		})
		floating(panel)

		ui.Row().Style(s.Height(42), s.NoShrink(true), s.Padding(0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(hostIcon).Style(s.Width(14), s.Height(14), s.TextColor(func() s.Color {
				h := hostSig.Get()
				if h == nil {
					return paletteFor().textMuted
				}
				return paletteFor().hostColor(h)
			}))
			ui.Show(func() bool {
				return hostSig.Get() != nil && len(a.hostsSignal().Get()) > 1
			}, func() {
				a.pickerHosts(hostSig)
			}, func() {
				ui.Text(func() string {
					if h := hostSig.Get(); h != nil {
						return locales.PickerTitle(h.label())
					}
					return ""
				}).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(cText), s.SingleLine(true), s.NoShrink(true))
			})
			ui.Show(func() bool {
				return listSig.Get() != nil && hostSig.Get() != nil
			}, func() {
				ui.Text(func() string {
					l := listSig.Get()
					h := hostSig.Get()
					if l == nil || h == nil {
						return ""
					}
					return h.shortDir(l.Dir)
				}).Style(s.FontSize(12.5), s.TextColor(cTextFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			})
			ui.Spacer()
			hiddenLabel := func() string {
				if hiddenSig.Get() {
					return locales.PickerHideHidden()
				}
				return locales.PickerShowHidden()
			}
			b := ui.ButtonBase().Key("hidden").Style(
				s.Height(22),
				s.Padding(0, 8),
				s.Radius(6),
				palAttr(func(pal *palette) s.Attr { return s.Hover(s.Background(pal.rowHover)) }),
			).Label(hiddenLabel)
			b.Children(func() {
				ui.Text(hiddenLabel).Style(s.FontSize(12), s.TextColor(cTextMuted), s.SingleLine(true))
			})
			b.OnClick(func() {
				if p.list != nil {
					p.hidden = !p.hidden
					hiddenSig.Set(p.hidden)
					a.pickerGo(p.list.Dir)
				}
			})
		})
		ui.Row().Style(s.Height(44), s.NoShrink(true), s.Padding(0, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Icon(folderIcon).Style(s.Width(16), s.Height(16), s.TextColor(cTextMuted))
			in := ui.TextInputBase(querySig).Placeholder(locales.PickerPlaceholder())
			in.OnChange(func() {
				p.query = querySig.Peek()
				p.index = 0
				indexSig.Set(0)
				revealSig.Set(revealSig.Peek() + 1)
			})
			in.OnSubmit(enterItem)
			in.Key("q").Style(s.Grow(1), s.FontSize(15)).AutoFocus().Label(locales.PickerPlaceholder())
		})
		ui.Shortcut(0, ui.KeyDown, func() { move(1) })
		ui.Shortcut(ui.Ctrl, ui.KeyN, func() { move(1) })
		ui.Shortcut(0, ui.KeyUp, func() { move(-1) })
		ui.Shortcut(ui.Ctrl, ui.KeyP, func() { move(-1) })
		ui.Shortcut(ui.Cmd, ui.KeyEnter, openChosen)
		ui.Shortcut(0, ui.KeyEnter, enterItem)

		ui.ScrollView().Key("folders").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).TrackScroll(scroll).Children(func() {
			ui.Show(func() bool { return errSig.Get() != "" }, func() {
				ui.Text(errSig).Style(s.FontSize(13), s.TextColor(cDanger), s.Padding(12, 12)).Selectable()
			}, func() {
				ui.Show(func() bool { return listSig.Get() == nil }, func() {
					ui.Row().Style(s.Padding(12)).Children(func() { ui.Spinner() })
				}, func() {
					ui.Show(func() bool { return len(itemsMemo.Get()) == 0 }, func() {
						ui.Text(locales.PickerNoFolders()).Style(s.FontSize(13), s.TextColor(cTextFaint), s.Padding(12, 12))
					}, func() {
						ui.For(itemsMemo, func(it pickerItem) string { return it.path }, func(it pickerItem) {
							itemPath := it.path
							row := ui.Row().Key(itemPath).Role(ui.RoleOption).AccessSelected(func() bool { return isSelected.Is(itemPath) }).Style(
								s.Height(34),
								s.Padding(0, 10),
								s.Gap(10),
								s.Align(s.Center),
								s.Radius(8),
								s.Dynamic(func() s.Attr {
									pal := paletteFor()
									if isSelected.Is(itemPath) {
										return s.Background(pal.accent.Alpha(0.12))
									}
									return s.Hover(s.Background(pal.rowHover))
								}),
							)
							ui.Watch(func() uint64 {
								rev := revealSig.Get()
								if rev > 0 && isSelected.Is(itemPath) {
									return rev
								}
								return 0
							}, func(v, _ uint64) {
								if v > 0 {
									row.ScrollIntoView(ui.ScrollIntoViewOptions{})
								}
							})
							row.OnClick(func() {
								items := itemsMemo.Peek()
								if idx := slices.IndexFunc(items, func(o pickerItem) bool { return o.path == itemPath }); idx >= 0 {
									p.index = idx
									indexSig.Set(idx)
								}
							})
							row.OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
									a.pickerGo(itemPath)
								}
							})
							row.Children(func() {
								glyph := folderIcon
								if it.repo {
									glyph = branchIcon
								}
								ui.Icon(glyph).Style(s.Width(14), s.Height(14), s.TextColor(cTextFaint))
								ui.Text(it.name).Style(s.FontSize(13.5), s.TextColor(cText), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
							})
						})
					})
				})
			})
		})
		ui.Row().Style(s.Height(52), s.NoShrink(true), s.Padding(0, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PickerHint(actions.Glyphs("CmdOrCtrl+Enter"))).Style(s.FontSize(12), s.TextColor(cTextFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			button("cancel", locales.CommonCancel(), "esc", false, func() {
				p.open = false
				openSig.Set(false)
			})
			button("open", locales.CommonOpen(), "", true, openChosen)
		})
	})
}

// pickerChosen is the folder Open opens: the one chosen in the list,
// else, as with the parent chosen, the folder listed.
func (a *App) pickerChosen(items []pickerItem) string {
	p := &a.picker
	if len(items) > 0 && !items[p.index].up {
		return items[p.index].path
	}
	if p.list != nil {
		return p.list.Dir
	}
	return ""
}

// pickerHosts is the picker's switch of machines: the one it lists, and
// each other, which a click lists instead.
func (a *App) pickerHosts(shownSig *ui.Signal[*host]) {
	ui.Row().Key("hosts").Style(s.Gap(2), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
		ui.For(a.hostsSignal(), func(h *host) string { return h.name }, func(h *host) {
			label := h.label()
			active := func() bool { return shownSig.Get() == h }
			b := ui.ButtonBase().Key("host-"+h.name).Style(
				s.Height(24),
				s.Padding(0, 8),
				s.Radius(6),
				s.Align(s.Center),
				s.Opacity(func() float32 {
					st := h.statusSignal().Get()
					if h.remote() && st.conn != connReady {
						return 0.5
					}
					return 1
				}),
				palAttr(func(pal *palette) s.Attr {
					if active() {
						return s.Of(
							s.Background(pal.rowSelected),
							s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: pal.rowSelBorder, Inset: true}),
						)
					}
					return s.Hover(s.Background(pal.rowHover))
				}),
			).Label(locales.PickerTitle(label))
			b.Children(func() {
				ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(func() s.Color {
					pal := paletteFor()
					if active() {
						return pal.text
					}
					return pal.textMuted
				}), s.SingleLine(true))
			})
			b.OnClick(func() {
				if shownSig.Peek() != h {
					a.openProjectOn(h)
				}
			})
		})
	})
}
