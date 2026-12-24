package main

import (
	"encoding/json"
	"errors"
	"math"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/client"
	"kero/internal/proto"
	"kero/locales"
)

func TestEditorRatio(t *testing.T) {
	const narrowThreshold = minPanes + minSide + paneGap // 668
	cases := []struct {
		name      string
		sideWidth float32 // prefs.SideWidth; 0 for defaultSide
		w         float32
		want      float64
	}{
		{"zero", 0, 0, 0.5},
		{"negative", 0, -100, 0.5},
		{"narrow", 0, 500, 0.5},
		{"just under threshold", 0, narrowThreshold - 1, 0.5},
		// Between 668 and 780 the editor leaves the panes minPanes, as the viewer does.
		{"at threshold", 0, narrowThreshold, float64(narrowThreshold-minPanes) / float64(narrowThreshold)},
		{"panes keep minPanes", 0, 700, float64(700-minPanes) / 700},
		{"defaultSide fits", 0, minPanes + defaultSide, float64(defaultSide) / float64(minPanes+defaultSide)},
		{"standard", 0, 1000, float64(defaultSide) / 1000},
		{"wide clamped to MinRatio", 0, 4000, proto.MinRatio},
		{"user's width", 600, 1200, 0.5},
		{"user's width leaves minPanes", 900, 1000, float64(1000-minPanes) / 1000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp(t)
			a.prefs.SideWidth = tc.sideWidth
			got := a.editorRatio(tc.w)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("editorRatio(%v) = %v, want %v", tc.w, got, tc.want)
			}
			if got < proto.MinRatio || got > proto.MaxRatio {
				t.Errorf("editorRatio(%v) = %v outside [%v, %v]", tc.w, got, proto.MinRatio, proto.MaxRatio)
			}
			if tc.w >= narrowThreshold {
				if panes := tc.w * float32(1-got); panes < minPanes-0.01 {
					t.Errorf("editorRatio(%v) leaves the panes %v, less than minPanes", tc.w, panes)
				}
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
	if got := a.editorRatio(a.panesRowWidth(s)); got != 0.5 {
		t.Errorf("editorRatio with Diff Viewer narrowing panes row = %v, want 0.5", got)
	}
}

// recv receives from ch, failing the test rather than hanging when nothing
// comes.
func recv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// waitInOrder waits until every call made through callInOrder on h so far
// has been answered: a fake kerod has seen all of them, so a call it did
// not see was never made.
func waitInOrder(t *testing.T, h *host) {
	t.Helper()
	if h.inOrder != nil {
		recv(t, h.inOrder, "the host's Editor Pane calls")
	}
}

// noneSent fails the test if ch holds a value: call it after waitInOrder.
func noneSent[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected %s: %+v", what, v)
	default:
	}
}

// pinRecorder is a fake kerod that reports each pane.pin call's params.
func pinRecorder(t *testing.T) (*client.Client, chan proto.PinParams) {
	t.Helper()
	pins := make(chan proto.PinParams, 8)
	cl, _ := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.pin" {
			var p proto.PinParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			pins <- p
		}
		return true, nil
	})
	return cl, pins
}

