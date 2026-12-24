package daemon

import (
	"bytes"
	"encoding/json"
	"log"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
)

// callRPC calls a method of kerod's control protocol, as a client does.
func callRPC(t *testing.T, d *Daemon, method string, params any) (any, error) {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		var err error
		raw, err = json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
	}
	return d.call(&controlConn{done: make(chan struct{})}, method, raw)
}

// mustRPC is callRPC, failing the test on an error.
func mustRPC(t *testing.T, d *Daemon, method string, params any) any {
	t.Helper()
	res, err := callRPC(t, d, method, params)
	if err != nil {
		t.Fatalf("%s %+v: %v", method, params, err)
	}
	return res
}

// openEditorRPC calls pane.editor, failing the test on an error.
func openEditorRPC(t *testing.T, d *Daemon, p proto.EditorParams) proto.Session {
	t.Helper()
	return mustRPC(t, d, "pane.editor", p).(proto.Session)
}

func countPreview(panes []proto.Pane) int {
	n := 0
	for _, p := range panes {
		if p.Editor() && p.Preview {
			n++
		}
	}
	return n
}

// paneInfo is a pane as the clients see it, from whichever session.
func paneInfo(t *testing.T, d *Daemon, id string) proto.Pane {
	t.Helper()
	for _, s := range d.state().Sessions {
		if p := s.PaneByID(id); p != nil {
			return *p
		}
	}
	t.Fatalf("no pane %s", id)
	return proto.Pane{}
}

// sessionOf is a session as the clients see it.
func sessionOf(t *testing.T, d *Daemon, id string) proto.Session {
	t.Helper()
	for _, s := range d.state().Sessions {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no session %s", id)
	return proto.Session{}
}

// editorTestSession is a session of two browser panes, one above the
// other, for editor panes to open beside: a browser pane runs no shell.
func editorTestSession(t *testing.T, d *Daemon, dir string) (sid, top, bottom string) {
	t.Helper()
	s, err := d.create(proto.CreateParams{Dir: dir, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	top = s.Panes[0].ID
	s, err = d.split(proto.CreateParams{Split: top, Direction: "down", URL: "http://localhost:3001"})
	if err != nil {
		t.Fatal(err)
	}
	return s.ID, top, s.CreatedPane
}

// pane.editor refuses an empty or relative file, a session that is not
// there, and a Files root that is no directory.
func TestOpenEditorRefusesWhatItCannotOpen(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	for _, p := range []proto.EditorParams{
		{Session: sid},
		{Session: sid, File: "pkg/a.go"},
		{Session: "missing", File: filepath.Join(root, "a.go")},
		{Session: sid, File: filepath.Join(root, "a.go"), Dir: filepath.Join(root, "missing")},
	} {
		if _, err := callRPC(t, d, "pane.editor", p); err == nil {
			t.Errorf("pane.editor %+v opened", p)
		}
	}
	if n := len(sessionOf(t, d, sid).Panes); n != 2 {
		t.Errorf("%d panes after refusals, want 2", n)
	}
}

// A new editor pane goes right of all of the layout, taking the ratio
// asked, the focus, and the zoom away; a second goes right of that.
func TestOpenEditorWrapsTheLayoutOnTheRight(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, top, bottom := editorTestSession(t, d, root)
	mustRPC(t, d, "zoom", proto.FocusParams{Session: sid, Pane: top})

	fileA := filepath.Join(root, "pkg", "a.go")
	got := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA, Rel: "pkg/a.go", Dir: root, Ratio: 0.4})
	e1 := got.CreatedPane
	if e1 == "" || got.Focus != e1 || got.Zoomed != "" {
		t.Fatalf("created=%q focus=%q zoomed=%q", e1, got.Focus, got.Zoomed)
	}
	l := got.Layout
	if l == nil || !l.Row || math.Abs(l.Ratio-0.6) > 1e-9 {
		t.Fatalf("layout root %+v, want a row giving the left 0.6", l)
	}
	if l.A.Row || !slices.Equal(l.A.Panes(), []string{top, bottom}) || !l.B.Leaf() || l.B.Pane != e1 {
		t.Fatalf("layout %+v, want [%s over %s] | %s", l, top, bottom, e1)
	}
	ep := got.PaneByID(e1)
	if ep == nil || !ep.Editor() || !ep.Preview || ep.File != fileA || ep.Rel != "pkg/a.go" || ep.Dir != root || ep.Status != proto.Idle {
		t.Fatalf("editor pane %+v", ep)
	}
	if pn := d.findPane(e1); pn.term != nil || pn.proc != nil {
		t.Fatal("an editor pane has a terminal")
	}

	before := got.Layout
	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "pkg", "c.go"), Dir: root, Ratio: 0.35, Pin: true})
	e2 := got.CreatedPane
	l = got.Layout
	if !l.Row || math.Abs(l.Ratio-0.65) > 1e-9 || !l.A.SameShape(before) || math.Abs(l.A.Ratio-before.Ratio) > 1e-9 {
		t.Fatalf("layout %+v, want the last one, then %s, with 0.65 on the left", l, e2)
	}
	if !l.B.Leaf() || l.B.Pane != e2 {
		t.Fatalf("right of the layout %+v, want %s", l.B, e2)
	}
}

