package main

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/proto"

	"kero/locales"
)

// paletteState is the command palette's: a field that finds sessions and
// commands as one types.
type paletteState struct {
	open   bool
	query  string
	index  int
	scroll *ui.ScrollState
	reveal bool // the chosen item scrolls into view, once
	// convs are the conversations the hosts' kerods remember, the last to
	// run first, as they come; only shows them alone (Resume
	// Conversation…), and gen tells the palette they came for.
	convs []hostConversation
	only  bool
	gen   int
}

// hostConversation is a conversation a host's kerod remembers.
type hostConversation struct {
	host *host
	proto.Conversation
}

// recentConversations is how many conversations the palette shows before
// the user types.
const recentConversations = 5

// paletteItem is a session or a command the palette offers.
type paletteItem struct {
	session *proto.Session
	conv    *hostConversation
	title   string
	detail  string
	keys    string
	run     func()
	score   int
	words   string // what finds it besides its title and detail, unshown
	top     bool   // what the query asks for outright, before any match
}

func (a *App) openPalette() {
	a.pal = paletteState{open: true, reveal: true, gen: a.pal.gen + 1, scroll: ui.NewScrollState()}
	a.markOverlay()
	a.loadConversations()
}

// openConversations opens the palette on the conversations alone.
func (a *App) openConversations() {
	a.openPalette()
	a.pal.only = true
	a.markOverlay()
}

// loadConversations asks every host's kerod for the conversations it
// remembers. An older one knows of none.
func (a *App) loadConversations() {
	gen := a.pal.gen
	for _, h := range a.hosts {
		cl := h.cl
		if cl == nil {
			continue
		}
		go func() {
			var list []proto.Conversation
			if cl.Call("conversations", nil, &list) != nil {
				return
			}
			a.update(func() {
				if a.pal.gen != gen || !a.pal.open {
					return
				}
				for _, cv := range list {
					a.pal.convs = append(a.pal.convs, hostConversation{h, cv})
				}
				slices.SortStableFunc(a.pal.convs, func(x, y hostConversation) int { return cmp.Compare(y.Updated, x.Updated) })
				a.markOverlay()
			})
		}()
	}
}

// conversationItems are the palette's conversations: those no pane runs,
// as a session the palette has already shows them; all of them with only.
func (a *App) conversationItems() []paletteItem {
	var items []paletteItem
	names := map[string]string{}
	for _, p := range a.st.Projects {
		names[p.ID] = p.Name
	}
	now := time.Now()
	for i := range a.pal.convs {
		cv := &a.pal.convs[i]
		if cv.Session != "" && !a.pal.only {
			continue
		}
		detail := cmp.Or(proto.AgentNames[cv.Agent], cv.Agent)
		if cv.Name != "" && cv.Title != "" {
			detail = cv.Title + " · " + detail
		}
		if n := names[cv.Project]; n != "" {
			detail += " · " + n
		}
		if cv.host.remote() {
			detail = cv.host.name + " · " + detail
		}
		if cv.Session != "" {
			detail += " · " + locales.PaletteConversationRunning()
		} else {
			detail += " · " + ago(cv.Updated, now)
		}
		items = append(items, paletteItem{conv: cv, title: cv.Label(), detail: detail,
			words: cv.Title + " " + cv.Name + " " + cv.Dir + " " + cv.Agent + " " + cv.ID,
			run:   func() { a.resumeConversation(cv.host, cv.Conversation) }})
	}
	return items
}

// resumeConversation shows the session running a conversation of a
// host's, or starts one resuming it, beside the session shown.
func (a *App) resumeConversation(h *host, cv proto.Conversation) {
	cl := h.cl
	if cl == nil {
		a.toast(locales.HostNotConnected(h.name))
		return
	}
	p := proto.ConversationParams{Agent: cv.Agent, ID: cv.ID}
	if cur := a.session(a.selected); cur != nil && a.hostOf(cur.ID) == h {
		p.Cols, p.Rows = cur.Cols, cur.Rows
		if cur.Project == cv.Project {
			p.After = cur.ID
		}
	}
	go func() {
		var s proto.Session
		err := cl.Call("conversation.resume", p, &s)
		a.update(func() {
			if err != nil {
				a.toast(err.Error())
				return
			}
			delete(a.prefs.Collapsed, s.Project)
			a.addPending(h, s)
			a.selectSession(s.ID)
		})
	}()
}

