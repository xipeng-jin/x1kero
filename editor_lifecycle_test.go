package main

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/proto"
	"kero/locales"
)

func TestEditorRatio(t *testing.T) {
	const narrowThreshold = minPanes + minSide + paneGap // 668
	cases := []struct {
		name string
		w    float32
		want float64
	}{
		{"zero", 0, 0.5},
		{"negative", -100, 0.5},
		{"narrow", 500, 0.5},
		{"just under threshold", narrowThreshold - 1, 0.5},
		{"at threshold", narrowThreshold, float64(defaultSide) / float64(narrowThreshold)},
		{"standard", 1000, float64(defaultSide) / 1000},
		{"wide clamped to MinRatio", 4000, proto.MinRatio},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := editorRatio(tc.w)
			if math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("editorRatio(%v) = %v, want %v", tc.w, got, tc.want)
			}
			if got < proto.MinRatio || got > proto.MaxRatio {
				t.Errorf("editorRatio(%v) = %v outside [%v, %v]", tc.w, got, proto.MinRatio, proto.MaxRatio)
			}
		})
	}

	// With Changes Diff Viewer open, available panes width excludes the viewer card and gap.
	a := testApp(t)
	s := a.session("s1")
	a.side.rowW = 1000
	if got := a.panesRowWidth(s); got != 1000 {
		t.Errorf("panesRowWidth without viewer = %v, want 1000", got)
	}
	a.openView(s, sideChanges, nil)
	want := float32(1000) - a.sideWidth(1000) - paneGap
	if got := a.panesRowWidth(s); got != want {
		t.Errorf("panesRowWidth with Diff Viewer = %v, want %v", got, want)
	}
	if got := editorRatio(a.panesRowWidth(s)); got != 0.5 {
		t.Errorf("editorRatio with Diff Viewer narrowing panes row = %v, want 0.5", got)
	}
}

// pumpUpdates wires a.onUpdate to a buffered channel so tests can run async
// RPC callbacks deterministically on the test goroutine.
func pumpUpdates(a *App) (drainUntil func(t *testing.T, done func() bool)) {
	ch := make(chan func(), 32)
	a.onUpdate = func(fn func()) { ch <- fn }
	return func(t *testing.T, done func() bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !done() {
			select {
			case fn := <-ch:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for async update condition")
			}
		}
	}
}