// Opening another file as a preview shows it in the preview editor pane,
// in its place: the same pane, the same layout, its Files root kept when
// none is given.
func TestOpenEditorReplacesThePreviewInPlace(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, top, _ := editorTestSession(t, d, root)
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "pkg", "a.go"), Dir: root, Ratio: 0.4}).CreatedPane
	layout := sessionOf(t, d, sid).Layout

	mustRPC(t, d, "zoom", proto.FocusParams{Session: sid, Pane: top})
	fileB := filepath.Join(root, "pkg", "b.go")
	got := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileB, Rel: "pkg/b.go"})
	if got.CreatedPane != e1 || len(got.Panes) != 3 || got.Focus != e1 || got.Zoomed != "" {
		t.Fatalf("created=%q panes=%d focus=%q zoomed=%q, want %s again", got.CreatedPane, len(got.Panes), got.Focus, got.Zoomed, e1)
	}
	if !got.Layout.SameShape(layout) || math.Abs(got.Layout.Ratio-layout.Ratio) > 1e-9 {
		t.Errorf("layout %+v, want it as it was, %+v", got.Layout, layout)
	}
	if ep := got.PaneByID(e1); ep.File != fileB || ep.Rel != "pkg/b.go" || ep.Dir != root || !ep.Preview {
		t.Errorf("preview editor pane %+v", ep)
	}

	other := t.TempDir()
	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(other, "c.go"), Rel: "c.go", Dir: other})
	if ep := got.PaneByID(e1); got.CreatedPane != e1 || ep.Dir != other {
		t.Errorf("preview editor pane %+v, want it anchored to %s", ep, other)
	}
}

// A pinned editor pane opens beside the preview editor pane, which stays;
// the next preview replaces the preview, never the pinned pane: a session
// keeps one preview editor pane.
func TestOpenEditorPinnedKeepsThePreview(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	fileA := filepath.Join(root, "a.go")
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA, Dir: root}).CreatedPane

	fileC := filepath.Join(root, "c.go")
	got := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileC, Dir: root, Pin: true})
	e2 := got.CreatedPane
	if e2 == e1 || len(got.Panes) != 4 || countPreview(got.Panes) != 1 {
		t.Fatalf("pinned=%q panes=%d previews=%d", e2, len(got.Panes), countPreview(got.Panes))
	}
	if p := got.PaneByID(e2); p.Preview || p.File != fileC {
		t.Errorf("pinned editor pane %+v", p)
	}
	if p := got.PaneByID(e1); !p.Preview || p.File != fileA {
		t.Errorf("preview editor pane %+v, want it as it was", p)
	}

	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "d.go"), Dir: root})
	if got.CreatedPane != e1 || len(got.Panes) != 4 || countPreview(got.Panes) != 1 || got.PaneByID(e2).File != fileC {
		t.Errorf("next preview went to %q, panes=%d previews=%d", got.CreatedPane, len(got.Panes), countPreview(got.Panes))
	}
}