func (a *App) paletteItems() []paletteItem {
	if a.pal.only {
		return a.conversationItems()
	}
	var items []paletteItem
	names := map[string]string{}
	for _, p := range a.st.Projects {
		names[p.ID] = p.Name
	}
	for _, g := range a.groups() {
		for _, s := range g.sessions {
			id := s.ID
			detail := names[s.Project]
			if s.Process != "" {
				detail += " · " + s.Process
			}
			h := a.hostOf(id)
			if h.remote() {
				detail = h.name + " · " + detail
			}
			items = append(items, paletteItem{session: s, title: s.DisplayName(a.set.SessionName), detail: detail + " · " + h.shortDir(s.WorkDir()),
				run: func() { delete(a.prefs.Collapsed, s.Project); a.selectSession(id) }})
		}
	}
	var cmds []paletteItem
	// Commands are found by their English names too, in any language.
	en := locales.In("en")
	// An address typed opens in a browser beside the pane the user is in.
	if q := strings.TrimSpace(a.pal.query); proto.IsAddress(q) && a.session(a.selected) != nil {
		cmds = append(cmds, paletteItem{title: locales.PaletteOpenInBrowser(), detail: proto.BrowserURL(q), top: true,
			run: func() { a.openBrowser(q) }})
	}
	for _, act := range actions.All {
		id := act.ID
		cmds = append(cmds, paletteItem{title: strings.TrimSuffix(actionTitle(act.ID), "…"), keys: actions.Glyphs(actions.Keys(act, a.set.Shortcuts)),
			words: act.Title + " " + actionWords[id], run: func() { a.run(id, nil) }})
	}
	for _, page := range settingsPages {
		id := page.id
		cmds = append(cmds, paletteItem{title: locales.PaletteSettingsPage(page.title()), words: "settings preferences " + id + " " + pageWords[id], run: func() { a.openSettings(id) }})
	}
	cmds = append(cmds, a.awakeCommands()...)
	cmds = append(cmds, paletteItem{title: locales.PaletteRestartService(), detail: locales.PaletteRestartServiceDetail(),
		words: en.PaletteRestartService() + " " + en.PaletteRestartServiceDetail(), run: a.restartDaemon})
	for _, p := range a.st.Projects {
		id := p.ID
		h := a.hostOf(id)
		detail := h.shortDir(p.Dir)
		if h.remote() {
			detail = h.name + " · " + detail
		}
		cmds = append(cmds, paletteItem{title: locales.NewSessionIn(p.Name), detail: detail, words: en.NewSessionIn(p.Name), run: func() { a.newSession(id) }})
	}
	for _, h := range a.hosts[1:] {
		cmds = append(cmds,
			paletteItem{title: locales.NewSessionIn(h.name), detail: h.addr.String(), words: en.NewSessionIn(h.name), run: func() { a.newSessionOn(h, "") }},
			paletteItem{title: locales.PickerTitle(h.name), detail: h.addr.String(), words: en.PickerTitle(h.name), run: func() { a.openProjectOn(h) }},
			paletteItem{title: locales.HostReconnectTo(h.name), detail: h.addr.String(), words: en.HostReconnectTo(h.name), run: func() { a.reconnectHost(h) }})
	}
	convs := a.conversationItems()
	if a.pal.query == "" && len(convs) > recentConversations {
		convs = convs[:recentConversations]
	}
	items = append(items, convs...)
	return append(items, cmds...)
}

// What a palette's item is, which its group in the list goes by.
const (
	paletteSession = iota
	paletteConversation
	paletteCommand
)

func (it *paletteItem) kind() int {
	switch {
	case it.session != nil:
		return paletteSession
	case it.conv != nil:
		return paletteConversation
	}
	return paletteCommand
}

