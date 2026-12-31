package main

import (
	"maps"
	"reflect"
	"slices"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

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
