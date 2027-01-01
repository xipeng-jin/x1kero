package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/adblock"
	"kero/internal/cli"
	"kero/internal/client"
	"kero/internal/proto"
	"kero/internal/settings"
	"kero/internal/shell"

	"kero/locales"
)

// settingsPage is a page of the Settings window.
type settingsPage struct {
	id           string
	title        func() string
	icon         *ui.SVG
	experimental bool // tagged so beside its title
}

var settingsPages = []settingsPage{
	{"general", locales.PageGeneral, glyph("f7-gear-alt"), false},
	{"appearance", locales.PageAppearance, glyph("f7-paintbrush"), false},
	{"terminal", locales.PageTerminal, terminalIcon, false},
	{"shell", locales.PageShell, glyph("f7-chevron-left-slash-chevron-right"), false},
	{"browser", locales.PageBrowser, globeIcon, false},
	{"notifications", locales.PageNotifications, glyph("f7-bell"), false},
	{"keyboard", locales.PageKeyboard, glyph("f7-keyboard"), false},
	{"agents", locales.PageAgents, glyph("f7-sparkles"), false},
	{"hosts", locales.PageHosts, hostIcon, true},
	{"advanced", locales.PageAdvanced, glyph("f7-slider-horizontal-3"), false},
}

// settingsState is what the Settings window keeps besides the settings.
type settingsState struct {
	page       string
	recording  string // the action whose shortcut is being typed
	filter     string // the keyboard page's search
	query      string // the sidebar's search, of every page
	searchRef  ui.Element
	revealed   string // the query and page the search last scrolled to
	draft      map[string]string
	envDraft   string
	shellDraft string
	// dirBefore is where new sessions started before Custom was picked,
	// to go back to when its dialog is cancelled; choosingDir, that the
	// dialog is open.
	dirBefore   string
	choosingDir bool
	// featuresDraft is font-feature as the field has it, while
	// featuresEditing.
	featuresDraft   string
	featuresEditing bool
	shellEditing    bool
	loginOpen       bool // open at login, as the system says
	updates         updatePrefs
	cliPath         string
	service         string // kerod, as last asked
	notice          string // a line under the keyboard page, as of a conflict
	toast           string
	menus           map[string]*searchMenu     // the search menus', by key
	problems        []string                   // what the configuration file got wrong
	scrolls         map[string]*ui.ScrollState // each page's, for its scroll edge
	host            hostDraft                  // the Hosts page's form
	hostEdit        hostDraft                  // a host's, as the user edits it
	tailnet         tailnetLook                // this machine on the tailnet, for the Hosts page
	confirm         *confirmation              // a question, asked in this window
	confirmSig      *ui.Signal[*confirmation]
	searchHits      map[string]bool
	searchReveal    string
	groupRows       int
	// Reactive signals backing the Settings window without a coarse rev counter.
	pageSig         *ui.Signal[string]
	recordingSig    *ui.Signal[string]
	filterSig       *ui.Signal[string]
	querySig        *ui.Signal[string]
	foundSig        *ui.Signal[map[string][]string]
	searchHitsSig   *ui.Signal[map[string]bool]
	searchRevealSig *ui.Signal[string]
	loginOpenSig    *ui.Signal[bool]
	updatesSig      *ui.Signal[updatePrefs]
	cliPathSig      *ui.Signal[string]
	serviceSig      *ui.Signal[string]
	noticeSig       *ui.Signal[string]
	toastSig        *ui.Signal[string]
	problemsSig     *ui.Signal[[]string]
	envDraftSig     *ui.Signal[string]
	hostDraftSig    *ui.Signal[hostDraft]
	hostEditSig     *ui.Signal[hostDraft]
	tailnetSig      *ui.Signal[tailnetLook]
	previewSig      *ui.Signal[previewViewState]
	// preview is the Terminal page's sample terminal, made once
	// previewLoad, which waits for terminal.Load off the main thread,
	// gives its result; previewText is its text, for assistive technology.
	preview      *terminal.Terminal
	previewLoad  chan error
	previewText  string
	previewFont  terminal.Font
	previewLight terminal.Theme
	previewDark  terminal.Theme
	previewError error
}

// openSettings shows the Settings window, on a page.
func (a *App) openSettings(page string) {
	if page != "" {
		a.ss.page = page
	}
	if a.ss.page == "" {
		a.ss.page = "general"
	}
	if a.setWin != nil {
		a.ss.pageSignal().Set(a.ss.page)
		a.setWin.Show()
		a.setWin.Focus()
		return
	}
	a.ss.loginOpen = mygo.App.OpenAtLogin()
	a.refreshUpdates()
	offUpdates := updater.OnChange(func() {
		a.update(func() {
			a.refreshUpdates()
		})
	})
	a.ss.draft = map[string]string{}
	a.refreshAgents()
	a.refreshService()
	a.setWin = mygo.NewWindow(framed(mygo.WindowOptions{
		Title: locales.SettingsTitle(), Width: 820, Height: 620, MinWidth: 700, MinHeight: 480,
		StateKey: "settings",
		Vibrancy: vibrancyFor(a.set),
		Content:  ui.View(a.settingsView),
	}))
	a.setWin.OnClosed(func() {
		offUpdates()
		if a.ss.preview != nil {
			a.ss.preview.Close()
			a.ss.preview = nil
		}
		a.ss.previewLoad, a.ss.previewText, a.ss.previewError = nil, "", nil
		a.ss.menus = nil
		a.ss.scrolls = nil
		a.setWin = nil
		a.setRecording("") // the menus take their shortcuts back
		a.ss.query = ""
	})
}

// commitSettings applies any pending edits to a.set and notifies the
// Settings window.
func (a *App) commitSettings() {
	if !reflect.DeepEqual(a.set, a.applied) {
		if err := a.applySettings(a.set); err != nil {
			// The Settings window is where the change was made, and
			// it says so there: the main window's toast is behind it.
			a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
		}
	}
	a.syncSettingsState()
}

// updatePrefs are the updater's, as last read: the page reads these, not
// the updater, which needs the running app.
type updatePrefs struct {
	enabled     bool // this copy of Kero can update itself
	automatic   bool // checks in the background
	download    bool // and installs what it finds without asking
	lastChecked time.Time
}

func (a *App) refreshUpdates() {
	a.ss.updates = updatePrefs{
		enabled:     mygo.Updater.Enabled(),
		automatic:   updater.AutomaticChecks(),
		download:    updater.AutomaticDownloads(),
		lastChecked: updater.LastCheck(),
	}
}

func (a *App) refreshAgents() {
	a.ss.cliPath = cliInstalled()
	a.refreshSkills(time.Now(), true)
}

// refreshService asks kerod how it is, off the main thread.
func (a *App) refreshService() {
	go func() {
		line := serviceLine()
		a.update(func() {
			a.ss.service = line
		})
	}()
}

// serviceLine asks kerod how it is and says so, for the Settings window.
func serviceLine() string {
	c, err := client.Connect(true)
	switch {
	case errors.Is(err, client.ErrVersion):
		// kerod runs, of a version this one cannot talk to.
		return locales.SvcAnotherVersion()
	case err != nil:
		return locales.SvcNotRunning()
	}
	defer c.Close()
	up := time.Since(time.UnixMilli(c.Welcome.Started)).Round(time.Minute)
	pid := strconv.Itoa(c.Welcome.PID)
	var st proto.State
	if err := c.Call("state", nil, &st); err != nil {
		// kerod runs, but its state could not be read: "0 sessions"
		// would tell the user theirs were gone.
		return locales.SvcRunningUnreadable(pid, durationWords(up))
	}
	panes := 0
	for _, s := range st.Sessions {
		panes += len(s.Panes)
	}
	line := locales.SvcRunning(pid, durationWords(up), len(st.Sessions), panes)
	if kerodStale(c.Welcome.App, c.Welcome.Build) {
		line += locales.SvcStale()
	}
	return line
}

func durationWords(d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.DurUnderMinute()
	case d < time.Hour:
		return locales.DurMinutes(int(d.Minutes()))
	case d < 48*time.Hour:
		return locales.DurHours(int(math.Round(d.Hours())))
	}
	return locales.DurDays(int(d.Hours() / 24))
}

func (a *App) settingsConfirmSignal() *ui.Signal[*confirmation] {
	if a.ss.confirmSig == nil {
		a.ss.confirmSig = ui.NewSignal(a.ss.confirm)
	}
	return a.ss.confirmSig
}

func (a *App) setSettingsConfirm(cf *confirmation) {
	a.ss.confirm = cf
	a.settingsConfirmSignal().Set(cf)
}

