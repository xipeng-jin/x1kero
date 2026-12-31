package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/git"
	"kero/internal/proto"

	"kero/locales"
)

// Editor Panes and the new side of a diff in Changes edit as a code
// editor's do, VS Code's and Zed's. Edits stay in the app until the user
// saves them, ⌘S, as a dot on the pane's close button (or beside its
// title when sole), in the left sidebar's pane list, and beside a diff's
// file name says; closing an edited Editor Pane, the Diff Viewer, or a
// session containing dirty editors asks to save them first; quitting
// keeps them for the next launch (backup.go). kerod writes a file only as
// it was read: one changed meanwhile asks to overwrite it, or to discard
// the edits for the file as it is now. A text the user hasn't edited
// follows its file as it changes.

// edited is what an Editor Pane or diff keeps of a text the user edits.
type edited struct {
	saving bool
}

// editTarget is a text the user edits in an Editor Pane or the Diff Viewer,
// and its file.
type editTarget struct {
	kind  string // sideChanges for a diff's, or editorFiles for an Editor Pane's
	name  string // as prompts say it
	pane  string // a pane of the host the file is on
	host  string // that host's name, "" for this machine
	scope string // the list of changes a diff's is: its worktree's, or a turn's
	path  string // the file, on the host
	hash  *string
	buf   *editor.Buffer
	edits *edited
	// onDiscard runs as its edits are discarded: it reads the file anew,
	// for the text shows it as it is, or lets go of the edit backed up.
	onDiscard func()
	onSaved   func() // optional cleanup after a successful write
	// unrestored: the text is an edit backed up that no text shows yet
	// (backupEditorTarget), one to save whatever its buffer says.
	unrestored bool
	// gone: the pane the text is of went away, with its session. It is
	// not a text to save — no host has the pane, and the local one is
	// where its file is not — but its edit stays backed up, as the file
	// it was made on.
	gone bool
}

// editorFiles is the kind of an Editor Pane's unsaved text in unsaved.json.
const editorFiles = "editor"

// sigKey uniquely identifies an editTarget for deterministic backup
// signatures and ordering.
func (t editTarget) sigKey() string {
	return t.kind + "\x00" + t.host + "\x00" + t.scope + "\x00" + t.pane + "\x00" + t.path
}

// dirty tells that the text has edits to save.
func (t editTarget) dirty() bool {
	return t.buf != nil && (t.unrestored || t.buf.Modified()) && !t.gone
}

// promptName is an Editor Pane's file as prompts say it: its name.
func promptName(rel, path string) string {
	if name := pathBase(rel); name != "" {
		return name
	}
	return pathBase(path)
}

// fileTargetOn is an Editor Pane's file, fv, on the host named host.
func (a *App) fileTargetOn(fv *editorFile, host string) editTarget {
	t := editTarget{kind: editorFiles, name: promptName(fv.rel, fv.path), pane: fv.pane, host: host, path: fv.path, hash: &fv.hash, edits: &fv.edits,
		onDiscard: func() { fv.fetched = time.Time{} }}
	if fv.st != nil {
		t.buf = fv.st.Buffer
	}
	return t
}

// editorTarget is an Editor Pane's file, on the host it was opened on,
// which its pane may have left.
func (a *App) editorTarget(ep *editorPane) editTarget {
	return a.fileTargetOn(ep.file, ep.host)
}

// backupEditorTarget is an Editor Pane's edit backed up, u, kept by key,
// while no text of the pane shows it (loadedEditor): saving it writes it,
// and saving or discarding it lets the backup go.
func (a *App) backupEditorTarget(p *proto.Pane, key string, u unsavedText) editTarget {
	// Not read through p later: the session's panes may move meanwhile,
	// as a save's write comes back.
	host, file := a.hostOf(p.ID).name, p.File
	hash := u.Hash
	dropBackup := func() { a.dropBackupEdit(key, host, file) }
	return editTarget{
		kind:       editorFiles,
		name:       promptName(p.Rel, file),
		pane:       p.ID,
		host:       host,
		path:       file,
		hash:       &hash,
		buf:        editor.NewBuffer(u.Text),
		edits:      &edited{},
		onDiscard:  dropBackup,
		onSaved:    dropBackup,
		unrestored: true,
	}
}

