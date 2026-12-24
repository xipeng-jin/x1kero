package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/git"
	"kero/internal/proto"
)

// An edit of a diff comes back to the diff it was made in: the same file
// against another base is another text, and keeps its own.
func TestEditComesBackToItsOwnDiff(t *testing.T) {
	a := testApp(t)
	p := &a.st.Sessions[0].Panes[0]
	root := "/tmp/demo"
	p.Git = &proto.GitInfo{Root: root, Branch: "main", Default: "main"}
	head, branch := changesScope(p, git.BaseHead), changesScope(p, git.BaseBranch)
	if head == branch {
		t.Fatalf("the two lists of changes are one: %q", head)
	}
	text := proto.GitText{Old: "package main\n", New: "package main\n", Hash: "h"}
	// The app last quit with an edit of a.go's diff against head.
	a.side.backup.unsaved = map[string]unsavedText{
		unsavedKey(sideChanges, "", head, root+"/a.go"): {Kind: sideChanges, Scope: head, Pane: "a", Path: root + "/a.go", Hash: "h", Text: "// head\n"},
	}
	// The same file against another base is another text.
	other := &sideFile{pane: "a", scope: branch, root: root, f: proto.GitFile{Path: "a.go"}}
	a.showText(other, text)
	if got := other.d.New.String(); strings.Contains(got, "// head") {
		t.Errorf("the edit of the head diff came back in the branch diff: %q", got)
	}
	if _, ok := a.side.backup.unsaved[unsavedKey(sideChanges, "", head, root+"/a.go")]; !ok {
		t.Error("the edit of the head diff was spent on the branch diff")
	}
	// The head diff takes it.
	sf := &sideFile{pane: "a", scope: head, root: root, f: proto.GitFile{Path: "a.go"}}
	a.showText(sf, text)
	if got := sf.d.New.String(); !strings.Contains(got, "// head") {
		t.Errorf("the edit did not come back: %q", got)
	}
	if _, ok := a.side.backup.unsaved[unsavedKey(sideChanges, "", head, root+"/a.go")]; ok {
		t.Error("the edit stayed backed up after it came back")
	}
	// A file's edit keeps the key it always had: no scope of its own, so
	// one backed up before scopes were stays the file's.
	if got, want := unsavedKey(sideFiles, "", "", root+"/a.go"), sideFiles+"\x00\x00"+root+"/a.go"; got != want {
		t.Errorf("a file's key is %q, want %q", got, want)
	}
	// And an edit is backed up against the list it is in.
	a.side.changes.base = git.BaseHead
	a.side.changes.files = map[string]*sideFile{head + "|a.go": sf}
	sf.d.New.Edit(editor.Edit{Start: 0, End: 0, Text: "// again\n"})
	var backed bool
	for _, u := range a.backupNow().Unsaved {
		if u.Path == root+"/a.go" && u.Scope == head {
			backed = true
		}
	}
	if !backed {
		t.Error("the edit was backed up without the list of changes it is in")
	}
}

// The signature of the backup is of what the backup holds, not of the
// order a map yields its entries: several viewers, and the signature is
// the same from call to call, so the backup sees the pause and writes
// (backupEdits reads every change of it as the user typing on).
func TestBackupSigSteady(t *testing.T) {
	a := testApp(t)
	a.side.views = map[string]*sideView{
		"s1": {kind: sideChanges},
		"s2": {kind: sideChanges},
		"s3": {kind: sideChanges},
		"s4": {kind: sideChanges},
	}
	sig := a.backupSig()
	for i := 0; i < 100; i++ {
		if got := a.backupSig(); got != sig {
			t.Fatalf("the signature changed with nothing changed: %q, then %q", sig, got)
		}
	}
}

