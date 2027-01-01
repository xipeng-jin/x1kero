package main

import (
	"errors"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// webEntry is a browser pane's web view in the app: kerod keeps the pane's
// place and page, the app the page itself, which it loads where kerod
// last had it and tells kerod of as the user goes to others.
type webEntry struct {
	view *mygo.WebView
	err  string
	// url and title are the page's, as it last committed; told is what
	// kerod was last told.
	url, title string
	told       [2]string
	loading    bool
	back, fwd  bool
	// address is the address bar's text: the page's URL, unless the user
	// is typing in it (editing); focusAddress has it take the keyboard,
	// its text selected, as Command-L does.
	address      string
	editing      bool
	focusAddress bool
	// focused tells that the web view was given the keyboard since its
	// element took the focus, which a press on its page takes back.
	focused bool
	// The find bar's matches: a search runs off the main thread, and the
	// last asked for wins.
	found    mygo.FindResult
	foundSig *ui.Signal[mygo.FindResult]
	findSeq  int
	findText string
	// loads are kero browser's calls waiting for the page's load to end.
	loads []chan error
	// iconURL is the URL of the icon the page told: until it does, its
	// site's last shows.
	iconURL string
	// staged lays the page out unseen, for kero browser screenshot of a
	// pane never shown, which has no size, and so no picture.
	staged   bool
	stateSig *ui.Signal[webSnap]
}

func (e *webEntry) foundSignal() *ui.Signal[mygo.FindResult] {
	if e.foundSig == nil {
		e.foundSig = ui.NewSignal(e.found)
	}
	return e.foundSig
}

// browserUA makes the page look like Safari's on macOS: sites serve a bare
// WKWebView, whose user agent names no browser, older pages.
func browserUA() string {
	if runtime.GOOS == "darwin" {
		return "Version/18.0 Safari/605.1.15"
	}
	return ""
}

// ensureWeb makes the web view of a browser pane, on the page kerod has.
func (a *App) ensureWeb(p *proto.Pane) *webEntry {
	if e := a.webs[p.ID]; e != nil {
		return e
	}
	e := &webEntry{url: p.URL, title: p.Title, address: p.URL, told: [2]string{p.URL, p.Title}}
	if p.URL == proto.BlankURL {
		e.address, e.focusAddress = "", true
	}
	a.webs[p.ID] = e
	if a.win == nil {
		return e
	}
	v, err := a.win.NewWebView(mygo.WebViewOptions{
		Page: mygo.PageOptions{DevTools: mygo.DevToolsEnabled, UserAgentSuffix: browserUA(), ContentRules: a.adRules()},
	})
	if err != nil {
		e.err = err.Error()
		return e
	}
	e.view = v
	id := p.ID
	page := v.Page()
	// The page's events come on the main thread: they change what the
	// pane shows, and what kerod keeps.
	page.OnDidNavigate(func(url string) {
		a.update(func() {
			if a.webs[id] != e {
				return
			}
			e.url, e.err, e.iconURL = url, "", ""
			if !e.editing {
				e.address = url
			}
			e.syncNav()
			a.tellPage(id, e)
		})
	})
	page.OnPageTitleUpdated(func(t *mygo.TitleEvent) {
		a.update(func() {
			if a.webs[id] != e {
				return
			}
			e.title = t.Title
			// A page of an app changes its URL without navigating, and its
			// title with it.
			if url := page.URL(); url != "" {
				e.url = url
				if !e.editing {
					e.address = url
				}
			}
			e.syncNav()
			a.tellPage(id, e)
			// A page of an app changes its icon as it does its title.
			a.findFavicon(e)
		})
	})
	page.OnDidFinishLoad(func() {
		a.update(func() {
			e.syncNav()
			e.loadEnded(nil)
			a.findFavicon(e)
		})
	})
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		a.update(func() {
			e.syncNav()
			// A navigation the user left before it ended fails too: the
			// one that left it ends later.
			if err.Code != -999 && err.Description != "" {
				e.err = err.Description
				e.loadEnded(errors.New(err.Description))
			}
		})
	})
	page.OnRenderProcessGone(func(string) { page.Reload() })
	if p.URL != proto.BlankURL {
		e.load(p.URL)
	}
	return e
}

// syncNav reads where the page can go and whether it loads.
func (e *webEntry) syncNav() {
	if e.view == nil || e.view.IsDestroyed() {
		return
	}
	page := e.view.Page()
	e.back, e.fwd, e.loading = page.CanGoBack(), page.CanGoForward(), page.IsLoading()
}