func (a *App) settingsView() {
	c := ui.Current()
	a.watchWindowThemes()

	// Deliver Settings-window toasts.
	ui.Watch(a.ss.toastSignal().Get, func(msg, _ string) {
		if msg != "" {
			c.Toast(msg)
			a.ss.toast = ""
			a.ss.toastSignal().Set("")
		}
	})

	// Apply direct test edits to a.set and update search hits when query,
	// page, language, or shortcuts change.
	ui.WatchFunc(func() struct{} {
		a.ss.querySignal().Get()
		a.ss.pageSignal().Get()
		a.setSt().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if !reflect.DeepEqual(a.set, a.applied) {
			if err := a.applySettings(a.set); err != nil {
				a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
				a.ss.toastSignal().Set(a.ss.toast)
			}
		}
		found := a.searchSettings()
		a.ss.foundSignal().Set(found)
		a.ss.searchHitsSignal().Set(a.ss.searchHits)
		a.ss.searchRevealSignal().Set(a.ss.searchReveal)
		a.ss.pageSignal().Set(a.ss.page)
	}, nil)

	ui.Shortcut(ui.Cmd, ui.KeyF, func() { a.ss.searchRef.Focus() })

	row := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch))
	backdrop(row)
	row.Children(func() {
		// Under the traffic lights on macOS; elsewhere the search starts
		// the sidebar, centered on barMid as the page's title and the
		// window controls are.
		top := float32(topBar)
		if ownControls {
			top = barMid - (controlH+2)/2
		}
		ui.Column().Style(style.Width(212), style.NoShrink(true), style.Padding(top, 10, 12, 10), style.Gap(2)).DragWindow().Children(func() {
			a.settingsSearch()
			ui.Column().Role(ui.RoleTabList).Label(locales.SettingsTitle).Style(style.Gap(2)).Children(func() {
				ui.DynamicOn(func() string {
					found := a.ss.foundSignal().Get()
					var b strings.Builder
					b.WriteString(a.setSt().Get().Language)
					if found == nil {
						b.WriteString(":all")
						return b.String()
					}
					for _, p := range settingsPages {
						if found[p.id] != nil {
							b.WriteByte(':')
							b.WriteString(p.id)
						}
					}
					return b.String()
				}, func(string) {
					found := a.ss.foundSignal().Peek()
					for _, p := range settingsPages {
						if found == nil || found[p.id] != nil {
							a.settingsNav(p)
						}
					}
					if found != nil && len(found) == 0 {
						ui.Text(locales.CommonNoResults()).Style(style.FontSize(13), style.TextColor(cTextFaint), style.Padding(8, 10))
					}
				})
			})
			ui.Spacer()
			link := ui.ButtonBase().Key("open-config").Style(
				style.Padding(6, 10),
				style.Gap(6),
				style.Radius(7),
				style.Align(style.Center),
				palAttr(func(pal *palette) style.Attr {
					return style.Of(
						style.TextColor(pal.textMuted),
						style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
					)
				}),
			).Label(locales.SettingsOpenConfigLabel).Tooltip(proto.ShortDir(settings.Path()))
			link.Children(func() {
				ui.Icon(glyph("f7-chevron-left-slash-chevron-right")).Style(style.Width(13), style.Height(13))
				ui.Text(func() string {
					a.setSt().Get()
					return locales.SettingsOpenConfig()
				}).Style(style.FontSize(12.5), style.SingleLine(true))
			})
			link.OnClick(func() {
				a.openConfig()
				a.ss.toastSignal().Set(a.ss.toast)
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(cardGap, cardGap, cardGap, 0)).Children(func() {
			card := paned(ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Radius(14), style.Background(cCard))).Style(style.Overflow(style.Clip))
			card.Children(func() {
				ui.DynamicOn(func() string {
					pageID := a.ss.pageSignal().Get()
					if pageID == "" {
						pageID = settingsPages[0].id
					}
					return pageID + "\x00" + a.setSt().Get().Language
				}, func(string) {
					page := settingsPages[0]
					for _, p := range settingsPages {
						if p.id == a.ss.page {
							page = p
						}
					}
					// The page scrolls under its header, which macOS 27's hard
					// scroll edge frosts it under, as System Settings does.
					// The edge shows, as AppKit's, once content is under the bar,
					// or while the pointer is over it.
					if a.ss.scrolls == nil {
						a.ss.scrolls = map[string]*ui.ScrollState{}
					}
					sc := a.ss.scrolls[page.id]
					if sc == nil {
						sc = ui.NewScrollState()
						a.ss.scrolls[page.id] = sc
					}
					overHeader := ui.NewSignal(false)
					edgeAnim := ui.AnimateTo(func() float32 {
						return b2f(sc.Y() > 0.5 || overHeader.Get())
					}, ui.Animation{Duration: 160 * time.Millisecond})

					box := ui.Box().Key("page").Style(style.Grow(1), style.MinHeight(0))
					box.OnPointerMove(func(_, py float32) {
						overHeader.Set(py < headerH)
					}).OnHover(func(in bool) {
						if !in {
							overHeader.Set(false)
						}
					})
					box.Children(func() {
						ui.ScrollView().Key("page-"+page.id).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(headerH+16, 24, 28, 24)).ScrollbarInsets(style.Pad(headerH, 0, 0, 0)).TrackScroll(sc).Children(func() {
							ui.Column().Style(style.Gap(22), style.MaxWidth(620)).Children(func() {
								switch page.id {
								case "general":
									a.generalPage()
								case "appearance":
									a.appearancePage()
								case "terminal":
									a.terminalPage()
								case "shell":
									a.shellPage()
								case "browser":
									a.browserPage()
								case "notifications":
									a.notificationsPage()
								case "keyboard":
									a.keyboardPage()
								case "agents":
									a.agentsPage()
								case "hosts":
									a.hostsPage()
								case "advanced":
									a.advancedPage()
								}
							})
						})
						edge := ui.Box().Key("edge").Style(
							style.Position(style.Absolute),
							style.Top(0),
							style.Left(0),
							style.Right(0),
							style.Height(headerH),
							ui.LiveOpacity(edgeAnim),
						).PassThrough(true)
						edge.MaterialFunc(func() ui.Material {
							return glass.ScrollEdge{Hard: true, Background: paletteFor().card}
						})
						ui.Row().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(headerH), style.Align(style.Center), style.Padding(0, 10, 0, 24)).DragWindow().Children(func() {
							ui.Text(page.title()).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(cText))
							if page.experimental {
								ui.Row().Key("experimental").Style(
									style.Height(18),
									style.Margin(0, 0, 0, 8),
									style.Padding(0, 6),
									style.Radius(5),
									style.Align(style.Center),
									style.NoShrink(true),
									style.Background(palColor(func(pal *palette) style.Color { return pal.attention.Alpha(0.14) })),
								).Children(func() {
									ui.Text(locales.PageExperimental()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(cAttention), style.SingleLine(true))
								})
							}
							ui.Spacer()
							windowControls(a.setWin)
						})
					})
				})
			})
		})
	})
	confirmDialog(&a.ss.confirm, a.settingsConfirmSignal(), nil)
}

// searchSettings applies the sidebar's search: it shows a page with
// finds, when the page shown has none, and sets what the pages highlight.
// It returns what searchResults does.
func (a *App) searchSettings() map[string][]string {
	found := searchResults(a.ss.query, a.set.Shortcuts)
	a.ss.searchHits, a.ss.searchReveal = nil, ""
	if found == nil {
		a.ss.revealed = ""
		return nil
	}
	if found[a.ss.page] == nil {
		for _, p := range settingsPages {
			if found[p.id] != nil {
				a.ss.page = p.id
				a.setRecording("")
				break
			}
		}
	}
	labels := found[a.ss.page]
	a.ss.searchHits = map[string]bool{}
	for _, l := range labels {
		a.ss.searchHits[l] = true
	}
	// The first find comes into view once for each query and page, after
	// which the page scrolls as the user likes.
	if at := a.ss.query + "\x00" + a.ss.page; len(labels) > 0 && a.ss.revealed != at {
		a.ss.revealed, a.ss.searchReveal = at, labels[0]
	}
	return found
}

// settingsSearch is the sidebar's search field, which finds settings in
// every page by their labels, their keys in the configuration file, and
// words for them.
func (a *App) settingsSearch() {
	querySig := a.ss.querySignal()
	var in *ui.TextInputElement
	frame := ui.Row().Key("search").Style(style.Cursor(style.CursorText), style.Margin(0, 0, 10, 0))
	frame.Children(func() {
		ui.Icon(searchIcon).Style(style.Width(13), style.Height(13), style.TextColor(cTextFaint), style.NoShrink(true))
		in = ui.TextInputBase(querySig).Placeholder(locales.CommonSearch())
		in.OnChange(func() {
			a.ss.query = querySig.Peek()
		})
		in.Key("in").Ref(&a.ss.searchRef).Style(style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch), style.FontSize(13)).
			Label(locales.SettingsSearchLabel)
		in.OnShortcut(0, ui.KeyEscape, func() {
			a.ss.query = ""
			querySig.Set("")
		})
		ui.Show(func() bool { return querySig.Get() != "" }, func() {
			x := ui.ButtonBase().Key("clear").Style(
				style.Width(16),
				style.Height(16),
				style.Radius(8),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
				palAttr(func(pal *palette) style.Attr {
					return style.Of(
						style.Background(pal.textFaint.Alpha(0.55)),
						style.TextColor(pal.card),
						style.Hover(style.Background(pal.textMuted)),
					)
				}),
			).Label(locales.SettingsClearSearch)
			x.Children(func() { ui.Icon(closeIcon).Style(style.Width(8), style.Height(8)) })
			x.OnClick(func() {
				a.ss.query = ""
				querySig.Set("")
				a.ss.searchRef.Focus()
			})
		})
	})
	field(frame, in.Focused)
}

func (a *App) settingsNav(p settingsPage) {
	hovered := ui.NewSignal(false)
	isSel := func() bool {
		return a.ss.pageSignal().Get() == p.id
	}
	bg := ui.AnimateColorTo(func() style.Color {
		pal := paletteFor()
		if isSel() {
			return pal.rowSelected
		}
		if hovered.Get() {
			return pal.rowHover
		}
		return style.Transparent
	}, ui.Animation{Duration: 110 * time.Millisecond})

	item := ui.Row().Key(p.id).Role(ui.RoleTab).AccessSelected(isSel).Style(
		style.Height(32),
		style.Padding(0, 10),
		style.Gap(10),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(bg.Get),
		style.Dynamic(func() style.Attr {
			pal := paletteFor()
			if isSel() {
				return chosenAttr(pal)
			}
			if pal.dark {
				return style.Of(style.BorderWidth(1), style.BorderColor(style.Transparent))
			}
			return style.Attr{}
		}),
	)
	item.OnHover(func(in bool) { hovered.Set(in) })
	selectPage := func() {
		if a.ss.page != p.id {
			a.ss.page = p.id
			a.setRecording("")
			a.ss.pageSignal().Set(p.id)
		}
	}
	// A quick tap can press and release between frames; keep its click too.
	item.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			selectPage()
		}
	})
	item.OnClick(selectPage)
	item.Children(func() {
		ui.Icon(p.icon).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color {
			pal := paletteFor()
			if isSel() {
				return pal.accent
			}
			return pal.textMuted
		}))
		ui.Text(p.title()).Style(style.FontSize(13.5), style.TextColor(cText), style.SingleLine(true))
	})
}

// groupTitle is a group's title, which the search highlights as it does
// a setting.
func (a *App) groupTitle(title string) {
	row := ui.Row().Key("title-" + title).Style(style.Padding(0, 4))
	row.Children(func() {
		a.searchHighlight(row, title, 2, 3)
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(cTextMuted))
	})
}

// settingsGroup is a titled set of settings, on a soft panel.
func (a *App) settingsGroup(title, note string, fn func()) {
	a.settingsGroupFunc(title, func() string { return note }, fn)
}

func (a *App) settingsGroupFunc(title string, note func() string, fn func()) {
	ui.Column().Style(style.Gap(8)).Children(func() {
		if title != "" {
			a.groupTitle(title)
		}
		if fn != nil { // a group of a note alone has no panel
			a.ss.groupRows = 0
			ui.Column().Style(style.Radius(12), style.Background(cChip), style.Padding(4, 16)).Children(fn)
		}
		ui.Show(func() bool { return note() != "" }, func() {
			ui.Text(note).Style(style.FontSize(12), style.TextColor(cTextFaint), style.LineHeight(1.4), style.Padding(0, 4))
		})
	})
}

func settingDivider() {
	ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(palColor(func(pal *palette) style.Color {
		return pal.text.Alpha(0.07)
	})))
}

// settingRow is a row of a group: a label, what it does, and its control,
// which receives the row's label to name itself for assistive technology.
func (a *App) settingRow(label, detail string, control func(label string)) {
	a.settingRowFunc(label, func() string { return detail }, control)
}

func (a *App) settingRowFunc(label string, detail func() string, control func(label string)) {
	if a.ss.groupRows++; a.ss.groupRows > 1 {
		settingDivider()
	}
	a.settingRowBody(label, func() string { return label }, detail, func() { control(label) })
}

// settingRowAfter is a conditional row appearing after another row in a
// group (e.g. inside ui.Show), so it always renders its leading divider.
func (a *App) settingRowAfter(label, detail string, control func(label string)) {
	settingDivider()
	a.settingRowBody(label, func() string { return label }, func() string { return detail }, func() { control(label) })
}

func (a *App) settingRowBody(keyLabel string, label func() string, detail func() string, control func()) {
	row := ui.Row().Key("row-"+keyLabel).Style(style.Padding(11, 0), style.Gap(16), style.Align(style.Center))
	row.Children(func() {
		a.searchHighlight(row, keyLabel, 10, -2)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(label).Style(style.FontSize(13.5), style.TextColor(cText))
			ui.Show(func() bool { return detail() != "" }, func() {
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(cTextMuted), style.LineHeight(1.35))
			})
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(control)
	})
}

// toggleSetting binds a bool field of a.set via a.setStore to a toggle.
func (a *App) toggleSetting(key, label string, field func(*settings.Settings) *bool) ui.Element {
	sel := a.setSt().Select(func(s *settingsSnap) bool { return *field(&s.Settings) })
	return toggleField(key, label, sel.Get, func(v bool) {
		*field(&a.set) = v
		a.commitSettings()
	})
}