// fuzzy scores how well query matches s, as its letters in order: higher
// is better, -1 no match. Starts of words and runs score more. A space
// of the query is no letter: it takes none of the item's, which it did,
// and an item whose words are further apart was not found.
func fuzzy(query, s string) int {
	if query == "" {
		return 0
	}
	q := []rune(strings.ToLower(query))
	r := []rune(strings.ToLower(s))
	score, qi, run := 0, 0, 0
	for i := 0; i < len(r) && qi < len(q); {
		if q[qi] == ' ' {
			qi++
			continue
		}
		if r[i] == q[qi] {
			bonus := 1
			if i == 0 || !unicode.IsLetter(r[i-1]) && !unicode.IsDigit(r[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
		i++
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}

// keywords scores how well query finds words, a list of them: each of its
// terms the start of one. Too many to match as letters in order, which
// any query would.
func keywords(query, words string) int {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return -1
	}
	score := 0
	for _, t := range terms {
		best := -1
		for _, w := range strings.Fields(strings.ToLower(words)) {
			if strings.HasPrefix(w, t) {
				best = max(best, fuzzy(t, w))
			}
		}
		if best < 0 {
			return -1
		}
		score += best
	}
	return score
}

func (a *App) filteredPaletteItems(query string) []paletteItem {
	var items []paletteItem
	for _, it := range a.paletteItems() {
		sc := fuzzy(query, it.title+" "+it.detail)
		sc = max(sc, keywords(query, it.words))
		if t := fuzzy(query, it.title); t >= 0 {
			sc = max(sc, t+50)
		}
		if it.top {
			sc = math.MaxInt32
		}
		if sc < 0 {
			continue
		}
		it.score = sc
		items = append(items, it)
	}
	if query != "" {
		slices.SortStableFunc(items, func(x, y paletteItem) int { return y.score - x.score })
	}
	return items
}

func (a *App) paletteView() {
	openSig := ui.NewSignal(false)
	var ranItem bool
	ui.Watch(func() bool {
		a.overlayRev.Get()
		return a.pal.open
	}, func(v, _ bool) {
		openSig.Set(v)
	})
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open {
			a.pal.open = false
			ran := ranItem
			ranItem = false
			if !ran {
				a.focusTerminal()
			}
		}
	})

	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		querySig := ui.NewSignal(a.pal.query)
		indexSig := ui.NewSignal(a.pal.index)
		revealSig := ui.NewSignal(uint64(1))
		scroll := a.pal.scroll
		if scroll == nil {
			scroll = ui.NewScrollState()
			a.pal.scroll = scroll
		}
		ui.Watch(func() uint64 {
			return a.overlayRev.Get()
		}, func(_, _ uint64) {
			querySig.Set(a.pal.query)
			indexSig.Set(a.pal.index)
			if a.pal.reveal {
				a.pal.reveal = false
				revealSig.Set(revealSig.Peek() + 1)
			}
		})

		itemsMemo := ui.NewMemoFunc(func() []paletteItem {
			a.overlayRev.Get()
			a.stateRev.Get()
			a.prefsRev.Get()
			return a.filteredPaletteItems(querySig.Get())
		}, nil)

		choose := func(run func()) {
			if run == nil {
				return
			}
			ranItem = true
			a.pal.open = false
			openSig.Set(false)
			a.markOverlay()
			run()
		}
		chooseSelected := func() {
			items := itemsMemo.Peek()
			if len(items) == 0 {
				return
			}
			idx := min(max(indexSig.Peek(), 0), len(items)-1)
			choose(items[idx].run)
		}
		move := func(delta int) {
			items := itemsMemo.Peek()
			next := min(max(indexSig.Peek()+delta, 0), max(len(items)-1, 0))
			a.pal.index = next
			indexSig.Set(next)
			revealSig.Set(revealSig.Peek() + 1)
		}

		label := func() string {
			a.overlayRev.Get()
			if a.pal.only {
				return locales.PaletteConversationsLabel()
			}
			return locales.PaletteLabel()
		}
		placeholder := func() string {
			a.overlayRev.Get()
			if a.pal.only {
				return locales.PaletteConversationsPlaceholder()
			}
			return locales.PalettePlaceholder()
		}

		backdrop.Style(style.Background(cOverlay), style.Justify(style.Start), style.Padding(84, 0, 0, 0))
		panel.Key("palette").Style(
			style.Width(600),
			style.MaxHeight(460),
			style.Radius(14),
			style.Background(cPopover),
			style.Overflow(style.Clip),
		).Label(label)
		floating(panel)

		ui.Row().Style(style.Height(50), style.NoShrink(true), style.Padding(0, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Icon(searchIcon).Style(style.Width(16), style.Height(16), style.TextColor(cTextMuted))
			in := ui.TextInputBase(querySig).Placeholder(placeholder)
			in.OnChange(func() {
				a.pal.query = querySig.Peek()
				a.pal.index = 0
				indexSig.Set(0)
				revealSig.Set(revealSig.Peek() + 1)
			})
			in.OnSubmit(chooseSelected)
			in.Key("q").Style(style.Grow(1), style.FontSize(15)).AutoFocus()
		})
		ui.Shortcut(0, ui.KeyDown, func() { move(1) })
		ui.Shortcut(ui.Ctrl, ui.KeyN, func() { move(1) })
		ui.Shortcut(0, ui.KeyUp, func() { move(-1) })
		ui.Shortcut(ui.Ctrl, ui.KeyP, func() { move(-1) })
		ui.Shortcut(0, ui.KeyEnter, chooseSelected)

		ui.ScrollView().Key("results").Style(style.Grow(1), style.MinHeight(0), style.Padding(6)).TrackScroll(scroll).Children(func() {
			ui.Dynamic(func() {
				items := itemsMemo.Get()
				q := querySig.Get()
				only := a.pal.only
				if len(items) == 0 {
					none := locales.PaletteNoMatches()
					if only && q == "" {
						none = locales.PaletteNoConversations()
					}
					ui.Text(none).Style(style.FontSize(13), style.TextColor(cTextFaint), style.Padding(12, 12), style.LineHeight(1.4))
					return
				}
				lastKind := paletteSession
				for i, item := range items {
					idx, it := i, item
					kind := it.kind()
					// Conversations head their group even first, as with no
					// sessions, or they would read as sessions.
					if (idx > 0 || kind == paletteConversation) && kind != lastKind && q == "" && !only {
						title := locales.PaletteCommands()
						if kind == paletteConversation {
							title = locales.PaletteConversations()
						}
						ui.Text(title).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(cTextFaint), style.Padding(10, 10, 4, 10))
					}
					lastKind = kind
					row := ui.Row().Key(idx).Style(
						style.Height(38),
						style.Padding(0, 10),
						style.Gap(10),
						style.Align(style.Center),
						style.Radius(8),
						style.Dynamic(func() style.Attr {
							pal := paletteFor()
							sel := min(max(indexSig.Get(), 0), len(items)-1)
							if idx == sel {
								return style.Background(pal.accent.Alpha(0.12))
							}
							return style.Hover(style.Background(pal.rowHover))
						}),
					)
					ui.Watch(func() uint64 {
						rev := revealSig.Get()
						sel := min(max(indexSig.Get(), 0), len(items)-1)
						if idx == sel {
							return rev + 1
						}
						return 0
					}, func(v, _ uint64) {
						if v > 0 {
							row.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					row.OnClick(func() { choose(it.run) })
					row.Children(func() {
						switch kind {
						case paletteSession:
							statusIcon(it.session.Status, it.session.Unread, 14)
						case paletteConversation:
							ui.Icon(programIcon(&proto.Pane{Agent: it.conv.Agent})).Style(style.Width(14), style.Height(14), style.TextColor(cTextFaint))
						default:
							ui.Icon(returnIcon).Style(style.Width(14), style.Height(14), style.TextColor(cTextFaint))
						}
						ui.Text(it.title).Style(style.FontSize(13.5), style.TextColor(cText), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true), style.MaxWidth(300))
						ui.Text(it.detail).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						if it.keys != "" {
							kbd(it.keys)
						}
					})
				}
			})
		})
	})
}

