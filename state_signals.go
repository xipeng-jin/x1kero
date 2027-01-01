package main

import (
	"maps"
	"reflect"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/proto"
	"kero/internal/settings"
)

func (p prefs) clone() prefs {
	out := p
	out.Collapsed = maps.Clone(p.Collapsed)
	out.Expanded = maps.Clone(p.Expanded)
	return out
}

func (p prefs) Equal(o prefs) bool {
	return p.Selected == o.Selected &&
		p.SidebarWidth == o.SidebarWidth &&
		p.SidebarHidden == o.SidebarHidden &&
		p.FontSize == o.FontSize &&
		p.Side == o.Side &&
		p.SideTab == o.SideTab &&
		p.RightWidth == o.RightWidth &&
		p.SideWidth == o.SideWidth &&
		p.EndedOpen == o.EndedOpen &&
		p.ArchivedOpen == o.ArchivedOpen &&
		p.QuickSession == o.QuickSession &&
		maps.Equal(p.Collapsed, o.Collapsed) &&
		maps.Equal(p.Expanded, o.Expanded)
}

type settingsSnap struct {
	settings.Settings
}

func (s settingsSnap) Equal(o settingsSnap) bool {
	return reflect.DeepEqual(s.Settings, o.Settings)
}

type layoutDragSnap struct {
	session, split string
	ratio          float64
	seq            uint64
}

func (a *App) prefsSt() *ui.Store[prefs] {
	if a.prefsStore == nil {
		a.prefsStore = ui.NewStore(a.prefs.clone())
	}
	return a.prefsStore
}

func (a *App) syncPrefs() {
	a.prefsSt().Update(func(p *prefs) {
		*p = a.prefs.clone()
	})
}

func (a *App) setSt() *ui.Store[settingsSnap] {
	if a.setStore == nil {
		a.setStore = ui.NewStore(settingsSnap{Settings: a.set.Clone()})
	}
	return a.setStore
}

func (a *App) syncSettingsStore() {
	a.syncLooks()
	a.setSt().Update(func(s *settingsSnap) {
		s.Settings = a.set.Clone()
	})
}

func (a *App) layoutDragSignal() *ui.Signal[layoutDragSnap] {
	if a.layoutDragSig == nil {
		a.layoutDragSig = ui.NewSignal(layoutDragSnap{})
	}
	return a.layoutDragSig
}

func (a *App) syncLayoutDrag() {
	sig := a.layoutDragSignal()
	prev := sig.Peek()
	sig.Set(layoutDragSnap{
		session: a.layoutDrag.session,
		split:   a.layoutDrag.split,
		ratio:   a.layoutDrag.ratio,
		seq:     prev.seq + 1,
	})
}

func (a *App) pressHandleSignal() *ui.Signal[string] {
	if a.pressHandleSig == nil {
		a.pressHandleSig = ui.NewSignal(a.pressHandle)
	}
	return a.pressHandleSig
}

// bindSignal creates a *ui.Signal[T] synchronized one-way from reactive read
// (for MyGo base widgets like SwitchBase, SelectBase, SegmentedBase).
func bindSignal[T comparable](read func() T) *ui.Signal[T] {
	sig := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(v, _ T) {
		sig.Set(v)
	})
	return sig
}

// previewViewState is the comparable snapshot of Settings › Terminal's sample
// terminal for reactive rendering without a revision counter.
type previewViewState struct {
	term *terminal.Terminal
	err  error
	text string
}

func (s *settingsState) pageSignal() *ui.Signal[string] {
	if s.pageSig == nil {
		s.pageSig = ui.NewSignal(s.page)
	}
	return s.pageSig
}

func (s *settingsState) recordingSignal() *ui.Signal[string] {
	if s.recordingSig == nil {
		s.recordingSig = ui.NewSignal(s.recording)
	}
	return s.recordingSig
}

func (s *settingsState) filterSignal() *ui.Signal[string] {
	if s.filterSig == nil {
		s.filterSig = ui.NewSignal(s.filter)
	}
	return s.filterSig
}

func (s *settingsState) querySignal() *ui.Signal[string] {
	if s.querySig == nil {
		s.querySig = ui.NewSignal(s.query)
	}
	return s.querySig
}