// popupSetting binds a comparable field of a.set via a.setStore to popup.
func popupSetting[T comparable](a *App, key, name string, field func(*settings.Settings) *T, options []T, label func(T) string, width float32) ui.Element {
	sel := a.setSt().Select(func(s *settingsSnap) T { return *field(&s.Settings) })
	return popupField(key, name, sel.Get, options, label, width, func(v T) {
		*field(&a.set) = v
		a.commitSettings()
	})
}

// segmented chooses one of ids into a string field of a.set, as macOS's
// segmented control shows it.
func (a *App) segmented(key, label string, field func(*settings.Settings) *string, ids, labels []string) ui.Element {
	sel := a.setSt().Select(func(s *settingsSnap) string { return *field(&s.Settings) })
	return segmentedField(key, label, sel.Get, ids, labels, false, func(v string) {
		*field(&a.set) = v
		a.commitSettings()
	})
}

// segmentedField binds a reactive string reader and writer to a segmented
// control, across the width it has when fill is set.
func segmentedField(key, label string, read func() string, ids, labels []string, fill bool, write func(string)) ui.Element {
	idx := bindSignal(func() int { return max(slices.Index(ids, read()), 0) })
	seg := ui.SegmentedBase(idx)
	seg.Group.Key(key).Label(label).Style(
		style.Height(24),
		style.Padding(2),
		style.Radius(7),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr {
			if pal.dark {
				return style.Of(
					style.Background(style.RGBA(0, 0, 0, 0.24)),
					style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: style.RGBA(255, 255, 255, 0.06), Inset: true}),
				)
			}
			return style.Background(style.RGBA(0, 0, 0, 0.06))
		}),
	)
	if fill {
		seg.Group.Style(style.Width(style.Fill))
	}
	seg.Group.Children(func() {
		for n, label := range labels {
			i := n
			if i > 0 {
				// A separator, where neither segment beside it is chosen.
				ui.Box().Style(
					style.Width(1),
					style.Height(12),
					style.NoShrink(true),
					style.Background(func() style.Color {
						cur := idx.Get()
						pal := paletteFor()
						if i != cur && i-1 != cur {
							return pal.text.Alpha(0.14)
						}
						return style.Transparent
					}),
				)
			}
			el := seg.Segment().Style(
				style.Height(style.Fill),
				style.Padding(0, 12),
				style.Radius(5),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Dynamic(func() style.Attr {
					pal := paletteFor()
					if idx.Get() != i {
						return style.Attr{}
					}
					if pal.dark {
						return style.Of(
							style.Background(pal.control),
							style.Shadow(
								style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: pal.controlLight, Inset: true},
								style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: style.RGBA(0, 0, 0, 0.30)},
							),
						)
					}
					return style.Of(
						style.Background(pal.control),
						style.Shadow(
							style.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Spread: 0, Color: style.RGBA(0, 0, 0, 0.16)},
							style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: style.RGBA(0, 0, 0, 0.04)},
						),
					)
				}),
			)
			if fill {
				// Each its share of the width as its label's.
				el.Style(style.Grow(float32(utf8.RuneCountInString(label))), style.Basis(0), style.MinWidth(0), style.Padding(0, 6))
			}
			el.Children(func() {
				ui.Text(label).Style(
					style.FontSize(12.5),
					style.SingleLine(true),
					style.Ellipsis("…"),
					style.MinWidth(0),
					style.Dynamic(func() style.Attr {
						pal := paletteFor()
						if idx.Get() == i {
							return style.Of(style.FontWeight(500), style.TextColor(pal.text))
						}
						if pal.dark {
							return style.TextColor(pal.textMuted)
						}
						return style.TextColor(pal.text)
					}),
				)
			})
		}
	})
	seg.Group.OnChange(func() {
		if cur := idx.Peek(); cur >= 0 && cur < len(ids) {
			if write != nil {
				write(ids[cur])
			}
		}
	})
	return seg.Group
}

func (a *App) generalPage() {
	// Custom, picked with no folder yet, asks for one.
	ui.Watch(func() [2]string {
		s := a.setSt().Get().Settings
		return [2]string{s.NewSessionDir, s.NewSessionPath}
	}, func(v, _ [2]string) {
		if v[0] == "custom" && v[1] == "" {
			a.chooseNewSessionDir()
		} else if v[0] != "custom" {
			a.ss.dirBefore = v[0]
		}
	})

	a.settingsGroup(locales.SetSessions(), locales.SetSessionsDetail(a.tip(strings.TrimSuffix(actionTitle("app.quitAll"), "…"), "app.quitAll")), func() {
		a.settingRow(locales.SetNewSessionsStartIn(), "", func(label string) {
			a.segmented("newdir", label, func(s *settings.Settings) *string { return &s.NewSessionDir }, []string{"current", "project", "home", "custom"},
				[]string{locales.SetDirCurrent(), locales.SetDirProject(), locales.SetDirHome(), locales.SetDirCustom()})
		})
		ui.Show(func() bool {
			return a.setSt().Get().NewSessionDir == "custom"
		}, func() {
			settingDivider()
			a.settingRowBody("newdir-path", func() string {
				return a.setSt().Get().NewSessionPath
			}, func() string {
				return locales.SetNewSessionFolderDetail()
			}, func() {
				button("newdir-choose", locales.SetChooseFolder(), "", false, func() {
					a.chooseNewSessionDir()
				})
			})
		})
		a.settingRow(locales.SetSessionName(), locales.SetSessionNameDetail(), func(label string) {
			a.segmented("sessionname", label, func(s *settings.Settings) *string { return &s.SessionName }, []string{proto.NameFocused, proto.NameLead, proto.NameFolder},
				[]string{locales.SetNameFocused(), locales.SetNameLead(), locales.SetNameFolder()})
		})
		a.settingRow(locales.SetSidebarRows(), locales.SetSidebarRowsDetail(), func(label string) {
			a.segmented("sidebar-rows", label, func(s *settings.Settings) *string { return &s.SidebarRows }, []string{"detailed", "compact"}, []string{locales.SetRowsDetailed(), locales.SetRowsCompact()})
		})
		a.settingRow(locales.SetSidebarCount(), locales.SetSidebarCountDetail(), func(label string) {
			a.toggleSetting("sidebar-count", label, func(s *settings.Settings) *bool { return &s.SidebarCount })
		})
		a.settingRow(locales.SetFocusFollowsMouse(), locales.SetFocusFollowsMouseDetail(), func(label string) {
			a.toggleSetting("focusmouse", label, func(s *settings.Settings) *bool { return &s.FocusFollowsMouse })
		})
		a.settingRow(locales.SetAskBeforeClosing(), locales.SetAskBeforeClosingDetail(), func(label string) {
			a.toggleSetting("confirm", label, func(s *settings.Settings) *bool { return &s.ConfirmClose })
		})
		a.settingRow(locales.SetQuitEndsSessions(), locales.SetQuitEndsSessionsDetail(), func(label string) {
			a.toggleSetting("quit-ends", label, func(s *settings.Settings) *bool { return &s.QuitEndsSessions })
		})
		a.settingRow(locales.SetRestoreSessions(), locales.SetRestoreSessionsDetail(), func(label string) {
			a.toggleSetting("restore", label, func(s *settings.Settings) *bool { return &s.RestoreSessions })
		})
		ui.Show(func() bool {
			return a.setSt().Get().RestoreSessions
		}, func() {
			a.settingRowAfter(locales.SetResumeAgents(), locales.SetResumeAgentsDetail(), func(label string) {
				a.toggleSetting("resume", label, func(s *settings.Settings) *bool { return &s.ResumeAgents })
			})
		})
		a.settingRow(locales.SetSessionHistory(), locales.SetSessionHistoryDetail(), func(label string) {
			a.toggleSetting("session-history", label, func(s *settings.Settings) *bool { return &s.SessionHistory })
		})
	})
	a.settingsGroup(locales.SetGit(), locales.SetGitDetail(), func() {
		a.settingRow(locales.SetGitStatus(), locales.SetGitStatusDetail(), func(label string) {
			a.toggleSetting("git-status", label, func(s *settings.Settings) *bool { return &s.GitStatus })
		})
		a.settingRow(locales.SetDiffLayout(), locales.SetDiffLayoutDetail(), func(label string) {
			a.segmented("diff-layout", label, func(s *settings.Settings) *string { return &s.DiffLayout }, []string{"auto", "unified", "split"},
				[]string{locales.SetDiffAuto(), locales.ChangesUnified(), locales.ChangesSplit()})
		})
		a.settingRow(locales.SetWrapLines(), locales.SetWrapLinesDetail(), func(label string) {
			a.toggleSetting("wrap-lines", label, func(s *settings.Settings) *bool { return &s.WrapLines })
		})
	})
	a.settingsGroup("", "", func() {
		a.settingRow(locales.AwakeTitle(), locales.AwakeDetail(), func(label string) {
			popupSetting(a, "keep-awake", label, func(s *settings.Settings) *string { return &s.KeepAwake }, settings.KeepAwakeModes, awakeModeName, 200)
		})
		ui.Show(func() bool {
			return awakeDisplay && a.setSt().Get().KeepAwake != awakeOff
		}, func() {
			a.settingRowAfter(locales.AwakeDisplay(), locales.AwakeDisplayDetail(), func(label string) {
				a.toggleSetting("keep-display-on", label, func(s *settings.Settings) *bool { return &s.KeepDisplayOn })
			})
		})
	})
	// Windows and Linux always show the icon, in the notification area.
	if runtime.GOOS == "darwin" {
		a.settingsGroup("", "", func() {
			a.settingRowFunc(locales.SetAppIcon(), func() string {
				if a.setSt().Get().AppIcon != "dock" {
					return locales.SetAppIconDetail()
				}
				return ""
			}, func(label string) {
				popupSetting(a, "app-icon", label, func(s *settings.Settings) *string { return &s.AppIcon }, settings.AppIcons, appIconName, 180)
			})
		})
	}
	a.settingsGroup(locales.SetStartup(), "", func() {
		a.settingRow(locales.SetOpenAtLogin(), "", func(label string) {
			toggleField("login", label, a.ss.loginOpenSignal().Get, func(v bool) {
				a.ss.loginOpen = v
				if err := mygo.App.SetOpenAtLogin(a.ss.loginOpen); err != nil {
					a.ss.loginOpen = !a.ss.loginOpen
					a.ss.toast = locales.SetLoginFailed(err.Error())
					a.ss.toastSignal().Set(a.ss.toast)
				}
				a.ss.loginOpenSignal().Set(a.ss.loginOpen)
			})
		})
	})
	a.updatesGroup()
}

// browserPage is Settings › Browser: what browser panes block.
func (a *App) browserPage() {
	s := &a.set
	a.settingsGroupFunc(locales.SetAdBlocking(), func() string {
		if a.setSt().Get().BlockAds {
			return locales.SetAdListsNote()
		}
		return ""
	}, func() {
		a.settingRow(locales.SetBlockAds(), locales.SetBlockAdsDetail(), func(label string) {
			a.toggleSetting("browser-block-ads", label, func(s *settings.Settings) *bool { return &s.BlockAds })
		})
		ui.Show(func() bool {
			return a.setSt().Get().BlockAds
		}, func() {
			a.adListRows(s)
		})
	})
}