func TestFilesClickDoubleClickAndNewFileOpenEditorPane(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	s := a.session("s1")
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main"}
	s.Panes[0].Dir, s.Panes[0].Git = "/tmp/demo/internal", g
	s.Panes[1].Dir, s.Panes[1].Git = "/tmp/demo", g
	a.prefs.Side = sideFiles
	h := a.hostOf(s.ID)
	a.side.files.dirs = map[string]*dirList{
		filesKey(h, "/tmp/demo"): {entries: []proto.FSEntry{
			{Name: "internal", Dir: true},
			{Name: "main.go"},
			{Name: "notes.md"},
		}},
		filesKey(h, "/tmp/demo/internal"): {entries: []proto.FSEntry{
			{Name: "auth.go"},
		}},
	}
	a.side.files.open = map[string]bool{
		filesKey(h, "/tmp/demo/internal"): true,
	}

	// Simulate kerod's pane.editor semantics using server-owned state so
	// the server goroutine never races with App state on the test goroutine.
	srv := *s
	srv.Panes = append([]proto.Pane(nil), s.Panes...)
	srv.Layout = s.Layout.Clone()
	var calls []proto.EditorParams
	called := make(chan proto.EditorParams, 8)
	nextID := 1
	handleEditor := func(p proto.EditorParams) proto.Session {
		calls = append(calls, p)
		defer func() { called <- p }()
		// 1. Already open -> focus (and promote if Pin).
		for i := range srv.Panes {
			if srv.Panes[i].Editor() && srv.Panes[i].File == p.File {
				if p.Pin {
					srv.Panes[i].Preview = false
				}
				srv.Focus = srv.Panes[i].ID
				srv.Zoomed = ""
				out := srv
				out.Panes = append([]proto.Pane(nil), srv.Panes...)
				out.Layout = srv.Layout.Clone()
				out.CreatedPane = srv.Panes[i].ID
				return out
			}
		}
		// 2. Replace existing Preview Editor Pane when not pinning.
		if !p.Pin {
			for i := range srv.Panes {
				if srv.Panes[i].Editor() && srv.Panes[i].Preview {
					srv.Panes[i].File = p.File
					srv.Panes[i].Rel = p.Rel
					if p.Dir != "" {
						srv.Panes[i].Dir = p.Dir
					}
					srv.Focus = srv.Panes[i].ID
					srv.Zoomed = ""
					out := srv
					out.Panes = append([]proto.Pane(nil), srv.Panes...)
					out.Layout = srv.Layout.Clone()
					out.CreatedPane = srv.Panes[i].ID
					return out
				}
			}
		}
		// 3. Wrap layout root on the right with a new Editor Pane.
		id := "e" + itoa(nextID)
		nextID++
		ep := proto.Pane{
			ID:      id,
			File:    p.File,
			Rel:     p.Rel,
			Dir:     p.Dir,
			Preview: !p.Pin,
			Status:  proto.Idle,
		}
		if srv.Layout == nil {
			srv.Layout = &proto.Layout{Pane: srv.Panes[0].ID}
		}
		srv.Layout = srv.Layout.WrapRight(id, p.Ratio)
		srv.Panes = append(srv.Panes, ep)
		srv.Focus = id
		srv.Zoomed = ""
		out := srv
		out.Panes = append([]proto.Pane(nil), srv.Panes...)
		out.Layout = srv.Layout.Clone()
		out.CreatedPane = id
		return out
	}

	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "pane.editor":
			var p proto.EditorParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			return handleEditor(p), nil
		case "fs.create":
			return true, nil
		case "fs.list":
			return nil, errors.New("keep stubbed dir list")
		default:
			return true, nil
		}
	})
	defer stop()

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	// Mark stubbed dir entries current at fs.gen so filesSide does not issue fs.list RPCs.
	for _, l := range a.side.files.dirs {
		l.gen = a.side.files.gen
		l.stamp = gitStamp(g)
	}
	a.local().cl = cl

	// Record Files tree row coordinates before those filenames also appear in Editor Pane headers.
	mainRow, ok := tt.Find("main.go")
	if !ok {
		t.Fatal("missing main.go in Files tree")
	}
	notesRow, ok := tt.Find("notes.md")
	if !ok {
		t.Fatal("missing notes.md in Files tree")
	}
	waitCall := func() proto.EditorParams {
		t.Helper()
		select {
		case p := <-called:
			return p
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for pane.editor RPC")
			return proto.EditorParams{}
		}
	}

	// Single-click internal/auth.go -> Preview Editor Pane anchored to filesRoot (/tmp/demo), not /tmp/demo/internal.
	if err := tt.Click("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	c0 := waitCall()
	drain(t, func() bool { return a.session("s1").PaneByID("e1") != nil })
	tt.Frame()
	wantRatio := editorRatio(a.side.rowW)
	if c0.Session != "s1" || c0.File != "/tmp/demo/internal/auth.go" || c0.Rel != "internal/auth.go" || c0.Dir != "/tmp/demo" || c0.Pin {
		t.Fatalf("first pane.editor = %+v", c0)
	}
	if math.Abs(c0.Ratio-wantRatio) > 1e-6 {
		t.Errorf("ratio = %v, want %v", c0.Ratio, wantRatio)
	}
	s = a.session("s1")
	if a.viewOf(s) != nil {
		t.Fatal("clicking Files opened legacy side viewer")
	}
	e1 := s.PaneByID("e1")
	if e1 == nil || !e1.Preview || e1.File != "/tmp/demo/internal/auth.go" || a.focusOf(s) != "e1" {
		t.Fatalf("after single-click auth.go: e1=%+v focus=%q", e1, a.focusOf(s))
	}
	// Layout wrapped root on the right: e1 is at B.
	if s.Layout == nil || !s.Layout.Row || s.Layout.B == nil || s.Layout.B.Pane != "e1" {
		t.Fatalf("expected root-right wrap with e1, got %+v", s.Layout)
	}
	ep1 := a.ensureEditor(e1)
	ep1.file.fetched = time.Now()
	showFileText(ep1.file, "package internal\n")

	// Single-click main.go -> replaces Preview e1 in place and resets editor buffer state.
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.Frame()
	waitCall()
	drain(t, func() bool { p := a.session("s1").PaneByID("e1"); return p != nil && p.File == "/tmp/demo/main.go" })
	tt.Frame()
	s = a.session("s1")
	if len(s.Panes) != 3 {
		t.Fatalf("replacing preview changed pane count to %d, want 3", len(s.Panes))
	}
	e1 = s.PaneByID("e1")
	if e1 == nil || !e1.Preview || e1.File != "/tmp/demo/main.go" || e1.Rel != "main.go" {
		t.Fatalf("preview not replaced in place: %+v", e1)
	}
	if a.editors["e1"] == ep1 {
		t.Fatal("replacing preview did not reset editor state")
	}

	// Single-click already-open main.go while focused on terminal a -> focuses e1 without duplicating.
	a.focus[s.ID] = "a"
	s.Focus = "a"
	tt.Advance(time.Second)
	tt.Frame()
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.Frame()
	waitCall()
	drain(t, func() bool { return a.focusOf(a.session("s1")) == "e1" })
	tt.Frame()
	s = a.session("s1")
	if len(s.Panes) != 3 || a.focusOf(s) != "e1" || !s.PaneByID("e1").Preview {
		t.Fatalf("re-clicking open file gave %d panes, focus=%q, preview=%v", len(s.Panes), a.focusOf(s), s.PaneByID("e1").Preview)
	}

	// Double-click main.go in Files tree: click 1 fires single-click (Pin:false),
	// click 2 press fires double-click (Pin:true) and pins e1, and click 2 release
	// must NOT fire a redundant third call.
	tt.Advance(time.Second)
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.Frame()
	if c1 := waitCall(); c1.Pin || c1.File != "/tmp/demo/main.go" {
		t.Fatalf("double-click click 1 sent %+v, want Pin:false for main.go", c1)
	}
	last := waitCall()
	drain(t, func() bool { p := a.session("s1").PaneByID("e1"); return p != nil && !p.Preview })
	tt.Frame()
	if !last.Pin || last.File != "/tmp/demo/main.go" {
		t.Fatalf("double-click click 2 sent %+v, want Pin:true for main.go", last)
	}
	select {
	case extra := <-called:
		t.Fatalf("double-click release sent redundant pane.editor call: %+v", extra)
	default:
	}
	if s = a.session("s1"); s.PaneByID("e1").Preview {
		t.Fatal("double-click in Files tree did not pin e1")
	}

	// Double-click unopened notes.md in Files tree -> opens and pins e2 with no third call.
	tt.Advance(time.Second)
	tt.ClickAt(notesRow.X+notesRow.W/2, notesRow.Y+notesRow.H/2)
	tt.ClickAt(notesRow.X+notesRow.W/2, notesRow.Y+notesRow.H/2)
	tt.Frame()
	_ = waitCall() // click 1 (Pin: false)
	last = waitCall()
	drain(t, func() bool { p := a.session("s1").PaneByID("e2"); return p != nil && !p.Preview })
	tt.Frame()
	if !last.Pin || last.File != "/tmp/demo/notes.md" || last.Dir != "/tmp/demo" {
		t.Fatalf("double-click notes.md sent %+v, want Pin:true File:/tmp/demo/notes.md Dir:/tmp/demo", last)
	}
	select {
	case extra := <-called:
		t.Fatalf("double-click notes.md release sent redundant pane.editor call: %+v", extra)
	default:
	}
	s = a.session("s1")
	if e2 := s.PaneByID("e2"); e2 == nil || e2.Preview || e2.File != "/tmp/demo/notes.md" || a.focusOf(s) != "e2" {
		t.Fatalf("double-click notes.md pane = %+v, focus = %q", e2, a.focusOf(s))
	}

	// Creating a new file in Files tree opens it directly as a Pinned Editor Pane.
	a.startCreate(s, "a", "/tmp/demo/internal", "internal", false)
	a.side.files.edit.name = "newfile.go"
	a.commitName()
	// fs.create update calls openEditorFile(..., Pin: true); drain until e3 opens.
	drain(t, func() bool { return a.session("s1").PaneByID("e3") != nil })
	last = waitCall()
	tt.Frame()
	if !last.Pin || last.File != "/tmp/demo/internal/newfile.go" || last.Rel != "internal/newfile.go" || last.Dir != "/tmp/demo" {
		t.Fatalf("new file sent %+v, want Pin:true File:/tmp/demo/internal/newfile.go Rel:internal/newfile.go Dir:/tmp/demo", last)
	}
	s = a.session("s1")
	e3 := s.PaneByID("e3")
	if e3 == nil || e3.Preview || e3.File != "/tmp/demo/internal/newfile.go" || a.focusOf(s) != "e3" {
		t.Fatalf("new file pane = %+v, focus = %q", e3, a.focusOf(s))
	}
}