func (s *settingsState) foundSignal() *ui.Signal[map[string][]string] {
	if s.foundSig == nil {
		s.foundSig = ui.NewSignalFunc[map[string][]string](nil, func(a, b map[string][]string) bool {
			if (a == nil) != (b == nil) || len(a) != len(b) {
				return false
			}
			for k, av := range a {
				bv, ok := b[k]
				if !ok || !slices.Equal(av, bv) {
					return false
				}
			}
			return true
		})
	}
	return s.foundSig
}

func (s *settingsState) searchHitsSignal() *ui.Signal[map[string]bool] {
	if s.searchHitsSig == nil {
		s.searchHitsSig = ui.NewSignalFunc(s.searchHits, func(a, b map[string]bool) bool {
			return (a == nil) == (b == nil) && maps.Equal(a, b)
		})
	}
	return s.searchHitsSig
}

func (s *settingsState) searchRevealSignal() *ui.Signal[string] {
	if s.searchRevealSig == nil {
		s.searchRevealSig = ui.NewSignal(s.searchReveal)
	}
	return s.searchRevealSig
}

func (s *settingsState) loginOpenSignal() *ui.Signal[bool] {
	if s.loginOpenSig == nil {
		s.loginOpenSig = ui.NewSignal(s.loginOpen)
	}
	return s.loginOpenSig
}

func (s *settingsState) updatesSignal() *ui.Signal[updatePrefs] {
	if s.updatesSig == nil {
		s.updatesSig = ui.NewSignal(s.updates)
	}
	return s.updatesSig
}

func (s *settingsState) cliPathSignal() *ui.Signal[string] {
	if s.cliPathSig == nil {
		s.cliPathSig = ui.NewSignal(s.cliPath)
	}
	return s.cliPathSig
}

func (s *settingsState) serviceSignal() *ui.Signal[string] {
	if s.serviceSig == nil {
		s.serviceSig = ui.NewSignal(s.service)
	}
	return s.serviceSig
}

func (s *settingsState) noticeSignal() *ui.Signal[string] {
	if s.noticeSig == nil {
		s.noticeSig = ui.NewSignal(s.notice)
	}
	return s.noticeSig
}

func (s *settingsState) toastSignal() *ui.Signal[string] {
	if s.toastSig == nil {
		s.toastSig = ui.NewSignal(s.toast)
	}
	return s.toastSig
}

func (s *settingsState) problemsSignal() *ui.Signal[[]string] {
	if s.problemsSig == nil {
		s.problemsSig = ui.NewSignalFunc(slices.Clone(s.problems), slices.Equal)
	}
	return s.problemsSig
}

func (s *settingsState) envDraftSignal() *ui.Signal[string] {
	if s.envDraftSig == nil {
		s.envDraftSig = ui.NewSignal(s.envDraft)
	}
	return s.envDraftSig
}

func (s *settingsState) hostDraftSignal() *ui.Signal[hostDraft] {
	if s.hostDraftSig == nil {
		s.hostDraftSig = ui.NewSignal(s.host)
	}
	return s.hostDraftSig
}

func (s *settingsState) hostEditSignal() *ui.Signal[hostDraft] {
	if s.hostEditSig == nil {
		s.hostEditSig = ui.NewSignal(s.hostEdit)
	}
	return s.hostEditSig
}

func (s *settingsState) tailnetSignal() *ui.Signal[tailnetLook] {
	if s.tailnetSig == nil {
		s.tailnetSig = ui.NewSignalFunc(s.tailnet, func(a, b tailnetLook) bool {
			return a.self.DNSName == b.self.DNSName && (a.err == nil) == (b.err == nil) && a.looking == b.looking
		})
	}
	return s.tailnetSig
}

func (s *settingsState) previewSignal() *ui.Signal[previewViewState] {
	if s.previewSig == nil {
		s.previewSig = ui.NewSignal(previewViewState{term: s.preview, err: s.previewError, text: s.previewText})
	}
	return s.previewSig
}

func (a *App) syncSettingsState() {
	a.syncSettingsStore()
	ss := &a.ss
	ss.pageSignal().Set(ss.page)
	ss.recordingSignal().Set(ss.recording)
	ss.filterSignal().Set(ss.filter)
	ss.querySignal().Set(ss.query)
	ss.loginOpenSignal().Set(ss.loginOpen)
	ss.updatesSignal().Set(ss.updates)
	ss.cliPathSignal().Set(ss.cliPath)
	ss.serviceSignal().Set(ss.service)
	ss.noticeSignal().Set(ss.notice)
	ss.toastSignal().Set(ss.toast)
	ss.problemsSignal().Set(slices.Clone(ss.problems))
	ss.envDraftSignal().Set(ss.envDraft)
	ss.hostDraftSignal().Set(ss.host)
	ss.hostEditSignal().Set(ss.hostEdit)
	ss.tailnetSignal().Set(ss.tailnet)
	ss.previewSignal().Set(previewViewState{term: ss.preview, err: ss.previewError, text: ss.previewText})
	if ss.confirmSig != nil {
		ss.confirmSig.Set(ss.confirm)
	}
}

