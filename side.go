package main

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/git"
	"kero/internal/proto"

	"kero/locales"
)

// The right sidebar stands at the window's right edge, on its wash as the
// left sidebar does, with what the session's worktree is about, in tabs:
// Changes, the files the session's agent or the user changed, in their
// folders; Files, the worktree's tree (files.go). A file chosen in either
// opens in the viewer, a card beside the panes: Changes' as the diffs of
// them all, one after the other, scrolled to it; Files' as its text.

// The sidebar's tabs, as prefs.Side holds them, and the viewer's kinds.
const (
	sideChanges = "changes"
	sideFiles   = "files"
)

const (
	defaultSide = 420 // the viewer's width, as it first opens
	minSide     = 300
	minPanes    = 360 // the room the viewer leaves the panes
	splitWidth  = 760 // past which diff-layout auto shows diffs side by side
)

// sideState is the right sidebar's and the viewer's, beside the prefs
// that show them and size them.
type sideState struct {
	drag    float32 // the viewer's width as a drag of its edge began, 0 while none
	barDrag float32 // the sidebar's, as a drag of its edge began
	barW    float32 // the sidebar's width as it shows, 0 while hidden
	barWSig *ui.Signal[float32]
	// crowded tells that the window is too narrow for the sidebar beside
	// the cards (minCards), which it then leaves to them, shown as it is,
	// unless the user shows it anyway, forced, until the window widens.
	crowded, forced bool
	crowdedSig      *ui.Signal[bool]
	forcedSig       *ui.Signal[bool]
	viewsSig        *ui.Signal[map[string]bool]
	// rowW is the width of the row of the cards, the panes and the viewer.
	rowW    float32
	edge    float32 // the cards' column's right padding, none beside the sidebar
	focused bool    // the viewer has the keyboard: its Escape, its find
	changes changesState
	files   filesState
	// views are what the viewer shows, by session; backup what the app
	// keeps of them and of their edits not saved as it quits (backup.go).
	views  map[string]*sideView
	backup backupState
	// themes are the code editors' colors, made again only as the window's
	// appearance or the terminals' themes change.
	themes   codeThemes
	themeKey string
}

func (s *sideState) barWSignal() *ui.Signal[float32] {
	if s.barWSig == nil {
		s.barWSig = ui.NewSignal(s.barW)
	}
	return s.barWSig
}

// sideView is a session's Changes Diff Viewer, open or closed.
type sideView struct {
	open bool
}

// changesState is the Changes tab's: the files changed since a base,
// each with its diff, one after the other in one scroll.
type changesState struct {
	base string // the base chosen: git.BaseTurn, BaseHead or BaseBranch
	// scope is the pane and base the list is of, and stamp what of its
	// worktree it was fetched at; busy while a fetch is under way.
	scope   string
	stamp   string
	busy    bool
	since   time.Time
	fetched time.Time
	res     *proto.GitChanges
	err     string
	// lists are the lists fetched, by scope, which a base shows again at
	// once as the user comes back to it, while it is fetched anew; shown
	// is the scope the view last showed, and switched when it came to.
	lists    map[string]*proto.GitChanges
	shown    string
	switched time.Time
	// files are the files' diffs, by scope and path, kept as the list is
	// fetched anew; collapsed the files the user folded or unfolded, by
	// the same key; focus the file whose diff has the keyboard, for Find.
	files     map[string]*sideFile
	collapsed map[string]bool
	focus     *sideFile
	// diffList is the currently mounted Diff Viewer list, with its rows
	// and file header indices, so Changes tree clicks can scroll it directly.
	diffScope     string
	diffList      *ui.ListElement[changeRow, changeKey]
	diffRows      []changeRow
	diffHeads     []int
	scrollSig     *ui.Signal[uint64]
	baseSig       *ui.Signal[string]
	listSig       *ui.Signal[changesListSnap]
	collapsedSig  *ui.Signal[map[string]bool]
	treeClosedSig *ui.Signal[map[string]bool]
	filesSig      *ui.Signal[map[string]sideFileSnap]
	pollSig       *ui.Signal[int64]
	// tree is the tree of the files of treeOf, the list it was made of
	// (changes_tree.go); treeClosed the folders the user folded in it, by
	// scope and path. picked is the file last chosen in it, and current
	// the one it showed as there; reveal the one the diffs are to scroll
	// to, as they come.
	tree       []*treeNode
	treeOf     *proto.GitChanges
	treeClosed map[string]bool
	picked     string
	current    string
	reveal     string
}

// sideFile is a changed file's diff since a base, whose new side the
// user edits.
type sideFile struct {
	pane, base string
	scope      string // the list of changes it belongs to: a worktree's, or a turn's
	root       string // the worktree's, on the host
	host       string // the host's name, "" for this machine: as it was asked of
	edits      edited
	f          proto.GitFile     // the file as listed when its text was asked for
	d          *editor.DiffState // nil until its text comes, or for a binary file
	patch      bool              // d shows a patch: a file too large to show whole
	hash       string            // the file's on disk, as d shows it
	text       proto.GitText     // what came of it last, but its text
	stamp      string            // the worktree's stamp it was fetched at
	busy       bool
	writing    bool
	err        string
}

// sideTab is the tab the sidebar shows, or showed last while it hides.
func (a *App) sideTab() string {
	tab := a.prefs.Side
	if tab == "" {
		tab = a.prefs.SideTab
	}
	if tab != sideFiles {
		tab = sideChanges
	}
	return tab
}

// showTab shows a tab of the sidebar.
func (a *App) showTab(tab string) {
	a.prefs.Side, a.prefs.SideTab = tab, tab
	a.savePrefs()
	a.syncPrefs()
	a.syncSide()
}

// toggleSide shows a tab of the sidebar, and for Changes their diffs; or,
// when the sidebar shows it, hides the sidebar, closing the Diff Viewer
// when hiding Changes. Editor Panes are panes, not the viewer: they stay
// open.
func (a *App) toggleSide(tab string) {
	s := a.session(a.selected)
	if a.prefs.Side == tab && a.rightShown() {
		a.prefs.Side, a.prefs.SideTab = "", tab
		a.side.forced = false
		if tab == sideChanges {
			a.closeView(s)
		}
	} else {
		a.prefs.Side, a.prefs.SideTab = tab, tab
		a.side.forced = a.side.crowded
		if tab == sideChanges && s != nil {
			a.openView(s)
			// A program asking through kero do leaves the user's keyboard be.
			if a.from == nil {
				a.focusViewer()
			}
		}
	}
	a.savePrefs()
	a.syncPrefs()
	a.syncSide()
}

// toggleRight shows the sidebar, on the tab it showed last, or hides it.
func (a *App) toggleRight() {
	if a.rightShown() {
		a.prefs.Side, a.prefs.SideTab = "", a.prefs.Side
		a.side.forced = false
	} else {
		if a.prefs.Side == "" {
			a.prefs.Side = a.sideTab()
		}
		a.side.forced = a.side.crowded
	}
	a.savePrefs()
	a.syncPrefs()
	a.syncSide()
}

// minCards is the room the right sidebar leaves the cards: in a window
// narrower, it gets out of their way (sideState.crowded).
const minCards = 420

// rightShown tells that the right sidebar shows, or comes: shown, and the
// window wide enough for it, or shown anyway.
func (a *App) rightShown() bool {
	return a.prefs.Side != "" && (!a.side.crowded || a.side.forced)
}

// viewOf is what a session's viewer shows, nil while it is closed.
func (a *App) viewOf(s *proto.Session) *sideView {
	if s == nil {
		return nil
	}
	if v := a.side.views[s.ID]; v != nil && v.open {
		return v
	}
	return nil
}

// openView opens a session's Changes Diff Viewer.
func (a *App) openView(s *proto.Session) {
	if a.side.views == nil {
		a.side.views = map[string]*sideView{}
	}
	v := a.side.views[s.ID]
	if v == nil {
		v = &sideView{}
		a.side.views[s.ID] = v
	}
	v.open = true
	a.syncSide()
}

// closeView closes a session's viewer, giving the keyboard back to its
// pane when the viewer had it.
func (a *App) closeView(s *proto.Session) {
	v := a.viewOf(s)
	if v == nil {
		return
	}
	// Asking first to save what the user edited in it.
	ts := a.viewTargets(v, s)
	a.askToSave(ts, func(dontSave bool) {
		if dontSave {
			discardAll(ts)
		}
		v.open = false
		a.syncSide()
		if a.side.focused {
			a.side.focused = false
			a.focusTerminal()
		}
	})
}

// focusViewer gives the viewer the keyboard, as it comes if it has yet to:
// a click that opens it leaves the keyboard with no one, where Close would
// take the pane beside it.
func (a *App) focusViewer() { a.focusRef("side-card") }