func TestFilesRootAnchoringInEditorOnlySession(t *testing.T) {
	a := testApp(t)
	s := a.session("s1")
	// Editor-only session: all terminals closed, sole pane is Editor Pane anchored to /tmp/demo.
	s.Panes = []proto.Pane{{
		ID:      "e1",
		File:    "/tmp/demo/internal/sub/deep.go",
		Rel:     "internal/sub/deep.go",
		Dir:     "/tmp/demo",
		Preview: true,
		Status:  proto.Idle,
	}}
	s.Layout = nil
	s.Focus = "e1"
	a.focus[s.ID] = "e1"

	p, root := a.filesRoot(s)
	if p == nil || p.ID != "e1" || root != "/tmp/demo" {
		t.Fatalf("filesRoot(editor-only) = (%+v, %q), want (e1, /tmp/demo)", p, root)
	}
}

func TestOutdatedRemoteKerodShowsUpdateToast(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	remoteHost := &host{name: "devbox", conn: connReady, loaded: true}
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.editor" {
			return nil, errors.New(`unknown method "pane.editor"`)
		}
		return true, nil
	})
	defer stop()
	remoteHost.cl = cl
	a.hosts = append(a.hosts, remoteHost)
	rs := proto.Session{
		ID: "rs1", Project: "rp1", Name: "remote",
		Panes: []proto.Pane{{ID: "ra", Shell: "bash", Dir: "/srv/app", Status: proto.Idle, Progress: -1}},
		Focus: "ra",
	}
	a.mergeState(remoteHost, proto.State{
		Projects: []proto.Project{{ID: "rp1", Name: "app", Dir: "/srv/app"}},
		Sessions: []proto.Session{rs},
	})
	a.selected = "rs1"

	a.openEditorFile(a.session("rs1"), "/srv/app/main.go", "main.go", false)
	want := locales.HostUpdateForEditor("devbox")
	drain(t, func() bool { return a.pendingToast != "" })
	if a.pendingToast != want {
		t.Fatalf("toast = %q, want %q", a.pendingToast, want)
	}
}

