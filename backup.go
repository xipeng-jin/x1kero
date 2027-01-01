package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/proto"
	"kero/locales"
)

// The editors' and Diff Viewer's edits not saved outlast the app, as
// VS Code's hot exit keeps them: quitting asks nothing, and the next
// launch shows them as it left them, not saved still. Open Editor Panes
// are persisted by kerod in state.json; the desktop app writes open
// Changes Diff Viewers and all unsaved texts (for Editor Panes and diffs)
// to unsaved.json, a moment after the user pauses typing, so that a crash
// loses no more than that, and as it quits. An edit comes back as its
// file's text loads, in an Editor Pane or in a diff of Changes, and with
// the hash of the file it was made on, so that saving it over a file
// changed meanwhile asks first (askOverwrite); until then it stays in the
// file.

// backupDelay is how long the user pauses typing before their edits are
// backed up.
const backupDelay = time.Second

// viewerBackup is unsaved.json: what each session's viewer shows, and the
// edits not saved.
type viewerBackup struct {
	Views   map[string]viewBackup `json:"views,omitempty"`
	Unsaved []unsavedText         `json:"unsaved,omitempty"`
}

// viewBackup is what a session's viewer shows: the diffs of Changes.
type viewBackup struct {
	Kind string `json:"kind"`
}

// unsavedText is a text the user edited and didn't save: an Editor Pane's
// file, or the new side of a diff of Changes (Kind), as its file has it,
// line endings too, and the hash of the file it was made on.
type unsavedText struct {
	Kind string `json:"kind"`
	Host string `json:"host,omitempty"` // "" for this machine
	// Scope is the list of changes a diff's is: a worktree's against a
	// base, or a turn's. Two of them may be of one file, and an edit of
	// one is not the other's.
	Scope string `json:"scope,omitempty"`
	Pane  string `json:"pane,omitempty"`
	Path  string `json:"path"`
	Hash  string `json:"hash"`
	Text  string `json:"text"`
}

func (u unsavedText) key() string {
	if u.Kind == editorFiles {
		return editorKey(u.Host, u.Pane, u.Path)
	}
	return unsavedKey(u.Kind, u.Host, u.Scope, u.Path)
}

// editorKey is what an Editor Pane's edit is remembered by: each pane's
// its own, as two panes may show one file, each with edits of its own.
func editorKey(host, pane, path string) string {
	return unsavedKey(editorFiles, host, pane, path)
}

// unsavedKey is what an edit is remembered by. A file's has no scope of
// its own, and keeps the key it always had, so an edit backed up before
// scopes were stays the file's.
func unsavedKey(kind, host, scope, path string) string {
	if scope == "" {
		return kind + "\x00" + host + "\x00" + path
	}
	return kind + "\x00" + host + "\x00" + scope + "\x00" + path
}

func backupPath() string { return filepath.Join(proto.Dir(), "unsaved.json") }

// backupState is what the app keeps of its backups.
type backupState struct {
	// unsaved are the edits backed up that no text shows yet, by kind,
	// host, scope and path (unsavedKey).
	unsaved map[string]unsavedText
	// sig is what the backup is of, as last seen, changed when it
	// changed; written what the file has.
	sig, written string
	// said is the failure last said, so that a failure that goes on is
	// said once, not once a second.
	said    string
	changed time.Time
	cancel  func()
}

// loadBackup reads the viewers and the edits the app left as it last
// quit. A backup that could not be read is said: the edits the user made
// are in it, and the app shows none of them without it. A backup that is
// not there is no news: there was none to restore.
func (a *App) loadBackup() {
	b, err := os.ReadFile(backupPath())
	if err != nil {
		if !os.IsNotExist(err) {
			a.toast(locales.ToastBackupUnreadable(err.Error()))
		}
		return
	}
	var vb viewerBackup
	if err := json.Unmarshal(b, &vb); err != nil {
		a.toast(locales.ToastBackupUnreadable(err.Error()))
		return
	}
	a.side.backup.unsaved = map[string]unsavedText{}
	for _, u := range vb.Unsaved {
		a.side.backup.unsaved[u.key()] = u
	}
	for sid, v := range vb.Views {
		// Only the Changes Diff Viewer lives in Views now; legacy sideFiles
		// entries are ignored cleanly while their Unsaved edits stay kept
		// above so they still restore when those files load.
		if v.Kind != sideChanges {
			continue
		}
		if a.side.views == nil {
			a.side.views = map[string]*sideView{}
		}
		a.side.views[sid] = &sideView{open: true}
	}
}

