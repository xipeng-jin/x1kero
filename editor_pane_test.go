package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/git"
	"kero/internal/proto"
	"kero/locales"
)

func TestEditorPaneStateLifecycle(t *testing.T) {
	a := testApp(t)
	s := a.session("s1")
	ep := proto.Pane{
		ID:      "e1",
		File:    "/tmp/demo/internal/auth.go",
		Rel:     "internal/auth.go",
		Dir:     "/tmp/demo",
		Preview: true,
		Status:  proto.Idle,
	}
	s.Panes = append(s.Panes, ep)
	s.Layout = s.Layout.WrapRight("e1", 0.4)

	// ensureTerm must ignore Editor Panes (never attach a terminal).
	a.local().conn = connReady
	a.ensureTerm("e1")
	if a.terms["e1"] != nil {
		t.Fatal("ensureTerm attached a terminal to an Editor Pane")
	}

	// ensureEditor creates and reuses state per pane ID.
	fv := a.ensureEditor(&s.Panes[2])
	if fv == nil || fv.pane != "e1" || fv.path != ep.File || fv.rel != ep.Rel {
		t.Fatalf("ensureEditor = %+v", fv)
	}
	if got := a.ensureEditor(&s.Panes[2]); got != fv {
		t.Fatal("ensureEditor did not reuse state for the same pane and file")
	}

	// Updating Rel on the same file keeps the existing buffer state.
	s.Panes[2].Rel = "auth.go"
	if got := a.ensureEditor(&s.Panes[2]); got != fv || fv.rel != "auth.go" {
		t.Fatalf("updating Rel replaced state or missed Rel: %+v", got)
	}

	// Replacing a Preview Editor Pane's File creates fresh state.
	s.Panes[2].File = "/tmp/demo/main.go"
	s.Panes[2].Rel = "main.go"
	fv2 := a.ensureEditor(&s.Panes[2])
	if fv2 == fv || fv2.path != "/tmp/demo/main.go" || fv2.rel != "main.go" {
		t.Fatalf("changing File did not reset editor state: %+v", fv2)
	}
	if a.fileViewLive(fv) || !a.fileViewLive(fv2) {
		t.Fatal("fileViewLive did not reject replaced editor state")
	}

	// State sync (mergeState + prunePanes) cleans up editor state when File changes or pane closes.
	next := a.st
	next.Sessions = append([]proto.Session(nil), a.st.Sessions...)
	next.Sessions[0].Panes = append([]proto.Pane(nil), s.Panes...)
	next.Sessions[0].Panes[2].File = "/tmp/demo/other.go"
	next.Sessions[0].Panes[2].Rel = "other.go"
	a.mergeState(a.local(), next)
	a.prunePanes()
	if a.editors["e1"] != nil {
		t.Fatal("prunePanes did not clean up editor state when pane File changed")
	}

	// closePane drops editor state.
	s = a.session("s1")
	a.ensureEditor(&s.Panes[2])
	if a.editors["e1"] == nil {
		t.Fatal("editor state not created")
	}
	a.closePane(s, "e1", false)
	if a.editors["e1"] != nil {
		t.Fatal("closePane did not clean up editor state")
	}

	// Fallback filename when Rel is empty (e.g., CLI-opened Editor Pane).
	noRel := &fileView{pane: "e2", path: "/tmp/demo/cli_open.go", fetched: time.Now()}
	showFileText(noRel, "package demo\n")
	if got := a.fileTarget(noRel).name; got != "cli_open.go" {
		t.Errorf("fileTarget name with empty Rel = %q, want cli_open.go", got)
	}
	if noRel.st == nil || noRel.st.Buffer == nil {
		t.Fatal("showFileText did not initialize buffer")
	}
	noRel.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edit\n"})
	if !a.fileTarget(noRel).dirty() {
		t.Error("edited buffer with empty Rel is not dirty")
	}
}

func TestEditorThemeIsTransparent(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := testApp(t)
		var codeTh, edTh *editor.Theme
		var cardColor ui.Color
		tt := ui.NewTester(func(c *ui.Context) {
			pal := paletteFor(c)
			cardColor = pal.card
			codeTh = a.codeTheme(c, pal)
			edTh = a.editorTheme(c, pal)
		}, 400, 300)
		tt.SetDark(dark)
		tt.Frame()
		if codeTh.Background != cardColor {
			t.Errorf("dark=%t: codeTheme.Background = %+v, want opaque pal.card %+v", dark, codeTh.Background, cardColor)
		}
		if edTh.Background.A != 0 {
			t.Errorf("dark=%t: editorTheme.Background.A = %d, want 0 (transparent)", dark, edTh.Background.A)
		}
		if edTh.Background == (ui.Color{}) {
			t.Errorf("dark=%t: editorTheme.Background is zero ui.Color{}, which editor.Theme.resolve would overwrite with opaque DefaultTheme.Background", dark)
		}
		if edTh == codeTh {
			t.Errorf("dark=%t: editorTheme aliased codeTheme", dark)
		}
	}
}