// adListRows are the filter lists to block with: those Kero offers, and
// those of other URLs the configuration names.
func (a *App) adListRows(s *settings.Settings) {
	ui.DynamicOn(func() string {
		lists := a.setSt().Get().AdLists
		var extras []string
		for _, id := range lists {
			if _, ok := adblock.Find(id); ok && !slices.ContainsFunc(adblock.Catalog, func(c adblock.Source) bool { return c.ID == id }) {
				extras = append(extras, id)
			}
		}
		return strings.Join(extras, "\x00")
	}, func(string) {
		sources := slices.Clone(adblock.Catalog)
		for _, id := range s.AdLists {
			if src, ok := adblock.Find(id); ok && !slices.ContainsFunc(sources, func(c adblock.Source) bool { return c.ID == id }) {
				sources = append(sources, src)
			}
		}
		for _, src := range sources {
			src := src
			onSig := bindSignal(func() bool {
				return slices.Contains(a.setSt().Get().AdLists, src.ID)
			})
			a.settingRowAfter(src.Name, adListDetail(src), func(label string) {
				toggle(onSig).Key("adlist-" + src.ID).Label(label).OnChange(func() {
					on := onSig.Peek()
					// In the order of the rows, whatever order the file had.
					var lists []string
					for _, other := range sources {
						if other.ID == src.ID && on || other.ID != src.ID && slices.Contains(s.AdLists, other.ID) {
							lists = append(lists, other.ID)
						}
					}
					if lists == nil {
						lists = []string{}
					}
					s.AdLists = lists
					a.commitSettings()
				})
			})
		}
	})
}

// adListDetail says what a filter list blocks, or where it is.
func adListDetail(src adblock.Source) string {
	switch src.ID {
	case "easylist":
		return locales.SetAdListEasylist()
	case "easyprivacy":
		return locales.SetAdListEasyprivacy()
	case "peter-lowe":
		return locales.SetAdListPeterLowe()
	case "easylist-china":
		return locales.SetAdListEasylistChina()
	case "fanboy-cookie":
		return locales.SetAdListFanboyCookie()
	case "fanboy-social":
		return locales.SetAdListFanboySocial()
	case "fanboy-annoyance":
		return locales.SetAdListFanboyAnnoyance()
	}
	return src.URL
}

func (a *App) updatesGroup() {
	uSig := a.ss.updatesSignal()
	version := func() string {
		u := uSig.Get()
		v := "Kero " + mygo.App.Version()
		switch {
		case !u.enabled:
			v += locales.SetVersionNoUpdate()
		case u.lastChecked.IsZero():
			v += locales.SetVersionNotChecked()
		default:
			v += locales.SetVersionLastChecked(durationWords(time.Since(u.lastChecked)))
		}
		return v
	}
	a.settingsGroup(locales.SetUpdates(), "", func() {
		a.settingRowFunc(locales.SetVersion(), version, func(string) {
			button("check-updates", locales.SetCheckForUpdates(), "", false, func() {
				updater.CheckForUpdates()
			})
		})
		a.settingRow(locales.SetAutoCheck(), locales.SetAutoCheckDetail(), func(label string) {
			toggleField("auto-check", label, func() bool { return uSig.Get().automatic }, func(v bool) {
				a.ss.updates.automatic = v
				updater.SetAutomaticChecks(v)
				uSig.Set(a.ss.updates)
			})
		})
		a.settingRow(locales.SetAutoInstall(), locales.SetAutoInstallDetail(), func(label string) {
			toggleField("auto-download", label, func() bool { return uSig.Get().download }, func(v bool) {
				a.ss.updates.download = v
				updater.SetAutomaticDownloads(v)
				uSig.Set(a.ss.updates)
			})
		})
	})
}

func (a *App) appearancePage() {
	a.settingsGroup("", "", func() {
		a.settingRow(locales.SetAppearance(), "", func(label string) {
			a.segmented("appearance", label, func(s *settings.Settings) *string { return &s.Appearance }, []string{"system", "light", "dark"}, []string{locales.SetThemeSystem(), locales.SetThemeLight(), locales.SetThemeDark()})
		})
		a.settingRow(locales.SetLanguage(), "", func(label string) {
			popupSetting(a, "language", label, func(s *settings.Settings) *string { return &s.Language }, append([]string{"system"}, settings.Languages...), languageName, 180)
		})
		a.settingRow(locales.SetTranslucent(), locales.SetTranslucentDetail(), func(label string) {
			a.toggleSetting("vibrancy", label, func(s *settings.Settings) *bool { return &s.Vibrancy })
		})
	})
	ui.Column().Style(style.Gap(8)).Children(func() {
		a.groupTitle(locales.SetBackground())
		// A theme for each appearance: the tiles of one show its colors.
		for _, dark := range []bool{false, true} {
			label := locales.SetLightWindows()
			if dark {
				label = locales.SetDarkWindows()
			}
			ui.Text(label).Style(style.FontSize(12), style.TextColor(cTextFaint), style.Padding(4, 4, 0, 4))
			ui.Row().Style(style.Gap(12), style.Wrap(true)).Children(func() {
				for _, t := range settings.KeroThemes {
					a.backgroundTile(t.ID, backgroundName(t.ID, t.Name), dark)
				}
			})
		}
	})
	// A Ghostty theme in place of kero's: none goes back to kero's default.
	none := locales.SetThemeNone()
	themes := append([]string{none}, terminal.GhosttyThemes()...)
	ghostty := func(key, name string, read func(*settings.Settings) string, choose func(string)) {
		a.searchPopup(key, name, func() string {
			s := a.setSt().Get().Settings
			v := read(&s)
			if keroID(v) != "" {
				return none
			}
			return v
		}, func() []string { return themes }, 240, nil, func(v string) {
			if v == none {
				v = settings.Default().LightTheme
			}
			choose(v)
			a.commitSettings()
		})
	}
	a.settingsGroup(locales.SetColors(), locales.SetColorsDetail(themesDir()), func() {
		a.settingRow(locales.SetLightWindows(), "", func(label string) {
			ghostty("light", label, func(s *settings.Settings) string { return s.LightTheme }, func(v string) { a.set.LightTheme = v })
		})
		a.settingRow(locales.SetDarkWindows(), "", func(label string) {
			ghostty("dark", label, func(s *settings.Settings) string { return s.DarkTheme }, func(v string) { a.set.DarkTheme = v })
		})
	})
}

// themesDir is the directory of the user's Ghostty themes, which the
// Colors row names: mygo reads them from $XDG_CONFIG_HOME, on Windows
// from %LOCALAPPDATA% when that is unset, else from ~/.config, as
// Ghostty finds them. The home goes as ~.
func themesDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return themesDirFor(runtime.GOOS, os.Getenv("XDG_CONFIG_HOME"), os.Getenv("LOCALAPPDATA"), home)
}

// themesDirFor is themesDir's logic on its own, for a GOOS and the
// environment of the machine: no home directory gives no directory.
func themesDirFor(goos, xdg, localappdata, home string) string {
	dir := xdg
	if dir == "" && goos == "windows" {
		dir = localappdata
	}
	if dir == "" {
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	path := filepath.Join(dir, "ghostty", "themes")
	// The home goes as ~, but only when the path is under it: a sibling
	// directory that starts with the same letters is not under it.
	if home != "" && (path == home || strings.HasPrefix(path, home+string(filepath.Separator))) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// languageName names a language in itself, as "简体中文", so that whoever
// reads it finds theirs; "system" in the language the app shows.
func languageName(tag string) string {
	if tag == "system" {
		return locales.SetLanguageSystem()
	}
	return i18n.Autonym(tag)
}

// appIconName names a place the app's icon shows (settings.AppIcons).
func appIconName(id string) string {
	switch id {
	case "dock":
		return locales.SetAppIconDock()
	case "menubar":
		return locales.SetAppIconMenuBar()
	}
	return locales.SetAppIconBoth()
}

// localeTag is the tag of a language setting for App.SetLocale: "" follows
// the system's languages.
func localeTag(language string) string {
	if language == "system" {
		return ""
	}
	return language
}

// backgroundName is a wash's name in the language the app shows.
func backgroundName(id, name string) string {
	if t, ok := map[string]func() string{"rex": locales.BgPetal, "mist": locales.BgMist, "meadow": locales.BgMeadow, "dusk": locales.BgDusk,
		"tide": locales.BgTide, "apricot": locales.BgApricot, "aurora": locales.BgAurora, "dune": locales.BgDune, "paper": locales.BgPaper, "plain": locales.BgPlain}[id]; ok {
		return t()
	}
	return name
}

// backgroundTile previews one of kero's themes as windows of an
// appearance show it, choosing it for them on a click: a card of its
// colors on its wash, with text, a prompt, the cursor and the programs'
// colors.
func (a *App) backgroundTile(id, name string, dark bool) {
	slot, key, windows := &a.set.LightTheme, "bg-light-", locales.SetLightWindows()
	if dark {
		slot, key, windows = &a.set.DarkTheme, "bg-dark-", locales.SetDarkWindows()
	}
	isSel := func() bool {
		s := a.setSt().Get().Settings
		if dark {
			return keroID(s.DarkTheme) == id
		}
		return keroID(s.LightTheme) == id
	}
	tile := ui.ButtonBase().Key(key+id).Style(style.Direction(style.Vertical), style.Width(124), style.Gap(8), style.Align(style.Stretch)).Label(name + ", " + windows)
	tile.OnClick(func() {
		*slot = keroName(id)
		a.commitSettings()
	})
	tile.Children(func() {
		l := keroLook(id, dark)
		th := l.term
		ui.Box().Children(func() {
			sw := raised(ui.Box().Style(style.Width(124), style.Height(80), style.Radius(12), ui.GradientFill(l.base))).Style(style.Overflow(style.Clip))
			sw.Children(func() {
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(l.glow))
				ui.Column().Style(style.Position(style.Absolute), style.Top(8), style.Left(8), style.Right(8), style.Bottom(8), style.Radius(8), style.Background(th.Background), style.Padding(8, 9), style.Justify(style.SpaceBetween)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
						ui.Text("Aa").Style(style.FontSize(17), style.TextColor(th.Foreground), style.Grow(1))
						ui.Box().Style(style.Radius(4), style.Padding(1, 4), style.Background(th.Selection)).Children(func() {
							ui.Text("~/").Style(style.Font(func() string {
								a.setSt().Get()
								return a.termFamily()
							}), style.FontSize(10), style.TextColor(th.Foreground))
						})
						ui.Box().Style(style.Width(6), style.Height(13), style.Radius(1.5), style.Background(th.Cursor))
					})
					ui.Row().Style(style.Gap(3)).Children(func() {
						for i := range 8 {
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(th.Palette[i]))
						}
					})
				})
			})
			ui.Show(isSel, func() {
				// The ring, a gap off the tile and around it, so that
				// nothing in the tile moves for it.
				ui.Box().Style(style.Position(style.Absolute), style.Top(-5), style.Left(-5), style.Right(-5), style.Bottom(-5), style.Radius(17), style.BorderWidth(2), style.BorderColor(l.pal.accent))
			})
		})
		ui.Text(name).Style(
			style.FontSize(12.5),
			style.TextAlign(style.Center),
			style.Dynamic(func() style.Attr {
				pal := paletteFor()
				if isSel() {
					return style.Of(style.TextColor(pal.text), style.FontWeight(600))
				}
				return style.TextColor(pal.textMuted)
			}),
		)
	})
}