// rightWidth is the sidebar's width, shown.
func (a *App) rightWidth() float32 {
	if w := a.prefs.RightWidth; w != 0 {
		return w
	}
	return defaultSidebar
}

// rightHandle is the sidebar's edge, which a drag moves: in the window,
// over the edge between the cards and the sidebar, right wide.
func (a *App) rightHandle(rightFn func() float32) {
	// A drag leaves the keyboard in the pane the user is in, unless that
	// pane is a browser: its page cannot hold it while the button is down.
	ui.DynamicOn(func() bool {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		a.pressHandleSignal().Get()
		return a.keepsFocus()
	}, func(keep bool) {
		h := ui.Box().Key("resize-right").Style(
			style.Position(style.Absolute),
			style.Right(func() style.Length { return style.Px(rightFn() - 5) }),
			style.Top(0),
			style.Bottom(0),
			style.Width(9),
			style.Cursor(style.CursorResizeColumn),
		)
		if keep {
			h.KeepFocus()
		}
		a.onWidthDrag(h, widthDrag{
			handle: "resize-right",
			grow:   -1,
			reset:  func() { a.prefs.RightWidth = 0 },
			start:  a.rightWidth,
			live:   &a.side.barDrag,
			set:    func(w float32) { a.prefs.RightWidth = min(max(w, minSidebar), maxSidebar) },
		})
	})
}

// rightSidebar is the sidebar at the window's right: its tabs, in a
// title bar as the left sidebar's, then the tab's view.
func (a *App) rightSidebar() {
	tabFn := func() string {
		a.prefsSt().Get()
		a.side.crowdedSignal().Get()
		a.side.forcedSignal().Get()
		return a.sideTab()
	}
	tabsW := func() float32 {
		a.prefsSt().Get()
		w := a.rightWidth() - 10
		if a.hasMainControls() {
			w -= controlsW + 6
		}
		return w
	}
	shownW := func() float32 {
		w := tabsW()
		if a.hasMainControls() {
			return min(max(a.side.barWSignal().Get()-a.side.edge-10-(controlsW+6), 0), w)
		}
		return w
	}

	ui.Row().Key("right-bar").Style(style.Height(topBar), style.NoShrink(true), style.Align(style.Stretch)).DragWindow().Children(func() {
		ui.Row().Key("shown").Style(
			style.Width(func() style.Length { return style.Px(shownW()) }),
			style.NoShrink(true),
			style.Align(style.Stretch),
			style.Overflow(style.ClipX),
		).Children(func() {
			ui.Row().Key("tabs").Style(
				style.Width(func() style.Length { return style.Px(tabsW()) }),
				style.NoShrink(true),
				style.Align(style.Center),
				style.Padding(0, 0, 0, 10),
				style.Gap(2),
			).Children(func() {
				ui.Row().Key("tab-list").Style(
					style.Grow(1),
					style.Shrink(1),
					style.MinWidth(0),
					style.Align(style.Center),
					style.Gap(2),
				).Children(func() {
					a.tabButton(sideChanges, locales.SideChanges(), tabFn)
					a.tabButton(sideFiles, locales.SideFiles(), tabFn)
				})
				iconButtonFunc("hide-right", func() *ui.SVG { return sidebarRightIcon }, func() string {
					return a.tipLive(locales.RightSidebarHide(), "rightSidebar.toggle")
				}, a.toggleRight)
			})
		})
	})
	ui.DynamicOn(tabFn, func(tab string) {
		ui.Column().Key("tab-"+tab).Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			if tab == sideFiles {
				a.filesSide()
			} else {
				a.changesSide()
			}
		})
	})
}

// tabButton is a tab of the sidebar, its own chosen as a session's row is,
// in the same weight as the others.
func (a *App) tabButton(id, label string, activeTab func() string) {
	hovered := ui.NewSignal(false)
	bgColor := ui.AnimateColorTo(func() style.Color {
		pal := paletteFor()
		switch {
		case id == activeTab():
			return pal.rowSelected
		case hovered.Get():
			return pal.rowHover
		default:
			return style.Transparent
		}
	}, ui.Animation{Duration: 110 * time.Millisecond})

	b := ui.ButtonBase().Key("tab-"+id).Style(
		style.Height(26),
		style.Radius(7),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Shrink(1),
		style.MinWidth(0),
		style.Background(bgColor.Get),
		style.Dynamic(func() style.Attr {
			pal := paletteFor()
			pad := style.Padding(0, 8)
			if pal.dark {
				// Compensate for the 1px border so light and dark tabs keep the same width.
				pad = style.Padding(0, 7)
			}
			if id == activeTab() {
				return style.Of(pad, chosenAttr(pal))
			}
			if pal.dark {
				return style.Of(pad, style.BorderWidth(1), style.BorderColor(style.Transparent))
			}
			return pad
		}),
	).Label(label)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.Children(func() {
		ui.Text(label).Style(
			style.FontSize(13),
			style.FontWeight(500),
			style.SingleLine(true),
			style.Ellipsis("…"),
			style.Shrink(1),
			style.MinWidth(0),
			style.TextColor(func() style.Color {
				pal := paletteFor()
				if id == activeTab() || hovered.Get() {
					return pal.text
				}
				return pal.textMuted
			}),
		)
	})
	b.OnClick(func() {
		a.showTab(id)
	})
}

// sideWidth is the viewer's width in a row of width w, leaving the panes
// their room, or half of a row too narrow for both.
func (a *App) sideWidth(w float32) float32 {
	sw := a.prefs.SideWidth
	if sw == 0 {
		sw = defaultSide
	}
	switch {
	case w <= 0:
	case w < minPanes+minSide+paneGap:
		// Too narrow for either's least: they share it, the viewer never
		// running past the row, under the right sidebar.
		return (w - paneGap) / 2
	default:
		sw = min(sw, w-minPanes)
	}
	return max(sw, minSide)
}

// sideEdge is the gap between the panes and the viewer, which a drag
// moves.
func (a *App) sideEdge(rowWFn func() float32) {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	d := ui.Box().Key("side-edge").Style(style.Width(paneGap), style.NoShrink(true), style.Cursor(style.CursorResizeColumn))
	d.OnHover(func(in bool) { hovered.Set(in) })

	var showGrip bool
	var gripCol style.Color
	ui.Effect(func() {
		showGrip = hovered.Get() || pressed.Get()
		gripCol = paletteFor().textFaint.Alpha(0.7)
		d.Repaint()
	})
	d.Draw(func(p *ui.Painter, r ui.Rect) {
		if showGrip {
			p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, gripCol, 1.5)
		}
	})

	a.onWidthDrag(d, widthDrag{
		grow:    -1,
		reset:   func() { a.prefs.SideWidth = defaultSide },
		start:   func() float32 { return a.sideWidth(rowWFn()) },
		live:    &a.side.drag,
		set:     func(w float32) { a.prefs.SideWidth = min(max(w, minSide), max(rowWFn()-minPanes, minSide)) },
		pressed: pressed,
	})
}

// viewerCard is the Changes Diff Viewer, a card beside the panes as
// theirs. It is the card at the window's right edge, whose header keeps
// room for the window's controls (controlsRoom).
func (a *App) viewerCard(sid string, rowWFn func() float32) {
	widthFn := func() float32 {
		a.prefsSt().Get()
		return a.sideWidth(rowWFn())
	}
	card := ui.Column().Key("side").Style(
		style.Width(func() style.Length { return style.Px(widthFn()) }),
		style.NoShrink(true),
		style.MinHeight(0),
		style.Radius(14),
		style.Overflow(style.Clip),
		style.Background(cCard),
	).Focusable()
	paned(card)
	a.bindRef("side-card", card)
	ui.Watch(card.FocusWithin, func(in, _ bool) {
		a.side.focused = in
	})
	ui.OnCleanup(func() { a.side.focused = false })
	card.Children(func() {
		a.changesViewer(sid, widthFn)
	})
	card.OnShortcut(0, ui.KeyEscape, func() {
		a.focusTerminal()
	})
	a.onEditorKeys(card, "editor.save")
}

// viewerHeader is the viewer's header: an icon and a title, as a pane's
// header shows its program, what follows it, then the viewer's buttons.
func (a *App) viewerHeader(sid string, svg *ui.SVG, title string, dirty func() bool, after, buttons func()) {
	ui.Row().Key("hdr").Style(style.Height(headerH), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 10, 0, 16), style.Gap(8)).Children(func() {
		ui.Icon(svg).Style(style.Width(14), style.Height(14), style.TextColor(cTextFaint), style.NoShrink(true))
		ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(cText), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
		if after != nil {
			after()
		}
		ui.Box().Key("drag").Style(style.Grow(1), style.AlignSelf(style.Stretch)).DragWindow()
		if buttons != nil {
			buttons()
		}
		closeButton("close-side", locales.SideClose, dirty, func() { a.closeView(a.session(sid)) })
		a.showRightButton()
		a.controlsRoom(8)
	})
}