// --- Daemon state (ui.Store[proto.State] + ui.Reconcile) & domain signals ---

func cloneLayout(l *proto.Layout) *proto.Layout {
	if l == nil {
		return nil
	}
	c := *l
	c.A = cloneLayout(l.A)
	c.B = cloneLayout(l.B)
	return &c
}

func clonePane(p proto.Pane) proto.Pane {
	if p.Command != nil {
		p.Command = slices.Clone(p.Command)
	}
	if p.Records != nil {
		p.Records = slices.Clone(p.Records)
	}
	if p.CommandExit != nil {
		v := *p.CommandExit
		p.CommandExit = &v
	}
	if p.AgentSession != nil {
		v := *p.AgentSession
		p.AgentSession = &v
	}
	if p.Git != nil {
		v := *p.Git
		p.Git = &v
	}
	if p.Turn != nil {
		v := *p.Turn
		p.Turn = &v
	}
	return p
}

func cloneSession(s proto.Session) proto.Session {
	s.Pane = clonePane(s.Pane)
	if s.Panes != nil {
		panes := make([]proto.Pane, len(s.Panes))
		for i, p := range s.Panes {
			panes[i] = clonePane(p)
		}
		s.Panes = panes
	}
	s.Layout = cloneLayout(s.Layout)
	return s
}

func cloneProtoState(st proto.State) proto.State {
	out := st
	if st.Projects != nil {
		out.Projects = slices.Clone(st.Projects)
	}
	if st.Sessions != nil {
		out.Sessions = make([]proto.Session, len(st.Sessions))
		for i, s := range st.Sessions {
			out.Sessions[i] = cloneSession(s)
		}
	}
	return out
}

func reconcileProtoState(dst *proto.State, src proto.State) {
	dst.Viewed = src.Viewed
	dst.Started = src.Started
	dst.Conversations = src.Conversations
	ui.Reconcile(&dst.Projects, src.Projects, func(p proto.Project) string { return p.ID })
	// Keep each existing session's Panes slice reconciled by pane ID as well.
	prevPanes := make(map[string][]proto.Pane, len(dst.Sessions))
	for _, s := range dst.Sessions {
		prevPanes[s.ID] = s.Panes
	}
	ui.Reconcile(&dst.Sessions, src.Sessions, func(s proto.Session) string { return s.ID })
	for i := range dst.Sessions {
		s := &dst.Sessions[i]
		if old, ok := prevPanes[s.ID]; ok {
			fresh := s.Panes
			s.Panes = old
			ui.Reconcile(&s.Panes, fresh, func(p proto.Pane) string { return p.ID })
		}
	}
}

func (a *App) stateSt() *ui.Store[proto.State] {
	if a.stateStore == nil {
		a.stateStore = ui.NewStore(cloneProtoState(a.st))
	}
	return a.stateStore
}

func (a *App) loadedSignal() *ui.Signal[bool] {
	if a.loadedSig == nil {
		a.loadedSig = ui.NewSignal(a.loaded)
	}
	return a.loadedSig
}

func (a *App) selectedSignal() *ui.Signal[string] {
	if a.selectedSig == nil {
		a.selectedSig = ui.NewSignal(a.selected)
	}
	return a.selectedSig
}

func (a *App) renamingSignal() *ui.Signal[string] {
	if a.renamingSig == nil {
		a.renamingSig = ui.NewSignal(a.renaming)
	}
	return a.renamingSig
}

func (a *App) renamingProjectSignal() *ui.Signal[string] {
	if a.renamingProjectSig == nil {
		a.renamingProjectSig = ui.NewSignal(a.renamingProject)
	}
	return a.renamingProjectSig
}

func (a *App) endedAllSignal() *ui.Signal[bool] {
	if a.endedAllSig == nil {
		a.endedAllSig = ui.NewSignal(a.endedAll)
	}
	return a.endedAllSig
}