func TestPreviewAutoPinsOnEditAndMove(t *testing.T) {
	pins := make(chan proto.PinParams, 8)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.pin" {
			var p proto.PinParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			pins <- p
		}
		return true, nil
	})
	defer stop()

	waitPin := func(t *testing.T, wantID string) {
		t.Helper()
		select {
		case p := <-pins:
			if p.ID != wantID {
				t.Fatalf("pane.pin ID = %q, want %q", p.ID, wantID)
			}
		case <-time.After(time.Second):
			t.Fatalf("pane.pin was not called for %q", wantID)
		}
	}

	// 1. Editing the buffer promotes Preview -> Pinned once, and stays Pinned after undo.
	a := testApp(t)
	a.local().cl = cl
	s, fv := withEditorPane(a, "e1", "/tmp/demo/auth.go", "auth.go", true)
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	if !s.PaneByID("e1").Preview {
		t.Fatal("clean Preview Editor Pane was pinned before editing")
	}
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edited\n"})
	tt.Frame()
	if s.PaneByID("e1").Preview {
		t.Fatal("editing buffer did not promote Preview Editor Pane to Pinned")
	}
	waitPin(t, "e1")
	fv.st.Buffer.Undo()
	tt.Frame()
	if s.PaneByID("e1").Preview {
		t.Fatal("undoing edit reverted Pinned Editor Pane back to Preview")
	}

	// 2. Dragging/moving a Preview Editor Pane promotes it to Pinned.
	a = testApp(t)
	a.local().cl = cl
	s, _ = withEditorPane(a, "e2", "/tmp/demo/main.go", "main.go", true)
	a.movePane(s.ID, "e2", "a", zoneLeft)
	if s.PaneByID("e2").Preview {
		t.Fatal("moving Preview Editor Pane did not promote it to Pinned")
	}
	waitPin(t, "e2")

	// 3. Swapping another pane onto a Preview Editor Pane promotes it to Pinned too.
	a = testApp(t)
	a.local().cl = cl
	s, _ = withEditorPane(a, "e3", "/tmp/demo/notes.md", "notes.md", true)
	a.movePane(s.ID, "a", "e3", zoneSwap)
	if s.PaneByID("e3").Preview {
		t.Fatal("swapping onto Preview Editor Pane did not promote it to Pinned")
	}
	waitPin(t, "e3")
}

