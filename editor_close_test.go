package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/git"
	"kero/internal/proto"
	"kero/locales"
)

func TestEditorCloseGuardSaveCancelAndFailure(t *testing.T) {
	t.Run("cancel keeps pane open and dirty", func(t *testing.T) {
		a := testApp(t)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()

		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// unsaved\n"})
		a.closePane(s, "e1", true)
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
			t.Fatalf("confirm = %+v, want ViewerSaveOne(auth.go)", a.confirm)
		}
		if err := tt.Click(locales.CommonCancel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.confirm != nil {
			t.Fatal("Cancel did not dismiss confirmation")
		}
		if s.PaneByID("e1") == nil || !fv.st.Buffer.Modified() {
			t.Fatal("Cancel closed the pane or cleared dirty state")
		}
	})

	t.Run("save writes file then closes pane", func(t *testing.T) {
		a := testApp(t)
		drain := pumpUpdates(a)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		fv.hash = git.Hash([]byte("package auth\n\nfunc SignIn() {}\n"))

		var wrote proto.FSWriteParams
		closed := make(chan string, 2)
		cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
			switch method {
			case "fs.write":
				if err := json.Unmarshal(raw, &wrote); err != nil {
					return nil, err
				}
				return git.Hash([]byte(wrote.Text)), nil
			case "pane.close":
				var p proto.IDParams
				_ = json.Unmarshal(raw, &p)
				closed <- p.ID
				return true, nil
			default:
				return true, nil
			}
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()
		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// saved\n"})
		a.closePane(s, "e1", true)
		tt.Frame()
		if err := tt.Click(locales.ViewerSave()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// Drain async fs.write completion, then run deferred closePane.
		drain(t, func() bool { return !fv.st.Buffer.Modified() })
		tt.Frame()

		if wrote.Path != "/tmp/demo/internal/auth.go" || wrote.Text != "// saved\npackage auth\n\nfunc SignIn() {}\n" {
			t.Fatalf("fs.write = %+v", wrote)
		}
		if got := recv(t, closed, "pane.close"); got != "e1" {
			t.Fatalf("pane.close ID = %q, want e1", got)
		}
		if s.PaneByID("e1") != nil || a.editors["e1"] != nil {
			t.Fatal("pane remained open after Save")
		}
	})

	t.Run("save failure aborts close and keeps dirty edits", func(t *testing.T) {
		a := testApp(t)
		drain := pumpUpdates(a)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		fv.hash = git.Hash([]byte("package auth\n\nfunc SignIn() {}\n"))

		cl, stop := projectClient(t, func(method string, _ json.RawMessage) (any, error) {
			if method == "fs.write" {
				return nil, errors.New("disk full")
			}
			return true, nil
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()
		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// keep\n"})
		a.closePane(s, "e1", true)
		tt.Frame()
		if err := tt.Click(locales.ViewerSave()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		drain(t, func() bool { return !fv.edits.saving })
		tt.Frame()

		if s.PaneByID("e1") == nil || !fv.st.Buffer.Modified() {
			t.Fatal("failed Save closed the pane or lost dirty state")
		}
	})
}

func TestEditorSessionCloseGuardMultiEditorsDiffViewerAndConfirmations(t *testing.T) {
	t.Run("cancel keeps session open and dirty", func(t *testing.T) {
		a := testApp(t)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()

		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// unsaved\n"})
		a.run("session.close", nil)
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
			t.Fatalf("confirm = %+v, want ViewerSaveOne(auth.go)", a.confirm)
		}
		if err := tt.Click(locales.CommonCancel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if a.confirm != nil {
			t.Fatal("Cancel did not dismiss confirmation")
		}
		if a.session(s.ID) == nil || s.PaneByID("e1") == nil || !fv.st.Buffer.Modified() {
			t.Fatal("Cancel closed the session or cleared dirty state")
		}
	})

	t.Run("collects multiple dirty editor panes and dirty diff viewer, saves all, then asks busy confirmation", func(t *testing.T) {
		a := testApp(t)
		drain := pumpUpdates(a)
		a.set.ConfirmClose = true
		s, fv1 := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 1}
		s.Panes[0].Git, s.Panes[1].Git = g, g
		s.Panes[0].Process = "claude"
		s.Process = "claude"
		s.Status = proto.Working
		fv1.hash = git.Hash([]byte("package auth\n\nfunc SignIn() {}\n"))

		// Add a second dirty Editor Pane in the same session.
		s.Panes = append(s.Panes, proto.Pane{
			ID: "e2", File: "/tmp/demo/main.go", Rel: "main.go", Dir: "/tmp/demo", Git: g, Status: proto.Idle,
		})
		s.Layout = s.Layout.WrapRight("e2", 0.3)
		fv2 := a.ensureEditor(&s.Panes[2]).file
		fv2.fetched = time.Now()
		fv2.hash = git.Hash([]byte("package main\n"))
		showFileText(fv2, "package main\n")

		// Add a dirty Diff Viewer target in the same session.
		a.openView(s)
		scope := changesScope(&s.Panes[0], git.BaseHead)
		a.side.changes.base = git.BaseHead
		sf := &sideFile{pane: "a", scope: scope, root: "/tmp/demo", f: proto.GitFile{Path: "pkg/diff.go"}}
		a.showText(sf, proto.GitText{Old: "package pkg\n", New: "package pkg\n", Hash: "hd"})
		a.side.changes.files = map[string]*sideFile{scope + "|pkg/diff.go": sf}

		fv1.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// e1\n"})
		fv2.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// e2\n"})
		sf.d.New.Edit(editor.Edit{Start: 0, End: 0, Text: "// diff\n"})

		wrote := make(chan string, 4)
		closed := make(chan string, 2)
		cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
			switch method {
			case "fs.write":
				var p proto.FSWriteParams
				_ = json.Unmarshal(raw, &p)
				wrote <- p.Path
				return git.Hash([]byte(p.Text)), nil
			case "close":
				var p proto.CloseParams
				_ = json.Unmarshal(raw, &p)
				closed <- p.ID
				return true, nil
			default:
				return true, nil
			}
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()

		a.run("session.close", nil)
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.ViewerSaveMany(3) {
			t.Fatalf("confirm = %+v, want ViewerSaveMany(3)", a.confirm)
		}

		// Pressing session.close again while a confirmation is open must not clobber it.
		prev := a.confirm
		a.run("session.close", nil)
		if a.confirm != prev {
			t.Fatal("second session.close clobbered active confirmation dialog")
		}

		if err := tt.Click(locales.ViewerSave()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		drain(t, func() bool {
			return !fv1.st.Buffer.Modified() && !fv2.st.Buffer.Modified() && !sf.d.New.Modified()
		})
		tt.Frame()

		var paths []string
		for range 3 {
			paths = append(paths, recv(t, wrote, "fs.write"))
		}
		slices.Sort(paths)
		wantPaths := []string{"/tmp/demo/internal/auth.go", "/tmp/demo/main.go", "/tmp/demo/pkg/diff.go"}
		if !slices.Equal(paths, wantPaths) {
			t.Fatalf("saved paths = %v, want %v", paths, wantPaths)
		}

		// After saving all dirty files, busy-process confirmation appears next.
		if a.confirm == nil || a.confirm.title != locales.ConfirmCloseTitle("demo") {
			t.Fatalf("after save, confirm = %+v, want busy session confirmation", a.confirm)
		}
		if err := tt.Click(locales.ActionCloseSession()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := recv(t, closed, "close"); got != "s1" {
			t.Fatalf("close session ID = %q, want s1", got)
		}
		if a.session("s1") != nil {
			t.Fatal("session still open after confirming close")
		}
		if a.side.views["s1"] != nil {
			t.Fatal("endSession left stale side.views entry for closed session")
		}
	})

	t.Run("don't save coordinates cleanly with worktree confirmation", func(t *testing.T) {
		a := testApp(t)
		drain := pumpUpdates(a)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/wt/auth.go", "auth.go", false)
		s.Worktree = &proto.Worktree{Path: "/tmp/wt", Branch: "feat", Main: "/tmp/repo"}

		checked := make(chan string, 2)
		closed := make(chan proto.CloseParams, 2)
		cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
			switch method {
			case "worktree.check":
				var p proto.IDParams
				_ = json.Unmarshal(raw, &p)
				checked <- p.ID
				return proto.WorktreeCheck{Path: "/tmp/wt", Branch: "feat", Merged: true}, nil
			case "close":
				var p proto.CloseParams
				_ = json.Unmarshal(raw, &p)
				closed <- p
				return true, nil
			default:
				return true, nil
			}
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()
		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// discard\n"})
		a.closeSession(s.ID, true)
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
			t.Fatalf("confirm = %+v, want ViewerSaveOne(auth.go)", a.confirm)
		}
		if err := tt.Click(locales.ViewerDontSave()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := recv(t, checked, "worktree.check"); got != "s1" {
			t.Fatalf("worktree.check ID = %q, want s1", got)
		}
		drain(t, func() bool { return a.confirm != nil })
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.WorktreeRemoveTitle("demo") {
			t.Fatalf("worktree confirm = %+v, want WorktreeRemoveTitle(demo)", a.confirm)
		}
		if err := tt.Click(locales.WorktreeKeep()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := recv(t, closed, "close"); got.ID != "s1" || got.RemoveWorktree {
			t.Fatalf("close params = %+v, want ID:s1 RemoveWorktree:false", got)
		}
		if a.session("s1") != nil {
			t.Fatal("session still open after worktree choice")
		}
	})
}

// Don't Save discards the edits as the session closes, not before: a
// question after it, of the worktree or of the program the session runs,
// may still cancel the close, and the edits stay.
func TestDontSaveKeepsEditsUntilTheCloseIsCertain(t *testing.T) {
	const edited = "// keep\npackage auth\n\nfunc SignIn() {}\n"
	backed := func(a *App, path string) bool {
		for _, u := range a.backupNow().Unsaved {
			if u.Path == path {
				return true
			}
		}
		return false
	}

	t.Run("cancel at the worktree question", func(t *testing.T) {
		a := testApp(t)
		drain := pumpUpdates(a)
		a.set.ConfirmClose = false
		s, fv := withEditorPane(a, "e1", "/tmp/wt/auth.go", "auth.go", false)
		s.Worktree = &proto.Worktree{Path: "/tmp/wt", Branch: "feat", Main: "/tmp/repo"}
		cl, stop := projectClient(t, func(method string, _ json.RawMessage) (any, error) {
			if method == "worktree.check" {
				return proto.WorktreeCheck{Path: "/tmp/wt", Branch: "feat", Merged: true}, nil
			}
			return true, nil
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()
		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// keep\n"})
		a.closeSession(s.ID, true)
		tt.Frame()
		if err := tt.Click(locales.ViewerDontSave()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		drain(t, func() bool { return a.confirm != nil })
		tt.Frame()
		if a.confirm == nil || a.confirm.title != locales.WorktreeRemoveTitle("demo") {
			t.Fatalf("confirm = %+v, want the worktree question", a.confirm)
		}
		if !fv.st.Buffer.Modified() {
			t.Fatal("Don't Save discarded the edits before the worktree question was answered")
		}
		if err := tt.Click(locales.CommonCancel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.session("s1") == nil {
			t.Fatal("Cancel at the worktree question closed the session")
		}
		if got := bufferText(fv.st.Buffer); got != edited || !fv.st.Buffer.Modified() {
			t.Fatalf("Cancel at the worktree question lost the edits: %q (modified %v)", got, fv.st.Buffer.Modified())
		}
		if !backed(a, "/tmp/wt/auth.go") {
			t.Fatal("the edits kept are not backed up")
		}
		// Closing again asks to save again.
		a.closeSession(s.ID, true)
		if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
			t.Fatalf("closing again asked %+v", a.confirm)
		}
	})

	t.Run("cancel, then confirm, at the busy question", func(t *testing.T) {
		a := testApp(t)
		a.set.ConfirmClose = true
		s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
		s.Process, s.Status = "claude", proto.Working
		closed := make(chan string, 2)
		cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
			if method == "close" {
				var p proto.CloseParams
				_ = json.Unmarshal(raw, &p)
				closed <- p.ID
			}
			return true, nil
		})
		defer stop()
		a.local().cl = cl

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()
		fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// keep\n"})
		dontSave := func() {
			t.Helper()
			a.run("session.close", nil)
			tt.Frame()
			if err := tt.Click(locales.ViewerDontSave()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if a.confirm == nil || a.confirm.title != locales.ConfirmCloseTitle("demo") {
				t.Fatalf("confirm = %+v, want the busy question", a.confirm)
			}
		}

		dontSave()
		if err := tt.Click(locales.CommonCancel()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.session("s1") == nil || bufferText(fv.st.Buffer) != edited || !fv.st.Buffer.Modified() {
			t.Fatalf("Cancel at the busy question lost the session or its edits: %q", bufferText(fv.st.Buffer))
		}

		dontSave()
		if err := tt.Click(locales.ActionCloseSession()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := recv(t, closed, "close"); got != "s1" {
			t.Fatalf("closed %q, want s1", got)
		}
		if a.session("s1") != nil {
			t.Fatal("the session stayed open")
		}
		// Discarded, not kept as a pane closed without asking keeps its edits.
		if backed(a, "/tmp/demo/internal/auth.go") {
			t.Fatalf("the edits the user said not to save stayed backed up: %+v", a.side.backup.unsaved)
		}
	})
}

// An Editor Pane whose text has not loaded, as its file can't be read,
// still has the edit backed up of its file to save: it shows the unsaved
// dot and closing it asks first. Saving it with its host away says so.
func TestUnloadedEditorPaneGuardsItsBackedUpEdit(t *testing.T) {
	a := testApp(t)
	a.set.ConfirmClose = false
	const file = "/tmp/demo/locked.go"
	s := a.session("s1")
	s.Panes[1] = proto.Pane{ID: "e1", File: file, Rel: "locked.go", Dir: "/tmp/demo", Status: proto.Idle}
	var l *proto.Layout
	s.Layout = l.Split("a", "e1", "right", 0.5)
	fv := a.ensureEditor(&s.Panes[1]).file
	fv.fetched, fv.err = time.Now(), "permission denied"
	u := unsavedText{Kind: editorFiles, Pane: "e1", Path: file, Hash: "h", Text: "// backed up\n"}
	a.side.backup.unsaved = map[string]unsavedText{u.key(): u}

	if a.editors["e1"] == nil || fv.st != nil {
		t.Fatal("precondition: the pane's editor exists with no text loaded")
	}
	if !a.paneUnsaved("e1") {
		t.Fatal("an unloaded pane with an edit backed up shows no unsaved dot")
	}
	if ts := a.editorTargets("e1"); len(ts) != 1 || !ts[0].dirty() {
		t.Fatalf("editorTargets = %+v, want the edit backed up", ts)
	}
	n := 0
	for _, b := range a.backupNow().Unsaved {
		if b.Path == file {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("backed up %d copies of the edit, want 1", n)
	}

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	// Save with the host away: said, and the pane stays.
	a.closePane(s, "e1", true)
	tt.Frame()
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("locked.go") {
		t.Fatalf("closing asked %+v", a.confirm)
	}
	if err := tt.Click(locales.ViewerSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	want := locales.ViewerSaveFailed("locked.go", locales.HostNotConnected(a.local().label()))
	if !tt.HasText(want) && !strings.Contains(a.pendingToast, want) {
		t.Fatalf("no toast %q; texts %q", want, tt.Texts())
	}
	if s.PaneByID("e1") == nil || !a.paneUnsaved("e1") {
		t.Fatal("a Save that could not write closed the pane or dropped its edit")
	}

	// Don't Save: the pane closes, its edit with it.
	a.closePane(s, "e1", true)
	tt.Frame()
	if err := tt.Click(locales.ViewerDontSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.PaneByID("e1") != nil {
		t.Fatal("Don't Save did not close the pane")
	}
	if len(a.side.backup.unsaved) != 0 {
		t.Fatalf("Don't Save kept the edit: %+v", a.side.backup.unsaved)
	}
}

// Close never takes the place of a question that shows: not the user's
// keys, nor a program's through kero do.
func TestCloseDoesNotReplaceAnOpenQuestion(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// dirty\n"})
	a.setFocus(s, "e1")
	other := &confirmation{open: true, title: "another question", action: "OK", run: func() {}}
	a.confirm = other

	for _, id := range []string{"pane.close", "session.close"} {
		a.run(id, nil)
		if a.confirm != other {
			t.Fatalf("%s replaced the question with %+v", id, a.confirm)
		}
	}
	a.from = a.local()
	a.run("pane.close", nil)
	a.from = nil
	if a.confirm != other {
		t.Fatalf("kero do's pane.close replaced the question with %+v", a.confirm)
	}
	if s.PaneByID("e1") == nil || !fv.st.Buffer.Modified() {
		t.Fatal("Close behind a question closed the pane or dropped its edits")
	}
}

// Pin Pane is an action: it pins the focused Preview Editor Pane, and
// leaves any other pane be.
func TestPinPaneAction(t *testing.T) {
	cl, pins := pinRecorder(t)
	a := testApp(t)
	a.local().cl = cl
	s, _ := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)

	a.setFocus(s, "a")
	a.run("pane.pin", nil)
	if !s.PaneByID("e1").Preview {
		t.Fatal("pane.pin in a terminal pinned another pane")
	}
	a.setFocus(s, "e1")
	a.run("pane.pin", nil)
	if s.PaneByID("e1").Preview {
		t.Fatal("pane.pin left the focused Preview Editor Pane a Preview one")
	}
	if got := recv(t, pins, "pane.pin"); got.ID != "e1" {
		t.Fatalf("pane.pin pinned %q, want e1", got.ID)
	}
	if actionTitle("pane.pin") != locales.PanePin() {
		t.Errorf("pane.pin's title = %q, want %q", actionTitle("pane.pin"), locales.PanePin())
	}
}

func TestEditorOnlySessionAndLastPaneClose(t *testing.T) {
	a := testApp(t)
	a.set.ConfirmClose = false
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main"}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()

	// Closing the only Terminal Pane leaves the Editor Pane open as an editor-only Session.
	a.setFocus(s, "a")
	a.focusPane("a")
	tt.Frame()
	a.run("pane.close", nil)
	tt.Frame()
	if a.session("s1") == nil || len(s.Panes) != 1 || s.Panes[0].ID != "e1" {
		t.Fatalf("closing terminal did not leave editor-only session: %+v", s.Panes)
	}
	if _, root := a.filesRoot(s); root != "/tmp/demo" {
		t.Fatalf("editor-only session filesRoot = %q, want /tmp/demo", root)
	}

	// Sole Editor Pane hides its header × button (even when dirty), while showing unsaved dot.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// dirty sole\n"})
	tt.Frame()
	if _, ok := tt.Find(a.tip(locales.PaneClose(), "pane.close")); ok {
		t.Fatal("sole Editor Pane showed Close button")
	}
	if !tt.HasText(locales.ViewerUnsaved()) {
		t.Fatal("sole dirty Editor Pane missing unsaved indicator")
	}

	// If Diff Viewer has focus, Cmd+W closes Diff Viewer without closing the sole Editor Pane.
	a.openView(s)
	a.focusViewer()
	tt.Frame()
	tt.Frame()
	if !a.side.focused {
		t.Fatal("Diff Viewer did not take focus")
	}
	a.run("pane.close", nil)
	tt.Frame()
	if a.viewOf(s) != nil {
		t.Fatal("Cmd+W in Diff Viewer did not close Diff Viewer")
	}
	if a.session("s1") == nil || s.PaneByID("e1") == nil {
		t.Fatal("Cmd+W in Diff Viewer closed the sole Editor Pane")
	}

	// Cmd+W on the sole dirty Editor Pane closes the Session with save confirmation.
	a.focusPane("e1")
	tt.Frame()
	tt.Frame()
	a.run("pane.close", nil)
	tt.Frame()
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
		t.Fatalf("Cmd+W on sole dirty Editor Pane asked %+v", a.confirm)
	}
	if err := tt.Click(locales.ViewerDontSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.session("s1") != nil {
		t.Fatal("Don't Save did not close the editor-only Session")
	}
}