func (a *App) focusSignal() *ui.Signal[map[string]string] {
	if a.focusSig == nil {
		a.focusSig = ui.NewSignalFunc(maps.Clone(a.focus), maps.Equal)
	}
	return a.focusSig
}

func (a *App) keyPaneSignal() *ui.Signal[string] {
	if a.keyPaneSig == nil {
		a.keyPaneSig = ui.NewSignal(a.keyPane)
	}
	return a.keyPaneSig
}

type hostStatusSnap struct {
	name      string
	addr      string
	conn      connState
	err       string
	errKind   error
	daemonApp string
	daemonFP  string
	info      proto.HostInfo
	loaded    bool
	busy      string
	convGen   uint64
	convCount int
	rc        bool
	hasClient bool
}

func (h *host) statusSnap() hostStatusSnap {
	return hostStatusSnap{
		name:      h.name,
		addr:      h.addr.String(),
		conn:      h.conn,
		err:       h.err,
		errKind:   h.errKind,
		daemonApp: h.daemonApp,
		daemonFP:  h.daemonFP,
		info:      h.info,
		loaded:    h.loaded,
		busy:      h.busy,
		convGen:   h.convGen,
		convCount: len(h.convs),
		rc:        h.cfg.RemoteControl,
		hasClient: h.cl != nil,
	}
}

func (h *host) statusSignal() *ui.Signal[hostStatusSnap] {
	if h.statusSig == nil {
		h.statusSig = ui.NewSignal(h.statusSnap())
	}
	return h.statusSig
}

func (a *App) hostsSignal() *ui.Signal[[]*host] {
	if a.hostsSig == nil {
		a.hostsSig = ui.NewSignalFunc(slices.Clone(a.hosts), slices.Equal)
	}
	return a.hostsSig
}

type termSnap struct {
	term *terminal.Terminal
	err  string
}

func (a *App) termsSignal() *ui.Signal[map[string]termSnap] {
	if a.termsSig == nil {
		a.termsSig = ui.NewSignalFunc(a.snapshotTerms(), maps.Equal)
	}
	return a.termsSig
}

func (a *App) snapshotTerms() map[string]termSnap {
	m := make(map[string]termSnap, len(a.terms))
	for id, e := range a.terms {
		if e != nil {
			m[id] = termSnap{term: e.term, err: e.err}
		}
	}
	return m
}

type webSnap struct {
	url          string
	title        string
	address      string
	err          string
	iconURL      string
	view         *mygo.WebView
	favicon      ui.ImageSource
	loading      bool
	back, fwd    bool
	staged       bool
	focusAddress bool
}

func (e *webEntry) stateSignal() *ui.Signal[webSnap] {
	if e.stateSig == nil {
		e.stateSig = ui.NewSignal(webSnap{
			url:          e.url,
			title:        e.title,
			address:      e.address,
			err:          e.err,
			iconURL:      e.iconURL,
			view:         e.view,
			loading:      e.loading,
			back:         e.back,
			fwd:          e.fwd,
			staged:       e.staged,
			focusAddress: e.focusAddress,
		})
	}
	return e.stateSig
}

func (a *App) stagedWebsSignal() *ui.Signal[[]string] {
	if a.stagedWebsSig == nil {
		a.stagedWebsSig = ui.NewSignalFunc(a.snapshotStagedWebs(), slices.Equal)
	}
	return a.stagedWebsSig
}