func TestPreviewDoesNotAutoPinOnZoomOrSolePane(t *testing.T) {
	pins := make(chan proto.PinParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.pin" {
			var p proto.PinParams
			_ = json.Unmarshal(raw, &p)
			pins <- p
		}
		return true, nil
	})
	defer stop()

	a := testApp(t)
	a.set.ConfirmClose = false
	a.local().cl = cl
	s, _ := withEditorPane(a, "e1", "/tmp/demo/auth.go", "auth.go", true)
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()

	// Zooming and unzooming must preserve Preview state.
	a.zoomPane(s, "e1")
	tt.Frame()
	if !s.PaneByID("e1").Preview {
		t.Fatal("zooming Preview Editor Pane auto-pinned it")
	}
	a.zoomPane(s, "e1")
	tt.Frame()
	if !s.PaneByID("e1").Preview {
		t.Fatal("unzooming Preview Editor Pane auto-pinned it")
	}

	// Closing sibling terminal so Preview Editor Pane becomes sole pane must preserve Preview state.
	a.closePane(s, "a", false)
	tt.Frame()
	if len(s.Panes) != 1 || s.Panes[0].ID != "e1" || !s.Panes[0].Preview {
		t.Fatalf("becoming sole pane altered Preview state: %+v", s.Panes)
	}

	// Confirm no pane.pin RPC was issued.
	select {
	case p := <-pins:
		t.Fatalf("unexpected pane.pin RPC for %+v", p)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestRightSidebarAndDiffViewerDecoupledFromEditorPanes(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	s, _ := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main"}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	h := a.hostOf(s.ID)
	a.side.files.dirs = map[string]*dirList{
		filesKey(h, "/tmp/demo"): {entries: []proto.FSEntry{{Name: "main.go"}, {Name: "internal", Dir: true}}},
	}

	srv := *s
	srv.Panes = append([]proto.Pane(nil), s.Panes...)
	srv.Layout = s.Layout.Clone()
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.editor" {
			var p proto.EditorParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			for i := range srv.Panes {
				if srv.Panes[i].Editor() && srv.Panes[i].Preview {
					srv.Panes[i].File, srv.Panes[i].Rel = p.File, p.Rel
					srv.Focus = srv.Panes[i].ID
					break
				}
			}
			out := srv
			out.Panes = append([]proto.Pane(nil), srv.Panes...)
			out.Layout = srv.Layout.Clone()
			return out, nil
		}
		return true, nil
	})
	defer stop()
	a.local().cl = cl

	tt := ui.NewTester(a.view, 1280, 720)
	// Open Changes Diff Viewer alongside Editor Pane.
	a.run("changes.toggle", nil)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if v := a.viewOf(a.session("s1")); v == nil || v.kind != sideChanges {
		t.Fatalf("changes.toggle did not open Diff Viewer: %+v", v)
	}
	if a.session("s1").PaneByID("e1") == nil {
		t.Fatal("changes.toggle closed Editor Pane e1")
	}

	// Switch to Files tab and open another file -> Diff Viewer stays open!
	a.showTab(sideFiles)
	tt.Frame()
	a.openEditorFile(a.session("s1"), "/tmp/demo/main.go", "main.go", false)
	drain(t, func() bool { p := a.session("s1").PaneByID("e1"); return p != nil && p.File == "/tmp/demo/main.go" })
	if v := a.viewOf(a.session("s1")); v == nil || v.kind != sideChanges {
		t.Fatalf("opening Editor Pane from Files closed Changes Diff Viewer: %+v", v)
	}

	// files.toggle hides Right Sidebar without closing Editor Pane OR Changes Diff Viewer.
	a.run("files.toggle", nil)
	tt.Frame()
	if a.prefs.Side != "" {
		t.Fatalf("files.toggle did not hide Right Sidebar: %q", a.prefs.Side)
	}
	if a.session("s1").PaneByID("e1") == nil {
		t.Fatal("files.toggle closed Editor Pane e1")
	}
	if v := a.viewOf(a.session("s1")); v == nil || v.kind != sideChanges {
		t.Fatalf("files.toggle closed Changes Diff Viewer: %+v", v)
	}

	// rightSidebar.toggle shows and hides Right Sidebar without closing Editor Pane.
	a.run("rightSidebar.toggle", nil)
	tt.Frame()
	a.run("rightSidebar.toggle", nil)
	tt.Frame()
	if a.session("s1").PaneByID("e1") == nil {
		t.Fatal("rightSidebar.toggle closed Editor Pane e1")
	}

	// Toggling Changes on and off closes only Diff Viewer, leaving Editor Pane open.
	a.run("changes.toggle", nil)
	tt.Frame()
	a.run("changes.toggle", nil)
	tt.Frame()
	if a.viewOf(a.session("s1")) != nil {
		t.Fatal("changes.toggle off did not close Changes Diff Viewer")
	}
	if a.session("s1").PaneByID("e1") == nil {
		t.Fatal("changes.toggle off closed Editor Pane e1")
	}
}