// fontChoices are the fonts the picker offers: kero's own first, then
// the system's, then common coding fonts the user may have installed.
var fontChoices = []string{"JetBrains Mono Nerd Font", "System", "SF Mono", "Menlo", "Monaco", "JetBrains Mono", "Fira Code", "Cascadia Code",
	"Iosevka", "Berkeley Mono", "Geist Mono", "IBM Plex Mono", "Source Code Pro", "Hack", "Maple Mono"}

// fontOptions are the families the font menu offers: kero's own, the
// system's, the common coding fonts, and every monospaced family the
// machine has, so that a font installed with the system is there to pick.
// Fonts installed while kero runs show after a restart, as MyGo lists
// them once. The system's is named in the language the app shows now.
func fontOptions() []string {
	return append([]string{fontChoices[0], locales.SetFontSystem()}, otherFonts()...)
}

// otherFonts are the families of fontOptions after kero's own and the
// system's, listed once.
var otherFonts = sync.OnceValue(func() []string {
	var opts []string
	seen := map[string]bool{fontChoices[0]: true, bundledFont: true}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		opts = append(opts, name)
	}
	for _, name := range fontChoices[2:] {
		add(name)
	}
	for _, f := range ui.FontFamilies() {
		if f.Monospaced {
			add(f.Name)
		}
	}
	return opts
})

func (a *App) terminalPage() {
	s := &a.set
	a.terminalPreview()
	a.settingsGroup(locales.SetText(), "", func() {
		a.settingRow(locales.SetFont(), locales.SetFontDetail(), func(label string) {
			// The picker's names for the settings' values: "" is kero's
			// font, "monospace" the system's.
			fontName := func() string {
				fam := a.setSt().Get().FontFamily
				switch fam {
				case "":
					return "JetBrains Mono Nerd Font"
				case "monospace":
					return locales.SetFontSystem()
				}
				return fam
			}
			a.searchPopup("font", label, fontName, func() []string {
				opts := fontOptions()
				fam := fontName()
				if !slices.Contains(opts, fam) {
					opts = append([]string{fam}, opts...)
				}
				return opts
			}, 240, locales.SetUseFont, func(v string) {
				switch v {
				case "JetBrains Mono Nerd Font":
					v = ""
				case locales.SetFontSystem():
					v = "monospace"
				}
				a.set.FontFamily = v
				a.commitSettings()
			})
		})
		a.settingRow(locales.SetSize(), locales.SetSizeDetail(a.keys("text.bigger"), a.keys("text.smaller")), func(label string) {
			sizes := []float32{10, 11, 12, 13, 14, 15, 16, 18, 20, 22, 24, 28}
			if !slices.Contains(sizes, s.FontSize) {
				sizes = append(sizes, s.FontSize)
				slices.Sort(sizes)
			}
			popupSetting(a, "size", label, func(s *settings.Settings) *float32 { return &s.FontSize }, sizes, func(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) + " pt" }, 90)
		})
		a.settingRow(locales.SetCellWidth(), locales.SetCellWidthDetail(), func(label string) {
			cwSig := bindSignal(func() float64 { return float64(a.setSt().Get().CellWidth) })
			slider("cw", label, cwSig, 0.8, 2, 160).OnChange(func() {
				a.set.CellWidth = float32(int(cwSig.Peek()*100+0.5)) / 100
				a.commitSettings()
			})
			ui.Text(func() string {
				return fmt.Sprintf("%.2f×", a.setSt().Get().CellWidth)
			}).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.Width(40), style.FontFeatures("tnum"))
		})
		a.settingRow(locales.SetLineHeight(), "", func(label string) {
			lhSig := bindSignal(func() float64 { return float64(a.setSt().Get().LineHeight) })
			slider("lh", label, lhSig, 1, 2, 160).OnChange(func() {
				a.set.LineHeight = float32(int(lhSig.Peek()*100+0.5)) / 100
				a.commitSettings()
			})
			ui.Text(func() string {
				return fmt.Sprintf("%.2f×", a.setSt().Get().LineHeight)
			}).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.Width(40), style.FontFeatures("tnum"))
		})
		weights := []int{300, 400, 500, 600}
		if !slices.Contains(weights, s.FontWeight) {
			weights = append(weights, s.FontWeight)
			slices.Sort(weights)
		}
		// The usual weights are named; a configured one between them shows
		// its number rather than a blank face.
		weightNames := map[int]string{
			300: locales.SetWeightLight(), 400: locales.SetWeightRegular(),
			500: locales.SetWeightMedium(), 600: locales.SetWeightSemibold(),
		}
		a.settingRow(locales.SetWeight(), "", func(label string) {
			popupSetting(a, "weight", label, func(s *settings.Settings) *int { return &s.FontWeight }, weights, func(w int) string {
				if name, ok := weightNames[w]; ok {
					return name
				}
				return strconv.Itoa(w)
			}, 140)
		})
		a.settingRow(locales.SetLigatures(), locales.SetLigaturesDetail(), func(label string) {
			a.toggleSetting("liga", label, func(s *settings.Settings) *bool { return &s.Ligatures })
		})
		a.settingRow(locales.SetFontFeatures(), locales.SetFontFeaturesDetail(), func(string) {
			a.fontFeaturesField()
		})
		a.settingRow(locales.SetThicken(), locales.SetThickenDetail(), func(label string) {
			a.toggleSetting("thicken", label, func(s *settings.Settings) *bool { return &s.Thicken })
		})
	})
	a.settingsGroup("", "", func() {
		a.settingRow(locales.SetDimUnfocused(), locales.SetDimUnfocusedDetail(), func(label string) {
			a.toggleSetting("dim-unfocused", label, func(s *settings.Settings) *bool { return &s.DimUnfocused })
		})
	})
	a.settingsGroup(locales.SetCursor(), "", func() {
		a.settingRow(locales.SetShape(), locales.SetShapeDetail(), func(label string) {
			a.segmented("cursor", label, func(s *settings.Settings) *string { return &s.Cursor }, []string{"block", "bar", "underline"}, []string{locales.SetCursorBlock(), locales.SetCursorBar(), locales.SetCursorUnderline()})
		})
		a.settingRow(locales.SetBlink(), "", func(label string) {
			a.toggleSetting("blink", label, func(s *settings.Settings) *bool { return &s.CursorBlink })
		})
	})
	a.settingsGroup(locales.SetInput(), "", func() {
		a.settingRow(locales.SetOptionMeta(), locales.SetOptionMetaDetail(), func(label string) {
			a.toggleSetting("optalt", label, func(s *settings.Settings) *bool { return &s.OptionAsAlt })
		})
		a.settingRow(locales.SetCopyOnSelect(), locales.SetCopyOnSelectDetail(), func(label string) {
			a.toggleSetting("cos", label, func(s *settings.Settings) *bool { return &s.CopyOnSelect })
		})
		a.settingRow(locales.SetRightClick(), "", func(label string) {
			popupSetting(a, "rc", label, func(s *settings.Settings) *string { return &s.RightClick }, []string{"menu", "paste", "copyOrPaste"}, func(id string) string {
				return map[string]string{"menu": locales.SetRightClickMenu(), "paste": locales.SetRightClickPaste(), "copyOrPaste": locales.SetRightClickCopyOrPaste()}[id]
			}, 170)
		})
		a.settingRow(locales.SetClipboardRead(), locales.SetClipboardReadDetail(), func(label string) {
			a.segmented("clip", label, func(s *settings.Settings) *string { return &s.Clipboard }, []string{"ask", "allow", "deny"}, []string{locales.SetAsk(), locales.SetAllow(), locales.SetDeny()})
		})
	})
	// mouse-scroll-multiplier's discrete: and precision:.
	a.settingsGroup(locales.SetScrolling(), "", func() {
		a.settingRow(locales.SetWheelScroll(), locales.SetWheelScrollDetail(), func(label string) {
			rows := []float32{1, 2, 3, 4, 5, 6, 8, 10}
			if !slices.Contains(rows, s.ScrollDiscrete) {
				rows = append(rows, s.ScrollDiscrete)
				slices.Sort(rows)
			}
			popupSetting(a, "wheel", label, func(s *settings.Settings) *float32 { return &s.ScrollDiscrete }, rows, func(n float32) string {
				if n == float32(int(n)) {
					return locales.SetScrollRows(int(n))
				}
				return strconv.FormatFloat(float64(n), 'f', -1, 32)
			}, 110)
		})
		a.settingRow(locales.SetTrackpadScroll(), locales.SetTrackpadScrollDetail(), func(label string) {
			spSig := bindSignal(func() float64 { return float64(a.setSt().Get().ScrollPrecision) })
			slider("trackpad", label, spSig, 0.25, 3, 160).OnChange(func() {
				a.set.ScrollPrecision = float32(int(spSig.Peek()*20+0.5)) / 20
				a.commitSettings()
			})
			ui.Text(func() string {
				return fmt.Sprintf("%.2f×", a.setSt().Get().ScrollPrecision)
			}).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.Width(40), style.FontFeatures("tnum"))
		})
	})
}

// terminalPreview uses the terminals' renderer for the font, cell geometry,
// and colors of the window's appearance.
func (a *App) terminalPreview() {
	curTheme := func() *terminal.Theme {
		a.setSt().Get()
		pal := paletteFor()
		light, dark := a.termThemes()
		if pal.dark {
			return dark
		}
		return light
	}
	previewHeight := func() style.Length {
		a.setSt().Get()
		font := a.termFont()
		metrics := (ui.Font{Family: font.Family, Size: font.Size, Weight: font.Weight, Thicken: font.Thicken}).Metrics()
		rowHeight := float32(math.Ceil(float64((metrics.Ascent + metrics.Descent + metrics.LineGap) * font.LineHeight)))
		return style.Px(3 * rowHeight)
	}

	ui.WatchFunc(func() struct{} {
		a.setSt().Get()
		if a.looksSig != nil {
			a.looksSig.Get()
		}
		return struct{}{}
	}, func(_, _ struct{}) {
		light, dark := a.termThemes()
		font := a.termFont()
		if a.ss.preview == nil && a.ss.previewError == nil {
			a.makePreview(font, light, dark)
		}
		if a.ss.preview != nil {
			if !reflect.DeepEqual(font, a.ss.previewFont) {
				a.ss.preview.SetFont(font)
				a.ss.previewFont = font
			}
			if *light != a.ss.previewLight || *dark != a.ss.previewDark {
				a.ss.preview.SetTheme(light, dark)
				a.ss.previewLight, a.ss.previewDark = *light, *dark
			}
		}
	}, nil)

	box := raised(ui.Column().Style(
		style.Radius(12),
		style.Padding(16, 18),
		style.Gap(0),
		style.Background(func() style.Color { return curTheme().Background }),
	))
	box.Children(func() {
		ui.DynamicOn(a.ss.previewSignal().Get, func(st previewViewState) {
			switch {
			case st.err != nil:
				ui.Text(st.err.Error()).Style(style.TextColor(cTextMuted))
			case st.term != nil:
				terminal.View(st.term).Key("terminal-preview").Style(style.Height(previewHeight), style.NoShrink(true)).IgnoreInput(true).
					Role(ui.RoleText).Label(st.text)
			default: // libghostty-vt is loading
				ui.Box().Style(style.Height(previewHeight), style.NoShrink(true))
			}
		})
		ui.Row().Style(style.Gap(4), style.Margin(10, 0, 0, 0)).Children(func() {
			for i := range 16 {
				idx := i
				ui.Box().Style(
					style.Width(16),
					style.Height(10),
					style.Radius(3),
					style.Background(func() style.Color { return curTheme().Palette[idx] }),
				)
			}
		})
	})
}

