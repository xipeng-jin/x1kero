package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// worktreeAsk asks the name of the branch a new session checks out in a
// worktree of its own (plans/git.md, Phase 3), to start it on a host
// with p.
type worktreeAsk struct {
	open   bool
	branch string
	host   *host
	p      proto.CreateParams
}

// newWorktreeSession asks a branch's name for a session in a worktree of
// its own, of the repository of the session the user is in, else of its
// host's first project.
func (a *App) newWorktreeSession() {
	h := a.selectedHost()
	if h.cl == nil {
		a.toast(locales.HostNotConnected(h.label()))
		return
	}
	var p proto.CreateParams
	if cur := a.session(a.selected); cur != nil && a.hostOf(cur.ID) == h {
		p.Project, p.After, p.Dir = cur.Project, cur.ID, cur.FocusPane().WorkDir()
		p.Cols, p.Rows = cur.Cols, cur.Rows
	}
	if a.set.WorktreeBase == "current" {
		p.Base = "HEAD"
	}
	a.setWorktreeAsk(&worktreeAsk{open: true, host: h, p: p})
}

func (a *App) worktreeView() {
	wtSig := a.wtAskSignal()
	openSig := ui.NewSignal(false)
	ui.Watch(func() bool {
		w := wtSig.Get()
		return w != nil && w.open
	}, func(v, _ bool) {
		openSig.Set(v)
	})
	ui.Watch(openSig.Get, func(open, prev bool) {
		if prev && !open && a.wtAsk != nil {
			a.wtAsk.open = false
			a.setWorktreeAsk(nil)
			a.focusTerminal()
		}
	})

	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(cOverlay))
		panel.Key("worktree").Style(
			style.Width(420),
			style.Padding(22),
			style.Gap(8),
			style.Radius(14),
			style.Background(cPopover),
		).Label(locales.WorktreeTitle())
		floating(panel)

		ui.DynamicOn(wtSig.Get, func(w *worktreeAsk) {
			if w == nil || !w.open {
				return
			}
			branchSig := ui.NewSignal(w.branch)
			submit := func() {
				w.branch = branchSig.Peek()
				if branch := strings.TrimSpace(w.branch); branch != "" {
					w.open = false
					openSig.Set(false)
					w.p.Worktree = branch
					host, p := w.host, w.p
					a.setWorktreeAsk(nil)
					a.create(host, p, p.Project)
					a.focusTerminal()
				}
			}
			cancel := func() {
				w.open = false
				openSig.Set(false)
			}

			ui.Text(locales.WorktreeTitle()).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(cText))
			detail := locales.WorktreeDetailDefault()
			if w.p.Base == "HEAD" {
				detail = locales.WorktreeDetailCurrent()
			}
			ui.Text(detail).Style(style.FontSize(13), style.TextColor(cTextMuted), style.LineHeight(1.4))
			ui.Row().Style(style.Margin(8, 0, 0, 0)).Children(func() {
				in := textField("branch", branchSig, locales.WorktreeBranch(), 0)
				in.OnChange(func() { w.branch = branchSig.Peek() })
				in.OnSubmit(submit)
				in.AutoFocus()
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Margin(14, 0, 0, 0)).Children(func() {
				button("cancel", locales.CommonCancel(), "esc", false, cancel)
				button("ok", locales.WorktreeCreate(), "↩", true, submit)
			})
		})
	})
}

// askCloseWorktree closes a session in a worktree of its own once the
// user says whether its worktree goes with it, as what kerod finds the
// removal would lose decides: Remove at hand when nothing, Keep when
// changes. A worktree another session works in stays, unasked. end closes
// the session as the answer says (endSession, and what goes with it).
func (a *App) askCloseWorktree(id string, end func(proto.CloseParams)) {
	s, h := a.session(id), a.hostOf(id)
	cl := h.cl
	if s == nil || cl == nil {
		return
	}
	name := s.DisplayName(a.set.SessionName)
	go func() {
		var wc proto.WorktreeCheck
		err := cl.Call("worktree.check", proto.IDParams{ID: id}, &wc)
		a.update(func() {
			if a.session(id) == nil {
				return
			}
			keep := func() { end(proto.CloseParams{ID: id}) }
			if err != nil || wc.Shared {
				keep()
				return
			}
			remove := func(force bool) func() {
				return func() { end(proto.CloseParams{ID: id, RemoveWorktree: true, Force: force}) }
			}
			path := h.shortDir(wc.Path)
			cf := &confirmation{open: true, title: locales.WorktreeRemoveTitle(name),
				action: locales.WorktreeRemove(), run: remove(false), alt: locales.WorktreeKeep(), altRun: keep}
			switch {
			case wc.Files > 0:
				cf.detail = locales.WorktreeRemoveDirty(wc.Files, path, wc.Branch)
				cf.action, cf.run = locales.WorktreeKeep(), keep
				cf.alt, cf.altRun, cf.altDestroy = locales.WorktreeRemoveAnyway(), remove(true), true
			case wc.Merged:
				cf.detail = locales.WorktreeRemoveMerged(path, wc.Branch)
			default:
				cf.detail = locales.WorktreeRemoveUnmerged(path, wc.Branch)
			}
			a.setConfirm(cf)
		})
	}()
}