// concurrentClient is a fake kerod that, as kerod does, serves each call
// of the connection on its own goroutine.
func concurrentClient(t *testing.T, handle func(string, json.RawMessage) (any, error)) *client.Client {
	t.Helper()
	t.Setenv("KERO_HOME", t.TempDir())
	t.Setenv("KERO_SOCKET", "")
	listener, err := net.Listen("unix", proto.SocketPath())
	if err != nil {
		t.Fatal(err)
	}
	var served sync.WaitGroup
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
		var wmu sync.Mutex
		var hello proto.Hello
		if dec.Decode(&hello) != nil || enc.Encode(proto.Welcome{Version: proto.Version}) != nil {
			return
		}
		for {
			var req struct {
				ID     int64           `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if dec.Decode(&req) != nil {
				return
			}
			served.Add(1)
			go func() {
				defer served.Done()
				result, err := handle(req.Method, req.Params)
				msg := proto.Message{ID: req.ID, Result: result}
				if err != nil {
					msg.Error = err.Error()
				}
				wmu.Lock()
				enc.Encode(msg)
				wmu.Unlock()
			}()
		}
	}()
	cl, err := client.Connect(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close(); listener.Close(); served.Wait() })
	return cl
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

// fakeEditorDaemon starts a projectClient implementing kerod's pane.editor
// semantics on its own server-owned session copy, reporting each pane.editor
// request on the returned channel.
func fakeEditorDaemon(t *testing.T, initial *proto.Session) (*client.Client, func(), chan proto.EditorParams) {
	t.Helper()
	srv := *initial
	srv.Panes = append([]proto.Pane(nil), initial.Panes...)
	srv.Layout = initial.Layout.Clone()
	called := make(chan proto.EditorParams, 16)
	nextID := 1
	snapshot := func(created string) proto.Session {
		out := srv
		out.Panes = append([]proto.Pane(nil), srv.Panes...)
		out.Layout = srv.Layout.Clone()
		out.CreatedPane = created
		return out
	}
	handleEditor := func(p proto.EditorParams) proto.Session {
		defer func() { called <- p }()
		for i := range srv.Panes {
			if srv.Panes[i].Editor() && srv.Panes[i].File == p.File {
				if p.Pin {
					srv.Panes[i].Preview = false
				}
				srv.Focus = srv.Panes[i].ID
				srv.Zoomed = ""
				return snapshot(srv.Panes[i].ID)
			}
		}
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
					return snapshot(srv.Panes[i].ID)
				}
			}
		}
		id := "e" + itoa(nextID)
		nextID++
		if srv.Layout == nil {
			srv.Layout = &proto.Layout{Pane: srv.Panes[0].ID}
		}
		srv.Layout = srv.Layout.WrapRight(id, p.Ratio)
		srv.Panes = append(srv.Panes, proto.Pane{
			ID:      id,
			File:    p.File,
			Rel:     p.Rel,
			Dir:     p.Dir,
			Preview: !p.Pin,
			Status:  proto.Idle,
		})
		srv.Focus = id
		srv.Zoomed = ""
		return snapshot(id)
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
	return cl, stop, called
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

	cl, stop, called := fakeEditorDaemon(t, s)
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
		return recv(t, called, "pane.editor RPC")
	}

	// Single-click internal/auth.go -> Preview Editor Pane anchored to filesRoot (/tmp/demo), not /tmp/demo/internal.
	if err := tt.Click("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	c0 := waitCall()
	drain(t, func() bool { return a.session("s1").PaneByID("e1") != nil })
	tt.Frame()
	wantRatio := a.editorRatio(a.side.rowW)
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
	// must NOT fire a redundant third call. Wait on click 1 before click 2 (within
	// the double-click window) so RPC ordering is deterministic under -race.
	tt.Advance(time.Second)
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	if c1 := waitCall(); c1.Pin || c1.File != "/tmp/demo/main.go" {
		t.Fatalf("double-click click 1 sent %+v, want Pin:false for main.go", c1)
	}
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.Frame()
	last := waitCall()
	drain(t, func() bool { p := a.session("s1").PaneByID("e1"); return p != nil && !p.Preview })
	tt.Frame()
	if !last.Pin || last.File != "/tmp/demo/main.go" {
		t.Fatalf("double-click click 2 sent %+v, want Pin:true for main.go", last)
	}
	waitInOrder(t, a.local())
	noneSent(t, called, "pane.editor call from the double-click's release")
	if s = a.session("s1"); s.PaneByID("e1").Preview {
		t.Fatal("double-click in Files tree did not pin e1")
	}

	// Single-click auth.go -> opens a separate Preview Editor Pane e2 (leaving Pinned e1 untouched).
	// Then single-clicking already-open Pinned main.go focuses e1 without replacing Preview e2.
	tt.Advance(time.Second)
	if err := tt.Click("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	waitCall()
	drain(t, func() bool { return a.session("s1").PaneByID("e2") != nil })
	tt.Frame()
	tt.Advance(time.Second)
	tt.ClickAt(mainRow.X+mainRow.W/2, mainRow.Y+mainRow.H/2)
	tt.Frame()
	waitCall()
	drain(t, func() bool { return a.focusOf(a.session("s1")) == "e1" })
	s = a.session("s1")
	if len(s.Panes) != 4 || s.PaneByID("e2").File != "/tmp/demo/internal/auth.go" || !s.PaneByID("e2").Preview {
		t.Fatalf("clicking already-open pinned file touched preview pane: %+v", s.Panes)
	}

	// Double-click unopened notes.md in Files tree -> replaces/opens and pins e2 with no third call.
	tt.Advance(time.Second)
	tt.ClickAt(notesRow.X+notesRow.W/2, notesRow.Y+notesRow.H/2)
	_ = waitCall() // click 1 (Pin: false)
	tt.ClickAt(notesRow.X+notesRow.W/2, notesRow.Y+notesRow.H/2)
	tt.Frame()
	last = waitCall()
	drain(t, func() bool {
		p := a.session("s1").PaneByID("e2")
		return p != nil && p.File == "/tmp/demo/notes.md" && !p.Preview
	})
	tt.Frame()
	if !last.Pin || last.File != "/tmp/demo/notes.md" || last.Dir != "/tmp/demo" {
		t.Fatalf("double-click notes.md sent %+v, want Pin:true File:/tmp/demo/notes.md Dir:/tmp/demo", last)
	}
	waitInOrder(t, a.local())
	noneSent(t, called, "pane.editor call from the double-click's release")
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
	drain := pumpUpdates(a)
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

	// Opening another file from Files anchors the new pane to the same root,
	// not the file's folder, so Files and Changes keep their root.
	cl, stop, called := fakeEditorDaemon(t, s)
	defer stop()
	a.local().cl = cl
	a.openEditorFile(s, "/tmp/demo/pkg/other/x.go", "pkg/other/x.go", false)
	if c := recv(t, called, "pane.editor RPC"); c.Dir != "/tmp/demo" || c.File != "/tmp/demo/pkg/other/x.go" {
		t.Fatalf("pane.editor from an editor-only session = %+v, want Dir /tmp/demo", c)
	}
	drain(t, func() bool {
		p := a.session("s1").PaneByID("e1")
		return p != nil && p.File == "/tmp/demo/pkg/other/x.go"
	})
	if _, root := a.filesRoot(a.session("s1")); root != "/tmp/demo" {
		t.Errorf("Files root after opening a nested file = %q, want /tmp/demo", root)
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
	cl, pins := pinRecorder(t)
	waitPin := func(t *testing.T, wantID string) {
		t.Helper()
		if p := recv(t, pins, "pane.pin for "+wantID); p.ID != wantID {
			t.Fatalf("pane.pin ID = %q, want %q", p.ID, wantID)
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
	// A state kerod sent before it heard of the pin says Preview again: the
	// edit already pinned it, and is no new edit.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// again\n"})
	tt.Frame()
	s.PaneByID("e1").Preview = true
	tt.Frame()
	tt.Frame()
	waitInOrder(t, a.local())
	noneSent(t, pins, "pane.pin with no new edit")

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

// A Preview Editor Pane whose text loads with edits backed up has no edit
// the user made: it stays a Preview one until they edit it.
func TestPreviewDoesNotAutoPinOnRestoredEdits(t *testing.T) {
	cl, pins := pinRecorder(t)
	a := testApp(t)
	a.local().cl = cl
	s := a.session("s1")
	s.Panes[1] = proto.Pane{ID: "e1", File: "/tmp/demo/auth.go", Rel: "auth.go", Dir: "/tmp/demo", Preview: true, Status: proto.Idle}
	var l *proto.Layout
	s.Layout = l.Split("a", "e1", "right", 0.5)
	if a.side.backup.unsaved == nil {
		a.side.backup.unsaved = map[string]unsavedText{}
	}
	u := unsavedText{Kind: editorFiles, Path: "/tmp/demo/auth.go", Text: "// backed up\npackage auth\n"}
	a.side.backup.unsaved[u.key()] = u
	fv := a.ensureEditor(&s.Panes[1]).file
	fv.fetched = time.Now()
	a.showFile(fv, []byte("package auth\n"))
	if !fv.st.Buffer.Modified() {
		t.Fatal("the backed-up edit was not restored")
	}
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Frame()
	if !s.PaneByID("e1").Preview {
		t.Fatal("restoring backed-up edits pinned the Preview Editor Pane")
	}
	waitInOrder(t, a.local())
	noneSent(t, pins, "pane.pin for restored edits")

	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "x"})
	tt.Frame()
	if s.PaneByID("e1").Preview {
		t.Fatal("editing restored text did not pin the Preview Editor Pane")
	}
	if p := recv(t, pins, "pane.pin"); p.ID != "e1" {
		t.Fatalf("pane.pin ID = %q, want e1", p.ID)
	}
}

func TestPreviewDoesNotAutoPinOnZoomOrSolePane(t *testing.T) {
	cl, pins := pinRecorder(t)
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

	waitInOrder(t, a.local())
	noneSent(t, pins, "pane.pin RPC")
}

// kerod serves a connection's calls concurrently: a pin made before a
// click on another file reaches it first, so the click opens a new
// Preview Editor Pane rather than replacing the pane just pinned.
func TestEditorPaneCallsReachKerodInOrder(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	var mu sync.Mutex
	var order []string
	editorDone := make(chan struct{})
	cl := concurrentClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "pane.pin":
			// Hold the pin until the click's call comes, as it would to a
			// kerod that serves calls as they come; it never does while the
			// pin is unanswered.
			select {
			case <-editorDone:
			case <-time.After(300 * time.Millisecond):
			}
		case "pane.editor":
			defer close(editorDone)
		}
		mu.Lock()
		order = append(order, method)
		mu.Unlock()
		if method == "pane.editor" {
			return *orderedOpenAnswer(raw), nil
		}
		return true, nil
	})
	a.local().cl = cl
	s, _ := withEditorPane(a, "e1", "/tmp/demo/auth.go", "auth.go", true)
	a.pinPane(s.PaneByID("e1"))
	a.openEditorFile(s, "/tmp/demo/main.go", "main.go", false)
	waitInOrder(t, a.local())
	drain(t, func() bool { return a.session("s1").PaneByID("e2") != nil })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"pane.pin", "pane.editor"}) {
		t.Fatalf("kerod served %v, want the pin before the click's open", order)
	}
}

// A pane dragged into place, then a click on a file: kerod serves the
// drag's layout first, which it would refuse after the click's new pane,
// losing the drag.
func TestLayoutReachesKerodBeforeALaterEditorPaneCall(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	var mu sync.Mutex
	var order []string
	editorDone := make(chan struct{})
	cl := concurrentClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "layout":
			// Hold the layout until the click's call comes, which it never
			// does while the layout is unanswered.
			select {
			case <-editorDone:
			case <-time.After(300 * time.Millisecond):
			}
		case "pane.editor":
			defer close(editorDone)
		}
		mu.Lock()
		order = append(order, method)
		mu.Unlock()
		if method == "pane.editor" {
			return *orderedOpenAnswer(raw), nil
		}
		return true, nil
	})
	a.local().cl = cl
	s := a.session("s1")
	a.movePane(s.ID, "b", "a", zoneLeft)
	a.openEditorFile(s, "/tmp/demo/main.go", "main.go", false)
	waitInOrder(t, a.local())
	drain(t, func() bool { return a.session("s1").PaneByID("e2") != nil })
	mu.Lock()
	defer mu.Unlock()
	if i := slices.Index(order, "layout"); i < 0 || i > slices.Index(order, "pane.editor") {
		t.Fatalf("kerod served %v, want the drag's layout before the click's open", order)
	}
}

// orderedOpenAnswer is the session kerod answers pane.editor with in
// TestEditorPaneCallsReachKerodInOrder: e1 pinned, and the file opened in
// a new Preview Editor Pane e2.
func orderedOpenAnswer(raw json.RawMessage) *proto.Session {
	var p proto.EditorParams
	_ = json.Unmarshal(raw, &p)
	var l *proto.Layout
	return &proto.Session{
		ID: p.Session, Project: "p1", Name: "demo",
		Panes: []proto.Pane{
			{ID: "a", Shell: "fish", Dir: "/tmp", Status: proto.Idle, Progress: -1},
			{ID: "e1", File: "/tmp/demo/auth.go", Rel: "auth.go", Dir: "/tmp/demo", Status: proto.Idle},
			{ID: "e2", File: p.File, Rel: p.Rel, Dir: p.Dir, Preview: true, Status: proto.Idle},
		},
		Layout:      l.Split("a", "e1", "right", 0.5).WrapRight("e2", p.Ratio),
		Focus:       "e2",
		CreatedPane: "e2",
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

	cl, stop, _ := fakeEditorDaemon(t, s)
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

	// Hiding Files closes a file viewer it opened (as a backup restores),
	// still leaving the Editor Pane open.
	a.showTab(sideFiles)
	a.openView(a.session("s1"), sideFiles, &fileView{pane: "a", path: "/tmp/demo/main.go", rel: "main.go"})
	tt.Frame()
	a.run("files.toggle", nil)
	tt.Frame()
	if a.viewOf(a.session("s1")) != nil {
		t.Fatal("files.toggle off left the Files viewer open")
	}
	if a.session("s1").PaneByID("e1") == nil {
		t.Fatal("files.toggle off closed Editor Pane e1")
	}
}

func TestFilesTreeHighlightsFocusedEditorPane(t *testing.T) {
	a := testApp(t)
	s, _ := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)
	highlighted := func() string {
		if p := a.focusedEditorPane(s); p != nil {
			return p.File
		}
		return ""
	}

	// Terminal focused -> no file highlighted.
	a.focus[s.ID] = "a"
	s.Focus = "a"
	if got := highlighted(); got != "" {
		t.Errorf("highlight with terminal focused = %q, want empty", got)
	}

	// Editor Pane focused -> its file path is highlighted.
	a.focus[s.ID] = "e1"
	s.Focus = "e1"
	if got := highlighted(); got != "/tmp/demo/internal/auth.go" {
		t.Errorf("highlight with e1 focused = %q, want /tmp/demo/internal/auth.go", got)
	}

	// Even if a legacy sideFiles viewer is open, focused Terminal does not highlight it
	// and focused Editor Pane highlights the Editor Pane's file.
	a.openView(s, sideFiles, &fileView{pane: "a", path: "/tmp/demo/other.go", rel: "other.go"})
	if got := highlighted(); got != "/tmp/demo/internal/auth.go" {
		t.Errorf("highlight with e1 focused and sideView = %q, want /tmp/demo/internal/auth.go", got)
	}
	a.focus[s.ID] = "a"
	s.Focus = "a"
	if got := highlighted(); got != "" {
		t.Errorf("highlight with terminal focused and sideView = %q, want empty", got)
	}
}

func TestRenameSyncsEditorPanesAndRefreshesLanguage(t *testing.T) {
	renames := make(chan proto.FileRenameParams, 4)
	fsRenames := make(chan proto.FSRenameParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "pane.file":
			var p proto.FileRenameParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			renames <- p
		case "fs.rename":
			var p proto.FSRenameParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			fsRenames <- p
		}
		return true, nil
	})
	defer stop()

	a := testApp(t)
	drain := pumpUpdates(a)
	h := a.local()
	h.cl = cl
	_, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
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

	// 1. Folder rename in the Files tree: /tmp/demo/internal -> /tmp/demo/pkg,
	// through the name field, as the user renames it.
	langBefore := fv.st.Buffer.Language()
	a.startRenameEntry(a.session("s1"), "a", fileItem{
		FSEntry: proto.FSEntry{Name: "internal", Dir: true},
		path:    "/tmp/demo/internal", rel: "internal", parent: "/tmp/demo",
	})
	a.side.files.edit.name = "pkg"
	a.commitName()
	if p := recv(t, fsRenames, "fs.rename"); p.From != "/tmp/demo/internal" || p.To != "/tmp/demo/pkg" {
		t.Fatalf("fs.rename = %+v", p)
	}
	drain(t, func() bool { return a.session("s1").PaneByID("e1").File == "/tmp/demo/pkg/auth.go" })
	if p, want := recv(t, renames, "pane.file on folder rename"), (proto.FileRenameParams{From: "/tmp/demo/internal", To: "/tmp/demo/pkg", FromRel: "internal", ToRel: "pkg"}); p != want {
		t.Fatalf("pane.file = %+v, want %+v", p, want)
	}
	if fv.st.Buffer.Language() != langBefore {
		t.Error("folder rename changed the file's language")
	}
	e1 := a.session("s1").PaneByID("e1")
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
	fileRename := proto.FileRenameParams{From: "/tmp/demo/pkg/auth.go", To: "/tmp/demo/pkg/auth.ts", FromRel: "pkg/auth.go", ToRel: "pkg/auth.ts"}
	a.renamed(h, fileRename)
	if p := recv(t, renames, "pane.file on file rename"); p != fileRename {
		t.Fatalf("pane.file = %+v, want %+v", p, fileRename)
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
	a.renamed(h, proto.FileRenameParams{From: "/tmp/demo/pkg/auth.ts", To: "/tmp/demo/pkg/notes.txt", FromRel: "pkg/auth.ts", ToRel: "pkg/notes.txt"})
	recv(t, renames, "pane.file on extension change")
	if got := fv.st.Buffer.Language(); got != nil {
		t.Errorf("language after .ts -> .txt rename = %v, want nil", got)
	}

	// 4. A rename no Editor Pane shows is no news to kerod's Editor Panes.
	a.renamed(h, proto.FileRenameParams{From: "/tmp/demo/README.md", To: "/tmp/demo/README.txt", FromRel: "README.md", ToRel: "README.txt"})
	waitInOrder(t, h)
	noneSent(t, renames, "pane.file for a rename no Editor Pane shows")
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

// A click's pane.editor call still waiting its turn when the session opens
// another file is taken back, and an answer to an earlier call than the
// session's latest shows nothing.
func TestStaleOpenEditorResponseDiscarded(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	s := a.session("s1")
	base := *s
	base.Panes = append([]proto.Pane(nil), s.Panes...)
	base.Layout = s.Layout.Clone()
	firstDone := make(chan struct{})
	releaseFirst := make(chan struct{})
	served := make(chan string, 8)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		var p proto.EditorParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		served <- p.File
		out := base
		out.Panes = append([]proto.Pane(nil), base.Panes...)
		out.Panes = append(out.Panes, proto.Pane{
			ID: "e1", File: p.File, Rel: p.Rel, Dir: p.Dir, Preview: !p.Pin, Status: proto.Idle,
		})
		out.Layout = base.Layout.WrapRight("e1", 0.4)
		out.Focus, out.CreatedPane = "e1", "e1"
		if p.File == "/tmp/demo/old.go" {
			close(firstDone)
			<-releaseFirst
		}
		return out, nil
	})
	defer stop()
	a.local().cl = cl

	// kerod holds the answer to old.go's (Preview). Meanwhile the user
	// clicks mid.go (Preview), then double-clicks new.go (Pinned).
	a.openEditorFile(s, "/tmp/demo/old.go", "old.go", false)
	<-firstDone
	a.openEditorFile(s, "/tmp/demo/mid.go", "mid.go", false)
	a.openEditorFile(s, "/tmp/demo/new.go", "new.go", true)
	close(releaseFirst)

	drain(t, func() bool { e1 := a.session("s1").PaneByID("e1"); return e1 != nil && e1.File == "/tmp/demo/new.go" })
	waitInOrder(t, a.local())
	if got := []string{recv(t, served, "old.go's call"), recv(t, served, "new.go's call")}; !slices.Equal(got, []string{"/tmp/demo/old.go", "/tmp/demo/new.go"}) {
		t.Fatalf("kerod served %v, want old.go then new.go", got)
	}
	noneSent(t, served, "pane.editor for mid.go, which new.go replaced before its turn")
	if e1 := a.session("s1").PaneByID("e1"); e1.Preview {
		t.Fatalf("stale response overwrote newer state: %+v", e1)
	}

	// The answers of one session's calls do not stand for another's: an
	// error of a call that a later one in another session follows is said.
	failed := make(chan struct{})
	cl2, stop2 := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		var p proto.EditorParams
		_ = json.Unmarshal(raw, &p)
		if p.Session == "s1" {
			defer close(failed)
			return nil, errors.New("disk full")
		}
		return nil, errors.New("not found")
	})
	defer stop2()
	a.local().cl = cl2
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "s2", Project: "p1", Name: "two",
		Panes: []proto.Pane{{ID: "c", Shell: "fish", Dir: "/tmp", Status: proto.Idle, Progress: -1}}, Focus: "c"})
	a.openEditorFile(a.session("s1"), "/tmp/demo/a.go", "a.go", false)
	a.openEditorFile(a.session("s2"), "/tmp/b.go", "b.go", false)
	recv(t, failed, "s1's call")
	drain(t, func() bool { return a.pendingToast == "disk full" })
}

func TestRenameSurvivesStaleStateAndCrossRootClearsStaleRel(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	h := a.local()
	gate := make(chan struct{}, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "pane.file" {
			<-gate
		}
		return true, nil
	})
	defer stop()
	h.cl = cl
	snapshot := func() proto.State {
		s := a.session("s1")
		return proto.State{
			Projects: append([]proto.Project(nil), a.st.Projects...),
			Sessions: []proto.Session{{
				ID: s.ID, Project: s.Project, Name: s.Name, Focus: s.Focus, Layout: s.Layout.Clone(),
				Panes: append([]proto.Pane(nil), s.Panes...),
			}},
		}
	}

	// Pane whose File is outside its anchored Dir (cross-root rename).
	_, fv := withEditorPane(a, "e1", "/tmp/other/script.go", "old/script.go", false)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edit\n"})
	staleState := snapshot()

	a.renamed(h, proto.FileRenameParams{From: "/tmp/other/script.go", To: "/tmp/other/script.py", FromRel: "script.go", ToRel: "script.py"})
	e1 := a.session("s1").PaneByID("e1")
	if e1.Rel != "" {
		t.Errorf("cross-root rename kept stale Rel %q, want empty", e1.Rel)
	}
	if got, want := fv.st.Buffer.Language(), editor.LanguageFor("script.py"); got != want {
		t.Errorf("cross-root rename language = %v, want %v", got, want)
	}

	// An intervening kerod state broadcast carrying the old path must NOT drop the live editor.
	a.mergeState(h, staleState)
	a.prunePanes()
	if a.editors["e1"] == nil || a.editors["e1"].file != fv || !fv.st.Buffer.Modified() {
		t.Fatal("stale state broadcast during rename dropped live editor buffer")
	}
	if got := a.session("s1").PaneByID("e1").File; got != "/tmp/other/script.py" {
		t.Errorf("stale state reverted pane File to %q", got)
	}
	gate <- struct{}{}
	drain(t, func() bool { return len(a.editors["e1"].renames) == 0 })

	// A folder rename moves the Dir of a pane anchored in it too, which a
	// stale state keeps as well; and two renames kerod has yet to hear of
	// keep both old paths, the first heard leaving the second's.
	s := a.session("s1")
	s.Panes = append(s.Panes, proto.Pane{ID: "e2", File: "/tmp/other/sub/y.go", Rel: "y.go", Dir: "/tmp/other/sub", Status: proto.Idle})
	s.Layout = s.Layout.WrapRight("e2", 0.3)
	a.own(h, *s)
	ep2 := a.ensureEditor(&s.Panes[len(s.Panes)-1])
	staleState = snapshot()
	a.renamed(h, proto.FileRenameParams{From: "/tmp/other/sub", To: "/tmp/other/lib", FromRel: "sub", ToRel: "lib"})
	middleState := snapshot()
	a.renamed(h, proto.FileRenameParams{From: "/tmp/other/lib/y.go", To: "/tmp/other/lib/z.go", FromRel: "lib/y.go", ToRel: "lib/z.go"})
	want := proto.Pane{ID: "e2", File: "/tmp/other/lib/z.go", Rel: "z.go", Dir: "/tmp/other/lib", Status: proto.Idle}
	for _, st := range []proto.State{staleState, middleState} {
		a.mergeState(h, st)
		a.prunePanes()
		if got := *a.session("s1").PaneByID("e2"); got.File != want.File || got.Rel != want.Rel || got.Dir != want.Dir {
			t.Errorf("stale state gave e2 %+v, want File/Rel/Dir of %+v", got, want)
		}
		if a.editors["e2"] != ep2 {
			t.Fatal("stale state during folder rename dropped e2's editor")
		}
	}
	gate <- struct{}{}
	drain(t, func() bool { return len(ep2.renames) == 1 })
	a.mergeState(h, middleState)
	a.prunePanes()
	if a.editors["e2"] != ep2 || a.session("s1").PaneByID("e2").File != want.File {
		t.Fatal("the first rename heard forgot the second's old path")
	}
	gate <- struct{}{}
	drain(t, func() bool { return len(ep2.renames) == 0 })
}
