package main

import (
	"maps"
	"reflect"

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