// backupEditOf finds the edit backed up of an Editor Pane's file, path on
// host, that no text of the pane shows yet, and the key it is kept by:
// the pane's own; else one a pane left that no longer shows the file, as
// one closed without asking, or whose file another replaced; else one the
// removed Files viewer left (sideFiles), which restores into Editor Panes
// as their files load.
func (a *App) backupEditOf(host, pane, path string) (key string, u unsavedText, ok bool) {
	bu := a.side.backup.unsaved
	if len(bu) == 0 {
		return "", unsavedText{}, false
	}
	key = editorKey(host, pane, path)
	if u, ok = bu[key]; ok {
		return key, u, true
	}
	key = ""
	for k, v := range bu {
		// The least key of several, so that the one found is the same
		// whatever order the map yields them in.
		if v.Kind == editorFiles && v.Host == host && v.Path == path && !a.paneShows(v.Pane, path) && (key == "" || k < key) {
			key, u = k, v
		}
	}
	if key != "" {
		return key, u, true
	}
	key = unsavedKey(sideFiles, host, "", path)
	if u, ok = bu[key]; ok {
		return key, u, true
	}
	return "", unsavedText{}, false
}

// paneShows tells that pane is open, an Editor Pane of path.
func (a *App) paneShows(pane, path string) bool {
	p := a.paneOf(pane)
	return p != nil && p.Editor() && p.File == path
}

// backupEditFor is backupEditOf an Editor Pane p.
func (a *App) backupEditFor(p *proto.Pane) (key string, u unsavedText, ok bool) {
	if p == nil || !p.Editor() {
		return "", unsavedText{}, false
	}
	return a.backupEditOf(a.hostOf(p.ID).name, p.ID, p.File)
}

// dropBackupEdit lets go of the edit kept by key, of path on host, and of
// a legacy sideFiles one of the file it shadowed, so that the legacy one
// can't bring stale edits back after the file is saved and reopened.
func (a *App) dropBackupEdit(key, host, path string) {
	delete(a.side.backup.unsaved, key)
	delete(a.side.backup.unsaved, unsavedKey(sideFiles, host, "", path))
}

// restoreEdit puts back in b, a diff's new text just loaded, the edit
// backed up of its file, if any, with the hash of the file it was made on.
func (a *App) restoreEdit(kind string, h *host, scope, path string, b *editor.Buffer, hash *string) {
	key := unsavedKey(kind, h.name, scope, path)
	u, ok := a.side.backup.unsaved[key]
	if !ok {
		return
	}
	delete(a.side.backup.unsaved, key)
	replaceText(b, u.Text)
	*hash = u.Hash
}

// restoreEditorEdit puts back in fv, an Editor Pane's text just loaded on
// host h, the edit backed up of its file, if any (backupEditOf), with the
// hash of the file it was made on.
func (a *App) restoreEditorEdit(h *host, fv *editorFile) {
	key, u, ok := a.backupEditOf(h.name, fv.pane, fv.path)
	if !ok {
		return
	}
	a.dropBackupEdit(key, h.name, fv.path)
	replaceText(fv.st.Buffer, u.Text)
	fv.hash = u.Hash
}

// keepUnsaved keeps t's edit backed up once no text shows it, as an Editor
// Pane closed without asking, or replaced: its file is where it was, and
// the next text of it to load shows the edit again (restoreEdit).
func (a *App) keepUnsaved(t editTarget) {
	if a.side.backup.unsaved == nil {
		a.side.backup.unsaved = map[string]unsavedText{}
	}
	u := a.unsavedOf(t)
	a.side.backup.unsaved[u.key()] = u
}

// backupNow is the backup of open Diff Viewers and unsaved texts as they are.
func (a *App) backupNow() viewerBackup {
	vb := viewerBackup{Views: map[string]viewBackup{}}
	for sid, v := range a.side.views {
		if v.open {
			vb.Views[sid] = viewBackup{Kind: sideChanges}
		}
	}
	for _, t := range a.allTargets() {
		vb.Unsaved = append(vb.Unsaved, a.unsavedOf(t))
	}
	// The edits of panes gone, which are not saved but stay kept: their
	// files are where they were, and the worktree may show them again.
	for _, sf := range a.side.changes.files {
		if t := a.diffTarget(sf); t.gone && t.buf != nil && t.buf.Modified() {
			vb.Unsaved = append(vb.Unsaved, a.unsavedOf(t))
		}
	}
	for _, u := range a.side.backup.unsaved {
		vb.Unsaved = append(vb.Unsaved, u)
	}
	slices.SortFunc(vb.Unsaved, func(x, y unsavedText) int {
		if c := strings.Compare(x.key(), y.key()); c != 0 {
			return c
		}
		return strings.Compare(x.Pane, y.Pane)
	})
	return vb
}