// makePreview makes the Terminal page's sample terminal once terminal.Load
// returns, which it waits for off the main thread: a development build
// downloads libghostty-vt the first time.
func (a *App) makePreview(font terminal.Font, light, dark *terminal.Theme) {
	c := ui.Current()
	if a.ss.previewLoad == nil {
		loaded := make(chan error, 1)
		a.ss.previewLoad = loaded
		win := a.setWin
		go func() {
			loaded <- terminal.Load()
			c.Post(func() {
				if win != nil && a.setWin != win {
					return
				}
				if a.ss.preview == nil && a.ss.previewError == nil {
					l, d := a.termThemes()
					a.makePreview(a.termFont(), l, d)
				}
			})
		}()
	}
	var err error
	select {
	case err = <-a.ss.previewLoad:
		a.ss.previewLoad = nil
	default:
		return
	}
	var preview *terminal.Terminal
	if err == nil {
		conn := &previewConn{done: make(chan struct{})}
		preview, err = terminal.New(terminal.Options{
			Conn: conn, ResizeByConn: true,
			Font: font, Theme: light, DarkTheme: dark,
			Padding: terminal.Padding{X: -1, Y: -1}, Scrollback: -1,
		})
		if err != nil {
			conn.Close()
		}
	}
	if err != nil {
		a.ss.previewError = err
		a.ss.previewSignal().Set(previewViewState{err: err})
		return
	}
	preview.Resize(80, 3)
	// Nerd Fonts' folder and branch icons expose missing font coverage.
	preview.Feed([]byte("\x1b[?25l\x1b[34m\uf07b ~/dev/kero \x1b[35m\ue0a0 main \x1b[32m❯ \x1b[0mgit status\r\n" +
		"modified:   \x1b[31msettings_view.go\x1b[0m\r\n" +
		"\x1b[35mfunc \x1b[34mmain\x1b[0m() { x := a != b && c >= d => ok }"))
	a.ss.preview = preview
	a.ss.previewText = strings.TrimSpace(preview.Text())
	a.ss.previewFont = font
	a.ss.previewLight, a.ss.previewDark = *light, *dark
	a.ss.previewSignal().Set(previewViewState{term: preview, text: a.ss.previewText})
}

// previewConn holds a static terminal open without starting a shell.
type previewConn struct {
	done chan struct{}
	once sync.Once
}

func (p *previewConn) Read([]byte) (int, error) {
	<-p.done
	return 0, io.EOF
}

func (p *previewConn) Write(data []byte) (int, error) { return len(data), nil }

func (p *previewConn) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

// Resize keeps the sample's fixed grid while its view clips to the space available.
func (p *previewConn) Resize(cols, rows int) error { return nil }

// fontFeaturesField edits font-feature as a comma-separated list. What
// it can read applies as it is submitted or loses the focus; a tag it
// can't is left in the field, marked, for the user to fix.
func (a *App) fontFeaturesField() {
	if !a.ss.featuresEditing {
		a.ss.featuresDraft = strings.Join(a.set.FontFeatures, ", ")
	}
	draftSig := ui.NewSignal(a.ss.featuresDraft)
	ui.Watch(func() string {
		fs := a.setSt().Get().FontFeatures
		if a.ss.featuresEditing {
			return draftSig.Peek()
		}
		return strings.Join(fs, ", ")
	}, func(v, _ string) {
		if !a.ss.featuresEditing {
			a.ss.featuresDraft = v
			draftSig.Set(v)
		}
	})
	keep := func() {
		a.ss.featuresDraft = draftSig.Peek()
		if fs, err := settings.ParseFontFeatures(a.ss.featuresDraft); err == nil && !slices.Equal(fs, a.set.FontFeatures) {
			a.set.FontFeatures = fs
			a.commitSettings()
		}
	}
	in := textField("features", draftSig, "ss01, cv05=2, -calt", 200)
	in.OnChange(func() { a.ss.featuresDraft = draftSig.Peek() })
	in.OnSubmit(keep)
	in.OnFocus(func(focused bool) {
		a.ss.featuresEditing = focused
		if !focused {
			keep()
		}
	})
	in.Style(style.Font("monospace"), style.TextColor(func() style.Color {
		pal := paletteFor()
		if _, err := settings.ParseFontFeatures(draftSig.Get()); err != nil {
			return pal.danger
		}
		return pal.text
	}))
}

func (a *App) shellPage() {
	s := &a.set
	login := shell.Login()
	a.settingsGroupFunc(locales.SetShellGroup(), func() string {
		note := locales.SetShellGroupDetail()
		if len(a.hostsSignal().Get()) > 1 {
			note += " " + locales.SetShellThisComputer()
		}
		return note
	}, func() {
		a.settingRow(locales.SetShell(), locales.SetShellDetail(proto.ShortDir(login)), func(label string) {
			if !a.ss.shellEditing {
				a.ss.shellDraft = s.Shell
			}
			draftSig := ui.NewSignal(a.ss.shellDraft)
			ui.Watch(func() string {
				sh := a.setSt().Get().Shell
				if a.ss.shellEditing {
					return draftSig.Peek()
				}
				return sh
			}, func(v, _ string) {
				if !a.ss.shellEditing {
					a.ss.shellDraft = v
					draftSig.Set(v)
				}
			})
			keep := func() {
				a.ss.shellDraft = draftSig.Peek()
				if trimmed := strings.TrimSpace(a.ss.shellDraft); trimmed != a.set.Shell {
					a.set.Shell = trimmed
					a.commitSettings()
				}
			}
			in := textField("shell", draftSig, proto.ShortDir(login), 220)
			in.Label(label)
			in.OnChange(func() { a.ss.shellDraft = draftSig.Peek() })
			in.OnSubmit(keep)
			in.OnFocus(func(focused bool) {
				a.ss.shellEditing = focused
				if !focused {
					keep()
				}
			})
		})
		a.settingRow(locales.SetScrollback(), locales.SetScrollbackDetail(), func(label string) {
			sizes := []int{0, 1, 4, 16, 64}
			if !slices.Contains(sizes, s.Scrollback) {
				sizes = append(sizes, s.Scrollback)
			}
			popupSetting(a, "sb", label, func(s *settings.Settings) *int { return &s.Scrollback }, sizes, func(mb int) string {
				if mb == 0 {
					return locales.CommonNone()
				}
				return strconv.Itoa(mb) + " MB"
			}, 130)
		})
		a.settingRow(locales.SetImageLimit(), locales.SetImageLimitDetail(), func(label string) {
			sizes := []int{0, 64, 256, 1024}
			if !slices.Contains(sizes, s.ImageLimit) {
				sizes = append(sizes, s.ImageLimit)
			}
			popupSetting(a, "il", label, func(s *settings.Settings) *int { return &s.ImageLimit }, sizes, func(mb int) string {
				if mb == 0 {
					return locales.CommonUnlimited()
				}
				return strconv.Itoa(mb) + " MB"
			}, 130)
		})
	})
	a.settingsGroup(locales.SetEnvironment(), locales.SetEnvironmentDetail(), func() {
		type envItem struct {
			id      string // stable key across enable/disable toggles
			kv      string
			k, v    string
			enabled bool
			occ     int // 1-based occurrence among entries with same kv
			dup     bool
		}
		envItems := ui.NewMemoFunc(func() []envItem {
			cur := a.setSt().Get().Settings
			dups := map[string]int{}
			for _, kv := range cur.Env {
				dups[kv]++
			}
			for _, kv := range cur.DisabledEnv {
				dups[kv]++
			}
			seen := map[string]int{}
			out := make([]envItem, 0, len(cur.Env)+len(cur.DisabledEnv))
			for _, enabled := range []bool{true, false} {
				entries := cur.Env
				if !enabled {
					entries = cur.DisabledEnv
				}
				for _, kv := range entries {
					k, v, _ := strings.Cut(kv, "=")
					occ := seen[kv] + 1
					seen[kv] = occ
					out = append(out, envItem{
						id:      kv + "\x00" + strconv.Itoa(occ),
						kv:      kv,
						k:       k,
						v:       v,
						enabled: enabled,
						occ:     occ,
						dup:     dups[kv] > 1,
					})
				}
			}
			return out
		}, slices.Equal)
		ui.For(envItems, func(it envItem) string { return it.id }, func(it envItem) {
			id, kv, k, v := it.id, it.kv, it.k, it.v
			isEnabled := func() bool {
				for _, cur := range envItems.Get() {
					if cur.id == id {
						return cur.enabled
					}
				}
				return false
			}
			label := func() string {
				lbl := locales.SetEnvironment() + ": " + kv
				for _, cur := range envItems.Get() {
					if cur.id == id {
						if cur.dup {
							lbl += " (" + strconv.Itoa(cur.occ) + ")"
						}
						break
					}
				}
				return lbl
			}
			ui.Row().Key("env-"+id).Style(style.Padding(8, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Text(k).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(600), style.TextColor(func() style.Color {
					pal := paletteFor()
					if isEnabled() {
						return pal.text
					}
					return pal.textMuted
				}))
				ui.Text(v).Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(cTextMuted), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				onSig := bindSignal(isEnabled)
				toggle(onSig).Key("enabled").Label(label).OnChange(func() {
					want := onSig.Peek()
					if !want {
						if idx := slices.Index(a.set.Env, kv); idx >= 0 {
							a.set.Env = slices.Delete(slices.Clone(a.set.Env), idx, idx+1)
							a.set.DisabledEnv = append(slices.Clone(a.set.DisabledEnv), kv)
						}
					} else {
						if idx := slices.Index(a.set.DisabledEnv, kv); idx >= 0 {
							a.set.DisabledEnv = slices.Delete(slices.Clone(a.set.DisabledEnv), idx, idx+1)
							a.set.Env = append(slices.Clone(a.set.Env), kv)
						}
					}
					a.commitSettings()
				})
				iconButton("rm", closeIcon, locales.CommonRemove(), func() {
					if ui.Untrack(isEnabled) {
						if idx := slices.Index(a.set.Env, kv); idx >= 0 {
							a.set.Env = slices.Delete(slices.Clone(a.set.Env), idx, idx+1)
						}
					} else {
						if idx := slices.Index(a.set.DisabledEnv, kv); idx >= 0 {
							a.set.DisabledEnv = slices.Delete(slices.Clone(a.set.DisabledEnv), idx, idx+1)
						}
					}
					a.commitSettings()
				})
			})
		})
		envSig := a.ss.envDraftSignal()
		ui.Row().Style(style.Padding(8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
			addEnv := func() {
				a.ss.envDraft = envSig.Peek()
				if kv := strings.TrimSpace(a.ss.envDraft); strings.Contains(kv, "=") {
					a.set.Env = append(slices.Clone(a.set.Env), kv)
					a.ss.envDraft = ""
					envSig.Set("")
					a.commitSettings()
				}
			}
			in := textField("env-new", envSig, "NAME=value", 0)
			in.OnChange(func() { a.ss.envDraft = envSig.Peek() })
			in.OnSubmit(addEnv)
			in.Style(style.Font("monospace"))
			fieldButton("env-add", locales.CommonAdd(), false, addEnv)
		})
	})
}