// A file open already is focused where it is, never opened twice: pinned
// when asked to pin, a preview still when not; KeepFocus leaves the focus
// but still takes the zoom away.
func TestOpenEditorFocusesAnOpenFile(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, top, bottom := editorTestSession(t, d, root)
	fileA, fileC := filepath.Join(root, "a.go"), filepath.Join(root, "c.go")
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA, Dir: root}).CreatedPane
	e2 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileC, Dir: root, Pin: true}).CreatedPane

	mustRPC(t, d, "zoom", proto.FocusParams{Session: sid, Pane: bottom})
	got := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA})
	if got.CreatedPane != e1 || got.Focus != e1 || got.Zoomed != "" || len(got.Panes) != 4 || !got.PaneByID(e1).Preview {
		t.Fatalf("created=%q focus=%q zoomed=%q panes=%d preview=%v", got.CreatedPane, got.Focus, got.Zoomed, len(got.Panes), got.PaneByID(e1).Preview)
	}

	mustRPC(t, d, "zoom", proto.FocusParams{Session: sid, Pane: top})
	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileC, KeepFocus: true})
	if got.CreatedPane != e2 || got.Focus != top || got.Zoomed != "" {
		t.Fatalf("KeepFocus: created=%q focus=%q zoomed=%q, want %s, %s and none", got.CreatedPane, got.Focus, got.Zoomed, e2, top)
	}

	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA, Pin: true})
	if got.CreatedPane != e1 || len(got.Panes) != 4 || got.PaneByID(e1).Preview || countPreview(got.Panes) != 0 {
		t.Fatalf("pinning an open preview: created=%q panes=%d previews=%d", got.CreatedPane, len(got.Panes), countPreview(got.Panes))
	}
}

// An editor pane opened with no Files root anchors to the session's
// worktree, else its focused pane's directory, else its project's (ADR
// 0001), for git polling and the panes split from it to work in.
func TestOpenEditorAnchorsToTheFilesRoot(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	sid, top, _ := editorTestSession(t, d, sub)
	mustRPC(t, d, "focus", proto.FocusParams{Session: sid, Pane: top})

	got := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(sub, "a.go"), Pin: true})
	if dir := got.PaneByID(got.CreatedPane).Dir; dir != sub {
		t.Errorf("anchored to %q, want the focused pane's %q", dir, sub)
	}

	mustRPC(t, d, "focus", proto.FocusParams{Session: sid, Pane: top})
	pn := d.findPane(top)
	pn.mu.Lock()
	pn.info.Dir = ""
	pn.mu.Unlock()
	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "b.go"), Pin: true})
	if dir := got.PaneByID(got.CreatedPane).Dir; dir != root {
		t.Errorf("anchored to %q, want the project's %q", dir, root)
	}

	wt := t.TempDir()
	d.mu.Lock()
	d.findSessionLocked(sid).worktree = &proto.Worktree{Path: wt}
	d.mu.Unlock()
	got = openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(wt, "c.go"), Pin: true})
	if dir := got.PaneByID(got.CreatedPane).Dir; dir != wt {
		t.Errorf("anchored to %q, want the worktree's %q", dir, wt)
	}
}

