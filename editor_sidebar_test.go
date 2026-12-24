package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/proto"
	"kero/locales"
)

func TestPaneRowDetailsHelper(t *testing.T) {
	h := &host{}
	s := &proto.Session{
		ID: "s1",
		Pane: proto.Pane{
			ID:  "a",
			Dir: "/tmp/demo",
		},
	}

	// Editor Pane in nested directory: relative parent folder, file path tooltip.
	epNested := &proto.Pane{
		ID:      "e1",
		File:    "/tmp/demo/internal/auth.go",
		Rel:     "internal/auth.go",
		Dir:     "/tmp/demo",
		Preview: true,
		Git:     &proto.GitInfo{Root: "/tmp/demo", Branch: "feat-branch", Default: "main"},
	}
	if where, tip := paneRowDetails(h, s, epNested); where != "internal" || tip != "/tmp/demo/internal/auth.go" {
		t.Errorf("nested Editor Pane details = (%q, %q), want (internal, /tmp/demo/internal/auth.go)", where, tip)
	}

	// Editor Pane at root: no relative parent folder.
	epRoot := &proto.Pane{
		ID:   "e2",
		File: "/tmp/demo/main.go",
		Rel:  "main.go",
		Dir:  "/tmp/demo",
	}
	if where, tip := paneRowDetails(h, s, epRoot); where != "" || tip != "/tmp/demo/main.go" {
		t.Errorf("root Editor Pane details = (%q, %q), want (\"\", /tmp/demo/main.go)", where, tip)
	}

	// Editor Pane with empty Rel (e.g., CLI-opened): no folder, full path tooltip.
	epNoRel := &proto.Pane{
		ID:   "e3",
		File: "/tmp/demo/notes.md",
		Dir:  "/tmp/demo",
	}
	if where, tip := paneRowDetails(h, s, epNoRel); where != "" || tip != "/tmp/demo/notes.md" {
		t.Errorf("empty-Rel Editor Pane details = (%q, %q), want (\"\", /tmp/demo/notes.md)", where, tip)
	}

	// Terminal Pane keeps off-branch and message tooltip behavior.
	tp := &proto.Pane{
		ID:      "t1",
		Shell:   "zsh",
		Dir:     "/tmp/demo",
		Message: "Waiting for input",
		Git:     &proto.GitInfo{Root: "/tmp/demo", Branch: "fix-bug", Default: "main"},
	}
	if where, tip := paneRowDetails(h, s, tp); where != "fix-bug" || tip != "Waiting for input\n/tmp/demo" {
		t.Errorf("Terminal Pane details = (%q, %q)", where, tip)
	}
}