// load goes to what the user typed, as a URL or a search.
func (e *webEntry) load(text string) {
	url := proto.BrowserURL(text)
	e.url, e.address, e.err = url, url, ""
	if e.view == nil {
		return
	}
	if err := e.view.Page().LoadURL(url); err != nil {
		e.err = err.Error()
	}
	e.loading = true
}

// tellPage tells kerod the page a browser pane shows, which it keeps for
// a restore, and the title that names the pane.
func (a *App) tellPage(id string, e *webEntry) {
	if e.url == "" || e.told == [2]string{e.url, e.title} {
		return
	}
	e.told = [2]string{e.url, e.title}
	if s := a.sessionOfPane(id); s != nil {
		if p := s.PaneByID(id); p != nil {
			p.URL, p.Title = e.url, e.title
		}
	}
	a.call(id, "pane.page", proto.PageParams{ID: id, URL: e.url, Title: e.title}, nil)
}

func (a *App) dropWeb(id string) {
	if e := a.webs[id]; e != nil {
		if e.view != nil {
			e.view.Destroy()
		}
		delete(a.webs, id)
	}
}

// sessionOfPane returns the session a pane is of.
func (a *App) sessionOfPane(id string) *proto.Session {
	for i := range a.st.Sessions {
		if a.st.Sessions[i].PaneByID(id) != nil {
			return &a.st.Sessions[i]
		}
	}
	return nil
}

// paneOf returns a pane by its id, of whichever session; nil for none.
func (a *App) paneOf(id string) *proto.Pane {
	if s := a.sessionOfPane(id); s != nil {
		return s.PaneByID(id)
	}
	return nil
}

// isBrowser reports whether a pane is a browser's.
func (a *App) isBrowser(id string) bool {
	p := a.paneOf(id)
	return p != nil && p.Browser()
}

// openBrowser opens a browser pane beside the pane the user is in, or the
// address bar of the browser they are in.
func (a *App) openBrowser(url string) {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	at := a.focusOf(s)
	if e := a.webs[at]; e != nil && url == "" {
		e.focusAddress = true
		a.syncWebs()
		return
	}
	if url == "" {
		url = proto.BlankURL
	}
	a.split(s, proto.CreateParams{Split: at, Direction: "right", URL: url})
}

// focusAddress gives the address bar of the browser the user is in the
// keyboard.
func (a *App) focusAddress() {
	if s := a.session(a.selected); s != nil {
		if e := a.webs[a.focusOf(s)]; e != nil {
			e.focusAddress = true
			a.syncWebs()
		}
	}
}

type webBodyKey struct {
	blank bool
	view  *mygo.WebView
	err   string
}

// paneBrowser is a browser pane: its toolbar, which is its header, over
// its page.
func (a *App) paneBrowser(sid, pid string, f paneFrame) {
	p := a.paneOf(pid)
	if p == nil {
		return
	}
	e := a.ensureWeb(p)
	tools := a.browserBar(sid, pid, e, f)
	webHovered := ui.NewSignal(false)
	tools.OnPressOutside(func() {
		if webHovered.Peek() {
			if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
				a.setFocus(cur, pid)
			}
		}
	})

	ui.Box().Key("body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		ui.DynamicOn(func() webBodyKey {
			st := e.stateSignal().Get()
			blank := st.url == proto.BlankURL
			k := webBodyKey{blank: blank, view: st.view}
			if !blank && st.view == nil {
				k.err = st.err
			}
			return k
		}, func(k webBodyKey) {
			switch {
			case k.blank:
				// Nothing to show yet: the address bar asks.
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
					ui.Icon(globeIcon).Style(style.Width(36), style.Height(36), style.TextColor(cTextFaint))
					ui.Text(locales.BrowserBlank()).Style(style.FontSize(13), style.TextColor(cTextMuted))
				})
			case k.view == nil:
				a.message(locales.BrowserCantShow(), k.err, "", nil)
			default:
				web := a.bindRef(pid, ui.WebView(k.view).Key("web").Style(style.Grow(1)))
				web.OnHover(func(in bool) { webHovered.Set(in) })
				ui.OnCleanup(func() { webHovered.Set(false) })
				web.OnFocus(func(focused bool) {
					if focused && !e.focused {
						e.focused = true
						k.view.Focus()
						if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
							a.setFocus(cur, pid)
						}
					} else if !focused {
						e.focused = false
					}
				})
				ui.Show(func() bool {
					return e.stateSignal().Get().err != ""
				}, func() {
					a.browserError(e)
				})
				ui.Show(func() bool {
					return a.find.paneSignal().Get() == pid
				}, func() {
					a.browserFind(e)
				})
			}
		})
	})
}

