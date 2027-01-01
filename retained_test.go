package main

import (
	"fmt"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kero/internal/git"
	"kero/internal/proto"
	"kero/locales"
)

// Inline session and project rename inputs must stay mounted and focused across
// background daemon state syncs instead of losing focus or typed text.
func TestInlineRenameSurvivesStateSync(t *testing.T) {
	t.Run("session", func(t *testing.T) {
		a := testApp(t)
		a.local().conn = connReady
		s := &a.st.Sessions[0]
		s.Name = "dev"
		a.syncModel()

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()

		a.startRename(s.ID)
		tt.Frame()
		tt.Type("-one")
		tt.Frame()

		// Simulate a background daemon push while the user is mid-rename.
		s.Status = proto.Working
		s.Message = "building"
		a.syncState()
		tt.Frame()

		if a.renaming != s.ID {
			t.Fatalf("daemon sync cancelled session rename (renaming=%q)", a.renaming)
		}
		tt.Type("-two")
		tt.Frame()
		if a.renameBuf != "dev-one-two" {
			t.Fatalf("renameBuf = %q, want %q", a.renameBuf, "dev-one-two")
		}
	})

	t.Run("project", func(t *testing.T) {
		a := testApp(t)
		a.local().conn = connReady
		a.st.Projects = []proto.Project{{ID: "p1", Name: "alpha", Dir: "/tmp/alpha"}}
		a.st.Sessions[0].Project = "p1"
		a.syncModel()

		tt := ui.NewTester(a.view, 1280, 720)
		tt.Frame()

		a.startProjectRename("p1")
		tt.Frame()
		tt.Type("-x")
		tt.Frame()

		// Simulate a background daemon push while renaming the project.
		a.st.Sessions[0].Status = proto.Working
		a.st.Sessions[0].Message = "running"
		a.syncState()
		tt.Frame()

		if a.renamingProject != "p1" {
			t.Fatalf("daemon sync cancelled project rename (renamingProject=%q)", a.renamingProject)
		}
		tt.Type("-y")
		tt.Frame()
		if a.renameBuf != "alpha-x-y" {
			t.Fatalf("renameBuf = %q, want %q", a.renameBuf, "alpha-x-y")
		}
	})
}

// Toggling the Diff Viewer open and closed must keep all mounted Panes intact
// without tearing down or remounting their cards.
func TestPanesSurviveDiffViewerToggle(t *testing.T) {
	a := testApp(t)
	a.local().conn = connReady
	s, _ := withEditorPane(a, "e1", "/tmp/demo/main.go", "main.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 2}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(g)
	ch.res = &proto.GitChanges{Root: "/tmp/demo", Files: []proto.GitFile{{Path: "main.go", Status: "modified", Added: 2}}}
	ch.fetched = time.Now()
	a.syncModel()

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()

	termCard := a.paneRef("card-a")
	editorCard := a.paneRef("card-e1")
	if !termCard.Valid() || !editorCard.Valid() {
		t.Fatalf("initial pane cards invalid: term=%v editor=%v", termCard.Valid(), editorCard.Valid())
	}

	a.openView(s)
	tt.Frame()
	if !termCard.Valid() || !editorCard.Valid() {
		t.Fatalf("opening Diff Viewer remounted panes: term=%v editor=%v", termCard.Valid(), editorCard.Valid())
	}

	a.closeView(s)
	tt.Frame()
	if !termCard.Valid() || !editorCard.Valid() {
		t.Fatalf("closing Diff Viewer remounted panes: term=%v editor=%v", termCard.Valid(), editorCard.Valid())
	}
}

// Folding a folder or receiving a daemon update in the Changes tab must keep
// the Changes tree scrolled where the user left it.
func TestChangesTreePreservesScrollAcrossUpdatesAndFold(t *testing.T) {
	a := testApp(t)
	a.local().conn = connReady
	s := &a.st.Sessions[0]
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 40, Added: 40}
	s.Panes[0].Git = g
	a.prefs.Side = sideChanges
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(g)
	files := make([]proto.GitFile, 40)
	for i := range files {
		files[i] = proto.GitFile{Path: fmt.Sprintf("dir%02d/file%02d.go", i/2, i), Status: "modified", Added: 1}
	}
	ch.res = &proto.GitChanges{Root: "/tmp/demo", Files: files}
	ch.fetched = time.Now()
	a.syncModel()

	tt := ui.NewTester(a.view, 1280, 500)
	tt.Frame()
	tt.Frame()

	firstRow, ok := tt.Find("file00.go")
	if !ok {
		t.Fatalf("file00.go not rendered; texts %q", tt.Texts())
	}
	// Scroll the Changes tree well past the top files.
	tt.Scroll(ui.Point{X: firstRow.X + 10, Y: firstRow.Y + 40}, 0, 500)
	for range 3 {
		tt.Frame()
	}
	if tt.HasText("file00.go") {
		t.Fatal("Changes tree did not scroll past file00.go")
	}

	// Fold an off-screen folder and push a daemon update; scroll must not reset to top.
	if ch.treeClosed == nil {
		ch.treeClosed = map[string]bool{}
	}
	ch.treeClosed[scope+"|dir00"] = true
	s.Panes[0].Message = "checking"
	a.syncState()
	a.syncSide()
	tt.Frame()
	tt.Frame()

	if tt.HasText("dir00") {
		t.Fatal("Changes tree snapped back to the top after folder fold and state sync")
	}
}