func TestFilesTreeHighlightsFocusedEditorPane(t *testing.T) {
	a := testApp(t)
	s, _ := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)

	// Terminal focused -> no file highlighted.
	a.focus[s.ID] = "a"
	s.Focus = "a"
	if got := a.focusedEditorFile(s); got != "" {
		t.Errorf("focusedEditorFile with terminal focused = %q, want empty", got)
	}

	// Editor Pane focused -> its file path is highlighted.
	a.focus[s.ID] = "e1"
	s.Focus = "e1"
	if got := a.focusedEditorFile(s); got != "/tmp/demo/internal/auth.go" {
		t.Errorf("focusedEditorFile with e1 focused = %q, want /tmp/demo/internal/auth.go", got)
	}

	// Even if a legacy sideFiles viewer is open, focused Terminal does not highlight it
	// and focused Editor Pane highlights the Editor Pane's file.
	a.openView(s, sideFiles, &fileView{pane: "a", path: "/tmp/demo/other.go", rel: "other.go"})
	if got := a.focusedEditorFile(s); got != "/tmp/demo/internal/auth.go" {
		t.Errorf("focusedEditorFile with e1 focused and sideView = %q, want /tmp/demo/internal/auth.go", got)
	}
	a.focus[s.ID] = "a"
	s.Focus = "a"
	if got := a.focusedEditorFile(s); got != "" {
		t.Errorf("focusedEditorFile with terminal focused and sideView = %q, want empty", got)
	}
}