// browserBar is a browser pane's header: back, forward, reload and the
// address bar, which the pane is dragged by, then the pane's buttons. As
// a terminal's header, it drags the window where it is empty, and keeps
// clear of the traffic lights and the sidebar's buttons.
func (a *App) browserBar(sid, pid string, e *webEntry, f paneFrame) ui.Element {
	c := ui.Current()
	// Loading ends with an event, which a page that never ends loading sends
	// late: look again meanwhile.
	var cancelPoll func()
	var pollLoading func()
	pollLoading = func() {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if e.loading {
			cancelPoll = c.After(500*time.Millisecond, func() {
				cancelPoll = nil
				was := e.loading
				e.syncNav()
				if e.loading != was {
					a.syncWebs()
				}
				pollLoading()
			})
		}
	}
	ui.Watch(func() bool {
		return e.stateSignal().Get().loading
	}, func(loading, _ bool) {
		if loading {
			pollLoading()
		}
	})
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	// The first button's icon starts where a header's title does.
	h := ui.Row().Key("hdr").Style(
		style.Height(headerH),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Gap(2),
		style.Dynamic(func() style.Attr {
			return style.Padding(0, 10, 0, a.headerStart(f)-6)
		}),
	)
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
				a.setFocus(cur, pid)
				a.focusPane(pid)
			}
		}
	})
	h.Children(func() {
		if f.top && f.left {
			a.sidebarButtons(f.barReader, f.chromeFn)
		}
		navButton("back", chevronLeftIcon, locales.BrowserBack(), func() bool {
			return e.stateSignal().Get().back
		}, func() {
			if e.view != nil {
				e.view.Page().GoBack()
			}
		})
		navButton("forward", chevronIcon, locales.BrowserForward(), func() bool {
			return e.stateSignal().Get().fwd
		}, func() {
			if e.view != nil {
				e.view.Page().GoForward()
			}
		})
		ui.Show(func() bool {
			return e.stateSignal().Get().loading
		}, func() {
			navButton("stop", closeIcon, locales.BrowserStop(), func() bool { return true }, func() {
				if e.view != nil {
					e.view.Page().Stop()
				}
				e.loading = false
				a.syncWebs()
			})
		}, func() {
			navButton("reload", reloadIcon, locales.BrowserReload(), func() bool {
				st := e.stateSignal().Get()
				return st.view != nil && st.url != proto.BlankURL
			}, func() {
				if e.view != nil {
					e.view.Page().Reload()
				}
				e.loading = true
				a.syncWebs()
			})
		})
		gap := ui.Box().Key("drag-l").Style(style.Width(8), style.NoShrink(true), style.AlignSelf(style.Stretch))
		a.addressBar(sid, pid, e, f)
		// The room the address bar leaves moves the window, and zooms it
		// on a double click.
		rest := ui.Box().Key("drag").Style(style.Grow(1), style.MinWidth(8), style.AlignSelf(style.Stretch))
		if f.top {
			gap.DragWindow()
			rest.DragWindow()
		}
		// The room past the address bar takes the buttons as they show.
		// The button that shows the right sidebar sits by the pane's own,
		// as one row of buttons.
		ui.Row().Key("buttons").Style(style.Align(style.Center)).Children(func() {
			a.paneControls(sid, pid, f.showControls, f.multi)
			if f.top && f.right != nil {
				ui.Show(f.right, a.showRightButton)
			}
		})
		if f.top && f.right != nil {
			ui.Show(f.right, func() { a.controlsRoom(2) })
		}
	})
	return h
}

// navButton is a toolbar's button, faint while it can do nothing.
func navButton(key string, svg *ui.SVG, label string, enabled func() bool, fn func()) {
	b := ui.ButtonBase().Key(key).Style(
		style.Width(28),
		style.Height(26),
		style.Radius(6),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Dynamic(func() style.Attr {
			pal := paletteFor()
			if !enabled() {
				return style.TextColor(pal.textFaint.Alpha(0.6))
			}
			return style.Of(
				style.TextColor(pal.textMuted),
				style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
				style.Pressed(style.Background(pal.rowHover.Alpha(0.12))),
			)
		}),
	).Label(label).Tooltip(label).Disabled(func() bool { return !enabled() })
	b.Children(func() { ui.Icon(svg).Style(style.Width(15), style.Height(15)) })
	b.OnClick(func() {
		if enabled() && fn != nil {
			fn()
		}
	})
}