// showRightButton shows the right sidebar, at the right of the header at
// the window's top right while the sidebar hides, as the left sidebar's
// shows it.
func (a *App) showRightButton() {
	ui.Show(func() bool {
		a.prefsSt().Get()
		a.side.crowdedSignal().Get()
		a.side.forcedSignal().Get()
		a.side.barWSignal().Get()
		return !a.rightShown()
	}, func() {
		iconButtonFunc("show-right", func() *ui.SVG { return sidebarRightIcon }, func() string {
			return a.tipLive(locales.RightSidebarShow(), "rightSidebar.toggle")
		}, a.toggleRight)
	})
}

// --- the Changes tab ---

// changesPanes returns the panes the Changes tab is of: the one the user
// is in, whose worktree it shows, and the one of the session whose agent
// last started a turn, the user's first, nil for none.
func (a *App) changesPanes(s *proto.Session) (here, turn *proto.Pane) {
	here = withGit(s, s.PaneByID(a.focusOf(s)))
	if here == nil {
		return nil, nil
	}
	if here.Turn != nil {
		return here, here
	}
	for i := range s.Panes {
		p := &s.Panes[i]
		if p.Turn != nil && (turn == nil || p.Turn.At > turn.Turn.At) {
			turn = p
		}
	}
	return here, turn
}

// withGit is a pane with its worktree, as kerod last told it; for one it
// has yet to look at, as a pane just split from another, the worktree of
// another pane of the session that holds its directory, so that the
// sidebar keeps showing it rather than no repository for that moment.
func withGit(s *proto.Session, p *proto.Pane) *proto.Pane {
	if p == nil || p.Git != nil {
		return p
	}
	dir := p.WorkDir()
	if dir == "" {
		return p
	}
	for i := range s.Panes {
		if g := s.Panes[i].Git; g != nil && withinDir(dir, g.Root) {
			cp := *p
			cp.Git = g
			return &cp
		}
	}
	return p
}