// Tab in the Folder Picker must traverse focus rather than descending into a
// directory.
func TestPickerTabDoesNotDescend(t *testing.T) {
	a := testApp(t)
	a.local().conn = connReady
	a.picker = folderPicker{
		open: true,
		host: a.local(),
		list: &proto.FSList{
			Dir: "/tmp/demo",
			Entries: []proto.FSEntry{
				{Name: "sub", Dir: true},
				{Name: "other", Dir: true},
			},
		},
	}
	a.syncPicker()

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()

	if a.picker.list == nil || a.picker.list.Dir != "/tmp/demo" {
		t.Fatalf("Tab changed picker dir to %v, want /tmp/demo", a.picker.list)
	}
}

// Copying the tailnet address in Settings must work and show its toast even
// when no main window is open (a.win == nil).
func TestSettingsCopyWithoutMainWindow(t *testing.T) {
	a := testApp(t)
	a.win = nil
	a.set.Listen = []string{"tailnet://:7373"}
	a.ss.page = "hosts"
	a.ss.tailnet = tailnetLook{at: time.Now()}
	a.ss.tailnet.self.DNSName = "box.tail1234.ts.net."
	a.syncModel()

	tt := ui.NewTester(a.settingsView, 820, 900)
	tt.Frame()
	if err := tt.Click(locales.HostCopyAddress()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(locales.ToastCopied()); !ok {
		t.Fatalf("copy button did not switch to copied state; texts %q", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if _, ok := tt.Find(locales.HostCopyAddress()); !ok {
		t.Fatalf("copy button did not reset after timer; texts %q", tt.Texts())
	}
}

// Image Peek must accept only formats MyGo's decoder supports (no .webp/.bmp).
func TestPeekableFormats(t *testing.T) {
	for _, yes := range []string{"shot.png", "photo.JPG", "pic.jpeg", "anim.gif"} {
		if !peekable[strings.ToLower(path.Ext(yes))] {
			t.Errorf("peekable[%q] = false, want true", yes)
		}
	}
	for _, no := range []string{"photo.webp", "photo.WEBP", "icon.bmp", "doc.pdf", "note.txt"} {
		if peekable[strings.ToLower(path.Ext(no))] {
			t.Errorf("peekable[%q] = true, want false", no)
		}
	}
}

// Search/find/rename inputs and interactive rows across the main window
// (sidebar, Changes/Files trees, command palette, folder picker) must expose
// accessible names, semantic roles, and selection/expansion states.
func TestMainViewAccessLabelsAndRoles(t *testing.T) {
	a := testApp(t)
	a.local().conn = connReady
	a.st.Projects = []proto.Project{{ID: "p1", Name: "alpha", Dir: "/tmp/alpha"}}
	s := &a.st.Sessions[0]
	s.Project = "p1"
	s.Name = "dev"
	s.Panes = append(s.Panes, proto.Pane{ID: "b", Dir: "/tmp/alpha", Title: "shell"})
	s.Layout = &proto.Layout{Row: true, Ratio: 0.5, A: &proto.Layout{Pane: "a"}, B: &proto.Layout{Pane: "b"}}
	a.prefs.Expanded = map[string]bool{s.ID: true}
	g := &proto.GitInfo{Root: "/tmp/alpha", Branch: "feat", Default: "main", Files: 1, Added: 2}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	a.prefs.Side = sideChanges
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(g)
	ch.res = &proto.GitChanges{Root: "/tmp/alpha", Files: []proto.GitFile{{Path: "pkg/main.go", Status: "modified", Added: 2}}}
	ch.fetched = time.Now()
	a.syncModel()

	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Frame()

	// Sidebar project expanded state, selected session, focused pane, Changes
	// segmented base control, and Changes tree items.
	var sawProjectExpanded, sawSelectedSession, sawBaseGroup, sawTreeFolder, sawTreeFile bool
	for _, n := range tt.AccessAll() {
		switch n.Role {
		case ui.RoleListItem:
			if strings.Contains(n.Name, "alpha") && n.Expanded {
				sawProjectExpanded = true
			}
			if n.Selectable && n.Selected && strings.Contains(n.Name, "dev") {
				sawSelectedSession = true
			}
		case ui.RoleRadioGroup:
			if n.Name == "" {
				t.Errorf("Changes segmented control has empty accessible name")
			} else {
				sawBaseGroup = true
			}
		case ui.RoleTreeItem:
			if n.Name == "pkg" && n.Expanded {
				sawTreeFolder = true
			}
			if strings.Contains(n.Name, "main.go") {
				sawTreeFile = true
			}
		}
	}
	if !sawProjectExpanded || !sawSelectedSession || !sawBaseGroup || !sawTreeFolder || !sawTreeFile {
		t.Errorf("sidebar/changes access: projectExpanded=%v selectedSession=%v baseGroup=%v treeFolder=%v treeFile=%v",
			sawProjectExpanded, sawSelectedSession, sawBaseGroup, sawTreeFolder, sawTreeFile)
	}

	// Inline session and project rename inputs remain accessible and labeled.
	a.startRename(s.ID)
	tt.Frame()
	if f, ok := tt.AccessByRole(ui.RoleTextField, locales.ActionRenameSession()); !ok || f.Name == "" {
		t.Errorf("session rename input missing accessible label; ok=%v", ok)
	}
	a.renaming = ""
	a.renamingSignal().Set("")
	a.startProjectRename("p1")
	tt.Frame()
	if f, ok := tt.AccessByRole(ui.RoleTextField, locales.SessionRename()); !ok || f.Name == "" {
		t.Errorf("project rename input missing accessible label; ok=%v", ok)
	}
	a.renamingProject = ""
	a.renamingProjectSignal().Set("")
	tt.Frame()

	// Command palette input and selectable option rows.
	a.openPalette()
	tt.Frame()
	if f, ok := tt.AccessByRole(ui.RoleTextField, locales.PaletteLabel()); !ok || f.Name == "" {
		t.Errorf("palette input missing accessible label; ok=%v", ok)
	}
	var palSelected bool
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleListItem && n.Selectable && n.Selected {
			palSelected = true
		}
	}
	if !palSelected {
		t.Error("palette exposed no selected option")
	}
	a.pal.open = false
	a.syncPalette()
	tt.Frame()

	// Folder picker input and selectable option rows.
	a.picker = folderPicker{
		open: true,
		host: a.local(),
		list: &proto.FSList{
			Dir:     "/tmp/alpha",
			Entries: []proto.FSEntry{{Name: "sub", Dir: true}},
		},
	}
	a.syncPicker()
	tt.Frame()
	if f, ok := tt.AccessByRole(ui.RoleTextField, locales.PickerPlaceholder()); !ok || f.Name == "" {
		t.Errorf("picker input missing accessible label; ok=%v", ok)
	}
	var pickSelected bool
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleListItem && n.Selectable && n.Selected && n.Name == "sub" {
			pickSelected = true
		}
	}
	if !pickSelected {
		t.Error("picker exposed no selected option for sub")
	}
	a.resetPicker()
	tt.Frame()

	assertCleanReactivity(t, tt)
}