// addressBar is where the page's URL shows, and the user types another, or
// words to search for. With several panes, its globe is the pane's handle,
// as a terminal's title is.
func (a *App) addressBar(sid, pid string, e *webEntry, f paneFrame) {
	addrSig := ui.NewSignal(e.address)
	ui.Watch(func() string {
		return e.stateSignal().Get().address
	}, func(addr, _ string) {
		if !e.editing {
			addrSig.Set(addr)
		}
	})

	// It takes the room up to a width that reads well, and leaves the
	// rest to move the window by.
	frame := ui.Row().Key("address").Style(
		style.Grow(100),
		style.MinWidth(120),
		style.MaxWidth(760),
		style.Height(28),
		style.Padding(0, 10, 0, 4),
		style.Gap(3),
		style.Radius(8),
		style.Align(style.Center),
		style.Background(cChip),
		style.Cursor(style.CursorText),
	)
	var in *ui.TextInputElement
	frame.Children(func() {
		grip := ui.Row().Key("grip").Style(
			style.Width(22),
			style.Height(22),
			style.Radius(6),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.NoShrink(true),
			style.TextColor(cTextFaint),
		)
		if f.multi {
			grip.Drag(paneDrag{sid, pid}).Tooltip(locales.PaneDragTip())
			grip.OnDragging(func(d bool) { f.dragging.Set(d) })
			grip.Style(style.Dynamic(func() style.Attr {
				pal := paletteFor()
				if f.dragging.Get() {
					return style.Background(pal.popover)
				}
				return style.Hover(style.Background(pal.rowHover), style.TextColor(pal.textMuted), style.Cursor(style.CursorGrab))
			}))
		}
		grip.Children(func() {
			ui.Show(func() bool {
				st := e.stateSignal().Get()
				return st.url != proto.BlankURL && st.favicon != nil
			}, func() {
				ui.Image(func() ui.ImageSource {
					return e.stateSignal().Get().favicon
				}).Style(style.Width(14), style.Height(14), style.Radius(3))
			}, func() {
				ui.Icon(globeIcon).Style(style.Width(13), style.Height(13))
			})
		})
		in = ui.TextInputBase(addrSig).Placeholder(locales.BrowserAddress())
		in.OnChange(func() {
			e.address = addrSig.Peek()
		})
		in.OnSubmit(func() {
			e.address = addrSig.Peek()
			if e.address != "" {
				e.load(e.address)
				addrSig.Set(e.address)
				// The page takes the keyboard, through its element, which the
				// field gives the focus up to.
				e.focused = false
				a.tellPage(pid, e)
				a.syncWebs()
				a.focusPane(pid)
			}
		})
		in.Key("in").Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5)).Label(locales.BrowserAddress())
		ui.Watch(func() bool {
			return e.stateSignal().Get().url == proto.BlankURL
		}, func(blank, _ bool) {
			if blank {
				// With no page, the pane's keyboard is the address bar's.
				a.refs[pid] = in.Element
				if a.pendingFocus == pid {
					a.pendingFocus = ""
					in.Focus()
				}
			} else if a.refs[pid] == in.Element {
				delete(a.refs, pid)
			}
		})
		ui.OnCleanup(func() {
			if a.refs[pid] == in.Element {
				delete(a.refs, pid)
			}
		})
	})

	glow := ui.AnimateTo(func() float32 { return b2f(in.Focused()) }, ui.Animation{Duration: 120 * time.Millisecond})
	frame.Style(style.Dynamic(func() style.Attr {
		g := glow.Get()
		if g <= 0 {
			return style.Attr{}
		}
		return style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 3 * g, Color: paletteFor().accent.Alpha(0.3 * g)})
	}))
	frame.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && !in.Focused() {
			in.Focus()
		}
	})
	in.OnFocus(func(focused bool) {
		e.editing = focused
		if focused {
			if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
				a.setFocus(cur, pid)
			}
		} else if e.url != proto.BlankURL {
			e.address = e.url
			addrSig.Set(e.address)
		}
	})
	ui.Watch(func() bool {
		return e.stateSignal().Get().focusAddress
	}, func(want, _ bool) {
		if want {
			e.focusAddress = false
			a.syncWebs()
			in.Focus()
			in.SetTextSelection(0, utf8.RuneCountInString(e.address))
			if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
				a.setFocus(cur, pid)
			}
		}
	})
	// Escape gives the field back the page's URL, as a browser's does.
	frame.OnShortcut(0, ui.KeyEscape, func() {
		e.address = e.url
		if e.url == proto.BlankURL {
			e.address = ""
		}
		addrSig.Set(e.address)
	})
}