// unsavedOf is a text the backup keeps, as its file has it.
func (a *App) unsavedOf(t editTarget) unsavedText {
	return unsavedText{Kind: t.kind, Host: t.host, Scope: t.scope, Pane: t.pane, Path: t.path, Hash: *t.hash, Text: bufferText(t.buf)}
}

// backupSig is what the backup is of, cheaply: each Diff Viewer's, and
// each text's with edits, at its version. The entries are sorted: the
// maps yield them in any order, and a signature that changed with nothing
// changed would read as the user typing on, and the write would wait
// for a pause that never comes.
func (a *App) backupSig() string {
	var b strings.Builder
	sids := make([]string, 0, len(a.side.views))
	for sid := range a.side.views {
		sids = append(sids, sid)
	}
	slices.Sort(sids)
	for _, sid := range sids {
		if a.side.views[sid].open {
			fmt.Fprint(&b, sid, "\x00")
		}
	}
	ts := a.allTargets()
	slices.SortFunc(ts, func(x, y editTarget) int {
		return strings.Compare(x.sigKey(), y.sigKey())
	})
	for _, t := range ts {
		fmt.Fprint(&b, t.sigKey(), "\x00", t.buf.Version(), "\x00", *t.hash, "\x00")
	}
	ukeys := make([]string, 0, len(a.side.backup.unsaved))
	for k := range a.side.backup.unsaved {
		ukeys = append(ukeys, k)
	}
	slices.Sort(ukeys)
	for _, k := range ukeys {
		u := a.side.backup.unsaved[k]
		fmt.Fprint(&b, k, "\x00", u.Hash, "\x00", len(u.Text), "\x00")
	}
	return b.String()
}

// backupEdits writes the backup once what it is of changed, and the user
// paused for backupDelay.
func (a *App) backupEdits() {
	c := ui.Current()
	bs := &a.side.backup
	if bs.cancel != nil {
		bs.cancel()
		bs.cancel = nil
	}
	sig := a.backupSig()
	if sig != bs.sig {
		bs.sig, bs.changed = sig, c.Now()
	}
	if sig == bs.written {
		return
	}
	if wait := backupDelay - c.Now().Sub(bs.changed); wait > 0 {
		bs.cancel = c.After(wait, func() {
			bs.cancel = nil
			a.backupEdits()
		})
		return
	}
	if err := writeBackup(a.backupNow()); err != nil {
		// Nothing was written, so the backup is still owed: another
		// moment on, and it tries again — not as though it were done.
		// The user's edits are not backed up: say it, once per trouble,
		// and not once a second.
		if err.Error() != bs.said {
			bs.said = err.Error()
			a.toast(locales.ToastBackupFailed(err.Error()))
		}
		bs.cancel = c.After(backupDelay, func() {
			bs.cancel = nil
			a.backupEdits()
		})
		return
	}
	bs.said = ""
	bs.written = sig
}

// writeBackup writes the backup: small, the texts the user edited alone,
// and written as they pause, so at once. It says whether it was written,
// so that one that was not is tried again.
func writeBackup(vb viewerBackup) error {
	path := backupPath()
	if err := keepBrokenBackup(path); err != nil {
		return err
	}
	if len(vb.Views) == 0 && len(vb.Unsaved) == 0 {
		// Nothing of the user's to keep; a file that isn't there is
		// the answer already. One that is there but cannot be taken
		// away is a failure to say, not "the backup is gone": the stale
		// edits it holds would come back after the next start, as though
		// they had never been saved and closed.
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(vb)
	if err != nil {
		return err
	}
	// Private: it holds what the user typed.
	if err := os.MkdirAll(proto.Dir(), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// keepBrokenBackup moves an unreadable backup aside before removing or
// replacing it, without overwriting an earlier backup kept there.
func keepBrokenBackup(path string) error {
	old, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		var held viewerBackup
		if json.Unmarshal(old, &held) == nil {
			return nil
		}
	}
	broken := path + ".broken"
	if _, err := os.Lstat(broken); err == nil {
		return fmt.Errorf("cannot move the unreadable backup aside: %s already exists", broken)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(path, broken); err != nil {
		return fmt.Errorf("the backup that is there cannot be read or moved aside: %w", err)
	}
	return nil
}

// backupOnQuit writes the backup as the app quits: nothing retries this
// one, and there is nowhere to say it failed.
func (a *App) backupOnQuit() {
	_ = writeBackup(a.backupNow())
}