func (a *App) snapshotStagedWebs() []string {
	var ids []string
	for id, e := range a.webs {
		if e != nil && e.staged && e.view != nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

type editorSnap struct {
	st     *editor.State
	path   string
	gone   bool
	large  bool
	binary bool
	dirty  bool
	err    string
}

func (a *App) editorsSignal() *ui.Signal[map[string]editorSnap] {
	if a.editorsSig == nil {
		a.editorsSig = ui.NewSignalFunc(a.snapshotEditors(), maps.Equal)
	}
	return a.editorsSig
}

func (a *App) snapshotEditors() map[string]editorSnap {
	m := make(map[string]editorSnap, len(a.editors))
	for id, ep := range a.editors {
		if ep == nil {
			continue
		}
		fv := ep.file
		m[id] = editorSnap{
			st:     fv.st,
			path:   fv.path,
			gone:   fv.gone,
			large:  fv.large,
			binary: fv.binary,
			dirty:  a.editorTarget(ep).dirty(),
			err:    fv.err,
		}
	}
	return m
}

func (a *App) syncWebs() {
	for _, e := range a.webs {
		if e == nil {
			continue
		}
		e.stateSignal().Set(webSnap{
			url:          e.url,
			title:        e.title,
			address:      e.address,
			err:          e.err,
			iconURL:      e.iconURL,
			view:         e.view,
			favicon:      a.favicon(e),
			loading:      e.loading,
			back:         e.back,
			fwd:          e.fwd,
			staged:       e.staged,
			focusAddress: e.focusAddress,
		})
	}
	a.stagedWebsSignal().Set(a.snapshotStagedWebs())
}

// syncState reconciles daemon state into stateStore (by ID via ui.Reconcile)
// and publishes changed domain signals with value-equality deduplication.
func (a *App) syncState() {
	a.stateSt().Update(func(dst *proto.State) {
		reconcileProtoState(dst, cloneProtoState(a.st))
	})
	a.loadedSignal().Set(a.loaded)
	a.selectedSignal().Set(a.selected)
	a.renamingSignal().Set(a.renaming)
	a.renamingProjectSignal().Set(a.renamingProject)
	a.endedAllSignal().Set(a.endedAll)
	a.focusSignal().Set(maps.Clone(a.focus))
	a.keyPaneSignal().Set(a.keyPane)
	a.hostsSignal().Set(slices.Clone(a.hosts))
	for _, h := range a.hosts {
		if h != nil {
			h.statusSignal().Set(h.statusSnap())
		}
	}
	a.termsSignal().Set(a.snapshotTerms())
	a.syncWebs()
	a.editorsSignal().Set(a.snapshotEditors())
}

// --- Right Sidebar & Diff Viewer domain signals ---

type changesListSnap struct {
	base     string
	scope    string
	stamp    string
	busy     bool
	err      string
	res      *proto.GitChanges
	shown    string
	switched int64
	listsLen int
}

type sideFileSnap struct {
	scope   string
	d       *editor.DiffState
	writing bool
	dirty   bool
	large   bool
	binary  bool
	err     string
}

type fileDirSnap struct {
	err    string
	busy   bool
	stamp  string
	gen    int
	count  int
	first  string
	last   string
	loaded bool
}

func (s *sideState) crowdedSignal() *ui.Signal[bool] {
	if s.crowdedSig == nil {
		s.crowdedSig = ui.NewSignal(s.crowded)
	}
	return s.crowdedSig
}

func (s *sideState) forcedSignal() *ui.Signal[bool] {
	if s.forcedSig == nil {
		s.forcedSig = ui.NewSignal(s.forced)
	}
	return s.forcedSig
}

func (s *sideState) viewsSignal() *ui.Signal[map[string]bool] {
	if s.viewsSig == nil {
		s.viewsSig = ui.NewSignalFunc(s.snapshotViews(), maps.Equal)
	}
	return s.viewsSig
}

func (s *sideState) snapshotViews() map[string]bool {
	m := make(map[string]bool, len(s.views))
	for sid, v := range s.views {
		if v != nil && v.open {
			m[sid] = true
		}
	}
	return m
}

func (ch *changesState) baseSignal() *ui.Signal[string] {
	if ch.baseSig == nil {
		ch.baseSig = ui.NewSignal(ch.base)
	}
	return ch.baseSig
}

func (ch *changesState) listSignal() *ui.Signal[changesListSnap] {
	if ch.listSig == nil {
		ch.listSig = ui.NewSignal(ch.snapshotList())
	}
	return ch.listSig
}

func (ch *changesState) snapshotList() changesListSnap {
	return changesListSnap{
		base:     ch.base,
		scope:    ch.scope,
		stamp:    ch.stamp,
		busy:     ch.busy,
		err:      ch.err,
		res:      ch.res,
		shown:    ch.shown,
		switched: ch.switched.UnixNano(),
		listsLen: len(ch.lists),
	}
}

func (ch *changesState) collapsedSignal() *ui.Signal[map[string]bool] {
	if ch.collapsedSig == nil {
		ch.collapsedSig = ui.NewSignalFunc(maps.Clone(ch.collapsed), maps.Equal)
	}
	return ch.collapsedSig
}

func (ch *changesState) treeClosedSignal() *ui.Signal[map[string]bool] {
	if ch.treeClosedSig == nil {
		ch.treeClosedSig = ui.NewSignalFunc(maps.Clone(ch.treeClosed), maps.Equal)
	}
	return ch.treeClosedSig
}

func (ch *changesState) scrollSignal() *ui.Signal[uint64] {
	if ch.scrollSig == nil {
		ch.scrollSig = ui.NewSignal[uint64](0)
	}
	return ch.scrollSig
}

func (ch *changesState) pollSignal() *ui.Signal[int64] {
	if ch.pollSig == nil {
		ch.pollSig = ui.NewSignal[int64](0)
	}
	return ch.pollSig
}

func (a *App) sideFilesSignal() *ui.Signal[map[string]sideFileSnap] {
	ch := &a.side.changes
	if ch.filesSig == nil {
		ch.filesSig = ui.NewSignalFunc(a.snapshotSideFiles(), maps.Equal)
	}
	return ch.filesSig
}

func (a *App) snapshotSideFiles() map[string]sideFileSnap {
	ch := &a.side.changes
	m := make(map[string]sideFileSnap, len(ch.files))
	for k, sf := range ch.files {
		if sf == nil {
			continue
		}
		m[k] = sideFileSnap{
			scope:   sf.scope,
			d:       sf.d,
			writing: sf.writing,
			dirty:   a.diffTarget(sf).dirty(),
			large:   sf.text.Large,
			binary:  sf.text.Binary,
			err:     sf.err,
		}
	}
	return m
}

func (fs *filesState) dirsSignal() *ui.Signal[map[string]fileDirSnap] {
	if fs.dirsSig == nil {
		fs.dirsSig = ui.NewSignalFunc(fs.snapshotDirs(), maps.Equal)
	}
	return fs.dirsSig
}

func (fs *filesState) snapshotDirs() map[string]fileDirSnap {
	m := make(map[string]fileDirSnap, len(fs.dirs))
	for k, d := range fs.dirs {
		if d == nil {
			continue
		}
		var first, last string
		if n := len(d.entries); n > 0 {
			first, last = d.entries[0].Name, d.entries[n-1].Name
		}
		m[k] = fileDirSnap{
			err:    d.err,
			busy:   d.busy,
			stamp:  d.stamp,
			gen:    d.gen,
			count:  len(d.entries),
			first:  first,
			last:   last,
			loaded: d.entries != nil,
		}
	}
	return m
}

func (fs *filesState) openSignal() *ui.Signal[map[string]bool] {
	if fs.openSig == nil {
		fs.openSig = ui.NewSignalFunc(maps.Clone(fs.open), maps.Equal)
	}
	return fs.openSig
}

func (fs *filesState) editSignal() *ui.Signal[*nameEdit] {
	if fs.editSig == nil {
		fs.editSig = ui.NewSignal(fs.edit)
	}
	return fs.editSig
}

func (fs *filesState) pollSignal() *ui.Signal[int64] {
	if fs.pollSig == nil {
		fs.pollSig = ui.NewSignal[int64](0)
	}
	return fs.pollSig
}

func (a *App) syncSide() {
	s := &a.side
	s.crowdedSignal().Set(s.crowded)
	s.forcedSignal().Set(s.forced)
	s.viewsSignal().Set(s.snapshotViews())
	ch := &s.changes
	ch.baseSignal().Set(ch.base)
	ch.listSignal().Set(ch.snapshotList())
	ch.collapsedSignal().Set(maps.Clone(ch.collapsed))
	ch.treeClosedSignal().Set(maps.Clone(ch.treeClosed))
	a.sideFilesSignal().Set(a.snapshotSideFiles())
	fs := &s.files
	fs.dirsSignal().Set(fs.snapshotDirs())
	fs.openSignal().Set(maps.Clone(fs.open))
	fs.editSignal().Set(fs.edit)
	a.editorsSignal().Set(a.snapshotEditors())
}

// syncModel reconciles every reactive store and domain signal with App's
// current state; equality checks ensure unchanged domains wake nothing.
func (a *App) syncModel() {
	a.syncState()
	a.syncPrefs()
	a.syncSide()
	a.syncSettingsState()
	a.syncQuickView()
	a.syncPeek()
	a.syncPalette()
	a.syncPicker()
	a.find.sync()
	a.confirmSignal().Set(a.confirm)
	a.wtAskSignal().Set(a.wtAsk)
	if a.pendingToast != "" {
		a.toastSignal().Set(a.pendingToast)
	}
}