func (a *App) notificationsPage() {
	note := ""
	if !mygo.NotificationsSupported() {
		note = locales.SetNotifyUnpackaged()
	}
	a.settingsGroup(locales.SetNotifyWhen(), note, func() {
		a.settingRow(locales.SetNotifyWaiting(), locales.SetNotifyWaitingDetail(), func(label string) {
			a.toggleSetting("nw", label, func(s *settings.Settings) *bool { return &s.NotifyWaiting })
		})
		a.settingRow(locales.SetNotifyDone(), locales.SetNotifyDoneDetail(), func(label string) {
			a.toggleSetting("nd", label, func(s *settings.Settings) *bool { return &s.NotifyDone })
		})
		a.settingRow(locales.SetNotifyFailed(), locales.SetNotifyFailedDetail(), func(label string) {
			a.toggleSetting("nf", label, func(s *settings.Settings) *bool { return &s.NotifyFailed })
		})
	})
	a.settingsGroup(locales.SetHow(), "", func() {
		a.settingRow(locales.SetPlaySound(), "", func(label string) {
			a.toggleSetting("ns", label, func(s *settings.Settings) *bool { return &s.NotifySound })
		})
		a.settingRow(locales.SetDockBadge(), locales.SetDockBadgeDetail(), func(label string) {
			popupSetting(a, "dock-badge", label, func(s *settings.Settings) *settings.DockBadge { return &s.DockBadge }, settings.DockBadgeModes, dockBadgeName, 180)
		})
		a.settingRow(locales.SetDockBounce(), locales.SetDockBounceDetail(), func(label string) {
			a.toggleSetting("nbo", label, func(s *settings.Settings) *bool { return &s.BounceDock })
		})
	})
	button("test-notif", locales.SetTestNotification(), "", false, func() {
		n := mygo.NewNotification(mygo.NotificationOptions{Title: "Kero", Body: locales.SetTestNotificationBody(), Silent: !a.set.NotifySound})
		go func() {
			if err := n.Show(); err != nil {
				a.update(func() {
					a.ss.toast = locales.SetNotifyError(err.Error())
					a.ss.toastSignal().Set(a.ss.toast)
				})
			}
		}()
	})
}

func (a *App) agentsPage() {
	c := ui.Current()
	a.settingsGroup(locales.SetRemoteControl(), "", func() {
		a.settingRow(locales.SetRemoteControlRow(), locales.SetRemoteControlDetail(), func(label string) {
			a.toggleSetting("remote", label, func(s *settings.Settings) *bool { return &s.RemoteControl })
		})
	})
	codeBlock("kero do pane.split.down\nkero do session.attention\nkero actions        # what kero do runs")
	a.settingsGroup(locales.SetCli(), locales.SetCliDetail(), func() {
		cliSig := a.ss.cliPathSignal()
		a.settingRowFunc(locales.SetCliRow(), func() string {
			if p := cliSig.Get(); p != "" {
				return p
			}
			return locales.SetCliNotInstalled()
		}, func(string) {
			ui.Show(func() bool { return cliSig.Get() == "" }, func() {
				button("cli", locales.CommonInstall(), "", true, func() {
					a.installCLI(true)
					a.syncSettingsState()
				})
			}, func() {
				button("cli", locales.CommonReinstall(), "", false, func() {
					a.installCLI(true)
					a.syncSettingsState()
				})
			})
		})
	})
	skillsRefreshed := false
	ui.Watch(a.ss.pageSignal().Get, func(_, _ string) {
		if !skillsRefreshed {
			skillsRefreshed = true
			a.refreshSkills(c.Now(), true)
		}
	})
	a.settingsGroup(locales.SetSkills(), locales.SetSkillsDetail(), func() {
		skillsSig := a.skillsSignal()
		ui.For(skillsSig, func(st cli.SkillState) string { return st.Agent }, func(st cli.SkillState) {
			agent := st.Agent
			curState := func() cli.SkillState {
				for _, x := range skillsSig.Get() {
					if x.Agent == agent {
						return x
					}
				}
				return st
			}
			ui.Show(func() bool {
				list := skillsSig.Get()
				return len(list) > 0 && list[0].Agent != agent
			}, settingDivider)
			name := map[string]string{"claude": "Claude Code", "codebuddy": "CodeBuddy Code", "agents": "Codex, OpenCode, Pi"}[agent]
			a.settingRowBody(name, func() string { return name }, func() string {
				cur := curState()
				return map[string]string{"current": locales.SetSkillInstalled(), "outdated": locales.SetSkillOutdated(), "missing": locales.SetSkillMissing(), "unreadable": locales.SetSkillUnreadable()}[cur.State] + " · " + proto.ShortDir(cur.Dir)
			}, func() {
				ui.Show(func() bool { return curState().State != "missing" }, func() {
					button("rm-"+agent, locales.CommonRemove(), "", false, func() {
						if err := cli.RemoveSkill(agent); err != nil {
							c.Toast(err.Error())
						}
						a.refreshSkills(c.Now(), true)
					})
				})
				ui.Show(func() bool { return curState().State != "current" }, func() {
					ui.Show(func() bool { return curState().State == "outdated" }, func() {
						button("in-"+agent, locales.CommonUpdate(), "", true, func() {
							if err := cli.InstallSkill(agent); err != nil {
								c.Toast(err.Error())
							}
							a.refreshSkills(c.Now(), true)
						})
					}, func() {
						button("in-"+agent, locales.CommonInstall(), "", true, func() {
							if err := cli.InstallSkill(agent); err != nil {
								c.Toast(err.Error())
							}
							a.refreshSkills(c.Now(), true)
						})
					})
				})
			})
		})
	})
	a.settingsGroup(locales.SetProgramStatus(), locales.SetProgramStatusDetail(), nil)
	codeBlock("kero report working \"Deploying\" --progress 40\nkero report blocked \"Approve the migration?\" --kind permission\nkero report done \"Deployed\"")
}

// docLink opens a page of Kero's documentation in the browser: the
// accent's words and an arrow, under the group it tells more of.
func docLink(key, label, url string) {
	b := ui.ButtonBase().Key(key).Style(
		style.AlignSelf(style.Start),
		style.Padding(2, 4),
		style.Gap(3),
		style.Radius(5),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.TextColor(pal.accent),
				style.Hover(style.TextColor(pal.accent.Mix(pal.text, 0.25))),
			)
		}),
	).Label(label).Tooltip(url)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(500))
		ui.Icon(linkIcon).Style(style.Width(11), style.Height(11))
	})
	b.OnClick(func() {
		mygo.Shell.OpenExternal(url)
	})
}

func codeBlock(code string) {
	ui.Text(code).Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.55), style.TextColor(cText), style.Padding(12, 16), style.Radius(10), style.Background(cChip)).Selectable()
}

func (a *App) advancedPage() {
	a.settingsGroup(locales.SetConfiguration(), locales.SetConfigurationDetail(), func() {
		a.settingRow(locales.SetConfigFile(), proto.ShortDir(settings.Path()), func(string) {
			button("reveal-config", locales.CommonShowIn(fileManager()), "", false, func() {
				if err := a.ensureConfig(); err != nil {
					a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
					a.ss.toastSignal().Set(a.ss.toast)
				} else {
					revealPath(settings.Path())
				}
			})
			button("edit-config", locales.CommonOpen(), "", true, func() {
				a.openConfig()
				a.ss.toastSignal().Set(a.ss.toast)
			})
		})
		type problemRow struct {
			key, text string
		}
		problemRows := ui.NewMemoFunc(func() []problemRow {
			ps := a.ss.problemsSignal().Get()
			out := make([]problemRow, len(ps))
			for i, p := range ps {
				out[i] = problemRow{key: strconv.Itoa(i) + "\x00" + p, text: p}
			}
			return out
		}, slices.Equal)
		ui.For(problemRows, func(r problemRow) string { return r.key }, func(r problemRow) {
			ui.Row().Key("problem-"+r.key).Style(style.Padding(0, 0, 8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(cAttention), style.NoShrink(true))
				ui.Text(r.text).Style(style.FontSize(12.5), style.TextColor(cAttention), style.Grow(1), style.MinWidth(0))
			})
		})
	})
	a.settingsGroup(locales.SetBackgroundService(), locales.SetBackgroundServiceDetail(), func() {
		a.settingRowFunc("kerod", a.ss.serviceSignal().Get, func(string) {
			button("svc-restart", locales.CommonRestart(), "", false, func() {
				a.setSettingsConfirm(&confirmation{
					open: true, title: locales.ConfirmRestartServiceTitle(),
					detail: locales.RestartServiceDetail(),
					action: locales.CommonRestart(), destroy: true,
					run: func() { a.restartDaemon(); time.AfterFunc(2*time.Second, func() { a.update(a.refreshService) }) },
				})
			})
		})
		a.settingRow(locales.SetLog(), proto.ShortDir(filepath.Join(proto.Dir(), "kerod.log")), func(string) {
			button("log", locales.CommonShow(), "", false, func() {
				revealPath(filepath.Join(proto.Dir(), "kerod.log"))
			})
		})
	})
	a.settingsGroup(locales.SetData(), locales.SetDataDetail(), func() {
		a.settingRow(locales.SetFolder(), proto.ShortDir(proto.Dir()), func(string) {
			button("reveal", locales.CommonShowIn(fileManager()), "", false, func() {
				openPath(proto.Dir())
			})
		})
		a.settingRow(locales.SetReset(), locales.SetResetDetail(), func(string) {
			button("reset", locales.SetResetButton(), "", false, func() {
				a.setSettingsConfirm(&confirmation{
					open: true, title: locales.SetResetTitle(), detail: locales.SetResetConfirmDetail(), action: locales.SetResetAction(), destroy: true,
					run: func() {
						if err := a.applySettings(settings.Default()); err != nil {
							a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
						}
						a.syncSettingsState()
					},
				})
			})
		})
	})
}

// chooseNewSessionDir asks, with the system's dialog, for the folder new
// sessions start in. Cancelled with none chosen yet, the choice goes back
// to what it was.
func (a *App) chooseNewSessionDir() {
	if a.ss.choosingDir {
		return
	}
	a.ss.choosingDir = true
	// The button lives in the Settings window: the dialog is its, not the
	// main window's, which may be closed or behind it.
	win := a.setWin
	if win == nil {
		win = a.win
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: locales.NewSessionFolderTitle(), Directory: true, ButtonLabel: locales.CommonChoose(),
			Message: locales.NewSessionFolderMessage(),
		})
		a.update(func() {
			a.ss.choosingDir = false
			switch {
			case err == nil && len(paths) > 0:
				a.set.NewSessionDir, a.set.NewSessionPath = "custom", proto.ShortDir(paths[0])
			case a.set.NewSessionPath == "":
				a.set.NewSessionDir = cmp.Or(a.ss.dirBefore, "current")
			}
			a.commitSettings()
		})
	}()
}

// ensureConfig writes the configuration file, with its header, when
// there is none yet, so that there is a file to open. It says when it
// could not: a configuration that was not written is not one to open,
// and the editor would open a file of its own making instead.
func (a *App) ensureConfig() error {
	if _, err := os.Stat(settings.Path()); err == nil {
		return nil
	}
	return settings.Save(a.set)
}

// openConfig opens the configuration in the user's text editor. It is
// the Settings window's own toast that says when it could not: the
// button that asks is there, and the main window's toast is not shown
// in it.
func (a *App) openConfig() {
	if err := a.ensureConfig(); err != nil {
		a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
		return
	}
	if err := openTextFile(settings.Path()); err != nil {
		a.ss.toast = locales.ToastOpenConfigFailed(err.Error())
	}
}

// --- keyboard ---