func (a *App) confirmView() {
	confirmDialog(&a.confirm, &a.overlayRev, func() {
		a.markOverlay()
		a.focusTerminal()
	})
}

// confirmDialog asks *pending's question in c's window, and clears it once
// answered, invoking onDismiss when closed without replacing *pending.
func confirmDialog(pending **confirmation, rev *ui.Signal[uint64], onDismiss func()) {
	openSig := ui.NewSignal(false)
	var active *confirmation
	ui.Watch(func() *confirmation {
		rev.Get()
		cf := *pending
		if cf != nil && cf.open {
			return cf
		}
		return nil
	}, func(cf, _ *confirmation) {
		active = cf
		openSig.Set(cf != nil)
	})
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open && active != nil {
			cf := active
			active = nil
			cf.open = false
			if *pending == cf {
				*pending = nil
				if onDismiss != nil {
					onDismiss()
				}
			}
		}
	})

	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(cOverlay))
		panel.Key("confirm").Style(
			style.Width(func() style.Length {
				rev.Get()
				if cf := *pending; cf != nil && cf.alt != "" {
					return style.Px(460) // room for a third button
				}
				return style.Px(380)
			}),
			style.Padding(22),
			style.Gap(8),
			style.Radius(14),
			style.Background(cPopover),
		).Label(func() string {
			rev.Get()
			if cf := *pending; cf != nil {
				return cf.title
			}
			return ""
		})
		floating(panel)

		ui.DynamicOn(func() *confirmation {
			rev.Get()
			cf := *pending
			if cf != nil && cf.open {
				return cf
			}
			return nil
		}, func(cf *confirmation) {
			if cf == nil {
				return
			}
			runAction := func(fn func()) {
				cf.open = false
				if *pending == cf {
					*pending = nil
				}
				active = nil
				if fn != nil {
					fn()
				}
				if next := *pending; next != nil && next.open {
					active = next
					openSig.Set(true)
					return
				}
				openSig.Set(false)
				if onDismiss != nil {
					onDismiss()
				}
			}

			ui.Text(cf.title).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(cText))
			ui.Text(cf.detail).Style(style.FontSize(13), style.TextColor(cTextMuted), style.LineHeight(1.4))
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Margin(14, 0, 0, 0)).Children(func() {
				button("cancel", locales.CommonCancel(), "esc", false, func() {
					cf.open = false
					openSig.Set(false)
				})
				if cf.alt != "" {
					button("alt", cf.alt, "", false, func() { runAction(cf.altRun) })
				}
				defaultButton("ok", cf.action, "↩", true, func() { runAction(cf.run) })
			})
			ui.Shortcut(0, ui.KeyEnter, func() { runAction(cf.run) })
		})
	})
}

// shortcuts are the window's keys that no menu item has.
func (a *App) shortcuts() {
	c := ui.Current()
	blocked := func() bool {
		return a.pal.open || a.picker.open || a.confirm != nil || a.wtAsk != nil ||
			a.renaming != "" || a.renamingProject != "" || a.side.files.edit != nil
	}
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range keys {
		idx := i
		ui.Shortcut(ui.Cmd, k, func() {
			if blocked() {
				return
			}
			ids := a.visibleOrder()
			if idx < len(ids) {
				a.selectSession(ids[idx])
			}
		})
	}
	ui.Shortcut(ui.Ctrl, ui.KeyTab, func() {
		if blocked() {
			return
		}
		a.selectOffset(1)
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab, func() {
		if blocked() {
			return
		}
		a.selectOffset(-1)
	})
	ui.Watch(func() uint64 {
		return a.overlayRev.Get()
	}, func(_, _ uint64) {
		if a.copyText != "" {
			c.WriteClipboard(a.copyText)
			c.Toast(locales.ToastCopied())
			a.copyText = ""
		}
	})
}