// pane.pin makes a preview editor pane pinned, leaves a pinned one so,
// and refuses another kind of pane.
func TestPinEditorPane(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, top, _ := editorTestSession(t, d, root)
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "a.go"), Dir: root}).CreatedPane

	mustRPC(t, d, "pane.pin", proto.PinParams{ID: e1})
	if paneInfo(t, d, e1).Preview {
		t.Error("pane.pin left the pane a preview")
	}
	mustRPC(t, d, "pane.pin", proto.PinParams{ID: e1})
	if paneInfo(t, d, e1).Preview {
		t.Error("pinning again made the pane a preview")
	}
	if _, err := callRPC(t, d, "pane.pin", proto.PinParams{ID: top}); err == nil || !strings.Contains(err.Error(), "browser") {
		t.Errorf("pane.pin of a browser pane: %v", err)
	}
	if _, err := callRPC(t, d, "pane.pin", proto.PinParams{ID: "missing"}); err == nil {
		t.Error("pane.pin of no pane")
	}
}

// pane.file follows the rename of a file, and of a folder, in the editor
// panes showing it, their Rel from their Files root; a folder of a name
// that only begins the same stays.
func TestRenameEditorFile(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	fileB, fileC := filepath.Join(root, "pkg", "b.go"), filepath.Join(root, "pkg", "c.go")
	sibling := filepath.Join(root, "pkg2", "keep.go")
	eB := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileB, Rel: "pkg/b.go", Dir: root}).CreatedPane
	eC := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileC, Rel: "pkg/c.go", Dir: root, Pin: true}).CreatedPane
	eS := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: sibling, Rel: "pkg2/keep.go", Dir: root, Pin: true}).CreatedPane

	renamed := filepath.Join(root, "pkg", "b_renamed.go")
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: fileB, To: renamed, FromRel: "pkg/b.go", ToRel: "pkg/b_renamed.go"})
	if p := paneInfo(t, d, eB); p.File != renamed || p.Rel != "pkg/b_renamed.go" || p.Dir != root {
		t.Errorf("after renaming the file: %+v", p)
	}
	if p := paneInfo(t, d, eC); p.File != fileC || p.Rel != "pkg/c.go" {
		t.Errorf("another file's pane changed: %+v", p)
	}

	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: filepath.Join(root, "pkg"), To: filepath.Join(root, "lib"), FromRel: "pkg", ToRel: "lib"})
	for id, want := range map[string]string{eB: "lib/b_renamed.go", eC: "lib/c.go"} {
		if p := paneInfo(t, d, id); p.File != filepath.Join(root, filepath.FromSlash(want)) || p.Rel != want || p.Dir != root {
			t.Errorf("after renaming the folder: %+v, want %s", p, want)
		}
	}
	if p := paneInfo(t, d, eS); p.File != sibling || p.Rel != "pkg2/keep.go" {
		t.Errorf("renaming pkg moved pkg2: %+v", p)
	}
}

// Renaming the folder an editor pane is anchored to, or a folder it is
// in, moves its Dir with its File, so git polling and splits keep working
// and Rel keeps its folders (ADR 0001).
func TestRenameEditorFileMovesItsFilesRoot(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	lib := filepath.Join(root, "lib")
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	sid, _, _ := editorTestSession(t, d, root)
	nested := filepath.Join(lib, "lib", "nested.go")
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: nested, Rel: "lib/nested.go", Dir: lib, Pin: true}).CreatedPane

	core := filepath.Join(root, "core")
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: lib, To: core, FromRel: "lib", ToRel: "core"})
	if p := paneInfo(t, d, e1); p.File != filepath.Join(core, "lib", "nested.go") || p.Dir != core || p.Rel != "lib/nested.go" {
		t.Errorf("after renaming its Files root: %+v", p)
	}

	moved := root + "-moved"
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: root, To: moved})
	if p := paneInfo(t, d, e1); p.File != filepath.Join(moved, "core", "lib", "nested.go") || p.Dir != filepath.Join(moved, "core") || p.Rel != "lib/nested.go" {
		t.Errorf("after renaming a folder its Files root is in: %+v", p)
	}
}