// editorTargets are the texts of Editor Panes with edits to save, of
// the panes named: their loaded texts', else the edits backed up of their
// files, as of panes in sessions not yet shown since launch.
func (a *App) editorTargets(panes ...string) []editTarget {
	var ts []editTarget
	for _, id := range panes {
		if ep := a.loadedEditor(id); ep != nil {
			if t := a.editorTarget(ep); t.dirty() {
				ts = append(ts, t)
			}
			continue
		}
		p := a.paneOf(id)
		if key, u, ok := a.backupEditFor(p); ok {
			ts = append(ts, a.backupEditorTarget(p, key, u))
		}
	}
	return ts
}

// sessionTargets are the texts of s with edits to save: its dirty Editor
// Panes, plus any dirty diffs in its open Diff Viewer.
func (a *App) sessionTargets(s *proto.Session) []editTarget {
	if s == nil {
		return nil
	}
	panes := make([]string, len(s.Panes))
	for i := range s.Panes {
		panes[i] = s.Panes[i].ID
	}
	ts := a.editorTargets(panes...)
	if v := a.viewOf(s); v != nil {
		ts = append(ts, a.viewTargets(v, s)...)
	}
	return ts
}

// diffTarget is the new side of a file's diff.
func (a *App) diffTarget(sf *sideFile) editTarget {
	t := editTarget{kind: sideChanges, name: pathBase(sf.f.Path), pane: sf.pane, host: sf.host, scope: sf.scope,
		path: a.hostOf(sf.pane).joinPath(sf.root, sf.f.Path), hash: &sf.hash, edits: &sf.edits, onDiscard: func() { a.fetchFile(sf, "") }}
	if sf.d != nil && !sf.patch {
		t.buf = sf.d.New
	}
	t.gone = !a.paneAlive(t.pane)
	if t.host == "" {
		t.host = a.hostOf(t.pane).name
	}
	return t
}