// A backup that could not be written is tried again a moment on: it was
// marked written before it was written, so a failure left the edits
// unbacked until the app quit.
func TestBackupWriteIsRetried(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/main.go", "main.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 1}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	fv.stamp = gitStamp(g)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// retry\n"})

	// Nothing can be written where the backup's temp file goes.
	if err := os.MkdirAll(backupPath()+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if _, err := os.Stat(backupPath()); err == nil {
		t.Fatal("a backup was written where nothing can be")
	}
	if a.side.backup.written == a.side.backup.sig {
		t.Error("the backup is marked written though nothing was written")
	}

	// The way is clear again: the edit is backed up without a keystroke.
	os.RemoveAll(backupPath() + ".tmp")
	tt.Advance(2 * time.Second)
	tt.Frame()
	var vb viewerBackup
	b, err := os.ReadFile(backupPath())
	if err != nil {
		t.Fatalf("the backup was not tried again: %v", err)
	}
	json.Unmarshal(b, &vb)
	if len(vb.Unsaved) != 1 || vb.Unsaved[0].Path != "/tmp/demo/main.go" {
		t.Errorf("backed up %+v", vb.Unsaved)
	}
}

// A backup that could not be read is said: the edits the user made are
// in it, and the app shows none of them without it. A backup that is not
// there is no news: there was none to restore.
func TestUnreadableBackupIsSaid(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KERO_HOME", home)
	t.Setenv("KERO_CONFIG", filepath.Join(home, "config"))
	// The backup cannot be read: the path is a directory.
	if err := os.MkdirAll(backupPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	a := newApp()
	if !strings.Contains(a.pendingToast, "unsaved") {
		t.Errorf("the unreadable backup was not said: %q", a.pendingToast)
	}

	// The backup is there, and is not what the app wrote: it is said too.
	home = t.TempDir()
	t.Setenv("KERO_HOME", home)
	t.Setenv("KERO_CONFIG", filepath.Join(home, "config"))
	if err := os.WriteFile(backupPath(), []byte(`{"unsaved": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	a = newApp()
	if !strings.Contains(a.pendingToast, "unsaved") {
		t.Errorf("the corrupt backup was not said: %q", a.pendingToast)
	}
	if len(a.side.backup.unsaved) != 0 {
		t.Errorf("the corrupt backup was read: %+v", a.side.backup.unsaved)
	}

	// And a backup that is not there is no news.
	home = t.TempDir()
	t.Setenv("KERO_HOME", home)
	t.Setenv("KERO_CONFIG", filepath.Join(home, "config"))
	a = newApp()
	if a.pendingToast != "" {
		t.Errorf("the missing backup was said: %q", a.pendingToast)
	}

	// A backup the app wrote is read, and said nothing about.
	home = t.TempDir()
	t.Setenv("KERO_HOME", home)
	t.Setenv("KERO_CONFIG", filepath.Join(home, "config"))
	b, err := json.Marshal(viewerBackup{Unsaved: []unsavedText{{Kind: sideFiles, Path: "/tmp/demo/main.go", Hash: "h", Text: "// mine\n"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backupPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a = newApp()
	if a.pendingToast != "" {
		t.Errorf("the backup was said: %q", a.pendingToast)
	}
	if len(a.side.backup.unsaved) != 1 {
		t.Errorf("the backup was not read: %+v", a.side.backup.unsaved)
	}
}

// A backup that could not be written is said: the user's edits are not
// backed up, and a crash loses them. It is said once, and not once a
// second while the trouble goes on.
func TestUnwritableBackupIsSaid(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/main.go", "main.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 1}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	fv.stamp = gitStamp(g)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// unwritable\n"})

	// Nothing can be written where the backup's temp file goes.
	if err := os.MkdirAll(backupPath()+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	// The toasts the window shows, as it shows them.
	var said []string
	tt := ui.NewTester(func(c *ui.Context) {
		if a.pendingToast != "" {
			said = append(said, a.pendingToast)
		}
		a.view(c)
	}, 1280, 720)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if n := countToast(said, "unsaved"); n != 1 {
		t.Errorf("the backup that could not be written was said %d times: %q", n, said)
	}
	// The trouble goes on, and the backup is tried again every second: it
	// is not said again.
	tt.Advance(4 * time.Second)
	tt.Frame()
	if n := countToast(said, "unsaved"); n != 1 {
		t.Errorf("the backup was said again: %q", said)
	}
}

// countToast is how many of the toasts say what.
func countToast(said []string, what string) int {
	var n int
	for _, s := range said {
		if strings.Contains(s, what) {
			n++
		}
	}
	return n
}

// An unreadable backup is the user's only copy of edits the app could
// not read: the next backup writes over a file it can read, not over the
// one it cannot. The old file moves aside, so a hand can still get the
// edits out of it.
func TestWriteBackupKeepsAnUnreadableBackup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KERO_HOME", dir)
	path := backupPath()
	broken := path + ".broken"
	for _, old := range []string{`{"unsaved": [`, "not json at all"} {
		if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		vb := viewerBackup{Unsaved: []unsavedText{{Kind: sideFiles, Path: "/tmp/main.go", Hash: "h", Text: "new"}}}
		if err := writeBackup(vb); err != nil {
			t.Fatalf("the write failed: %v", err)
		}
		b, err := os.ReadFile(broken)
		if err != nil || string(b) != old {
			t.Fatalf("the unreadable backup: %q, %v — want %q kept", b, err, old)
		}
		if nb, err := os.ReadFile(path); err != nil || !strings.Contains(string(nb), `"text":"new"`) {
			t.Fatalf("the new backup was not written: %q, %v", nb, err)
		}
		os.Remove(broken)
	}
	// With nothing new to keep, a corrupt backup must still be moved aside.
	if err := os.WriteFile(path, []byte("broken on startup"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeBackup(viewerBackup{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(broken); err != nil || string(b) != "broken on startup" {
		t.Fatalf("the empty backup did not keep the broken one: %q, %v", b, err)
	}
	if err := os.WriteFile(path, []byte("another broken backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeBackup(viewerBackup{}); err == nil {
		t.Fatal("overwrote an earlier broken backup")
	}
	if b, err := os.ReadFile(broken); err != nil || string(b) != "broken on startup" {
		t.Fatalf("the earlier broken backup changed: %q, %v", b, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "another broken backup" {
		t.Fatalf("the later broken backup changed: %q, %v", b, err)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// One that cannot be read at all is kept too, where permissions hold.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.WriteFile(path, []byte("no read"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		vb := viewerBackup{Unsaved: []unsavedText{{Kind: sideFiles, Path: "/tmp/main.go", Hash: "h", Text: "new"}}}
		if err := writeBackup(vb); err != nil {
			t.Fatalf("the write failed: %v", err)
		}
		// Its mode moved with it: make it readable to check it is there.
		if err := os.Chmod(broken, 0o600); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(broken); err != nil || string(b) != "no read" {
			t.Fatalf("the unreadable backup: %q, %v", b, err)
		}
		os.Remove(broken)
	}
	// A backup that reads fine is written over as it always was.
	if err := writeBackup(viewerBackup{Unsaved: []unsavedText{{Kind: sideFiles, Path: "/tmp/m.go", Hash: "h", Text: "newer"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path + ".broken"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a readable backup moved aside: %v", err)
	}
}

// A backup that could not be removed is not one that was written: it is
// said, and the backup is still owed, or the stale edits it holds come
// back after a restart — as a write that could not be made is said since
// #505.
func TestBackupThatCannotBeRemovedIsSaid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissions are Unix's")
	}
	if os.Geteuid() == 0 {
		t.Skip("root removes a file in a folder it cannot write")
	}
	dir := t.TempDir()
	t.Setenv("KERO_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "unsaved.json"), []byte("old edits"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The file is there, and it cannot be taken away: nothing can be
	// written to its folder.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := writeBackup(viewerBackup{}); err == nil {
		t.Fatal("a backup that could not be removed was removed")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "unsaved.json")); string(b) != "old edits" {
		t.Errorf("the backup was taken away: %q", b)
	}
}

func TestLoadBackupIgnoresLegacySideFilesViewsAndPreservesUnsaved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KERO_HOME", home)
	t.Setenv("KERO_CONFIG", filepath.Join(home, "config"))

	legacyJSON := `{
		"views": {
			"s1": {"kind": "files", "pane": "a", "path": "/tmp/demo/main.go", "rel": "main.go"},
			"s2": {"kind": "changes"}
		},
		"unsaved": [
			{"kind": "files", "pane": "a", "path": "/tmp/demo/main.go", "hash": "h-legacy", "text": "// legacy edit\n"},
			{"kind": "editor", "pane": "e1", "path": "/tmp/demo/auth.go", "hash": "h-editor", "text": "// editor edit\n"},
			{"kind": "files", "pane": "a", "path": "/tmp/demo/both.go", "hash": "h-old", "text": "// old\n"},
			{"kind": "editor", "pane": "e2", "path": "/tmp/demo/both.go", "hash": "h-new", "text": "// new\n"},
			{"kind": "changes", "scope": "/tmp/demo|head", "pane": "a", "path": "/tmp/demo/diff.go", "hash": "h-diff", "text": "// diff edit\n"}
		]
	}`
	if err := os.WriteFile(backupPath(), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	a := newApp()
	if a.pendingToast != "" {
		t.Fatalf("unexpected toast loading legacy backup: %q", a.pendingToast)
	}
	if a.side.views["s1"] != nil {
		t.Fatalf("legacy sideFiles view was not ignored: %+v", a.side.views["s1"])
	}
	if v := a.side.views["s2"]; v == nil || v.kind != sideChanges {
		t.Fatalf("sideChanges view was not restored: %+v", v)
	}
	if len(a.side.backup.unsaved) != 5 {
		t.Fatalf("preserved %d unsaved entries, want 5: %+v", len(a.side.backup.unsaved), a.side.backup.unsaved)
	}

	// Opening main.go in an Editor Pane restores its legacy sideFiles edit + base hash.
	s := proto.Session{
		ID: "s1", Project: "p1", Name: "demo",
		Panes: []proto.Pane{
			{ID: "e1", File: "/tmp/demo/main.go", Rel: "main.go", Dir: "/tmp/demo", Status: proto.Idle},
			{ID: "e2", File: "/tmp/demo/auth.go", Rel: "auth.go", Dir: "/tmp/demo", Status: proto.Idle},
			{ID: "e3", File: "/tmp/demo/both.go", Rel: "both.go", Dir: "/tmp/demo", Status: proto.Idle},
		},
		Focus: "e1",
	}
	a.st.Sessions = []proto.Session{s}

	ep1 := a.ensureEditor(&a.st.Sessions[0].Panes[0])
	a.showFile(ep1.file, []byte("package main\n"))
	if got := bufferText(ep1.file.st.Buffer); got != "// legacy edit\n" || !ep1.file.st.Buffer.Modified() || ep1.file.hash != "h-legacy" {
		t.Fatalf("legacy edit restored as %q (modified=%v hash=%q), want // legacy edit\\n (true, h-legacy)", got, ep1.file.st.Buffer.Modified(), ep1.file.hash)
	}
	if _, ok := a.side.backup.unsaved[unsavedKey(sideFiles, "", "", "/tmp/demo/main.go")]; ok {
		t.Error("restored legacy edit stayed in backup map")
	}

	ep2 := a.ensureEditor(&a.st.Sessions[0].Panes[1])
	a.showFile(ep2.file, []byte("package auth\n"))
	if got := bufferText(ep2.file.st.Buffer); got != "// editor edit\n" || !ep2.file.st.Buffer.Modified() || ep2.file.hash != "h-editor" {
		t.Fatalf("editor edit restored as %q (modified=%v hash=%q)", got, ep2.file.st.Buffer.Modified(), ep2.file.hash)
	}

	// When both editor and legacy files entries exist for the same path, editor wins
	// and the shadowed legacy entry is dropped so it cannot resurrect stale edits later.
	ep3 := a.ensureEditor(&a.st.Sessions[0].Panes[2])
	a.showFile(ep3.file, []byte("package both\n"))
	if got := bufferText(ep3.file.st.Buffer); got != "// new\n" || ep3.file.hash != "h-new" {
		t.Fatalf("both.go restored %q (hash=%q), want // new\\n (h-new)", got, ep3.file.hash)
	}
	if _, ok := a.side.backup.unsaved[unsavedKey(sideFiles, "", "", "/tmp/demo/both.go")]; ok {
		t.Fatal("shadowed legacy sideFiles entry was not removed when editor entry restored")
	}
	// Reopening both.go cleanly must not resurrect the old legacy text.
	fvFresh := &fileView{pane: "e3", path: "/tmp/demo/both.go", rel: "both.go"}
	a.showFile(fvFresh, []byte("package both // saved\n"))
	if got := bufferText(fvFresh.st.Buffer); got != "package both // saved\n" || fvFresh.st.Buffer.Modified() {
		t.Fatalf("reopened both.go resurrected stale text %q (modified=%v)", got, fvFresh.st.Buffer.Modified())
	}
}

func TestBackupMultiSessionEditorsAndChangesViews(t *testing.T) {
	a := testApp(t)
	s1, fv1 := withEditorPane(a, "e1", "/tmp/demo/main.go", "main.go", false)
	fv1.hash = "h1"
	fv1.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// local s1\n"})

	// Second session on a remote host with the same file path.
	box := &host{name: "devbox", conn: connReady, loaded: true}
	a.hosts = append(a.hosts, box)
	s2 := proto.Session{
		ID: "s2", Project: "p2", Name: "remote",
		Panes: []proto.Pane{{ID: "e2", File: "/tmp/demo/main.go", Rel: "main.go", Dir: "/tmp/demo", Status: proto.Idle}},
		Focus: "e2",
	}
	a.mergeState(box, proto.State{
		Projects: []proto.Project{{ID: "p2", Name: "demo", Dir: "/tmp/demo"}},
		Sessions: []proto.Session{s2},
	})
	ep2 := a.ensureEditor(&a.session("s2").Panes[0])
	ep2.file.fetched = time.Now()
	ep2.file.hash = "h2"
	showFileText(ep2.file, "package remote\n")
	ep2.file.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// remote s2\n"})

	// Changes Diff Viewer open on s1 with a dirty diff.
	s1 = a.session("s1")
	s1.Panes[0].Git = &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main"}
	a.side.views = map[string]*sideView{"s1": {kind: sideChanges}}
	scope := changesScope(&s1.Panes[0], git.BaseHead)
	a.side.changes.base = git.BaseHead
	sf := &sideFile{pane: "a", scope: scope, root: "/tmp/demo", f: proto.GitFile{Path: "diff.go"}}
	a.showText(sf, proto.GitText{Old: "package demo\n", New: "package demo\n", Hash: "h3"})
	sf.d.New.Edit(editor.Edit{Start: 0, End: 0, Text: "// diff\n"})
	a.side.changes.files = map[string]*sideFile{scope + "|diff.go": sf}

	// backupSig must stay deterministic with same-path editors across hosts.
	sig := a.backupSig()
	for range 100 {
		if got := a.backupSig(); got != sig {
			t.Fatalf("backupSig fluctuated: %q vs %q", sig, got)
		}
	}

	// Hot-exit writes unsaved.json with no confirmation prompt.
	a.backupOnQuit()
	if a.confirm != nil {
		t.Fatalf("backupOnQuit prompted %+v", a.confirm)
	}

	// Reload in a fresh App instance.
	b := newApp()
	if len(b.side.views) != 1 || b.side.views["s1"] == nil || b.side.views["s1"].kind != sideChanges {
		t.Fatalf("restored views = %+v, want only s1 sideChanges", b.side.views)
	}
	if len(b.side.backup.unsaved) != 3 {
		t.Fatalf("restored unsaved count = %d, want 3: %+v", len(b.side.backup.unsaved), b.side.backup.unsaved)
	}

	// Reopened Editor Panes restore their respective host's unsaved buffer and hash.
	b.hosts = append(b.hosts, &host{name: "devbox", conn: connReady, loaded: true})
	b.st = a.st
	b.owner = map[string]*host{"s1": b.local(), "a": b.local(), "e1": b.local(), "s2": b.hosts[1], "e2": b.hosts[1]}
	rp1 := b.ensureEditor(b.session("s1").PaneByID("e1"))
	b.showFile(rp1.file, []byte("package auth\n"))
	if !strings.HasPrefix(bufferText(rp1.file.st.Buffer), "// local s1\n") || rp1.file.hash != "h1" {
		t.Fatalf("local e1 restored %q (hash=%q)", bufferText(rp1.file.st.Buffer), rp1.file.hash)
	}
	rp2 := b.ensureEditor(b.session("s2").PaneByID("e2"))
	b.showFile(rp2.file, []byte("package remote\n"))
	if !strings.HasPrefix(bufferText(rp2.file.st.Buffer), "// remote s2\n") || rp2.file.hash != "h2" {
		t.Fatalf("remote e2 restored %q (hash=%q)", bufferText(rp2.file.st.Buffer), rp2.file.hash)
	}
}