// withEditorPane replaces pane b of testApp's s1 with an Editor Pane.
func withEditorPane(a *App, id, file, rel string, preview bool) (*proto.Session, *fileView) {
	s := a.session("s1")
	s.Panes[1] = proto.Pane{
		ID:      id,
		File:    file,
		Rel:     rel,
		Dir:     "/tmp/demo",
		Preview: preview,
		Status:  proto.Idle,
	}
	var l *proto.Layout
	s.Layout = l.Split("a", id, "right", 0.5)
	fv := a.ensureEditor(&s.Panes[1])
	fv.fetched = time.Now()
	showFileText(fv, "package auth\n\nfunc SignIn() {}\n")
	return s, fv
}

func TestEditorPaneHeaderAndDoubleClickPin(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)

	pins := make(chan proto.PinParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "pane.pin":
			var p proto.PinParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			pins <- p
			return true, nil
		case "focus":
			return true, nil
		default:
			return true, nil
		}
	})
	defer stop()
	a.local().cl = cl

	tt := ui.NewTester(a.view, 1280, 720)
	a.focus[s.ID] = "e1"
	s.Focus = "e1"
	tt.Frame()
	if _, ok := tt.Find("auth.go"); !ok {
		t.Fatalf("Editor Pane header missing filename auth.go; texts %q", tt.Texts())
	}
	if _, ok := tt.Find("internal"); !ok {
		t.Fatalf("Editor Pane header missing parent dir internal; texts %q", tt.Texts())
	}
	if _, ok := tt.Find(locales.ViewerWrap()); !ok {
		t.Fatalf("Editor Pane header missing Wrap Lines button; texts %q", tt.Texts())
	}
	if _, ok := tt.Find(locales.ChangesOpenFile()); !ok {
		t.Fatalf("Editor Pane header missing Open in Default App button; texts %q", tt.Texts())
	}

	// Double-click filename in multi-pane mode pins Preview Editor Pane and never renames session.
	r, ok := tt.Find("auth.go")
	if !ok {
		t.Fatal("missing auth.go")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if s.Panes[1].Preview {
		t.Fatal("double-clicking filename did not pin Preview Editor Pane")
	}
	if a.renaming != "" {
		t.Fatalf("double-clicking Editor Pane filename started session rename %q", a.renaming)
	}
	select {
	case p := <-pins:
		if p.ID != "e1" {
			t.Errorf("pane.pin ID = %q, want e1", p.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("pane.pin RPC was not called on double-click")
	}

	// Unsaved indicator shows on Close button even when unfocused in multi-pane mode.
	a.focus[s.ID] = "a"
	s.Focus = "a"
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edited\n"})
	tt.Frame()
	if !tt.HasText(locales.ViewerUnsaved()) {
		t.Fatalf("dirty unfocused Editor Pane missing unsaved indicator; texts %q", tt.Texts())
	}

	// Open in Default App hides when file is gone.
	a.focus[s.ID] = "e1"
	s.Focus = "e1"
	fv.gone = true
	tt.Frame()
	if _, ok := tt.Find(locales.ChangesOpenFile()); ok {
		t.Error("Open in Default App shown when file is gone")
	}
	fv.gone = false

	// Sole Editor Pane (!multi): hides Zoom & Close, double-click still pins and never renames session.
	s.Panes = []proto.Pane{{
		ID:      "e1",
		File:    "/tmp/demo/internal/auth.go",
		Rel:     "internal/auth.go",
		Dir:     "/tmp/demo",
		Preview: true,
		Status:  proto.Idle,
	}}
	s.Layout = nil
	s.Focus = "e1"
	a.focus[s.ID] = "e1"
	tt.Frame()
	if _, ok := tt.Find(a.tip(locales.ActionZoomPane(), "pane.zoom")); ok {
		t.Error("sole Editor Pane showed Zoom button")
	}
	if _, ok := tt.Find(a.tip(locales.PaneClose(), "pane.close")); ok {
		t.Error("sole Editor Pane showed Close button")
	}
	r, ok = tt.Find("auth.go")
	if !ok {
		t.Fatal("sole Editor Pane missing auth.go")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if s.Panes[0].Preview {
		t.Fatal("double-clicking sole Preview Editor Pane filename did not pin it")
	}
	if a.renaming != "" {
		t.Fatalf("double-clicking sole Editor Pane filename triggered session rename %q", a.renaming)
	}
	select {
	case p := <-pins:
		if p.ID != "e1" {
			t.Errorf("sole pane pane.pin ID = %q, want e1", p.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("sole pane pane.pin RPC was not called on double-click")
	}
}

func TestEditorPaneLayoutNavigationZoomAndSplit(t *testing.T) {
	a := testApp(t)
	s, _ := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)

	splits := make(chan proto.CreateParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "split":
			var p proto.CreateParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			splits <- p
			return nil, errors.New("stop")
		default:
			return true, nil
		}
	})
	defer stop()
	a.local().cl = cl

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()

	// Keyboard pane navigation into Editor Pane.
	a.run("pane.next", nil)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" {
		t.Fatalf("pane.next focused %q, want e1", got)
	}
	a.run("pane.left", nil)
	tt.Frame()
	if got := a.focusOf(s); got != "a" {
		t.Fatalf("pane.left focused %q, want a", got)
	}
	a.run("pane.right", nil)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" {
		t.Fatalf("pane.right focused %q, want e1", got)
	}

	// Zoom & unzoom Editor Pane.
	a.run("pane.zoom", nil)
	tt.Frame()
	if s.Zoomed != "e1" {
		t.Fatalf("pane.zoom left Zoomed = %q, want e1", s.Zoomed)
	}
	a.run("pane.zoom", nil)
	tt.Frame()
	if s.Zoomed != "" {
		t.Fatalf("second pane.zoom left Zoomed = %q, want empty", s.Zoomed)
	}

	// Splitting while Editor Pane is focused targets e1 with zero Cols/Rows (not bogus 10x0).
	a.run("pane.split.right", nil)
	select {
	case p := <-splits:
		if p.Split != "e1" || p.Direction != "right" || p.Cols != 0 || p.Rows != 0 {
			t.Fatalf("split from Editor Pane sent %+v, want Split:e1 Direction:right Cols:0 Rows:0", p)
		}
	case <-time.After(time.Second):
		t.Fatal("split RPC was not called from Editor Pane")
	}

	// Drag/swap reorders Editor Pane via movePane.
	a.movePane(s.ID, "e1", "a", zoneSwap)
	tt.Frame()
	order := s.Layout.Panes()
	if len(order) != 2 || order[0] != "e1" || order[1] != "a" {
		t.Fatalf("swap left layout panes %v, want [e1 a]", order)
	}

	// FocusFollowsMouse focuses Editor Pane when pointer moves into it.
	a.set.FocusFollowsMouse = true
	a.focus[s.ID] = "a"
	s.Focus = "a"
	tt.Frame()
	r, ok := tt.Find("auth.go")
	if !ok {
		t.Fatal("missing auth.go")
	}
	tt.Move(10, 10)
	tt.Frame()
	tt.Move(r.X+r.W/2, r.Y+100)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" {
		t.Fatalf("FocusFollowsMouse left focus on %q, want e1", got)
	}
}

