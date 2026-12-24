package main

import (
	"strings"
	"time"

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
	kind    string // sideChanges for a diff's, or editorFiles for an Editor Pane's
	name    string // as prompts say it
	pane    string // a pane of the host the file is on
	host    string // that host's name, "" for this machine
	scope   string // the list of changes a diff's is: its worktree's, or a turn's
	path    string // the file, on the host
	hash    *string
	buf     *editor.Buffer
	edits   *edited
	reload  func() // reads the file anew, for the text shows it as it is
	onSaved func() // optional cleanup after a successful write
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
func (t editTarget) dirty() bool { return t.buf != nil && t.buf.Modified() && !t.gone }

// fileTarget is an Editor Pane's file.
func (a *App) fileTarget(fv *fileView) editTarget {
	return a.fileTargetOn(fv, a.hostOf(fv.pane).name)
}

func (a *App) fileTargetOn(fv *fileView, host string) editTarget {
	name := pathBase(fv.rel)
	if name == "" {
		name = pathBase(fv.path)
	}
	t := editTarget{kind: editorFiles, name: name, pane: fv.pane, host: host, path: fv.path, hash: &fv.hash, edits: &fv.edits,
		reload: func() { fv.fetched = time.Time{} }}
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

// backupEditorTarget constructs a dirty editTarget for an Editor Pane
// whose unsaved edits have not yet been loaded into a live buffer (e.g.,
// an unselected session right after hot-exit relaunch).
func (a *App) backupEditorTarget(p *proto.Pane, u unsavedText) editTarget {
	name := pathBase(p.Rel)
	if name == "" {
		name = pathBase(p.File)
	}
	host := a.hostOf(p.ID).name
	hash := u.Hash
	buf := editor.NewBuffer("")
	replaceText(buf, u.Text)
	if !buf.Modified() {
		// Preserve modified state even if backed-up text is empty.
		buf.Edit(editor.Edit{Start: 0, End: 0, Text: " "})
		buf.Edit(editor.Edit{Start: 0, End: 1, Text: ""})
	}
	clear := func() { a.clearBackupFor(host, p.File) }
	return editTarget{
		kind:    editorFiles,
		name:    name,
		pane:    p.ID,
		host:    host,
		path:    p.File,
		hash:    &hash,
		buf:     buf,
		edits:   &edited{},
		reload:  clear,
		onSaved: clear,
	}
}

// editorTargets are the texts of Editor Panes with edits to save, of
// the panes named (including un-restored hot-exit backups for panes in
// sessions not yet viewed since launch).
func (a *App) editorTargets(panes ...string) []editTarget {
	var ts []editTarget
	for _, id := range panes {
		if ep := a.editors[id]; ep != nil {
			if t := a.editorTarget(ep); t.dirty() {
				ts = append(ts, t)
			}
			continue
		}
		if p := a.paneOf(id); p != nil && p.Editor() {
			if _, u, ok := a.backupEditFor(p); ok {
				ts = append(ts, a.backupEditorTarget(p, u))
			}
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
		path: a.hostOf(sf.pane).joinPath(sf.root, sf.f.Path), hash: &sf.hash, edits: &sf.edits, reload: func() { a.fetchFile(sf, "") }}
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
	if v == nil || v.kind != sideChanges {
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
// and every open Editor Pane.
func (a *App) allTargets() []editTarget {
	var ts []editTarget
	for _, sf := range a.side.changes.files {
		if t := a.diffTarget(sf); t.dirty() {
			ts = append(ts, t)
		}
	}
	for id := range a.editors {
		ts = append(ts, a.editorTargets(id)...)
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
	cl := a.hostOf(t.pane).cl
	if cl == nil || t.buf == nil {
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
	a.confirm = &confirmation{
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
	}
}

// discard drops a text's edits, for its file as it is now.
func discard(t editTarget) {
	t.buf.MarkSaved()
	t.reload()
}

// askToSave asks to save texts' edits before then, which saving them, or
// not, runs; Cancel doesn't.
func (a *App) askToSave(ts []editTarget, then func()) {
	if len(ts) == 0 {
		then()
		return
	}
	title := locales.ViewerSaveMany(len(ts))
	if len(ts) == 1 {
		title = locales.ViewerSaveOne(ts[0].name)
	}
	a.confirm = &confirmation{
		open:   true,
		title:  title,
		detail: locales.ViewerSaveDetail(),
		action: locales.ViewerSave(),
		run:    func() { a.saveTargets(ts, then) },
		alt:    locales.ViewerDontSave(),
		altRun: func() {
			for _, t := range ts {
				discard(t)
			}
			then()
		},
		altDestroy: true,
	}
}

// closeButton closes the viewer or a pane: a dot while it has edits to
// save, as an editor's tab shows, the cross as the pointer comes over it.
func closeButton(c *ui.Context, key string, pal *palette, label string, dirty bool, fn func()) {
	if dirty {
		label = locales.ViewerUnsaved() + " — " + label
	}
	b := ui.ButtonBase(c.Key(key)).Size(28, 26).Radius(6).Center().TextColor(pal.textMuted).Label(label).Tooltip(label)
	hovered := b.Hovered() || b.Pressed()
	if b.Pressed() {
		b.Background(pal.rowHover.Alpha(0.12))
	} else if hovered {
		b.Background(pal.rowHover).TextColor(pal.text)
	}
	b.Children(func() {
		if dirty && !hovered {
			unsavedDot(c, pal)
			return
		}
		ui.Icon(c, closeIcon).Size(16, 16)
	})
	if b.Clicked() {
		fn()
	}
}

// unsavedDot says a text has edits to save.
func unsavedDot(c *ui.Context, pal *palette) ui.Element {
	return ui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(pal.textMuted)
}

// bufferText is a buffer's text as its file has it, its line endings too.
func bufferText(b *editor.Buffer) string {
	var sb strings.Builder
	b.WriteTo(&sb)
	return sb.String()
}