func TestRenameSyncsEditorPanesAndRefreshesLanguage(t *testing.T) {
	renames := make(chan proto.FileRenameParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.file" {
			var p proto.FileRenameParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			renames <- p
		}
		return true, nil
	})
	defer stop()

	a := testApp(t)
	h := a.local()
	h.cl = cl
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// unsaved\n"})
	if got, want := fv.st.Buffer.Language(), editor.LanguageFor("auth.go"); got != want {
		t.Fatalf("initial language = %v, want %v", got, want)
	}

	// Add a second session anchored inside /tmp/demo/internal to verify Dir+Rel rewrite,
	// and a remote host session with the same path to verify host isolation.
	s2 := proto.Session{
		ID: "s2", Project: "p1", Name: "sub",
		Panes: []proto.Pane{{ID: "e2", File: "/tmp/demo/internal/auth.go", Rel: "auth.go", Dir: "/tmp/demo/internal", Status: proto.Idle}},
		Focus: "e2",
	}
	a.st.Sessions = append(a.st.Sessions, s2)
	a.own(h, s2)
	ep2 := a.ensureEditor(&a.st.Sessions[1].Panes[0])
	showFileText(ep2.file, "package internal\n")

	otherHost := &host{name: "remote", conn: connReady, loaded: true}
	a.hosts = append(a.hosts, otherHost)
	rs := proto.Session{
		ID: "rs1", Project: "rp1", Name: "remote",
		Panes: []proto.Pane{{ID: "re1", File: "/tmp/demo/internal/auth.go", Rel: "internal/auth.go", Dir: "/tmp/demo", Status: proto.Idle}},
		Focus: "re1",
	}
	a.st.Sessions = append(a.st.Sessions, rs)
	a.own(otherHost, rs)
	rep := a.ensureEditor(&a.st.Sessions[2].Panes[0])
	showFileText(rep.file, "package internal\n")

	// 1. Folder rename: /tmp/demo/internal -> /tmp/demo/pkg
	a.renamed(h, "/tmp/demo/internal", "/tmp/demo/pkg", "internal", "pkg")
	select {
	case p := <-renames:
		want := proto.FileRenameParams{From: "/tmp/demo/internal", To: "/tmp/demo/pkg", FromRel: "internal", ToRel: "pkg"}
		if p != want {
			t.Fatalf("pane.file = %+v, want %+v", p, want)
		}
	case <-time.After(time.Second):
		t.Fatal("pane.file RPC was not called on folder rename")
	}
	e1 := s.PaneByID("e1")
	if e1.File != "/tmp/demo/pkg/auth.go" || e1.Rel != "pkg/auth.go" || e1.Dir != "/tmp/demo" {
		t.Errorf("e1 after folder rename = %+v", e1)
	}
	if fv.path != "/tmp/demo/pkg/auth.go" || fv.rel != "pkg/auth.go" || !fv.st.Buffer.Modified() {
		t.Errorf("fv after folder rename = path:%q rel:%q modified:%v", fv.path, fv.rel, fv.st.Buffer.Modified())
	}
	if a.ensureEditor(e1).file != fv {
		t.Fatal("ensureEditor dropped renamed editor state")
	}
	e2 := a.session("s2").PaneByID("e2")
	if e2.File != "/tmp/demo/pkg/auth.go" || e2.Dir != "/tmp/demo/pkg" || e2.Rel != "auth.go" {
		t.Errorf("e2 anchored in renamed folder = %+v", e2)
	}
	// Remote host's pane with the same path must remain untouched.
	re1 := a.session("rs1").PaneByID("re1")
	if re1.File != "/tmp/demo/internal/auth.go" || rep.file.path != "/tmp/demo/internal/auth.go" {
		t.Errorf("remote host pane was mutated by local rename: %+v / %q", re1, rep.file.path)
	}

	// 2. File rename with extension change: auth.go -> auth.ts updates syntax language while keeping edits.
	a.renamed(h, "/tmp/demo/pkg/auth.go", "/tmp/demo/pkg/auth.ts", "pkg/auth.go", "pkg/auth.ts")
	select {
	case p := <-renames:
		want := proto.FileRenameParams{From: "/tmp/demo/pkg/auth.go", To: "/tmp/demo/pkg/auth.ts", FromRel: "pkg/auth.go", ToRel: "pkg/auth.ts"}
		if p != want {
			t.Fatalf("pane.file = %+v, want %+v", p, want)
		}
	case <-time.After(time.Second):
		t.Fatal("pane.file RPC was not called on file rename")
	}
	if got, want := fv.st.Buffer.Language(), editor.LanguageFor("auth.ts"); got != want {
		t.Errorf("language after .go -> .ts rename = %v, want %v", got, want)
	}
	if !fv.st.Buffer.Modified() {
		t.Error("file rename lost unsaved buffer edits")
	}
	if e2.Rel != "auth.ts" || ep2.file.st.Buffer.Language() != editor.LanguageFor("auth.ts") {
		t.Errorf("e2 after file rename = rel:%q lang:%v", e2.Rel, ep2.file.st.Buffer.Language())
	}

	// 3. Extension removed / unknown extension clears syntax language to nil.
	a.renamed(h, "/tmp/demo/pkg/auth.ts", "/tmp/demo/pkg/notes.txt", "pkg/auth.ts", "pkg/notes.txt")
	<-renames
	if got := fv.st.Buffer.Language(); got != nil {
		t.Errorf("language after .ts -> .txt rename = %v, want nil", got)
	}
}