func TestEditorPaneSaveFindEscAndDiffCoexistence(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 1}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	fv.hash = git.Hash([]byte("package auth\n\nfunc SignIn() {}\n"))
	fv.stamp = gitStamp(g)

	// Menu item for editor.save has localized title and default accelerator.
	if it := a.item("editor.save"); it == nil || it.Label != locales.ActionSave() || it.Accelerator == "" {
		t.Fatalf("item(editor.save) = %+v", it)
	}

	writes := make(chan proto.FSWriteParams, 4)
	sends := make(chan proto.SendParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "fs.write":
			var p proto.FSWriteParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			writes <- p
			return git.Hash([]byte(p.Text)), nil
		case "send":
			var p proto.SendParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			sends <- p
			return true, nil
		default:
			return true, nil
		}
	})
	defer stop()
	a.local().cl = cl

	var lastCtx *ui.Context
	tt := ui.NewTester(func(c *ui.Context) {
		lastCtx = c
		a.view(c)
	}, 1280, 720)
	tt.Frame()

	// Focus Editor Pane e1.
	a.setFocus(s, "e1")
	a.focusPane("e1")
	tt.Frame()
	tt.Frame()
	if !a.paneRef("e1").FocusWithin(lastCtx) {
		t.Fatal("Editor Pane e1 did not receive keyboard focus")
	}

	// editor.save writes the focused Editor Pane buffer.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// Auth.\n"})
	tt.Frame()
	a.run("editor.save", nil)
	select {
	case p := <-writes:
		if p.Path != "/tmp/demo/internal/auth.go" || p.Text != "// Auth.\npackage auth\n\nfunc SignIn() {}\n" {
			t.Errorf("editor.save wrote %+v", p)
		}
	case <-time.After(time.Second):
		t.Fatal("editor.save did not write focused Editor Pane")
	}
	fv.edits.saving = false

	// CmdOrCtrl+S inside a focused Editor Pane also saves the buffer.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// More.\n"})
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyS)
	select {
	case p := <-writes:
		if p.Path != "/tmp/demo/internal/auth.go" {
			t.Errorf("CmdOrCtrl+S wrote %q", p.Path)
		}
	case <-time.After(time.Second):
		t.Fatal("CmdOrCtrl+S did not write focused Editor Pane")
	}
	fv.edits.saving = false

	// find.open, find.next, and find.previous never open the terminal find bar on an Editor Pane.
	a.run("find.open", nil)
	tt.Frame()
	if a.find.pane != "" {
		t.Fatalf("find.open opened terminal find bar on pane %q", a.find.pane)
	}
	a.run("find.next", nil)
	a.run("find.previous", nil)
	if a.find.pane != "" {
		t.Fatalf("find.next/previous opened terminal find bar on pane %q", a.find.pane)
	}
	// Esc closes editor Find and stays inside the Editor Pane (never jumps to terminal pane a).
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" {
		t.Fatalf("Esc jumped focus to %q, want e1", got)
	}
	if !a.paneRef("e1").FocusWithin(lastCtx) {
		t.Fatal("Esc moved keyboard focus out of Editor Pane e1")
	}
	// A second Esc with Find closed still stays in the Editor Pane.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" || !a.paneRef("e1").FocusWithin(lastCtx) {
		t.Fatalf("second Esc jumped focus out of Editor Pane: focus=%q, within=%v", got, a.paneRef("e1").FocusWithin(lastCtx))
	}

	// Changes Diff Viewer coexists beside Session.Layout with open Editor Panes;
	// editor.save targets the Diff Viewer when it has focus, else the Editor Pane.
	a.local().cl = nil
	a.prefs.Side = sideChanges
	a.openView(s, sideChanges, nil)
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(g)
	ch.res = &proto.GitChanges{Root: "/tmp/demo", Files: []proto.GitFile{{Path: "pkg/diff.go", Status: "modified", Added: 1}}}
	ch.fetched = time.Now()
	tt.Frame()
	sf := ch.files[scope+"|pkg/diff.go"]
	if sf == nil {
		t.Fatal("Changes Diff Viewer did not load beside Editor Pane")
	}
	a.showText(sf, proto.GitText{Old: "package pkg\n", New: "package pkg\n\nvar x = 1\n", Hash: "hd"})
	sf.d.New.Edit(editor.Edit{Start: 0, End: 0, Text: "// Diff.\n"})
	ch.focus = sf
	a.focusViewer()
	tt.Frame()
	tt.Frame()
	if !a.side.focused {
		t.Fatal("Diff Viewer did not take focus")
	}
	// Both Editor Pane header and Diff Viewer header are visible simultaneously.
	if !tt.HasText("auth.go") || !tt.HasText("diff.go") {
		t.Fatalf("Editor Pane and Diff Viewer do not coexist; texts %q", tt.Texts())
	}
	a.local().cl = cl
	a.run("editor.save", nil)
	select {
	case p := <-writes:
		if p.Path != "/tmp/demo/pkg/diff.go" {
			t.Errorf("editor.save in Diff Viewer wrote %q, want /tmp/demo/pkg/diff.go", p.Path)
		}
	case <-time.After(time.Second):
		t.Fatal("editor.save did not save focused Diff Viewer edit")
	}

	// Dropping a fileDrag on an Editor Pane is a no-op (no send RPC).
	a.closeView(s)
	if a.confirm != nil {
		a.confirm.altRun()
		a.confirm = nil
	}
	a.prefs.Side = sideFiles
	a.side.files.dirs = map[string]*dirList{
		filesKey(a.hostOf(s.ID), "/tmp/demo"): {entries: []proto.FSEntry{{Name: "notes.txt"}}},
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	src, ok := tt.Find("notes.txt")
	if !ok {
		t.Fatalf("Files tree missing notes.txt; texts %q", tt.Texts())
	}
	dst, ok := tt.Find("auth.go")
	if !ok {
		t.Fatal("missing Editor Pane auth.go")
	}
	sx, sy := src.X+src.W/2, src.Y+src.H/2
	dx, dy := dst.X+dst.W/2, dst.Y+120
	tt.Press(sx, sy)
	tt.Move(sx-20, sy)
	tt.Move(dx, dy)
	tt.Release(dx, dy)
	tt.Frame()
	select {
	case p := <-sends:
		t.Fatalf("fileDrag drop onto Editor Pane sent %+v", p)
	case <-time.After(100 * time.Millisecond):
	}
}