func TestSidebarPaneListEditorPanes(t *testing.T) {
	a := testApp(t)
	a.set.ConfirmClose = false
	a.local().conn = connReady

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
	a.local().cl = cl

	s1, fv1 := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", true)
	s1.Panes = append(s1.Panes, proto.Pane{
		ID:      "e2",
		File:    "/tmp/demo/main.go",
		Rel:     "main.go",
		Dir:     "/tmp/demo",
		Preview: false,
		Status:  proto.Idle,
	})
	s1.Layout = s1.Layout.WrapRight("e2", 0.3)
	fv2 := a.ensureEditor(&s1.Panes[2]).file
	fv2.fetched = time.Now()
	showFileText(fv2, "package main\n")
	fv2.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// dirty\n"})
	_ = fv1

	// Add a second session and select it so s1's panes appear ONLY in the sidebar
	// (preventing duplicate text matches from pane headers).
	s2 := proto.Session{
		ID: "s2", Project: "p1", Name: "other",
		Panes: []proto.Pane{{ID: "x", Shell: "zsh", Dir: "/tmp", Status: proto.Idle, Progress: -1}},
		Focus: "x",
	}
	a.st.Sessions = append(a.st.Sessions, s2)
	s1 = a.session("s1")
	a.selected = "s2"
	a.prefs.Expanded = map[string]bool{"s1": true}

	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()

	// Both Editor Panes appear in the expanded left sidebar list, and dirty e2 shows unsaved indicator.
	if _, ok := tt.Find("auth.go"); !ok {
		t.Fatalf("sidebar missing Preview Editor Pane auth.go; texts %q", tt.Texts())
	}
	if _, ok := tt.Find("main.go"); !ok {
		t.Fatalf("sidebar missing Pinned Editor Pane main.go; texts %q", tt.Texts())
	}
	if !tt.HasText(locales.ViewerUnsaved()) {
		t.Fatalf("sidebar missing unsaved indicator for dirty Editor Pane; texts %q", tt.Texts())
	}

	// Right-click Preview Editor Pane e1 -> Pin Pane, Zoom Pane, Close Pane.
	if err := tt.RightClick("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	menu := tt.Menu()
	for _, want := range []string{locales.PanePin(), locales.ActionZoomPane(), locales.PaneClose()} {
		if !slices.Contains(menu, want) {
			t.Fatalf("Preview Editor Pane sidebar menu = %q, missing %q", menu, want)
		}
	}
	if err := tt.ChooseMenuItem(locales.PanePin()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if s1.PaneByID("e1").Preview {
		t.Fatal("Pin Pane menu item did not pin Preview Editor Pane")
	}
	if p := recv(t, pins, "pane.pin"); p.ID != "e1" {
		t.Fatalf("pane.pin ID = %q, want e1", p.ID)
	}

	// Right-click now-Pinned e1 -> Pin Pane is NOT shown.
	if err := tt.RightClick("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	menu = tt.Menu()
	if slices.Contains(menu, locales.PanePin()) {
		t.Fatalf("Pinned Editor Pane sidebar menu still contains Pin Pane: %q", menu)
	}
	if !slices.Contains(menu, locales.ActionZoomPane()) || !slices.Contains(menu, locales.PaneClose()) {
		t.Fatalf("Pinned Editor Pane sidebar menu = %q, missing Zoom/Close", menu)
	}
	// Dismiss menu with Escape.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// When e1 is zoomed, Zoom Pane is omitted from its context menu.
	s1.Zoomed = "e1"
	tt.Frame()
	if err := tt.RightClick("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	menu = tt.Menu()
	if slices.Contains(menu, locales.ActionZoomPane()) {
		t.Fatalf("zoomed Editor Pane sidebar menu still contains Zoom Pane: %q", menu)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	s1.Zoomed = ""
	tt.Frame()

	// Right-click dirty Pinned Editor Pane e2 -> Close Pane triggers dirty close guard.
	if err := tt.RightClick("main.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem(locales.PaneClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("main.go") {
		t.Fatalf("sidebar Close Pane on dirty Editor Pane asked %+v", a.confirm)
	}
	if s1.PaneByID("e2") == nil {
		t.Fatal("dirty Editor Pane closed before confirmation")
	}
	if err := tt.Click(locales.ViewerDontSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if s1.PaneByID("e2") != nil {
		t.Fatal("Don't Save did not close e2")
	}

	// Clicking auth.go in the sidebar selects s1 and focuses e1.
	if err := tt.Click("auth.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.selected != "s1" || a.focusOf(a.session("s1")) != "e1" {
		t.Fatalf("clicking Editor Pane row left selected=%q focus=%q, want s1/e1", a.selected, a.focusOf(a.session("s1")))
	}
}

func TestHotExitUnselectedSessionShowsUnsavedDotAndGuardsClose(t *testing.T) {
	a := testApp(t)
	drain := pumpUpdates(a)
	a.set.ConfirmClose = false
	a.local().conn = connReady

	writes := make(chan proto.FSWriteParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method == "fs.write" {
			var p proto.FSWriteParams
			_ = json.Unmarshal(raw, &p)
			writes <- p
			return "h-saved", nil
		}
		return true, nil
	})
	defer stop()
	a.local().cl = cl

	// Unselected session s2 with a backed-up (not yet loaded into a.editors) Editor Pane e2.
	var l *proto.Layout
	s2 := proto.Session{
		ID: "s2", Project: "p1", Name: "background",
		Panes: []proto.Pane{
			{ID: "t2", Shell: "zsh", Dir: "/tmp/demo", Status: proto.Idle, Progress: -1},
			{ID: "e2", File: "/tmp/demo/bg.go", Rel: "bg.go", Dir: "/tmp/demo", Status: proto.Idle},
		},
		Layout: l.Split("t2", "e2", "right", 0.5),
		Focus:  "t2",
	}
	// Unselected session s3 with a sole backed-up Editor Pane e3.
	s3 := proto.Session{
		ID: "s3", Project: "p1", Name: "bg-sole",
		Panes: []proto.Pane{
			{ID: "e3", File: "/tmp/demo/sole.go", Rel: "sole.go", Dir: "/tmp/demo", Status: proto.Idle},
		},
		Focus: "e3",
	}
	a.st.Sessions = append(a.st.Sessions, s2, s3)
	a.prefs.Expanded = map[string]bool{"s2": true}
	a.side.backup.unsaved = map[string]unsavedText{
		unsavedKey(editorFiles, "", "", "/tmp/demo/bg.go"):   {Kind: editorFiles, Pane: "e2", Path: "/tmp/demo/bg.go", Hash: "h-bg", Text: "// bg unsaved\n"},
		unsavedKey(editorFiles, "", "", "/tmp/demo/sole.go"): {Kind: editorFiles, Pane: "e3", Path: "/tmp/demo/sole.go", Hash: "h-sole", Text: "// sole unsaved\n"},
	}

	if a.editors["e2"] != nil || a.editors["e3"] != nil {
		t.Fatal("precondition: unselected sessions should not have live editors yet")
	}
	if !a.paneUnsaved("e2") || !a.paneUnsaved("e3") {
		t.Fatal("paneUnsaved missed un-restored hot-exit backups")
	}

	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	if !tt.HasText(locales.ViewerUnsaved()) {
		t.Fatalf("expanded unselected session missing unsaved dot; texts %q", tt.Texts())
	}

	// Sidebar Close Pane on un-restored e2 prompts to save; Save writes and clears backup.
	if err := tt.RightClick("bg.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem(locales.PaneClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("bg.go") {
		t.Fatalf("closing un-restored dirty pane asked %+v", a.confirm)
	}
	if err := tt.Click(locales.ViewerSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	w := recv(t, writes, "fs.write for bg.go")
	if w.Path != "/tmp/demo/bg.go" || w.Hash != "h-bg" || w.Text != "// bg unsaved\n" {
		t.Fatalf("fs.write = %+v", w)
	}
	drain(t, func() bool {
		_, ok := a.side.backup.unsaved[unsavedKey(editorFiles, "", "", "/tmp/demo/bg.go")]
		return !ok
	})
	tt.Frame()
	if a.session("s2").PaneByID("e2") != nil {
		t.Fatal("Save did not close un-restored Editor Pane e2")
	}

	// Closing unselected session s3 prompts to save; Don't Save clears backup and closes s3.
	a.closeSession("s3", true)
	tt.Frame()
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("sole.go") {
		t.Fatalf("closing unselected session with un-restored dirty pane asked %+v", a.confirm)
	}
	if err := tt.Click(locales.ViewerDontSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if a.session("s3") != nil {
		t.Fatal("Don't Save did not close s3")
	}
	if _, ok := a.side.backup.unsaved[unsavedKey(editorFiles, "", "", "/tmp/demo/sole.go")]; ok {
		t.Fatal("Don't Save left orphaned backup entry for sole.go")
	}
}