// An editor pane whose File is not inside its Dir takes its Rel from the
// rename as the Files tree saw it, when that still names its file; else
// it loses its Rel rather than keep a name the file no longer has.
func TestRenameEditorFileRelWithoutFilesRoot(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	file := filepath.Join(root, "a", "a", "x.go")
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: file, Rel: "a/a/x.go", Dir: root, Pin: true}).CreatedPane
	pn := d.findPane(e1)
	setRel := func(rel string) {
		pn.mu.Lock()
		pn.info.Dir, pn.info.Rel = "", rel
		pn.mu.Unlock()
	}
	setRel("a/a/x.go")

	y := filepath.Join(root, "a", "a", "y.go")
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: file, To: y, FromRel: "a/a/x.go", ToRel: "a/a/y.go"})
	if p := paneInfo(t, d, e1); p.File != y || p.Rel != "a/a/y.go" {
		t.Errorf("rename with the tree's paths: %+v", p)
	}

	z := filepath.Join(root, "a", "a", "z.go")
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: y, To: z})
	if p := paneInfo(t, d, e1); p.File != z || p.Rel != "" {
		t.Errorf("rename without the tree's paths: %+v, want no Rel", p)
	}

	// The tree rooted at a/ renames a/a to a/b: its a matches the pane's
	// Rel, rooted elsewhere, which would come out b/a/z.go.
	setRel("a/a/z.go")
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: filepath.Join(root, "a", "a"), To: filepath.Join(root, "a", "b"), FromRel: "a", ToRel: "b"})
	if p := paneInfo(t, d, e1); p.File != filepath.Join(root, "a", "b", "z.go") || p.Rel != "" {
		t.Errorf("rename by a tree of another root: %+v, want no Rel", p)
	}
}

// pane.file refuses a rename of no paths, of relative ones, and of a
// volume's root, which would match every open file.
func TestRenameEditorFileRefusesRoots(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	file := filepath.Join(root, "a.go")
	e1 := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: file, Dir: root, Pin: true}).CreatedPane

	volume := filepath.VolumeName(root) + string(filepath.Separator)
	for _, p := range []proto.FileRenameParams{
		{From: volume, To: filepath.Join(volume, "moved")},
		{From: root, To: volume},
		{From: "a", To: "b"},
		{From: file},
	} {
		if _, err := callRPC(t, d, "pane.file", p); err == nil {
			t.Errorf("pane.file %+v renamed", p)
		}
	}
	if p := paneInfo(t, d, e1); p.File != file || p.Dir != root {
		t.Errorf("a refused rename moved the pane: %+v", p)
	}
}

