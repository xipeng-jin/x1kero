package daemon

import (
	"bytes"
	"encoding/json"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
)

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

func countPreview(panes []proto.Pane) int {
	n := 0
	for _, p := range panes {
		if p.Editor() && p.Preview {
			n++
		}
	}
	return n
}

func TestEditorPaneRPCs(t *testing.T) {
	d := testDaemon(t)
	rootDir := d.projects[0].Dir

	// Seed a session with two vertically split panes (using browser panes to keep the test fast and shell-free).
	s, err := d.create(proto.CreateParams{Dir: rootDir, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	p1 := s.Panes[0].ID
	s, err = d.split(proto.CreateParams{Split: p1, Direction: "down", URL: "http://localhost:3001"})
	if err != nil {
		t.Fatal(err)
	}
	p2 := s.CreatedPane

	// Validation: empty file or unknown session fail cleanly.
	if _, err := callRPC(t, d, "pane.editor", proto.EditorParams{Session: s.ID}); err == nil {
		t.Fatal("pane.editor accepted empty file")
	}
	if _, err := callRPC(t, d, "pane.editor", proto.EditorParams{Session: "missing", File: filepath.Join(rootDir, "a.go")}); err == nil {
		t.Fatal("pane.editor accepted unknown session")
	}

	// Zoom p1 so we verify pane.editor clears Zoomed.
	if _, err := callRPC(t, d, "zoom", proto.FocusParams{Session: s.ID, Pane: p1}); err != nil {
		t.Fatal(err)
	}

	// 1. Open first file as Preview: wraps entire root (p1 / p2) on the right with requested ratio.
	fileA := filepath.Join(rootDir, "pkg", "a.go")
	res, err := callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: fileA, Rel: "pkg/a.go", Dir: rootDir, Ratio: 0.4,
	})
	if err != nil {
		t.Fatalf("pane.editor first: %v", err)
	}
	got := res.(proto.Session)
	e1 := got.CreatedPane
	if e1 == "" {
		t.Fatal("pane.editor returned empty CreatedPane")
	}
	if got.Focus != e1 {
		t.Errorf("Focus = %q, want %q", got.Focus, e1)
	}
	if got.Zoomed != "" {
		t.Errorf("Zoomed = %q, want cleared", got.Zoomed)
	}
	if got.Layout == nil || !got.Layout.Row || math.Abs(got.Layout.Ratio-0.6) > 1e-9 {
		t.Fatalf("layout root = %+v, want Row=true Ratio=0.6", got.Layout)
	}
	if got.Layout.A == nil || got.Layout.A.Row || !slices.Equal(got.Layout.A.Panes(), []string{p1, p2}) {
		t.Fatalf("layout left subtree = %+v, want vertical split [p1, p2]", got.Layout.A)
	}
	if got.Layout.B == nil || !got.Layout.B.Leaf() || got.Layout.B.Pane != e1 {
		t.Fatalf("layout right subtree = %+v, want leaf %q", got.Layout.B, e1)
	}
	ep1 := got.PaneByID(e1)
	if ep1 == nil || !ep1.Editor() || !ep1.Preview || ep1.File != fileA || ep1.Rel != "pkg/a.go" || ep1.Dir != rootDir || ep1.Status != proto.Idle {
		t.Fatalf("first editor pane = %+v", ep1)
	}
	if countPreview(got.Panes) != 1 {
		t.Fatalf("preview count = %d, want 1", countPreview(got.Panes))
	}

	// 2. Second non-pin call replaces the Preview Editor Pane in place (same ID, same layout).
	if _, err := callRPC(t, d, "zoom", proto.FocusParams{Session: s.ID, Pane: p1}); err != nil {
		t.Fatal(err)
	}
	fileB := filepath.Join(rootDir, "pkg", "b.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: fileB, Rel: "pkg/b.go",
	})
	if err != nil {
		t.Fatalf("pane.editor replace preview: %v", err)
	}
	got = res.(proto.Session)
	if got.CreatedPane != e1 {
		t.Errorf("replace preview created %q, want reuse of %q", got.CreatedPane, e1)
	}
	if len(got.Panes) != 3 {
		t.Errorf("pane count = %d, want 3", len(got.Panes))
	}
	if got.Zoomed != "" || got.Focus != e1 {
		t.Errorf("after replace: Focus=%q Zoomed=%q", got.Focus, got.Zoomed)
	}
	ep1 = got.PaneByID(e1)
	if ep1.File != fileB || ep1.Rel != "pkg/b.go" || ep1.Dir != rootDir || !ep1.Preview {
		t.Errorf("replaced preview editor pane = %+v", ep1)
	}
	if countPreview(got.Panes) != 1 {
		t.Fatalf("preview count = %d, want 1", countPreview(got.Panes))
	}

	// 3. Pin: true opens a new Pinned Editor Pane without clobbering existing Preview.
	fileC := filepath.Join(rootDir, "pkg", "c.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: fileC, Rel: "pkg/c.go", Dir: rootDir, Ratio: 0.35, Pin: true,
	})
	if err != nil {
		t.Fatalf("pane.editor pin new: %v", err)
	}
	got = res.(proto.Session)
	e2 := got.CreatedPane
	if e2 == "" || e2 == e1 {
		t.Fatalf("pinned pane ID = %q, want new pane distinct from %q", e2, e1)
	}
	if len(got.Panes) != 4 || countPreview(got.Panes) != 1 {
		t.Fatalf("panes=%d previews=%d, want 4 and 1", len(got.Panes), countPreview(got.Panes))
	}
	ep2 := got.PaneByID(e2)
	if ep2 == nil || !ep2.Editor() || ep2.Preview || ep2.File != fileC {
		t.Fatalf("pinned pane = %+v", ep2)
	}
	if !got.PaneByID(e1).Preview {
		t.Error("opening pinned editor pane clobbered existing preview editor pane")
	}

	// 4. Deduplication: opening an already-open Preview file with Pin: false focuses it without duplicating.
	if _, err := callRPC(t, d, "zoom", proto.FocusParams{Session: s.ID, Pane: p2}); err != nil {
		t.Fatal(err)
	}
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{Session: s.ID, File: fileB})
	if err != nil {
		t.Fatalf("pane.editor dedup focus: %v", err)
	}
	got = res.(proto.Session)
	if got.CreatedPane != e1 || got.Focus != e1 || got.Zoomed != "" || len(got.Panes) != 4 {
		t.Fatalf("dedup focus: created=%q focus=%q zoomed=%q panes=%d", got.CreatedPane, got.Focus, got.Zoomed, len(got.Panes))
	}
	if !got.PaneByID(e1).Preview {
		t.Error("dedup with Pin=false unexpectedly pinned preview editor pane")
	}

	// 5. Deduplication with Pin: true promotes Preview -> Pinned without duplicating.
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{Session: s.ID, File: fileB, Pin: true, KeepFocus: true})
	if err != nil {
		t.Fatalf("pane.editor dedup pin: %v", err)
	}
	got = res.(proto.Session)
	if got.CreatedPane != e1 || len(got.Panes) != 4 {
		t.Fatalf("dedup pin: created=%q panes=%d", got.CreatedPane, len(got.Panes))
	}
	if got.PaneByID(e1).Preview {
		t.Error("dedup with Pin=true did not promote preview editor pane")
	}
	if countPreview(got.Panes) != 0 {
		t.Errorf("preview count = %d, want 0", countPreview(got.Panes))
	}

	// 6. KeepFocus preserves existing focus when creating a new Preview pane.
	if _, err := callRPC(t, d, "focus", proto.FocusParams{Session: s.ID, Pane: p1}); err != nil {
		t.Fatal(err)
	}
	fileD := filepath.Join(rootDir, "pkg", "d.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: fileD, Rel: "pkg/d.go", Dir: rootDir, KeepFocus: true,
	})
	if err != nil {
		t.Fatalf("pane.editor keepFocus: %v", err)
	}
	got = res.(proto.Session)
	e3 := got.CreatedPane
	if got.Focus != p1 {
		t.Errorf("KeepFocus: Focus = %q, want %q", got.Focus, p1)
	}
	if !got.PaneByID(e3).Preview || countPreview(got.Panes) != 1 {
		t.Fatalf("new preview editor pane = %+v, previews=%d", got.PaneByID(e3), countPreview(got.Panes))
	}

	// 7. pane.pin promotes Preview -> Pinned, is idempotent, and rejects non-Editor panes.
	if _, err := callRPC(t, d, "pane.pin", proto.PinParams{ID: e3}); err != nil {
		t.Fatalf("pane.pin: %v", err)
	}
	if st := d.state(); st.Sessions[0].PaneByID(e3).Preview {
		t.Error("pane.pin did not clear Preview")
	}
	if _, err := callRPC(t, d, "pane.pin", proto.PinParams{ID: e3}); err != nil {
		t.Fatalf("pane.pin idempotent: %v", err)
	}
	if _, err := callRPC(t, d, "pane.pin", proto.PinParams{ID: p1}); err == nil {
		t.Error("pane.pin accepted non-editor pane")
	}

	// 8. pane.file: single-file rename and directory-prefix rename (ignoring sibling prefixes).
	siblingFile := filepath.Join(rootDir, "pkg2", "keep.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: siblingFile, Rel: "pkg2/keep.go", Dir: rootDir, Pin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	eSib := res.(proto.Session).CreatedPane

	// Single-file rename: pkg/b.go -> pkg/b_renamed.go.
	fileBRenamed := filepath.Join(rootDir, "pkg", "b_renamed.go")
	if _, err := callRPC(t, d, "pane.file", proto.FileRenameParams{
		From: fileB, To: fileBRenamed, FromRel: "pkg/b.go", ToRel: "pkg/b_renamed.go",
	}); err != nil {
		t.Fatalf("pane.file single: %v", err)
	}
	st := d.state().Sessions[0]
	if p := st.PaneByID(e1); p.File != fileBRenamed || p.Rel != "pkg/b_renamed.go" {
		t.Errorf("after single rename: %+v", p)
	}
	if p := st.PaneByID(e2); p.File != fileC {
		t.Errorf("unrelated pane changed: %+v", p)
	}

	// Directory-prefix rename: pkg -> lib (must rewrite b_renamed.go, c.go, d.go; must NOT touch pkg2/keep.go).
	if _, err := callRPC(t, d, "pane.file", proto.FileRenameParams{
		From: filepath.Join(rootDir, "pkg"), To: filepath.Join(rootDir, "lib"),
		FromRel: "pkg", ToRel: "lib",
	}); err != nil {
		t.Fatalf("pane.file dir: %v", err)
	}
	st = d.state().Sessions[0]
	if p := st.PaneByID(e1); p.File != filepath.Join(rootDir, "lib", "b_renamed.go") || p.Rel != "lib/b_renamed.go" {
		t.Errorf("dir rename e1 = %+v", p)
	}
	if p := st.PaneByID(e2); p.File != filepath.Join(rootDir, "lib", "c.go") || p.Rel != "lib/c.go" {
		t.Errorf("dir rename e2 = %+v", p)
	}
	if p := st.PaneByID(e3); p.File != filepath.Join(rootDir, "lib", "d.go") || p.Rel != "lib/d.go" {
		t.Errorf("dir rename e3 = %+v", p)
	}
	if p := st.PaneByID(eSib); p.File != siblingFile || p.Rel != "pkg2/keep.go" {
		t.Errorf("dir rename touched sibling prefix: %+v", p)
	}

	// Cross-session rename with a different anchored Dir computes Rel against that pane's own Dir,
	// and a root-only From ("/") never wildcard-matches open Editor Panes.
	libDir := filepath.Join(rootDir, "lib")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sOther, err := d.create(proto.CreateParams{Dir: libDir, URL: "http://localhost:3002"})
	if err != nil {
		t.Fatal(err)
	}
	nestedFile := filepath.Join(rootDir, "lib", "lib", "nested.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: sOther.ID, File: nestedFile, Rel: "lib/nested.go", Dir: filepath.Join(rootDir, "lib"), Pin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	eOther := res.(proto.Session).CreatedPane

	if _, err := callRPC(t, d, "pane.file", proto.FileRenameParams{
		From: filepath.Join(rootDir, "lib"), To: filepath.Join(rootDir, "core"),
		FromRel: "lib", ToRel: "core",
	}); err != nil {
		t.Fatalf("pane.file cross-session dir: %v", err)
	}
	otherSession := d.state().Sessions[1]
	if p := otherSession.PaneByID(eOther); p.File != filepath.Join(rootDir, "core", "lib", "nested.go") || p.Rel != "" {
		t.Errorf("cross-session dir rename = %+v, want File under core/lib and empty Rel", p)
	}

	if _, err := callRPC(t, d, "pane.file", proto.FileRenameParams{From: "/", To: "/moved"}); err != nil {
		t.Fatalf("pane.file root guard: %v", err)
	}
	if p := d.state().Sessions[0].PaneByID(eSib); p.File != siblingFile {
		t.Errorf("root-only From matched pane: %+v", p)
	}
}

func TestEditorPaneNonPTYAndEditorOnlySession(t *testing.T) {
	d := testDaemon(t)
	rootDir := d.projects[0].Dir

	// Start with a real session (browser pane stands in for another pane we'll close, then we test real split from editor).
	s, err := d.create(proto.CreateParams{Dir: rootDir, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.removeSession(s.ID) })
	origID := s.Panes[0].ID

	file := filepath.Join(rootDir, "README.md")
	res, err := callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: file, Rel: "README.md", Dir: rootDir, Pin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	eid := res.(proto.Session).CreatedPane
	ep := d.findPane(eid)
	if ep.term != nil || ep.proc != nil {
		t.Fatal("editor pane allocated terminal or process")
	}

	// Non-PTY methods behave safely.
	ep.resize(80, 24, 8, 16)
	ep.clear(proto.ClearScreen)
	if ep.tick(time.Now()) {
		t.Error("editor pane ticked a change")
	}
	if _, _, _, ok := ep.attach(newAttachment(nil)); ok {
		t.Error("attached to an editor pane")
	}
	if h := ep.history(true); h != nil {
		t.Error("editor pane returned non-nil history")
	}
	if _, err := callRPC(t, d, "send", proto.SendParams{ID: eid, Data: "hi"}); err == nil || strings.Contains(err.Error(), "browser") {
		t.Errorf("send to editor pane: %v", err)
	}
	if _, err := callRPC(t, d, "restart", proto.IDParams{ID: eid}); err == nil {
		t.Error("restarted an editor pane")
	}
	if _, err := callRPC(t, d, "pane.page", proto.PageParams{ID: eid, URL: "https://kero.sh"}); err == nil {
		t.Error("setPage accepted an editor pane")
	}
	if _, err := callRPC(t, d, "browser", proto.BrowserParams{ID: eid, Op: "text"}); err == nil || !strings.Contains(err.Error(), "editor") {
		t.Errorf("browser on editor pane: %v", err)
	}
	readRes, err := callRPC(t, d, "read", proto.ReadParams{ID: eid})
	if err != nil {
		t.Fatalf("read editor pane: %v", err)
	}
	if got := readRes.(proto.ReadResult).Text; got != file+"\n" {
		t.Errorf("read editor pane = %q, want %q", got, file+"\n")
	}

	// Closing the other pane leaves the editor-only Session alive.
	if _, err := callRPC(t, d, "pane.close", proto.IDParams{ID: origID}); err != nil {
		t.Fatalf("close other pane: %v", err)
	}
	st := d.state()
	if len(st.Sessions) != 1 || len(st.Sessions[0].Panes) != 1 || st.Sessions[0].Panes[0].ID != eid {
		t.Fatalf("editor-only session state = %+v", st.Sessions)
	}

	// Splitting from an Editor Pane inherits Dir and spawns a Terminal Pane in Dir.
	splitRes, err := callRPC(t, d, "split", proto.CreateParams{Split: eid})
	if err != nil {
		t.Fatalf("split from editor pane: %v", err)
	}
	splitSession := splitRes.(proto.Session)
	newTermID := splitSession.CreatedPane
	tp := splitSession.PaneByID(newTermID)
	if tp == nil || tp.Editor() || tp.Browser() || tp.Dir != rootDir {
		t.Fatalf("split terminal pane = %+v, want terminal in %q", tp, rootDir)
	}

	// Closing both panes removes the session cleanly.
	if _, err := callRPC(t, d, "pane.close", proto.IDParams{ID: newTermID}); err != nil {
		t.Fatalf("close terminal pane: %v", err)
	}
	if _, err := callRPC(t, d, "pane.close", proto.IDParams{ID: eid}); err != nil {
		t.Fatalf("close last editor pane: %v", err)
	}
	if got := d.state().Sessions; len(got) != 0 {
		t.Fatalf("sessions remaining after closing last editor pane: %+v", got)
	}
}

func TestEditorPanePersistence(t *testing.T) {
	d := testDaemon(t)
	rootDir := d.projects[0].Dir

	s, err := d.create(proto.CreateParams{Dir: rootDir, URL: "http://localhost:3000"})
	if err != nil {
		t.Fatal(err)
	}
	origID := s.Panes[0].ID

	file1 := filepath.Join(rootDir, "internal", "a.go")
	res, err := callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: file1, Rel: "internal/a.go", Dir: rootDir, Ratio: 0.4,
	})
	if err != nil {
		t.Fatal(err)
	}
	ePreview := res.(proto.Session).CreatedPane

	file2 := filepath.Join(rootDir, "internal", "b.go")
	res, err = callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: file2, Rel: "internal/b.go", Dir: rootDir, Ratio: 0.35, Pin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ePinned := res.(proto.Session).CreatedPane

	if _, err := callRPC(t, d, "pane.close", proto.IDParams{ID: origID}); err != nil {
		t.Fatal(err)
	}
	before := d.state().Sessions[0]
	d.saveState()

	var logs bytes.Buffer
	r := testDaemon(t)
	r.dir = d.dir
	r.log = log.New(&logs, "", 0)
	r.restore()

	if strings.Contains(logs.String(), "history") {
		t.Errorf("restoring editor panes logged history errors: %s", logs.String())
	}
	afterState := r.state()
	if len(afterState.Sessions) != 1 || len(afterState.Sessions[0].Panes) != 2 {
		t.Fatalf("restored sessions = %+v", afterState.Sessions)
	}
	after := afterState.Sessions[0]
	if !after.Layout.SameShape(before.Layout) || math.Abs(after.Layout.Ratio-before.Layout.Ratio) > 1e-9 {
		t.Errorf("restored layout = %+v, want %+v", after.Layout, before.Layout)
	}
	pPrev := after.PaneByID(ePreview)
	if pPrev == nil || !pPrev.Editor() || !pPrev.Preview || pPrev.File != file1 || pPrev.Rel != "internal/a.go" || pPrev.Dir != rootDir || pPrev.Status != proto.Idle || !pPrev.Restored {
		t.Errorf("restored preview editor pane = %+v", pPrev)
	}
	pPin := after.PaneByID(ePinned)
	if pPin == nil || !pPin.Editor() || pPin.Preview || pPin.File != file2 || pPin.Rel != "internal/b.go" || pPin.Dir != rootDir || pPin.Status != proto.Idle || !pPin.Restored {
		t.Errorf("restored pinned pane = %+v", pPin)
	}
	for _, id := range []string{ePreview, ePinned} {
		pn := r.findPane(id)
		if pn.term != nil || pn.proc != nil {
			t.Errorf("restored editor pane %s allocated terminal or shell", id)
		}
	}
}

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

	// Start with a Terminal Pane, open an Editor Pane anchored to repoDir, then close the Terminal Pane.
	s, err := d.create(proto.CreateParams{Dir: repoDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.removeSession(s.ID) })
	termID := s.Panes[0].ID

	res, err := callRPC(t, d, "pane.editor", proto.EditorParams{
		Session: s.ID, File: file, Rel: "hello.txt", Dir: repoDir, Pin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	eid := res.(proto.Session).CreatedPane

	if _, err := callRPC(t, d, "pane.close", proto.IDParams{ID: termID}); err != nil {
		t.Fatalf("close terminal pane: %v", err)
	}

	// Verify gitFollow polls the editor-only Session via its anchored Dir.
	d.git.look(time.Now())
	st := d.state()
	if len(st.Sessions) != 1 || len(st.Sessions[0].Panes) != 1 {
		t.Fatalf("expected 1 editor-only session, got %+v", st.Sessions)
	}
	ep := st.Sessions[0].PaneByID(eid)
	if ep == nil || ep.Git == nil {
		t.Fatalf("editor pane GitInfo is nil: %+v", ep)
	}
	if ep.Git.Files != 1 {
		t.Errorf("Git.Files = %d, want 1", ep.Git.Files)
	}

	// Verify gitOf / git.changes works on the editor-only Session.
	changesRes, err := callRPC(t, d, "git.changes", proto.GitParams{Pane: s.ID, Base: "head"})
	if err != nil {
		t.Fatalf("git.changes on editor-only session: %v", err)
	}
	changes := changesRes.(proto.GitChanges)
	if len(changes.Files) != 1 || changes.Files[0].Path != "hello.txt" {
		t.Errorf("git.changes files = %+v, want [hello.txt]", changes.Files)
	}
}