// withinDir tells that dir is root or a directory in it, with the paths
// of any host.
func withinDir(dir, root string) bool {
	root = strings.TrimRight(root, `/\`)
	if dir == root {
		return true
	}
	return strings.HasPrefix(dir, root+"/") || strings.HasPrefix(dir, root+`\`)
}

// changesDir is the worktree the Changes tab lists: the agent's where it
// shows its turn, else the one of the pane the user is in; "" for none.
func (a *App) changesDir(s *proto.Session) string {
	here, turn := a.changesPanes(s)
	switch {
	case turn != nil && (a.side.changes.base == git.BaseTurn || here.Git == nil):
		return turn.Turn.Root
	case here != nil && here.Git != nil:
		return here.Git.Root
	}
	return ""
}

// changesScope names what the Changes tab lists for a pane since a base:
// its worktree's changes, or its turn's, which the list, its files'
// diffs, folds and scroll position are kept by.
func changesScope(p *proto.Pane, base string) string {
	if base == git.BaseTurn && p.Turn != nil {
		return p.Turn.Root + "|" + p.Turn.Tree + "|" + base
	}
	if p.Git != nil {
		return p.Git.Root + "|" + base
	}
	return p.ID + "|" + base
}

// changesScopeOn names what the Changes tab lists for a pane on a host: a
// remote host's name is in it, as two hosts may have a worktree of the
// same path, and their changes are not each other's.
func changesScopeOn(host string, p *proto.Pane, base string) string {
	if host == "" {
		return changesScope(p, base)
	}
	return host + "|" + changesScope(p, base)
}

// changesPane is the pane whose changes the Changes tab shows for a
// session: the one the user is in, or the one of its agent's turn.
func changesPane(here, turn *proto.Pane, base string) *proto.Pane {
	if base == git.BaseTurn {
		return turn
	}
	return here
}

// changesScopeOf is the list of changes the Changes tab shows for a
// session: its worktree's changes, or its turn's.
func (a *App) changesScopeOf(s *proto.Session) string {
	here, turn := a.changesPanes(s)
	pane := changesPane(here, turn, a.side.changes.base)
	if pane == nil {
		return ""
	}
	return changesScopeOn(a.hostOf(pane.ID).name, pane, a.side.changes.base)
}

// gitStamp is what of a worktree's status changes its changes.
func gitStamp(g *proto.GitInfo) string {
	if g == nil {
		return ""
	}
	return fmt.Sprint(g.Root, g.Head, g.Branch, g.Files, g.Added, g.Removed)
}

// sessionWorking tells that an agent of the session works.
func sessionWorking(s *proto.Session) bool {
	for _, p := range s.Panes {
		if p.Status == proto.Working {
			return true
		}
	}
	return false
}

// changesFrame is the Changes tab's resolved state for a session.
type changesFrame struct {
	title, detail       string // why it lists nothing: git is off, no repository
	bases, labels, tips []string
	base                string      // the one of bases shown: the chosen, else the first
	pane                *proto.Pane // whose worktree, or turn, it lists
	scope, stamp        string
	remote              bool              // the worktree is another machine's
	list                *proto.GitChanges // nil until one comes
	held                bool              // list is another base's, faded for a moment
}

// changesFrameOf resolves the Changes tab's bases, scope, and cached list
// for s. It only reads, so memos, keys and bindings may call it;
// syncChanges commits what it resolved and fetches a stale list.
func (a *App) changesFrameOf(s *proto.Session, now time.Time) *changesFrame {
	cf := &changesFrame{}
	ch := &a.side.changes
	if s == nil {
		return cf
	}
	here, turn := a.changesPanes(s)
	if !a.set.GitStatus {
		cf.title, cf.detail = locales.ChangesGitOff(), locales.ChangesGitOffDetail()
		return cf
	}
	if here == nil || here.Git == nil && turn == nil {
		cf.title, cf.detail = locales.ChangesNoRepo(), locales.ChangesNoRepoDetail()
		return cf
	}

	// The bases this worktree offers, and the one shown: the agent's turn
	// first, as the tab opens.
	if turn != nil {
		cf.bases, cf.labels, cf.tips = append(cf.bases, git.BaseTurn), append(cf.labels, locales.ChangesTurn()), append(cf.tips, locales.ChangesTurnTip())
	}
	if here.Git != nil {
		cf.bases, cf.labels, cf.tips = append(cf.bases, git.BaseHead), append(cf.labels, locales.ChangesUncommitted()), append(cf.tips, locales.ChangesUncommittedTip())
		if d := here.Git.Default; d != "" {
			cf.bases, cf.labels, cf.tips = append(cf.bases, git.BaseBranch), append(cf.labels, locales.ChangesBranch()), append(cf.tips, locales.ChangesBranchTip(d))
		}
	}
	base := ch.base
	if !slices.Contains(cf.bases, base) {
		base = cf.bases[0]
	}
	pane := changesPane(here, turn, base)
	scope := changesScopeOn(a.hostOf(pane.ID).name, pane, base)
	stamp := gitStamp(pane.Git)
	if pane.Turn != nil && base == git.BaseTurn {
		stamp += "|" + pane.Turn.Tree
	}

	// A scope not shown yet is switched to now, as syncChanges records.
	switched := ch.switched
	if scope != ch.shown {
		switched = now
	}
	list, current := ch.res, ch.res != nil && ch.scope == scope
	if !current && ch.lists[scope] != nil {
		list, current = ch.lists[scope], true
	}
	held := !current && list != nil && now.Sub(switched) < 400*time.Millisecond
	if !current && !held {
		list = nil
	}
	cf.base, cf.pane, cf.scope, cf.stamp, cf.list, cf.held = base, pane, scope, stamp, list, held
	cf.remote = a.hostOf(pane.ID).remote()
	return cf
}

// syncChanges resolves the Changes tab for s as changesFrameOf does, then
// commits the base and scope shown and fetches the list when stale. It
// writes app state, so call it only from handlers or ui.Watch's apply.
func (a *App) syncChanges(s *proto.Session, now time.Time) *changesFrame {
	cf := a.changesFrameOf(s, now)
	if cf.pane == nil {
		return cf
	}
	ch := &a.side.changes
	if cf.scope != ch.shown {
		ch.shown, ch.switched = cf.scope, now
	}
	stale := cf.scope != ch.scope || cf.stamp != ch.stamp || sessionWorking(s) && time.Since(ch.fetched) > 5*time.Second
	if stale && !ch.busy && a.hostOf(cf.pane.ID).cl != nil {
		a.fetchChanges(cf.scope, cf.stamp, cf.pane.ID, cf.base)
	}
	if ch.base != cf.base {
		// What reads ch.base itself, as the bases' control, follows.
		ch.base = cf.base
		a.syncSide()
	}
	return cf
}

// changesNone shows why the Changes tab lists no files, a spinner while
// they come, and tells whether it showed one.
func (a *App) changesNone(cf *changesFrame) bool {
	c := ui.Current()
	ch := &a.side.changes
	res := cf.list
	switch {
	case cf.title != "":
		a.sideMessage(cf.title, cf.detail)
	case res == nil:
		if ch.err != "" && !ch.busy && ch.scope == cf.scope {
			a.sideMessage(locales.ChangesCantRead(), ch.err)
		} else if c.Now().Sub(ch.switched) > 250*time.Millisecond {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
		}
	case len(res.Files) == 0 && cf.held:
		// Another base's "no changes" would say the wrong thing.
	case len(res.Files) == 0:
		detail := map[string]string{git.BaseTurn: locales.ChangesNoneTurn(), git.BaseHead: locales.ChangesNoneUncommitted()}[cf.base]
		if cf.base == git.BaseBranch {
			detail = locales.ChangesNoneBranch(res.BaseName)
		}
		a.sideMessage(locales.ChangesNone(), detail)
	default:
		return false
	}
	return true
}

// changesSide is the Changes tab: the bases to choose from, what changed
// since the one chosen, and the tree of the files, a click on one of
// which opens the diffs in the viewer, scrolled to it.
func (a *App) changesSide() {
	c := ui.Current()
	ch := &a.side.changes
	var cancelPoll func()
	ui.WatchFunc(func() struct{} {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.loadedSignal().Get()
		ch.baseSignal().Get()
		ch.listSignal().Get()
		ch.pollSignal().Get()
		a.setSt().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		s := a.workSession()
		if s == nil {
			return
		}
		cf := a.syncChanges(s, c.Now())
		if cf.title == "" && cf.list == nil && !(ch.err != "" && !ch.busy && ch.scope == cf.scope) && c.Now().Sub(ch.switched) <= 250*time.Millisecond {
			cancelPoll = c.After(260*time.Millisecond, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
		} else if cf.held {
			cancelPoll = c.After(400*time.Millisecond, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
		} else if sessionWorking(s) {
			cancelPoll = c.After(5*time.Second, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
		}
	}, nil)
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	frameMemo := ui.NewMemoFunc(func() *changesFrame {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.loadedSignal().Get()
		ch.baseSignal().Get()
		ch.listSignal().Get()
		ch.pollSignal().Get()
		a.setSt().Get()
		s := a.workSession()
		if s == nil {
			return nil
		}
		return a.changesFrameOf(s, c.Now())
	}, nil)

	type sideHeaderKey struct {
		hasSession bool
		title      string
		detail     string
	}
	ui.DynamicOn(func() sideHeaderKey {
		cf := frameMemo.Get()
		if cf == nil {
			return sideHeaderKey{}
		}
		return sideHeaderKey{hasSession: true, title: cf.title, detail: cf.detail}
	}, func(k sideHeaderKey) {
		if !k.hasSession {
			return
		}
		if k.title != "" {
			a.sideMessage(k.title, k.detail)
			return
		}
		ui.Column().Key("bases").Style(style.NoShrink(true), style.Padding(0, 12, 6, 12), style.Gap(6), style.Align(style.Stretch)).Children(func() {
			ui.DynamicOn(func() string {
				cf := frameMemo.Get()
				if cf == nil || len(cf.bases) <= 1 {
					return ""
				}
				return strings.Join(cf.bases, "|")
			}, func(basesKey string) {
				if basesKey == "" {
					return
				}
				cf := ui.Untrack(frameMemo.Get)
				if cf == nil || len(cf.bases) <= 1 {
					return
				}
				segmentedField("base", locales.SideChanges(), ch.baseSignal().Get, slices.Clone(cf.bases), slices.Clone(cf.labels), true, func(v string) {
					ch.base = v
					a.syncSide()
				})
			})
			hasFiles := func() bool {
				cf := frameMemo.Get()
				return cf != nil && cf.list != nil && len(cf.list.Files) > 0
			}
			ui.Row().Style(style.Height(28), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Show(func() bool { return !hasFiles() }, func() {
					tipFn := func() string {
						cf := frameMemo.Get()
						if cf == nil || len(cf.tips) == 0 {
							return ""
						}
						i := max(slices.Index(cf.bases, cf.base), 0)
						if i >= len(cf.tips) {
							return ""
						}
						return cf.tips[i]
					}
					ui.Text(tipFn).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Tooltip(tipFn)
				}, func() {
					ui.Text(func() string {
						cf := frameMemo.Get()
						if cf == nil || cf.list == nil {
							return ""
						}
						return locales.ChangesFiles(len(cf.list.Files))
					}).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.SingleLine(true), style.NoShrink(true))
					a.lineCountsFunc(func() (int, int) {
						cf := frameMemo.Get()
						if cf == nil || cf.list == nil {
							return 0, 0
						}
						added, removed := 0, 0
						for _, f := range cf.list.Files {
							added, removed = added+f.Added, removed+f.Removed
						}
						return added, removed
					}, 12.5)
					ui.Show(func() bool {
						cf := frameMemo.Get()
						return cf != nil && cf.base == git.BaseBranch && cf.list != nil && cf.list.BaseName != ""
					}, func() {
						ui.Text(func() string {
							cf := frameMemo.Get()
							if cf == nil || cf.list == nil {
								return ""
							}
							return locales.ChangesSince(cf.list.BaseName)
						}).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
					ui.Spacer()
					ui.Show(func() bool {
						views := a.side.viewsSignal().Get()
						sid := a.selectedSignal().Get()
						return sid != "" && !views[sid]
					}, func() {
						iconButton("show-diffs", diffIcon, locales.ChangesShowDiffs(), func() {
							if cur := a.workSession(); cur != nil {
								a.openView(cur)
								a.focusViewer()
							}
						})
					})
				})
			})
		})

		type treeModeKey struct {
			scope    string
			hasFiles bool
			noneKind string
			err      string
			base     string
			baseName string
		}
		ui.DynamicOn(func() treeModeKey {
			cf := frameMemo.Get()
			if cf == nil {
				return treeModeKey{}
			}
			res := cf.list
			switch {
			case res == nil:
				if ch.err != "" && !ch.busy && ch.scope == cf.scope {
					return treeModeKey{noneKind: "err", err: ch.err}
				}
				if c.Now().Sub(ch.switched) > 250*time.Millisecond {
					return treeModeKey{noneKind: "spinner"}
				}
				return treeModeKey{noneKind: "blank"}
			case len(res.Files) == 0 && cf.held:
				return treeModeKey{noneKind: "blank"}
			case len(res.Files) == 0:
				return treeModeKey{noneKind: "empty", base: cf.base, baseName: res.BaseName}
			default:
				// While holding the previous base's list during a switch, keep
				// its scope key stable so the tree fades without remounting.
				shownScope := cf.scope
				if cf.held && ch.scope != "" {
					shownScope = ch.scope
				}
				return treeModeKey{scope: shownScope, hasFiles: true}
			}
		}, func(tk treeModeKey) {
			if !tk.hasFiles {
				switch tk.noneKind {
				case "err":
					a.sideMessage(locales.ChangesCantRead(), tk.err)
				case "spinner":
					ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
				case "empty":
					detail := map[string]string{git.BaseTurn: locales.ChangesNoneTurn(), git.BaseHead: locales.ChangesNoneUncommitted()}[tk.base]
					if tk.base == git.BaseBranch {
						detail = locales.ChangesNoneBranch(tk.baseName)
					}
					a.sideMessage(locales.ChangesNone(), detail)
				}
				return
			}
			ui.Column().Key("tree-"+tk.scope).Style(
				style.Grow(1),
				style.MinHeight(0),
				style.Align(style.Stretch),
				style.Opacity(func() float32 {
					cf := frameMemo.Get()
					return 1 - 0.45*b2f(cf != nil && cf.held)
				}),
			).Children(func() {
				a.changesTree(tk.scope, frameMemo.Get)
			})
		})
	})
}

type changesViewerKey struct {
	scope   string
	hasList bool
	empty   bool
	title   string
}

// changesViewer is the viewer of Changes: the diffs of the files the tab
// lists, one after the other, scrolled to the one chosen in the tree.
func (a *App) changesViewer(sid string, widthFn func() float32) {
	c := ui.Current()
	ch := &a.side.changes

	var cancelSync func()
	ui.WatchFunc(func() struct{} {
		a.stateSt().Get()
		ch.baseSignal().Get()
		ch.listSignal().Get()
		ch.pollSignal().Get()
		a.sideFilesSignal().Get()
		a.setSt().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if cancelSync != nil {
			cancelSync()
			cancelSync = nil
		}
		s := a.session(sid)
		if s == nil {
			return
		}
		cf := a.syncChanges(s, c.Now())
		if cf.title == "" && cf.list == nil && !(ch.err != "" && !ch.busy && ch.scope == cf.scope) && c.Now().Sub(ch.switched) <= 250*time.Millisecond {
			cancelSync = c.After(260*time.Millisecond, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
		} else if cf.held {
			cancelSync = c.After(400*time.Millisecond, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
		} else if cf.list != nil {
			if a.syncFiles(cf.scope, cf.pane, cf.list.Root, cf.list.Files) {
				cancelSync = c.After(50*time.Millisecond, func() { ch.pollSignal().Set(c.Now().UnixNano()) })
			}
		}
	}, nil)
	ui.OnCleanup(func() {
		if cancelSync != nil {
			cancelSync()
		}
	})

	dirtyFn := func() bool {
		a.stateSt().Get()
		ch.baseSignal().Get()
		files := a.sideFilesSignal().Get()
		s := a.session(sid)
		if s == nil {
			return false
		}
		scope := a.changesScopeOf(s)
		for _, sf := range files {
			if sf.scope == scope && sf.dirty {
				return true
			}
		}
		return false
	}

	a.viewerHeader(sid, diffIcon, locales.SideChanges(), dirtyFn, func() {
		ui.Show(func() bool {
			a.stateSt().Get()
			ch.listSignal().Get()
			s := a.session(sid)
			return s != nil && a.changesDir(s) != ""
		}, func() {
			ui.Text(func() string {
				a.stateSt().Get()
				ch.listSignal().Get()
				s := a.session(sid)
				if s == nil {
					return ""
				}
				return a.hostOf(sid).shortDir(a.changesDir(s))
			}).Style(style.FontSize(13), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(2), style.MinWidth(0)).Tooltip(func() string {
				a.stateSt().Get()
				ch.listSignal().Get()
				if s := a.session(sid); s != nil {
					return a.changesDir(s)
				}
				return ""
			})
		})
	}, func() {
		a.wrapButton()
		a.foldAllButton(sid)
		splitFn := func() bool {
			a.setSt().Get()
			return a.diffSplit(widthFn())
		}
		iconButtonFunc("layout", func() *ui.SVG {
			if splitFn() {
				return splitDownIcon
			}
			return splitRightIcon
		}, func() string {
			if splitFn() {
				return locales.ChangesUnified()
			}
			return locales.ChangesSplit()
		}, func() {
			set := a.set
			if a.diffSplit(widthFn()) {
				set.DiffLayout = "unified"
			} else {
				set.DiffLayout = "split"
			}
			a.applySettings(set)
		})
	})

	ui.DynamicOn(func() changesViewerKey {
		a.stateSt().Get()
		ch.baseSignal().Get()
		ch.listSignal().Get()
		ch.pollSignal().Get()
		a.setSt().Get()
		s := a.session(sid)
		if s == nil {
			return changesViewerKey{}
		}
		cf := a.changesFrameOf(s, c.Now())
		return changesViewerKey{
			scope:   cf.scope,
			hasList: cf.list != nil,
			empty:   cf.list != nil && len(cf.list.Files) == 0,
			title:   cf.title,
		}
	}, func(k changesViewerKey) {
		s := a.session(sid)
		if s == nil {
			return
		}
		cf := a.changesFrameOf(s, c.Now())
		if a.changesNone(cf) {
			return
		}
		scope := cf.scope
		remote := cf.remote

		rowsMemo := ui.NewMemoFunc(func() []changeRow {
			a.stateSt().Get()
			ch.baseSignal().Get()
			ch.listSignal().Get()
			ch.pollSignal().Get()
			ch.collapsedSignal().Get()
			a.sideFilesSignal().Get()
			a.setSt().Get()
			cur := a.session(sid)
			if cur == nil {
				return nil
			}
			f := a.changesFrameOf(cur, c.Now())
			if f.list == nil {
				return nil
			}
			var rows []changeRow
			for _, gf := range f.list.Files {
				collapsed := a.fileCollapsed(scope, gf)
				hasDiff := ch.files[scope+"|"+gf.Path] != nil && !collapsed
				rows = append(rows, changeRow{f: gf, root: f.list.Root, hasDiff: hasDiff})
				if hasDiff {
					rows = append(rows, changeRow{f: gf, root: f.list.Root, diff: true})
				}
			}
			return rows
		}, nil)
		// The Changes tree scrolls this list to a file's header by these.
		ui.WatchFunc(rowsMemo.Get, func(rows, _ []changeRow) {
			heads := make([]int, 0, len(rows))
			for i, r := range rows {
				if !r.diff {
					heads = append(heads, i)
				}
			}
			ch.diffScope, ch.diffRows, ch.diffHeads = scope, rows, heads
			ch.scrollSignal().Set(ch.scrollSignal().Peek() + 1)
		}, nil)

		op := ui.AnimateTo(func() float32 {
			ch.listSignal().Get()
			cur := a.session(sid)
			if cur == nil {
				return 1
			}
			return 1 - 0.45*b2f(a.changesFrameOf(cur, c.Now()).held)
		}, ui.Animation{Duration: 120 * time.Millisecond})

		box := ui.Row().Key("files-"+scope).Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch), style.Opacity(op.Get))
		box.Children(func() {
			var list *ui.ListElement[changeRow, changeKey]
			list = ui.List(rowsMemo, func(r changeRow) changeKey {
				return changeKey{r.f.Path, r.diff}
			}, func(r changeRow, lr ui.ListRow) {
				if r.diff {
					a.fileDiff(sid, scope, r.f, widthFn)
					return
				}
				// Opaque, over the diff scrolling under it; a folded file's
				// with the room below its section.
				filePath := r.f.Path
				ui.Column().Style(
					style.Width(style.Fill),
					style.Align(style.Stretch),
					style.Background(cCard),
					style.Dynamic(func() style.Attr {
						ch.collapsedSignal().Get()
						a.sideFilesSignal().Get()
						collapsed := a.fileCollapsed(scope, r.f)
						hasDiff := ch.files[scope+"|"+filePath] != nil && !collapsed
						if hasDiff {
							return style.Padding(0, 0, 0, 0)
						}
						return style.Padding(0, 0, sectionGap, 0)
					}),
				).Children(func() {
					a.fileHeader(scope, r.root, r.f, func() {
						// Folding it as the list pins it brings it back where
						// it stays: at the top.
						list.ScrollTo(lr.Index(), 0)
					}, remote)
				})
			}).Header(func(r changeRow) bool { return !r.diff }).
				Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(0, 0, 16, 0))
			diffScroll := ui.NewScrollState()
			list.Key("rows").ScrollbarInsets(style.Pad(stickyH, 0, 0, 0)).TrackScroll(diffScroll)
			ui.Watch(diffScroll.Y, func(_, _ float32) {
				ch.scrollSignal().Set(ch.scrollSignal().Peek() + 1)
			})

			ch.diffList = list
			ui.OnCleanup(func() {
				if ch.diffList == list {
					ch.diffList = nil
				}
			})

			ui.WatchFunc(func() struct{} {
				ch.listSignal().Get()
				ch.scrollSignal().Get()
				return struct{}{}
			}, func(_, _ struct{}) {
				if ch.reveal == "" {
					return
				}
				cur := a.session(sid)
				if cur == nil {
					return
				}
				f := a.changesFrameOf(cur, c.Now())
				if f.list == nil {
					return
				}
				if i := slices.IndexFunc(f.list.Files, func(gf proto.GitFile) bool { return gf.Path == ch.reveal }); i >= 0 && i < len(ch.diffHeads) {
					list.ScrollTo(ch.diffHeads[i], style.Start)
				}
				ch.reveal = ""
			}, nil)
		})
	})
}

// changeRow is a row of the list of changes: a file's header, or its
// diff; changeKey what it is, as the list keeps a row's state by.
type changeRow struct {
	f       proto.GitFile
	root    string
	diff    bool
	hasDiff bool
}

type changeKey struct {
	path string
	diff bool
}

// stickyH is the height of a file's header, which the list pins at its
// top; sectionGap the room below each file's section.
const (
	stickyH    = 32
	sectionGap = 6
)

// syncFiles keeps the diffs of a list's files: it asks for the text of
// each file shown that has none yet, a few at a time, and again of one
// whose change the list counts anew (Known, so that kerod sends only what
// changed), or of every one as the worktree's HEAD moves; the new side
// not of one the user edited (showText). Reports whether more files wait
// behind the concurrency cap.
func (a *App) syncFiles(scope string, pane *proto.Pane, root string, files []proto.GitFile) bool {
	ch := &a.side.changes
	if ch.files == nil || len(ch.files) > 400 {
		// Keeping those with edits to save.
		kept := map[string]*sideFile{}
		for k, sf := range ch.files {
			if a.diffTarget(sf).dirty() {
				kept[k] = sf
			}
		}
		ch.files = kept
	}
	stamp := gitStamp(pane.Git)
	asking := 0
	for _, sf := range ch.files {
		if sf.busy {
			asking++
		}
	}
	for _, f := range files {
		key := scope + "|" + f.Path
		sf := ch.files[key]
		if sf == nil {
			sf = &sideFile{pane: pane.ID, base: ch.base, scope: scope, f: f}
			ch.files[key] = sf
		}
		// The pane of the list now: the one it was asked for before may
		// be gone, with the session it was in, and the diff is asked of
		// the pane that is in the worktree now.
		sf.pane, sf.host, sf.root = pane.ID, a.hostOf(pane.ID).name, root
		if a.fileCollapsed(scope, f) || sf.busy || sf.writing || a.hostOf(pane.ID).cl == nil {
			continue
		}
		known := sf.hash
		switch {
		case sf.d == nil && !sf.text.Binary && !sf.text.Large && sf.err == "":
			known = "" // never shown
		case sf.stamp != stamp && sf.base != git.BaseTurn:
			known = "" // HEAD moved: the base's text too
		case sf.f != f:
		default:
			continue
		}
		if asking >= 4 {
			return true
		}
		asking++
		sf.f, sf.stamp = f, stamp
		a.fetchFile(sf, known)
	}
	return false
}

// fileCollapsed tells whether a file's diff is folded: as the user left
// it, else folded for a binary file or one of very many lines changed.
func (a *App) fileCollapsed(scope string, f proto.GitFile) bool {
	if v, ok := a.side.changes.collapsed[scope+"|"+f.Path]; ok {
		return v
	}
	return f.Binary || f.Added+f.Removed > 600
}

// wrapButton wraps the viewer's long lines, of diffs and files, or stops
// wrapping them, as wrap-lines keeps.
func (a *App) wrapButton() {
	iconButtonFunc("wrap", func() *ui.SVG {
		if a.setSt().Get().WrapLines {
			return unwrapIcon
		}
		return wrapIcon
	}, func() string {
		if a.setSt().Get().WrapLines {
			return locales.ViewerNoWrap()
		}
		return locales.ViewerWrap()
	}, func() {
		set := a.set
		set.WrapLines = !set.WrapLines
		a.applySettings(set)
	})
}

// foldAllButton folds every file's diff while any shows, else unfolds
// them all, keeping the file at the top of the list there.
func (a *App) foldAllButton(sid string) {
	c := ui.Current()
	ch := &a.side.changes
	frameOf := func() *changesFrame {
		a.stateSt().Get()
		ch.baseSignal().Get()
		ch.listSignal().Get()
		ch.pollSignal().Get()
		a.setSt().Get()
		s := a.session(sid)
		if s == nil {
			return nil
		}
		return a.changesFrameOf(s, c.Now())
	}
	shouldFold := func() bool {
		ch.collapsedSignal().Get()
		cf := frameOf()
		if cf == nil || cf.list == nil {
			return true
		}
		return slices.ContainsFunc(cf.list.Files, func(f proto.GitFile) bool { return !a.fileCollapsed(cf.scope, f) })
	}
	ui.Show(func() bool {
		cf := frameOf()
		return cf != nil && cf.list != nil && len(cf.list.Files) > 0
	}, func() {
		iconButtonFunc("fold-all", func() *ui.SVG {
			if shouldFold() {
				return collapseIcon
			}
			return expandIcon
		}, func() string {
			if shouldFold() {
				return locales.ChangesCollapseFiles()
			}
			return locales.ChangesExpandFiles()
		}, func() {
			s := a.session(sid)
			if s == nil {
				return
			}
			cf := a.changesFrameOf(s, c.Now())
			if cf.list == nil || len(cf.list.Files) == 0 {
				return
			}
			scope, files := cf.scope, cf.list.Files
			fold := slices.ContainsFunc(files, func(f proto.GitFile) bool { return !a.fileCollapsed(scope, f) })
			// The file at the top, whose header stays there: folded, each
			// file is a row, its header.
			top := -1
			if ch.diffScope == scope && ch.diffList != nil && fold {
				if first, _ := ch.diffList.Visible(); first >= 0 {
					for i, n := 0, 0; i < len(files) && n <= first; i++ {
						top = i
						n++
						if ch.files[scope+"|"+files[i].Path] != nil && !a.fileCollapsed(scope, files[i]) {
							n++
						}
					}
				}
			}
			if ch.collapsed == nil {
				ch.collapsed = map[string]bool{}
			}
			for _, f := range files {
				ch.collapsed[scope+"|"+f.Path] = fold
			}
			a.syncSide()
			if top >= 0 && ch.diffScope == scope && ch.diffList != nil {
				ch.diffList.ScrollTo(top, style.Start)
			}
		})
	})
}

type fileDiffKey struct {
	d      *editor.DiffState
	err    string
	binary bool
	large  bool
}

// fileDiff is a changed file's diff, under its header, or why it shows
// none.
func (a *App) fileDiff(sid, scope string, f proto.GitFile, widthFn func() float32) {
	ch := &a.side.changes
	key := scope + "|" + f.Path
	ui.Column().Style(style.Width(style.Fill), style.Align(style.Stretch), style.Padding(4, 0, sectionGap, 0)).Children(func() {
		ui.DynamicOn(func() fileDiffKey {
			fs := a.sideFilesSignal().Get()[key]
			return fileDiffKey{d: fs.d, err: fs.err, binary: fs.binary, large: fs.large}
		}, func(k fileDiffKey) {
			sf := ch.files[key]
			switch {
			case sf == nil:
				return
			case k.err != "" && k.d == nil:
				a.sectionNote(locales.ChangesCantRead() + ": " + k.err)
			case k.binary:
				a.sectionNote(locales.ChangesBinary())
			case k.large && k.d == nil:
				a.sectionNote(locales.ChangesTooLarge())
			case k.d == nil:
				ui.Column().Key("loading").Style(style.Height(48), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
			default:
				if s := a.session(sid); s != nil {
					a.diffOptions(ui.Untrack(paletteFor), s, sf, ui.Untrack(widthFn))
				}
				diff := editor.DiffView(k.d).Key("diff")
				ui.Watch(diff.FocusWithin, func(in, _ bool) {
					if in {
						ch.focus = sf
					}
				})
				type diffOptsKey struct {
					family  string
					size    float32
					wrap    bool
					split   bool
					working bool
					writing bool
					look    *look
				}
				ui.Watch(func() diffOptsKey {
					a.stateSt().Get()
					fs := a.sideFilesSignal().Get()[key]
					s := a.setSt().Get().Settings
					var working bool
					if sess := a.session(sid); sess != nil {
						working = sessionWorking(sess)
					}
					return diffOptsKey{
						family:  a.termFamily(),
						size:    s.FontSize,
						wrap:    s.WrapLines,
						split:   a.diffSplit(widthFn()),
						working: working,
						writing: fs.writing,
						look:    lookFor(),
					}
				}, func(_, _ diffOptsKey) {
					if s := a.session(sid); s != nil && sf.d == k.d {
						a.diffOptions(paletteFor(), s, sf, widthFn())
						k.d.Refresh()
					}
				})
			}
		})
	})
}

// fileHeader is a changed file's header: its change, its name and folder
// and the lines it adds and removes, which a click folds or unfolds,
// running folding first when set. remote tells whether the list is of
// another machine's worktree, whose paths this machine cannot open.
func (a *App) fileHeader(scope, root string, f proto.GitFile, folding func(), remote bool) {
	ch := &a.side.changes
	key := scope + "|" + f.Path
	collapsedFn := func() bool {
		ch.collapsedSignal().Get()
		return a.fileCollapsed(scope, f)
	}
	turn := ui.AnimateTo(func() float32 { return 90 * (1 - b2f(collapsedFn())) }, ui.Snappy)

	// Across the viewer, edge to edge.
	hdr := ui.Row().Key("hdr").Style(
		style.Height(stickyH),
		style.Padding(0, 10, 0, 12),
		style.Gap(8),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.Background(pal.chip),
				style.Hover(style.Background(pal.rowHover.Mix(pal.chip, 0.5))),
			)
		}),
	)
	tip := f.Path
	if f.OldPath != "" {
		tip = f.OldPath + " → " + f.Path
	}
	hdr.Tooltip(tip)
	hdr.OnClick(func() {
		if folding != nil {
			folding()
		}
		if ch.collapsed == nil {
			ch.collapsed = map[string]bool{}
		}
		ch.collapsed[key] = !a.fileCollapsed(scope, f)
		a.syncSide()
	})
	hdr.Children(func() {
		ui.Icon(chevronIcon).Style(
			style.Width(10),
			style.Height(10),
			style.TextColor(cTextFaint),
			style.NoShrink(true),
			style.Rotate(turn.Get),
		)
		a.statusBadge(f.Status)
		dir, name := path.Split(f.Path)
		fg := cText
		if f.Status == "deleted" {
			fg = cTextMuted
		}
		ui.Text(name).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true), style.MaxWidth(260))
		ui.Show(func() bool {
			return a.sideFilesSignal().Get()[key].dirty
		}, func() {
			ui.Box().Style(style.Width(7), style.Height(7), style.Radius(3.5), style.NoShrink(true), style.Background(cTextMuted)).Description(locales.ViewerUnsaved())
		})
		ui.Text(strings.TrimSuffix(dir, "/")).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		if f.Binary {
			ui.Text(locales.ChangesBinary()).Style(style.FontSize(11.5), style.TextColor(cTextFaint), style.SingleLine(true))
		} else {
			a.lineCountsFunc(func() (int, int) {
				ch.listSignal().Get()
				if sf := ch.files[key]; sf != nil {
					return sf.f.Added, sf.f.Removed
				}
				return f.Added, f.Removed
			}, 12)
		}
		if f.Status != "deleted" && !remote {
			full := filepath.Join(root, filepath.FromSlash(f.Path))
			iconButton("open", openFileIcon, locales.ChangesOpenFile(), func() { openPath(full) })
		}
	})
}

// sectionNote says why a file shows no diff.
func (a *App) sectionNote(text string) {
	ui.Text(text).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.Padding(10, 12), style.LineHeight(1.4))
}

// fetchChanges asks kerod for the list of a pane's changes since a base.
func (a *App) fetchChanges(scope, stamp, pane, base string) {
	ch := &a.side.changes
	ch.busy, ch.since = true, time.Now()
	if ch.scope != scope {
		ch.err = ""
	}
	cl := a.hostOf(pane).cl
	if cl == nil {
		ch.busy = false
		return
	}
	go func() {
		var res proto.GitChanges
		err := cl.Call("git.changes", proto.GitParams{Pane: pane, Base: base}, &res)
		a.update(func() {
			ch.busy, ch.fetched = false, time.Now()
			ch.scope, ch.stamp = scope, stamp
			if err != nil {
				ch.res, ch.err = nil, err.Error()
				delete(ch.lists, scope)
				return
			}
			ch.res, ch.err = &res, ""
			if ch.lists == nil || len(ch.lists) > 12 {
				ch.lists = map[string]*proto.GitChanges{}
			}
			ch.lists[scope] = &res
		})
	}()
}

// statusBadge is a file's change as a letter in its color: A added, M
// modified, D deleted, R renamed, T a change of type.
func (a *App) statusBadge(status string) {
	letter, _ := a.statusLetter(&lightPalette, status)
	colFn := func() style.Color {
		_, col := a.statusLetter(paletteFor(), status)
		return col
	}
	ui.Box().Style(
		style.Width(18),
		style.Height(18),
		style.Radius(5),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(func() style.Color { return colFn().Alpha(0.14) }),
	).Children(func() {
		ui.Text(letter).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(colFn), style.SingleLine(true))
	})
}

// statusLetter is a file's change as a letter, and its color.
func (a *App) statusLetter(pal *palette, status string) (string, style.Color) {
	added, removed, modified := a.diffColors(pal)
	switch status {
	case "added":
		return "A", added
	case "deleted":
		return "D", removed
	case "renamed":
		return "R", modified
	case "type":
		return "T", modified
	}
	return "M", modified
}

// lineCounts shows lines added and removed, as +12 −3, in the diffs'
// colors; nothing for none.
func (a *App) lineCounts(added, removed int, size float32) {
	if added == 0 && removed == 0 {
		return
	}
	ui.Row().Style(style.Gap(5), style.NoShrink(true)).Children(func() {
		if added > 0 {
			ui.Text("+"+itoa(added)).Style(style.FontSize(size), style.FontFeatures("tnum"), style.TextColor(func() style.Color {
				plus, _, _ := a.diffColors(paletteFor())
				return plus
			}), style.SingleLine(true))
		}
		if removed > 0 {
			ui.Text("−"+itoa(removed)).Style(style.FontSize(size), style.FontFeatures("tnum"), style.TextColor(func() style.Color {
				_, minus, _ := a.diffColors(paletteFor())
				return minus
			}), style.SingleLine(true))
		}
	})
}

func (a *App) lineCountsFunc(counts func() (int, int), size float32) {
	ui.Show(func() bool {
		add, rem := counts()
		return add > 0 || rem > 0
	}, func() {
		ui.Row().Style(style.Gap(5), style.NoShrink(true)).Children(func() {
			ui.Show(func() bool {
				add, _ := counts()
				return add > 0
			}, func() {
				ui.Text(func() string {
					add, _ := counts()
					return "+" + itoa(add)
				}).Style(style.FontSize(size), style.FontFeatures("tnum"), style.TextColor(func() style.Color {
					plus, _, _ := a.diffColors(paletteFor())
					return plus
				}), style.SingleLine(true))
			})
			ui.Show(func() bool {
				_, rem := counts()
				return rem > 0
			}, func() {
				ui.Text(func() string {
					_, rem := counts()
					return "−" + itoa(rem)
				}).Style(style.FontSize(size), style.FontFeatures("tnum"), style.TextColor(func() style.Color {
					_, minus, _ := a.diffColors(paletteFor())
					return minus
				}), style.SingleLine(true))
			})
		})
	})
}

// diffColors are the colors of lines added, removed and modified: the
// terminals' green, red and yellow, so that a diff reads as one printed in
// the pane beside it.
func (a *App) diffColors(pal *palette) (added, removed, modified style.Color) {
	light, dark := a.termThemes()
	t := light
	if pal.dark {
		t = dark
	}
	return t.Palette[2], t.Palette[1], t.Palette[3]
}

// codeThemes are the code editors' colors, the diff colors among them:
// card on the card's color, for the viewer, which sits on no card of its
// own; clear with Transparent=true, for an Editor Pane, whose card's
// color fades as the pane dims, as a terminal's does.
type codeThemes struct {
	card, clear *editor.Theme
}

// newCodeThemes are base's colors on the palette's, with the diff colors.
func newCodeThemes(base *editor.Theme, pal *palette, added, removed, modified style.Color) codeThemes {
	card := *base
	card.Background, card.Text = pal.card, pal.text
	card.Added, card.Deleted, card.Modified = added, removed, modified
	bare := card
	bare.Transparent = true
	return codeThemes{card: &card, clear: &bare}
}

// codeThemes are the window's code editors' colors (codeThemes).
func (a *App) codeThemes(pal *palette) codeThemes {
	c := ui.Current()
	added, removed, modified := a.diffColors(pal)
	key := fmt.Sprint(pal.dark, added, removed, modified)
	if a.side.themes.card == nil || a.side.themeKey != key {
		a.side.themes = newCodeThemes(editor.DefaultTheme(ui.Untrack(c.Theme)), pal, added, removed, modified)
		a.side.themeKey = key
	}
	return a.side.themes
}

// sideMessage says why the view shows nothing.
func (a *App) sideMessage(title, detail string) {
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6), style.Padding(24)).Children(func() {
		ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(cText), style.TextAlign(style.Center))
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.MaxWidth(300), style.TextAlign(style.Center), style.LineHeight(1.4))
		}
	})
}

// --- a file's diff ---

// fetchFile asks kerod for a file's text in the base and now; known is
// the hash of the text shown, which kerod then sends again only when it
// changed.
func (a *App) fetchFile(sf *sideFile, known string) {
	cl := a.hostOf(sf.pane).cl
	if cl == nil {
		return
	}
	sf.busy = true
	params := proto.GitParams{Pane: sf.pane, Base: sf.base, Path: sf.f.Path, OldPath: sf.f.OldPath, Known: known}
	go func() {
		var t proto.GitText
		err := cl.Call("git.file", params, &t)
		a.update(func() {
			sf.busy = false
			if err != nil {
				sf.err = err.Error()
				return
			}
			sf.err = ""
			if !t.Same {
				a.showText(sf, t)
			}
		})
	}()
}

// showText puts a file's text in its diff: anew for its first, else as
// edits, so that the diff keeps where it was scrolled; the new side not
// while the user has edits of it to write.
func (a *App) showText(sf *sideFile, t proto.GitText) {
	if sf.d != nil && !sf.patch && (sf.d.New.Modified() || sf.edits.saving) {
		// The user has edits of their own in this text: they stay as
		// they are, and the file is as it was read, whether it grew too
		// big to show or is no text at all. The hash stays as it was
		// too, so that saving asks before it writes over a file that
		// has changed.
		if !t.Binary && !t.Large {
			replaceText(sf.d.Old, t.Old)
		}
		return
	}
	sf.text = proto.GitText{Binary: t.Binary, Large: t.Large}
	sf.hash = t.Hash
	switch {
	case t.Binary || t.Large && t.Patch == "":
		sf.d, sf.patch = nil, false
	case t.Large:
		sf.d, sf.patch = &editor.DiffState{}, true
		if files, err := editor.ParsePatch(t.Patch); err == nil && len(files) > 0 {
			sf.d.SetPatch(files[0])
		}
	case sf.d == nil || sf.patch:
		lang := editor.LanguageFor(path.Base(sf.f.Path))
		old, now := editor.NewBuffer(t.Old), editor.NewBuffer(t.New)
		old.SetLanguage(lang)
		now.SetLanguage(lang)
		now.OnEdit(func(_, _ editor.Snapshot, _ []editor.Change) {
			a.syncSide()
		})
		sf.d, sf.patch = &editor.DiffState{Old: old, New: now}, false
		h := a.hostOf(sf.pane)
		a.restoreEdit(sideChanges, h, sf.scope, h.joinPath(sf.root, sf.f.Path), now, &sf.hash)
	default:
		replaceText(sf.d.Old, t.Old)
		replaceText(sf.d.New, t.New)
		sf.d.New.MarkSaved()
	}
	a.syncSide()
}

// replaceText makes a buffer's text text by one edit of what differs
// between them, on whole characters.
func replaceText(b *editor.Buffer, text string) {
	// A buffer keeps its lines' \r\n as \n.
	text = strings.ReplaceAll(text, "\r\n", "\n")
	cur := b.String()
	if cur == text {
		return
	}
	p := 0
	for p < len(cur) && p < len(text) && cur[p] == text[p] {
		p++
	}
	for p > 0 && p < len(cur) && !utf8.RuneStart(cur[p]) {
		p--
	}
	q := 0
	for q < len(cur)-p && q < len(text)-p && cur[len(cur)-1-q] == text[len(text)-1-q] {
		q++
	}
	for q > 0 && !utf8.RuneStart(cur[len(cur)-q]) {
		q--
	}
	b.Edit(editor.Edit{Start: p, End: len(cur) - q, Text: text[p : len(text)-q]})
}

// diffSplit tells whether diffs show side by side in a viewer this wide.
func (a *App) diffSplit(width float32) bool {
	switch a.set.DiffLayout {
	case "split":
		return true
	case "unified":
		return false
	}
	return width >= splitWidth
}

// diffOptions sets a file's diff's looks and actions: its new side edits
// (edits.go), and in a turn, while no agent of the session works, Revert
// and Keep show on each change, as the user reviews what the agent did.
func (a *App) diffOptions(pal *palette, s *proto.Session, sf *sideFile, width float32) {
	d := sf.d
	d.FitContent = true
	d.Wrap = a.set.WrapLines
	d.Font = editor.Font{Family: a.termFamily(), Size: max(a.set.FontSize-1, 10)}
	d.Theme = a.codeThemes(pal).card
	d.Layout = editor.DiffUnified
	if a.diffSplit(width) {
		d.Layout = editor.DiffSplit
	}
	working := sessionWorking(s)
	// The new side, the file now, edits.
	d.Editable = !sf.patch && !sf.writing && sf.f.Status != "deleted"
	d.RenderSeparator = func(sep ui.Element, s *editor.DiffSeparator) { a.separator(sep, s) }
	d.HunkActions = sf.base == git.BaseTurn && !sf.patch && !working && !sf.writing
	d.RenderHunkActions = func(bar ui.Element, h *editor.DiffHunkActions) {
		floating(bar.Style(style.Gap(2), style.Padding(3), style.Radius(8), style.Background(cPopover), style.Align(style.Center)))
		bar.Children(func() {
			hunkButton("revert", revertIcon, locales.ChangesRevert(), locales.ChangesRevertTip(), func() {
				h.Revert()
				a.writeBack(sf)
			})
			hunkButton("keep", checkIcon, locales.ChangesKeep(), locales.ChangesKeepTip(), func() {
				h.Keep()
			})
		})
	}
}

// separator is a diff's unchanged lines collapsed between its changes:
// chevrons that show more of them, up or down, and "N unmodified lines",
// which shows them all, on the diff's own background, with no bar; or a
// patch's hunk's header. Shift shows them all from any of them.
func (a *App) separator(sep ui.Element, s *editor.DiffSeparator) {
	c := ui.Current()
	sep.Children(func() {
		// Its chevron under the file's header's: the header's starts 12 in,
		// 10 wide, and the button's icon, 11 wide, sits in 24.
		ui.Row().Style(style.Grow(1), style.AlignSelf(style.Stretch), style.Align(style.Center), style.Gap(2), style.Padding(0, 12, 0, 5)).Children(func() {
			if s.Lines == 0 {
				ui.Text(s.Header).Style(style.Font(s.Font().Family), style.FontSize(s.Font().Size-1), style.TextColor(cTextFaint), style.SingleLine(true), style.Shrink(1), style.Padding(0, 7))
				return
			}
			expand := func(fn func()) func() {
				return func() {
					if c.Modifiers()&ui.Shift != 0 {
						s.ExpandAll()
						return
					}
					fn()
				}
			}
			chevron := func(key string, svg *ui.SVG, label string, fn func()) {
				b := ui.ButtonBase().Key(key).Style(
					style.Width(24),
					style.Height(24),
					style.Radius(6),
					style.Align(style.Center),
					style.Justify(style.Center),
					palAttr(func(pal *palette) style.Attr {
						return style.Of(
							style.TextColor(pal.textMuted),
							style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
							style.Pressed(style.Background(pal.rowHover), style.TextColor(pal.text)),
						)
					}),
				).Label(label).Tooltip(label)
				b.Children(func() { ui.Icon(svg).Style(style.Width(11), style.Height(11)) })
				b.OnClick(expand(fn))
			}
			switch {
			case s.First:
				chevron("up", chevronUpIcon, locales.ChangesExpandUp(), s.ExpandUp)
			case s.Last:
				chevron("down", chevronDownIcon, locales.ChangesExpandDown(), s.ExpandDown)
			case s.Lines <= s.Step:
				chevron("all", chevronIcon, locales.ChangesExpandAll(), s.ExpandAll)
			default:
				chevron("down", chevronDownIcon, locales.ChangesExpandDown(), s.ExpandDown)
				chevron("up", chevronUpIcon, locales.ChangesExpandUp(), s.ExpandUp)
			}
			label := locales.ChangesUnmodified(s.Lines)
			b := ui.ButtonBase().Key("lines").Style(
				style.Height(24),
				style.Padding(0, 4),
				style.Radius(6),
				style.Align(style.Center),
				palAttr(func(pal *palette) style.Attr {
					return style.Of(
						style.TextColor(pal.textFaint),
						style.Hover(style.TextColor(pal.textMuted)),
					)
				}),
			).Label(label).Tooltip(locales.ChangesExpandAll())
			b.Children(func() {
				ui.Text(label).Style(style.FontSize(12), style.SingleLine(true))
			})
			b.OnClick(func() {
				s.ExpandAll()
			})
		})
	})
}

// hunkButton is a small button of a change's actions, an icon and a
// label.
func hunkButton(key string, svg *ui.SVG, label, tip string, onClick func()) {
	b := ui.ButtonBase().Key(key).Style(
		style.Height(24),
		style.Padding(0, 8),
		style.Gap(5),
		style.Radius(6),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.TextColor(pal.textMuted),
				style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
				style.Pressed(style.Background(pal.rowHover), style.TextColor(pal.text)),
			)
		}),
	).Label(label).Tooltip(tip)
	b.Children(func() {
		ui.Icon(svg).Style(style.Width(13), style.Height(13))
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true))
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
}

// writeBack writes a file's diff's new text, which a change reverted
// changed, to the file, through kerod, which writes it only as the file
// was shown: one changed meanwhile is shown anew instead.
func (a *App) writeBack(sf *sideFile) {
	cl := a.hostOf(sf.pane).cl
	if cl == nil {
		return
	}
	text, v := bufferText(sf.d.New), sf.d.New.Version()
	sf.writing, sf.edits.saving = true, true
	go func() {
		var hash string
		err := cl.Call("git.revert", proto.GitWriteParams{Pane: sf.pane, Base: sf.base, Path: sf.f.Path, OldPath: sf.f.OldPath, Hash: sf.hash, Text: text}, &hash)
		a.update(func() {
			sf.writing, sf.edits.saving = false, false
			if err != nil {
				a.toast(locales.ChangesRevertFailed(err.Error()))
				sf.d.New.MarkSaved()
				a.fetchFile(sf, "")
				return
			}
			sf.hash = hash
			if sf.d.New.Version() == v {
				sf.d.New.MarkSaved()
			}
		})
	}()
}