func pathBase(p string) string { return p[strings.LastIndexAny(p, `/\`)+1:] }

// viewTargets are the diffs of the Changes Diff Viewer with edits to save.
func (a *App) viewTargets(v *sideView, s *proto.Session) []editTarget {
	var ts []editTarget
	if v == nil || !v.open {
		return ts
	}
	// The diffs of the list the viewer shows: those of another
	// worktree's changes are another session's, and stay theirs.
	scope := a.changesScopeOf(s)
	for _, sf := range a.side.changes.files {
		if sf.scope != scope {
			continue
		}
		if t := a.diffTarget(sf); t.dirty() {
			ts = append(ts, t)
		}
	}
	return ts
}

// allTargets are every text with edits to save, across the Diff Viewer
// and every open Editor Pane. The edits backed up that no text shows yet
// are not among them: the backup keeps them as they are.
func (a *App) allTargets() []editTarget {
	var ts []editTarget
	for _, sf := range a.side.changes.files {
		if t := a.diffTarget(sf); t.dirty() {
			ts = append(ts, t)
		}
	}
	for _, ep := range a.editors {
		if t := a.editorTarget(ep); t.dirty() {
			ts = append(ts, t)
		}
	}
	return ts
}

// saveTarget writes t if it has unsaved edits and is not already saving.
func (a *App) saveTarget(t editTarget) {
	if t.dirty() && !t.edits.saving {
		a.saveTargets([]editTarget{t}, nil)
	}
}

// saveFocusedEdit saves the text the user is in: the Diff Viewer's while
// it has the keyboard, else the focused Editor Pane's.
func (a *App) saveFocusedEdit(s *proto.Session) {
	if s == nil {
		return
	}
	if a.side.focused && a.viewOf(s) != nil {
		if sf := a.side.changes.focus; sf != nil {
			a.saveTarget(a.diffTarget(sf))
		}
		return
	}
	if ep := a.focusedEditor(s); ep != nil {
		a.saveTarget(a.editorTarget(ep))
	}
}

// saveTargets saves texts, then runs then once every one is saved: not
// when one isn't, as its file changed meanwhile and the user cancels, or
// kerod couldn't write it.
func (a *App) saveTargets(ts []editTarget, then func()) {
	left, failed := len(ts), false
	for _, t := range ts {
		a.saveText(t, false, func(ok bool) {
			failed = failed || !ok
			if left--; left == 0 && !failed && then != nil {
				then()
			}
		})
	}
}

// saveText writes an edited text to its file, through kerod, which writes
// it only as it was read unless forced. One changed meanwhile asks to
// overwrite it, or to discard the edits; one kerod couldn't write keeps
// its edits, as a toast says. done reports whether it was saved.
func (a *App) saveText(t editTarget, force bool, done func(ok bool)) {
	h := a.hostOf(t.pane)
	cl := h.cl
	if t.buf == nil {
		done(false)
		return
	}
	if cl == nil {
		a.toast(locales.ViewerSaveFailed(t.name, locales.HostNotConnected(h.label())))
		done(false)
		return
	}
	text, v := bufferText(t.buf), t.buf.Version()
	t.edits.saving = true
	go func() {
		var written string
		err := cl.Call("fs.write", proto.FSWriteParams{Path: t.path, Hash: *t.hash, Text: text, Force: force}, &written)
		a.update(func() {
			t.edits.saving = false
			switch {
			case err != nil && strings.Contains(err.Error(), git.ErrChanged.Error()):
				a.askOverwrite(t, done)
			case err != nil:
				a.toast(locales.ViewerSaveFailed(t.name, err.Error()))
				done(false)
			default:
				*t.hash = written
				if t.buf.Version() == v {
					t.buf.MarkSaved()
				}
				if t.onSaved != nil {
					t.onSaved()
				}
				done(true)
			}
		})
	}()
}

// askOverwrite asks what to do of a text whose file changed since it was
// read: overwrite it with the user's text, or discard the user's edits
// for the file as it is now.
func (a *App) askOverwrite(t editTarget, done func(ok bool)) {
	if a.confirm != nil {
		a.toast(locales.ViewerConflictTitle(t.name))
		done(false)
		return
	}
	a.setConfirm(&confirmation{
		open:    true,
		title:   locales.ViewerConflictTitle(t.name),
		detail:  locales.ViewerConflictDetail(),
		action:  locales.ViewerOverwrite(),
		destroy: true,
		run:     func() { a.saveText(t, true, done) },
		alt:     locales.ViewerDiscard(),
		altRun: func() {
			discard(t)
			done(false)
		},
		altDestroy: true,
	})
}

// discard drops a text's edits, for its file as it is now.
func discard(t editTarget) {
	t.buf.MarkSaved()
	t.onDiscard()
}

// discardAll drops texts' edits.
func discardAll(ts []editTarget) {
	for _, t := range ts {
		discard(t)
	}
}

// askToSave asks to save texts' edits before then: Save writes them, then
// runs then(false); Don't Save runs then(true), which discards them once
// what it closes closes, not before, as a question after may still cancel
// it; Cancel runs nothing. While another question shows, it asks nothing
// and runs nothing, as Cancel: the question is the user's to answer first.
func (a *App) askToSave(ts []editTarget, then func(dontSave bool)) {
	if len(ts) == 0 {
		then(false)
		return
	}
	if a.confirm != nil {
		return
	}
	title := locales.ViewerSaveMany(len(ts))
	if len(ts) == 1 {
		title = locales.ViewerSaveOne(ts[0].name)
	}
	a.setConfirm(&confirmation{
		open:       true,
		title:      title,
		detail:     locales.ViewerSaveDetail(),
		action:     locales.ViewerSave(),
		run:        func() { a.saveTargets(ts, func() { then(false) }) },
		alt:        locales.ViewerDontSave(),
		altRun:     func() { then(true) },
		altDestroy: true,
	})
}

// closeButton closes the viewer or a pane: a dot while it has edits to
// save, as an editor's tab shows, the cross as the pointer comes over it.
func closeButton(key string, label func() string, dirty func() bool, fn func()) {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	fullLabel := func() string {
		l := label()
		if dirty() {
			return locales.ViewerUnsaved() + " — " + l
		}
		return l
	}
	b := ui.ButtonBase().Key(key).Style(
		style.Width(28),
		style.Height(26),
		style.Radius(6),
		style.Align(style.Center),
		style.Justify(style.Center),
		palAttr(func(pal *palette) style.Attr {
			return style.Of(
				style.TextColor(pal.textMuted),
				style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
				style.Pressed(style.Background(pal.rowHover.Alpha(0.12))),
			)
		}),
	).Label(fullLabel).Tooltip(fullLabel)
	b.OnHover(func(in bool) { hovered.Set(in) })
	b.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed.Set(true)
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})
	b.Children(func() {
		ui.Show(func() bool {
			return dirty() && !hovered.Get() && !pressed.Get()
		}, func() {
			unsavedDot()
		}, func() {
			ui.Icon(closeIcon).Style(style.Width(16), style.Height(16))
		})
	})
	b.OnClick(fn)
}

// unsavedDot says a text has edits to save.
func unsavedDot() ui.Element {
	return ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true), style.Background(cTextMuted))
}

// bufferText is a buffer's text as its file has it, its line endings too.
func bufferText(b *editor.Buffer) string {
	var sb strings.Builder
	b.WriteTo(&sb)
	return sb.String()
}