func TestDeleteInvalidatesCleanEditorPaneAndPreservesDirtyBuffer(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	h := a.local()
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "fs.stat" {
			return proto.FSStat{Exists: false}, nil
		}
		return true, nil
	})
	defer stop()
	h.cl = cl

	s, cleanFV := withEditorPane(a, "e1", "/tmp/demo/internal/clean.go", "internal/clean.go", false)
	dirtyPane := proto.Pane{ID: "e2", File: "/tmp/demo/internal/dirty.go", Rel: "internal/dirty.go", Dir: "/tmp/demo", Status: proto.Idle}
	s.Panes = append(s.Panes, dirtyPane)
	s.Layout = s.Layout.WrapRight("e2", 0.4)
	dirtyFV := a.ensureEditor(&s.Panes[2]).file
	dirtyFV.fetched = time.Now()
	showFileText(dirtyFV, "package internal\n")
	dirtyFV.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// keep me\n"})

	// Delete the containing folder: both Editor Panes have fetched invalidated.
	a.deleted(h, "/tmp/demo/internal")
	if !cleanFV.fetched.IsZero() {
		t.Error("delete did not invalidate fetched on unmodified Editor Pane")
	}

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	drain(t, func() bool { return cleanFV.gone })
	tt.Frame()

	// Unmodified pane shows "The file is gone"; dirty buffer stays open with edits.
	if !cleanFV.gone {
		t.Fatal("unmodified Editor Pane did not mark file gone after delete")
	}
	if !tt.HasText(locales.FilesGone()) {
		t.Fatalf("unmodified Editor Pane did not render %q; texts %q", locales.FilesGone(), tt.Texts())
	}
	if dirtyFV.gone || !dirtyFV.st.Buffer.Modified() || bufferText(dirtyFV.st.Buffer) != "// keep me\npackage internal\n" {
		t.Fatalf("dirty Editor Pane was clobbered on delete: gone=%v modified=%v text=%q",
			dirtyFV.gone, dirtyFV.st.Buffer.Modified(), bufferText(dirtyFV.st.Buffer))
	}
}