// A path moves with a folder only when it is in it, as the host's paths
// go: a backslash separates on Windows alone, where case doesn't matter.
func TestRewritePath(t *testing.T) {
	type rewrite struct{ p, from, to, want string }
	cases := []rewrite{
		{"/a/b", "/a/b", "/a/c", "/a/c"},
		{"/a/b/x.go", "/a/b", "/a/c", "/a/c/x.go"},
		{"/a/bc/x.go", "/a/b", "/a/c", "/a/bc/x.go"},
		{"", "/a/b", "/a/c", ""},
	}
	if runtime.GOOS == "windows" {
		cases = append(cases,
			rewrite{`c:\A\B\x.go`, `C:\a\b`, `C:\a\c`, `C:\a\c\x.go`},
			rewrite{`C:\a\b/x.go`, `C:\a\b`, `C:\a\c`, `C:\a\c/x.go`},
			rewrite{`C:\a\bc\x.go`, `C:\a\b`, `C:\a\c`, `C:\a\bc\x.go`},
		)
	} else {
		cases = append(cases, rewrite{`/a/b\c`, "/a/b", "/a/c", `/a/b\c`})
	}
	for _, c := range cases {
		p, from, to, want := c.p, c.from, c.to, c.want
		if runtime.GOOS == "windows" && !strings.Contains(c.from, `:`) {
			p, from, to, want = filepath.FromSlash(p), filepath.FromSlash(from), filepath.FromSlash(to), filepath.FromSlash(want)
		}
		if got, _ := rewritePath(p, from, to); got != want {
			t.Errorf("rewritePath(%q, %q, %q) = %q, want %q", p, from, to, got, want)
		}
	}

	roots := map[string]bool{string(filepath.Separator): true, filepath.FromSlash("/a"): false}
	if runtime.GOOS == "windows" {
		roots[`C:\`] = true
		roots[`\\host\share\`] = true
	}
	for path, want := range roots {
		if got := volumeRoot(path); got != want {
			t.Errorf("volumeRoot(%q) = %v, want %v", path, got, want)
		}
	}

	a := filepath.FromSlash("/a")
	for target, want := range map[string]string{
		filepath.FromSlash("/a/b/c.go"): "b/c.go",
		filepath.FromSlash("/ab/c.go"):  "",
		a:                               "",
	} {
		if got := relativeToDir(a, target); got != want {
			t.Errorf("relativeToDir(%q, %q) = %q, want %q", a, target, got, want)
		}
	}
	if got := relativeToDir(string(filepath.Separator), filepath.FromSlash("/a/b")); got != "a/b" {
		t.Errorf("relativeToDir of the root = %q, want a/b", got)
	}
}

// A rename onto a file another editor pane of the session shows closes the
// preview of the two, its focus going to the pane left; two pinned editor
// panes of the file both stay, for the app to ask about unsaved edits.
func TestRenameEditorFileOntoAnOpenFile(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	fileA, fileB := filepath.Join(root, "a.go"), filepath.Join(root, "b.go")
	preview := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileA, Dir: root}).CreatedPane
	pinned := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileB, Dir: root, Pin: true}).CreatedPane
	mustRPC(t, d, "focus", proto.FocusParams{Session: sid, Pane: preview})

	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: fileB, To: fileA})
	s := sessionOf(t, d, sid)
	if s.PaneByID(preview) != nil || len(s.Panes) != 3 {
		t.Fatalf("panes %+v, want the preview closed", s.Panes)
	}
	if p := s.PaneByID(pinned); p.File != fileA || s.Focus != pinned {
		t.Errorf("pinned editor pane %+v, focus %q, want %s on a.go", p, s.Focus, pinned)
	}

	fileC, fileD := filepath.Join(root, "c.go"), filepath.Join(root, "d.go")
	eC := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileC, Dir: root, Pin: true}).CreatedPane
	eD := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: fileD, Dir: root, Pin: true}).CreatedPane
	mustRPC(t, d, "pane.file", proto.FileRenameParams{From: fileD, To: fileC})
	if paneInfo(t, d, eC).File != fileC || paneInfo(t, d, eD).File != fileC {
		t.Error("two pinned editor panes of one file did not both stay")
	}
}

// An editor pane runs no shell: the terminal's calls leave it be, send,
// restart and the browser's calls refuse it as an editor's, and read
// gives its file.
func TestEditorPaneTakesNoTerminalCalls(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	file := filepath.Join(root, "README.md")
	eid := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: file, Rel: "README.md", Dir: root, Pin: true}).CreatedPane
	ep := d.findPane(eid)

	ep.resize(80, 24, 8, 16)
	ep.clear(proto.ClearScreen)
	if ep.tick(time.Now()) {
		t.Error("an editor pane ticked a change")
	}
	if _, _, _, ok := ep.attach(newAttachment(nil)); ok {
		t.Error("attached to an editor pane")
	}
	if h := ep.history(true); h != nil {
		t.Error("an editor pane has a history")
	}
	for method, params := range map[string]any{
		"send":    proto.SendParams{ID: eid, Data: "hi"},
		"restart": proto.IDParams{ID: eid},
		"browser": proto.BrowserParams{ID: eid, Op: "text"},
	} {
		if _, err := callRPC(t, d, method, params); err == nil || !strings.Contains(err.Error(), "an editor") {
			t.Errorf("%s to an editor pane: %v", method, err)
		}
	}
	if _, err := callRPC(t, d, "pane.page", proto.PageParams{ID: eid, URL: "https://kero.sh"}); err == nil {
		t.Error("pane.page took an editor pane")
	}
	res := mustRPC(t, d, "read", proto.ReadParams{ID: eid}).(proto.ReadResult)
	if res.Text != file+"\n" {
		t.Errorf("read %q, want %q", res.Text, file+"\n")
	}
}

// A client attaching to an editor pane over the socket is refused, as one
// attaching to a browser pane is: it has no terminal.
func TestAttachToEditorPaneIsRefused(t *testing.T) {
	d := testDaemon(t)
	d.clients = map[*proto.ClientInfo]struct{}{}
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	eid := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "a.go"), Dir: root, Pin: true}).CreatedPane

	client, server := net.Pipe()
	defer client.Close()
	go d.serve(server, identity{peer: "test", via: "unix"})
	client.SetDeadline(time.Now().Add(10 * time.Second))
	if err := json.NewEncoder(client).Encode(proto.Hello{Kind: "attach", Version: proto.Version, Session: eid}); err != nil {
		t.Fatal(err)
	}
	var welcome proto.Welcome
	if err := json.NewDecoder(client).Decode(&welcome); err != nil {
		t.Fatal(err)
	}
	if welcome.Error == "" {
		t.Errorf("attached to an editor pane: %+v", welcome)
	}
}

// Closing every other pane leaves a session of an editor pane alone, a
// split of which is a terminal in its Files root; closing its last pane
// closes the session.
func TestEditorOnlySession(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	s, err := d.create(proto.CreateParams{Dir: root, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.removeSession(s.ID) })
	eid := openEditorRPC(t, d, proto.EditorParams{Session: s.ID, File: filepath.Join(root, "README.md"), Dir: root, Pin: true}).CreatedPane

	mustRPC(t, d, "pane.close", proto.IDParams{ID: s.Panes[0].ID})
	st := d.state()
	if len(st.Sessions) != 1 || len(st.Sessions[0].Panes) != 1 || st.Sessions[0].Panes[0].ID != eid {
		t.Fatalf("sessions %+v, want one of %s alone", st.Sessions, eid)
	}

	split := mustRPC(t, d, "split", proto.CreateParams{Split: eid}).(proto.Session)
	tp := split.PaneByID(split.CreatedPane)
	if tp == nil || tp.PaneKind() != proto.TerminalPane || tp.Dir != root {
		t.Fatalf("split pane %+v, want a terminal in %q", tp, root)
	}

	mustRPC(t, d, "pane.close", proto.IDParams{ID: split.CreatedPane})
	mustRPC(t, d, "pane.close", proto.IDParams{ID: eid})
	if got := d.state().Sessions; len(got) != 0 {
		t.Fatalf("sessions %+v after closing the last editor pane", got)
	}
}

// Editor panes come back from state.json where they were, on their file,
// in their Files root and mode, with no shell started and no history read.
func TestEditorPanePersistence(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	s, err := d.create(proto.CreateParams{Dir: root, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	file1, file2 := filepath.Join(root, "internal", "a.go"), filepath.Join(root, "internal", "b.go")
	ePreview := openEditorRPC(t, d, proto.EditorParams{Session: s.ID, File: file1, Rel: "internal/a.go", Dir: root, Ratio: 0.4}).CreatedPane
	ePinned := openEditorRPC(t, d, proto.EditorParams{Session: s.ID, File: file2, Rel: "internal/b.go", Dir: root, Ratio: 0.35, Pin: true}).CreatedPane
	mustRPC(t, d, "pane.close", proto.IDParams{ID: s.Panes[0].ID})
	before := d.state().Sessions[0]
	d.saveState()

	var logs bytes.Buffer
	r := testDaemon(t)
	r.dir = d.dir
	r.log = log.New(&logs, "", 0)
	r.restore()

	if strings.Contains(logs.String(), "history") {
		t.Errorf("restoring editor panes logged of histories: %s", logs.String())
	}
	st := r.state()
	if len(st.Sessions) != 1 || len(st.Sessions[0].Panes) != 2 {
		t.Fatalf("restored sessions %+v", st.Sessions)
	}
	after := st.Sessions[0]
	if !after.Layout.SameShape(before.Layout) || math.Abs(after.Layout.Ratio-before.Layout.Ratio) > 1e-9 {
		t.Errorf("restored layout %+v, want %+v", after.Layout, before.Layout)
	}
	for id, want := range map[string]proto.Pane{
		ePreview: {File: file1, Rel: "internal/a.go", Preview: true},
		ePinned:  {File: file2, Rel: "internal/b.go"},
	} {
		p := after.PaneByID(id)
		if p == nil || p.File != want.File || p.Rel != want.Rel || p.Preview != want.Preview || p.Dir != root || p.Status != proto.Idle || !p.Restored {
			t.Errorf("restored editor pane %+v, want %+v in %s", p, want, root)
		}
		if pn := r.findPane(id); pn.term != nil || pn.proc != nil {
			t.Errorf("restored editor pane %s has a terminal", id)
		}
	}
}

// A state.json with two preview editor panes in a session, as no kerod
// writes, comes back with the first a preview and the other pinned.
func TestRestoreKeepsOnePreview(t *testing.T) {
	d := testDaemon(t)
	root := d.projects[0].Dir
	sid, _, _ := editorTestSession(t, d, root)
	first := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "a.go"), Dir: root}).CreatedPane
	second := openEditorRPC(t, d, proto.EditorParams{Session: sid, File: filepath.Join(root, "b.go"), Dir: root, Pin: true}).CreatedPane
	pn := d.findPane(second)
	pn.mu.Lock()
	pn.info.Preview = true
	pn.mu.Unlock()
	d.saveState()

	r := testDaemon(t)
	r.dir = d.dir
	r.restore()
	s := r.state().Sessions[0]
	if countPreview(s.Panes) != 1 || !s.PaneByID(first).Preview || s.PaneByID(second).Preview {
		t.Errorf("restored panes %+v, want %s alone a preview", s.Panes, first)
	}
}

// kerod's git polling and git calls work in a session of an editor pane
// alone, in the Files root it is anchored to.
func TestEditorOnlySessionGitFollowAndGitOf(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repoDir := realPath(t, t.TempDir())
	gitIn(t, repoDir, "init", "-q")
	file := filepath.Join(repoDir, "hello.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repoDir, "add", "hello.txt")
	gitIn(t, repoDir, "commit", "-q", "-m", "init")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d := testDaemon(t)
	d.quit = make(chan struct{})
	d.git = newGitFollow(d)
	d.projects = []proto.Project{{ID: "pr", Name: "repo", Dir: repoDir}}

	s, err := d.create(proto.CreateParams{Dir: repoDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.removeSession(s.ID) })
	eid := openEditorRPC(t, d, proto.EditorParams{Session: s.ID, File: file, Rel: "hello.txt", Dir: repoDir, Pin: true}).CreatedPane
	mustRPC(t, d, "pane.close", proto.IDParams{ID: s.Panes[0].ID})

	d.git.look(time.Now())
	st := d.state()
	if len(st.Sessions) != 1 || len(st.Sessions[0].Panes) != 1 {
		t.Fatalf("sessions %+v, want one of an editor pane alone", st.Sessions)
	}
	ep := st.Sessions[0].PaneByID(eid)
	if ep == nil || ep.Git == nil || ep.Git.Files != 1 {
		t.Fatalf("editor pane's git %+v, want one file changed", ep)
	}

	changes := mustRPC(t, d, "git.changes", proto.GitParams{Pane: s.ID, Base: "head"}).(proto.GitChanges)
	if len(changes.Files) != 1 || changes.Files[0].Path != "hello.txt" {
		t.Errorf("git.changes files %+v, want [hello.txt]", changes.Files)
	}
}