// browserError shows why the page failed to load, over its top.
func (a *App) browserError(e *webEntry) {
	bar := ui.Row().Key("error").Style(
		style.Position(style.Absolute),
		style.Top(8),
		style.Left(12),
		style.Right(12),
		style.Padding(8, 8, 8, 12),
		style.Gap(8),
		style.Align(style.Center),
		style.Radius(10),
		style.Background(cPopover),
	)
	floating(bar).Children(func() {
		ui.Text(func() string {
			return e.stateSignal().Get().err
		}).Style(style.FontSize(12.5), style.TextColor(cDanger), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.SingleLine(true))
		button("retry", locales.CommonTryAgain(), "", false, func() {
			e.load(e.url)
			a.syncWebs()
		})
		iconButton("dismiss", closeIcon, locales.FindClose(), func() {
			e.err = ""
			a.syncWebs()
		})
	})
}

// browserFind is the find bar over a browser's page, as over a terminal.
func (a *App) browserFind(e *webEntry) {
	c := ui.Current()
	f := &a.find
	qSig := f.querySignal()
	ui.Watch(qSig.Get, func(q, _ string) {
		if e.findText != q {
			a.findInPage(e, false, false)
		}
	})
	bar := ui.Row().Key("find").Style(
		style.Position(style.Absolute),
		style.Top(8),
		style.Right(12),
		style.Height(36),
		style.Padding(0, 4, 0, 12),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(10),
		style.Background(cPopover),
	).Label(locales.FindLabel())
	floating(bar).Children(func() {
		ui.Icon(searchIcon).Style(style.Width(13), style.Height(13), style.TextColor(cTextMuted), style.NoShrink(true))
		in := ui.TextInputBase(qSig).Placeholder(locales.FindPlaceholder())
		in.OnChange(func() {
			f.query = qSig.Peek()
			a.findInPage(e, false, false)
		})
		in.OnSubmit(func() {
			a.findInPage(e, true, c.Modifiers()&ui.Shift != 0)
		})
		in.Key("q").AutoFocus().Style(style.Width(180), style.FontSize(13)).Label(locales.FindLabel())
		f.input = in
		ui.OnCleanup(func() {
			if f.input == in {
				f.input = nil
			}
		})
		ui.Watch(f.focusSignal().Get, func(_, _ uint64) {
			if f.focus {
				f.focus = false
				in.Focus()
				in.SetTextSelection(0, utf8.RuneCountInString(f.query))
			}
		})
		ui.Text(func() string {
			q := qSig.Get()
			found := e.foundSignal().Get()
			switch {
			case q == "":
				return ""
			case found.Matches == 0:
				return locales.FindNoMatches()
			default:
				return locales.FindCount(itoa(found.Active), itoa(found.Matches))
			}
		}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(cTextFaint), style.SingleLine(true), style.MinWidth(56), style.TextAlign(style.End), style.Margin(0, 4, 0, 0))
		iconButton("previous", chevronUpIcon, a.tip(locales.ActionFindPrevious(), "find.previous"), func() { a.findInPage(e, true, true) })
		iconButton("next", chevronDownIcon, a.tip(locales.ActionFindNext(), "find.next"), func() { a.findInPage(e, true, false) })
		iconButton("close", closeIcon, locales.FindClose(), func() { a.closeFind() })
	})
	bar.OnShortcut(0, ui.KeyEscape, func() {
		a.closeFind()
	})
}

// findInPage searches the page for the find bar's query, off the main
// thread, where the page answers: next goes on from the match shown.
func (a *App) findInPage(e *webEntry, next, back bool) {
	if e.view == nil {
		return
	}
	q := a.find.query
	e.findText = q
	e.findSeq++
	seq, page := e.findSeq, e.view.Page()
	if q == "" {
		e.found = mygo.FindResult{}
		e.foundSignal().Set(e.found)
		go page.StopFindInPage()
		return
	}
	go func() {
		res, err := page.FindInPage(q, mygo.FindOptions{FindNext: next, Backward: back})
		a.update(func() {
			if err == nil && e.findSeq == seq {
				e.found = res
				e.foundSignal().Set(res)
			}
		})
	}()
}