func (a *App) keyboardPage() {
	filterSig := a.ss.filterSignal()
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		in := textField("kb-search", filterSig, locales.SetKeyboardSearch(), 0)
		in.OnChange(func() {
			a.ss.filter = filterSig.Peek()
		})
		ui.Show(func() bool {
			return len(a.setSt().Get().Shortcuts) > 0
		}, func() {
			button("kb-reset", locales.SetRestoreDefaults(), "", false, func() {
				a.set.Shortcuts = nil
				a.ss.notice = ""
				a.commitSettings()
			})
		})
	})
	ui.Show(func() bool {
		return a.ss.noticeSignal().Get() != ""
	}, func() {
		ui.Text(a.ss.noticeSignal()).Style(style.FontSize(12), style.TextColor(cAttention), style.Padding(0, 4))
	})

	menus := []string{"Kero", "Session", "Edit", "Pane", "View"}
	visibleActs := func(menu, raw string, shortcuts map[string]string, hits map[string]bool) []actions.Action {
		q := strings.ToLower(strings.TrimSpace(raw))
		var acts []actions.Action
		for _, act := range actions.All {
			keys := actions.Glyphs(actions.Keys(act, shortcuts)) + " " + actions.Glyphs(actions.EditorKeys(act, shortcuts))
			found := q == "" || strings.Contains(strings.ToLower(actionTitle(act.ID)), q) || strings.Contains(strings.ToLower(act.Title), q) || strings.Contains(strings.ToLower(keys), q) || strings.Contains(act.ID, q)
			if hits != nil {
				found = found && hits[strings.TrimSuffix(actionTitle(act.ID), "…")]
			}
			if act.Menu == menu && found {
				acts = append(acts, act)
			}
		}
		return acts
	}
	ui.DynamicOn(func() string {
		hits := a.ss.searchHitsSignal().Get()
		shortcuts := a.setSt().Get().Shortcuts
		raw := filterSig.Get()
		var b strings.Builder
		for _, menu := range menus {
			for _, act := range visibleActs(menu, raw, shortcuts, hits) {
				b.WriteString(act.ID)
				b.WriteByte(',')
			}
			b.WriteByte(';')
		}
		return b.String()
	}, func(string) {
		raw := filterSig.Peek()
		hits := a.ss.searchHitsSignal().Peek()
		shortcuts := a.setSt().Peek().Shortcuts
		for _, menu := range menus {
			acts := visibleActs(menu, raw, shortcuts, hits)
			if len(acts) == 0 {
				continue
			}
			title := map[string]func() string{"Kero": locales.MenuApp, "Session": locales.MenuSession, "Edit": locales.MenuEdit, "Pane": locales.MenuPane, "View": locales.MenuView}[menu]()
			a.settingsGroup(title, "", func() {
				for _, act := range acts {
					a.shortcutRow(act)
				}
			})
		}
	})
	ui.Text(locales.SetKeyboardHelp()).Style(style.FontSize(12), style.TextColor(cTextFaint), style.Padding(0, 4))
}

func (a *App) shortcutRow(act actions.Action) {
	ui.Row().Key(act.ID).Style(style.Padding(7, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
			ui.Text(strings.TrimSuffix(actionTitle(act.ID), "…")).Style(style.FontSize(13.5), style.TextColor(cText), style.SingleLine(true))
			if act.Global {
				ui.Text(locales.SetShortcutGlobal()).Style(style.FontSize(11.5), style.TextColor(cTextFaint), style.SingleLine(true))
			}
			ui.Show(func() bool {
				return actions.EditorKeys(act, a.setSt().Get().Shortcuts) != ""
			}, func() {
				ui.Text(func() string {
					return locales.SetShortcutInEditors(actions.Glyphs(actions.EditorKeys(act, a.setSt().Get().Shortcuts)))
				}).Style(style.FontSize(11.5), style.TextColor(cTextFaint), style.SingleLine(true))
			})
		})
		ui.Show(func() bool {
			shortcuts := a.setSt().Get().Shortcuts
			keys := actions.Keys(act, shortcuts)
			_, custom := shortcuts[act.ID]
			return custom && keys != act.Keys
		}, func() {
			b := ui.ButtonBase().Key("undo").Style(
				style.Width(22),
				style.Height(22),
				style.Radius(6),
				style.Align(style.Center),
				style.Justify(style.Center),
				palAttr(func(pal *palette) style.Attr {
					return style.Of(
						style.TextColor(pal.textFaint),
						style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
					)
				}),
			).Label(locales.SetUseDefault(actions.Glyphs(act.Keys))).Tooltip(locales.SetDefaultKeys(actions.Glyphs(act.Keys)))
			b.Children(func() { ui.Icon(returnIcon).Style(style.Width(12), style.Height(12)) })
			b.OnClick(func() {
				delete(a.set.Shortcuts, act.ID)
				if len(a.set.Shortcuts) == 0 {
					a.set.Shortcuts = nil
				}
				a.commitSettings()
			})
		})

		isRec := func() bool {
			return a.ss.recordingSignal().Get() == act.ID
		}
		var chipEl ui.Element
		chip := ui.ButtonBase().Key("keys").Ref(&chipEl).Style(
			style.Height(26),
			style.MinWidth(84),
			style.Padding(0, 10),
			style.Radius(7),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Dynamic(func() style.Attr {
				pal := paletteFor()
				if isRec() {
					return style.Of(faceAttr(pal), style.Background(pal.accent.Alpha(0.18)))
				}
				return style.Of(
					faceAttr(pal),
					style.Background(pal.control),
					style.Hover(style.Background(pal.controlHover)),
				)
			}),
		).Label(locales.SetShortcutFor(strings.TrimSuffix(actionTitle(act.ID), "…")))
		chip.OnClick(func() {
			if a.ss.recording != act.ID {
				a.setRecording(act.ID)
				chipEl.Focus()
			}
		})
		chip.OnKey(func(ev ui.KeyEvent) bool {
			if a.ss.recording != act.ID {
				return false
			}
			if a.recordKey(act, ev.Mods, ev.Key) {
				a.commitSettings()
				return true
			}
			return false
		})
		chip.OnFocus(func(focused bool) {
			if !focused && a.ss.recording == act.ID {
				a.setRecording("")
			}
		})
		chip.Children(func() {
			ui.Text(func() string {
				if isRec() {
					return locales.SetTypeShortcut()
				}
				keys := actions.Keys(act, a.setSt().Get().Shortcuts)
				if keys == "" {
					return locales.CommonNone()
				}
				return actions.Glyphs(keys)
			}).Style(
				style.SingleLine(true),
				style.FontFeatures("tnum"),
				style.Dynamic(func() style.Attr {
					pal := paletteFor()
					if isRec() {
						return style.Of(style.FontSize(12.5), style.TextColor(pal.accent))
					}
					if actions.Keys(act, a.setSt().Get().Shortcuts) == "" {
						return style.Of(style.FontSize(12.5), style.TextColor(pal.textFaint))
					}
					return style.Of(style.FontSize(13), style.TextColor(pal.text))
				}),
			)
		})
	})
}

// setRecording starts or ends typing a shortcut. While one is typed, the
// menus give up their key equivalents, which macOS gives keys to first:
// else typing one bound already, as ⌘D, would split a pane, not record.
func (a *App) setRecording(id string) {
	if a.ss.recording == id {
		return
	}
	was := a.ss.recording != ""
	a.ss.recording = id
	a.ss.recordingSignal().Set(id)
	if was != (id != "") && a.win != nil {
		mygo.App.SetMenu(a.menu())
		a.applyGlobalShortcuts()
	}
}

// shortcutNeeds tells what a shortcut needs, typed without it.
func shortcutNeeds() string {
	if runtime.GOOS == "darwin" {
		return locales.SetShortcutNeedsMac()
	}
	return locales.SetShortcutNeedsPc()
}

// recordKey takes a key typed for a shortcut, reporting whether it took it.
func (a *App) recordKey(act actions.Action, mods ui.Modifiers, key ui.Key) bool {
	switch {
	case key == ui.KeyEscape && mods == 0:
		a.setRecording("")
		return true
	case (key == ui.KeyBackspace || key == ui.KeyDelete) && mods == 0:
		a.setShortcut(act.ID, "")
		a.setRecording("")
		return true
	}
	name, ok := keyNames[key]
	if !ok {
		return false // a modifier alone, or a key menus can't take
	}
	// A shortcut needs a modifier, unless it is a function key: the
	// letter F is not one, and a shortcut of it would take the plain F
	// keypress everywhere, as a menu's accelerator does.
	if mods&(ui.Super|ui.Ctrl|ui.Alt) == 0 && (key < ui.KeyF1 || key > ui.KeyF12) {
		a.ss.notice = shortcutNeeds()
		return true
	}
	var parts []string
	if mods&ui.Super != 0 && runtime.GOOS == "darwin" {
		parts = append(parts, "CmdOrCtrl")
	} else if mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	accel := strings.Join(append(parts, name), "+")
	a.setShortcut(act.ID, accel)
	a.setRecording("")
	return true
}

// setShortcut binds an action, taking the keys from any other that had
// them.
func (a *App) setShortcut(id, accel string) {
	sc := map[string]string{}
	for k, v := range a.set.Shortcuts {
		sc[k] = v
	}
	a.ss.notice = ""
	taken := ""
	if accel != "" {
		for _, other := range actions.All {
			if other.ID != id && strings.EqualFold(actions.Keys(other, sc), accel) {
				// The other action loses the keys: its own binding goes,
				// and it falls back to its default — which is none of its
				// own when the keys it had by default are the ones taken.
				delete(sc, other.ID)
				taken = other.ID
			}
		}
	}
	act, _ := actions.Find(id)
	if accel == act.Keys {
		delete(sc, id)
	} else {
		sc[id] = accel
	}
	if len(sc) == 0 {
		sc = nil
	}
	a.set.Shortcuts = sc
	// The other action says it has none now, when it has none: the keys
	// it had by default are the ones taken.
	if taken != "" {
		other, _ := actions.Find(taken)
		if actions.Keys(other, a.set.Shortcuts) == "" {
			a.ss.notice = locales.SetShortcutTaken(actions.Glyphs(accel), strings.TrimSuffix(actionTitle(other.ID), "…"))
		}
	}
}

// keyNames are the keys a shortcut takes, by their accelerator names.
var keyNames = func() map[ui.Key]string {
	m := map[ui.Key]string{
		ui.KeyEnter: "Enter", ui.KeyTab: "Tab", ui.KeySpace: "Space", ui.KeyBackspace: "Backspace", ui.KeyDelete: "Delete",
		ui.KeyEscape: "Escape", ui.KeyHome: "Home", ui.KeyEnd: "End", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
		ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
		ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".", ui.KeySlash: "/", ui.KeySemicolon: ";",
		ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]", ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
	}
	fs := []ui.Key{ui.KeyF1, ui.KeyF2, ui.KeyF3, ui.KeyF4, ui.KeyF5, ui.KeyF6, ui.KeyF7, ui.KeyF8, ui.KeyF9, ui.KeyF10, ui.KeyF11, ui.KeyF12}
	for i, k := range fs {
		m[k] = "F" + strconv.Itoa(i+1)
	}
	digits := []ui.Key{ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range digits {
		m[k] = strconv.Itoa(i)
	}
	letters := []ui.Key{ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG, ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM,
		ui.KeyN, ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU, ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ}
	for i, k := range letters {
		m[k] = string(rune('A' + i))
	}
	return m
}()
