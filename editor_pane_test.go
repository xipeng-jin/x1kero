package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/actions"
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
	st := a.ensureEditor(&s.Panes[2])
	fv := st.file
	if fv.pane != "e1" || fv.path != ep.File || fv.rel != ep.Rel {
		t.Fatalf("ensureEditor = %+v", fv)
	}
	if got := a.ensureEditor(&s.Panes[2]); got != st {
		t.Fatal("ensureEditor did not reuse state for the same pane and file")
	}

	// Updating Rel on the same file keeps the existing buffer state.
	s.Panes[2].Rel = "auth.go"
	if got := a.ensureEditor(&s.Panes[2]); got != st || fv.rel != "auth.go" {
		t.Fatalf("updating Rel replaced state or missed Rel: %+v", got.file)
	}

	// Replacing a Preview Editor Pane's File creates fresh state.
	s.Panes[2].File = "/tmp/demo/main.go"
	s.Panes[2].Rel = "main.go"
	st2 := a.ensureEditor(&s.Panes[2])
	if st2 == st || st2.file.path != "/tmp/demo/main.go" || st2.file.rel != "main.go" {
		t.Fatalf("changing File did not reset editor state: %+v", st2.file)
	}
	if a.editorFileLive(fv) || !a.editorFileLive(st2.file) {
		t.Fatal("editorFileLive did not reject replaced editor state")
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
	noRel := &editorFile{pane: "e2", path: "/tmp/demo/cli_open.go", fetched: time.Now()}
	showFileText(noRel, "package demo\n")
	if got := a.fileTargetOn(noRel, "").name; got != "cli_open.go" {
		t.Errorf("fileTargetOn name with empty Rel = %q, want cli_open.go", got)
	}
	if noRel.st == nil || noRel.st.Buffer == nil {
		t.Fatal("showFileText did not initialize buffer")
	}
	noRel.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// edit\n"})
	if !a.fileTargetOn(noRel, "").dirty() {
		t.Error("edited buffer with empty Rel is not dirty")
	}
}

// An Editor Pane's edits are backed up under their own kind, and outlast
// a pane closed without asking, coming back as an Editor Pane opens the
// file again.
func TestEditorPaneEditsAreBackedUp(t *testing.T) {
	a := testApp(t)
	const file = "/tmp/demo/internal/auth.go"
	s, fv := withEditorPane(a, "e1", file, "internal/auth.go", false)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// Auth.\n"})

	// A diff of the same file in Changes keeps its own edits.
	scope := "/tmp/demo|" + git.BaseHead
	sf := &sideFile{pane: "a", scope: scope, root: "/tmp/demo", f: proto.GitFile{Path: "internal/auth.go"}}
	a.showText(sf, proto.GitText{Old: "package auth\n", New: "package auth\n", Hash: "hd"})
	sf.d.New.Edit(editor.Edit{Start: 0, End: 0, Text: "// Diff.\n"})
	a.side.changes.files = map[string]*sideFile{scope + "|internal/auth.go": sf}

	keys := map[string]string{}
	for _, u := range a.backupNow().Unsaved {
		keys[u.key()] = u.Text
	}
	host := a.local().name
	if got := keys[editorKey(host, "e1", file)]; got != "// Auth.\npackage auth\n\nfunc SignIn() {}\n" {
		t.Errorf("Editor Pane's edit backed up as %q; backup %q", got, keys)
	}
	if got := keys[unsavedKey(sideChanges, host, scope, file)]; got != "// Diff.\npackage auth\n" {
		t.Errorf("diff's edit of the same file backed up as %q; backup %q", got, keys)
	}

	// Closed without asking: the edit stays backed up.
	a.side.changes.files = nil
	a.closePane(s, "e1", false)
	if _, ok := a.side.backup.unsaved[editorKey(host, "e1", file)]; !ok {
		t.Fatalf("closing a dirty Editor Pane without asking dropped its edit; kept %q", a.side.backup.unsaved)
	}

	// The file opened again in an Editor Pane shows the edit, not saved.
	s.Panes = append(s.Panes, proto.Pane{ID: "e2", File: file, Rel: "internal/auth.go", Dir: "/tmp/demo", Status: proto.Idle})
	ep := a.ensureEditor(&s.Panes[len(s.Panes)-1])
	a.showFile(ep.file, []byte("package auth\n\nfunc SignIn() {}\n"))
	if got := bufferText(ep.file.st.Buffer); got != "// Auth.\npackage auth\n\nfunc SignIn() {}\n" || !ep.file.st.Buffer.Modified() {
		t.Errorf("reopened Editor Pane shows %q (modified %t), want the edit backed up", got, ep.file.st.Buffer.Modified())
	}
	if len(a.side.backup.unsaved) != 0 {
		t.Errorf("the restored edit is still kept apart: %q", a.side.backup.unsaved)
	}
}

// Closing a dirty Editor Pane, or the session holding one, asks to save
// it first; Don't Save closes it, its edits dropped.
func TestEditorPaneCloseAsksToSave(t *testing.T) {
	a := testApp(t)
	a.set.ConfirmClose = false
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()

	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// Auth.\n"})
	a.closePane(s, "e1", true)
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("auth.go") {
		t.Fatalf("closing a dirty Editor Pane asked %+v", a.confirm)
	}
	if s.PaneByID("e1") == nil {
		t.Fatal("the pane closed before the answer")
	}
	a.confirm.altRun() // Don't Save
	a.confirm = nil
	tt.Frame()
	if s.PaneByID("e1") != nil || a.editors["e1"] != nil {
		t.Fatal("Don't Save left the Editor Pane open")
	}
	if len(a.side.backup.unsaved) != 0 {
		t.Errorf("Don't Save kept the edits: %q", a.side.backup.unsaved)
	}

	// The session's close asks too, before closing it.
	s.Panes = append(s.Panes, proto.Pane{ID: "b"})
	s, fv = withEditorPane(a, "e2", "/tmp/demo/main.go", "main.go", false)
	tt.Frame()
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// Main.\n"})
	a.closeSession(s.ID, true)
	if a.confirm == nil || a.confirm.title != locales.ViewerSaveOne("main.go") {
		t.Fatalf("closing a session with a dirty Editor Pane asked %+v", a.confirm)
	}
	if a.session("s1") == nil {
		t.Fatal("the session closed before the answer")
	}
	a.confirm.altRun()
	a.confirm = nil
	tt.Frame()
	if a.session("s1") != nil {
		t.Fatal("Don't Save left the session open")
	}
}

// The viewer's colors are on the card; an Editor Pane's are the same on
// no background of their own, so that its card shows through as it dims.
func TestCodeThemes(t *testing.T) {
	base := &editor.Theme{Text: ui.Hex("#000000")}
	for _, pal := range []*palette{&lightPalette, &darkPalette} {
		th := newCodeThemes(base, pal, ui.Hex("#00ff00"), ui.Hex("#ff0000"), ui.Hex("#ffff00"))
		if th.card.Background != pal.card {
			t.Errorf("dark=%t: the viewer's background is %+v, want the card's", pal.dark, th.card.Background)
		}
		if th.clear.Background != clearBackground {
			t.Errorf("dark=%t: an Editor Pane's background is %+v, want clearBackground", pal.dark, th.clear.Background)
		}
		bare := *th.clear
		bare.Background = th.card.Background
		if bare != *th.card {
			t.Errorf("dark=%t: an Editor Pane's colors differ from the viewer's but for the background", pal.dark)
		}
	}
	// What keeps it clear: no alpha, so the editor paints no background,
	// and not ui.Transparent, which the editor fills from its default theme.
	if clearBackground.A != 0 || clearBackground == ui.Transparent {
		t.Errorf("clearBackground = %+v", clearBackground)
	}
}

// withEditorPane replaces pane b of testApp's s1 with an Editor Pane.
func withEditorPane(a *App, id, file, rel string, preview bool) (*proto.Session, *editorFile) {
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
	fv := a.ensureEditor(&s.Panes[1]).file
	fv.fetched = time.Now()
	showFileText(fv, "package auth\n\nfunc SignIn() {}\n")
	return s, fv
}

// pressSave types Save's keys where no menu takes them first: its keys in
// editors, on Windows and Linux. On macOS ⌘S is the menu's alone, which
// runs the action, as this does.
func pressSave(tt *ui.Tester, a *App) {
	act, _ := actions.Find("editor.save")
	if mods, key := shortcutKey(actions.EditorKeys(act, a.set.Shortcuts)); key != ui.KeyUnknown {
		tt.Key(mods, key)
		return
	}
	a.run("editor.save", nil)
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
	fv.st.Buffer.MarkSaved()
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

// saveTestApp is testApp with a pinned Editor Pane e1 focused, whose
// file's writes the fake kerod reports on the channel returned.
func saveTestApp(t *testing.T) (*App, *proto.Session, *editorFile, *ui.Tester, *ui.Context, chan proto.FSWriteParams) {
	t.Helper()
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 1}
	s.Panes[0].Git, s.Panes[1].Git = g, g
	fv.hash = git.Hash([]byte("package auth\n\nfunc SignIn() {}\n"))
	fv.stamp = gitStamp(g)

	writes := make(chan proto.FSWriteParams, 4)
	cl, stop := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		if method != "fs.write" {
			return true, nil
		}
		var p proto.FSWriteParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		writes <- p
		return git.Hash([]byte(p.Text)), nil
	})
	t.Cleanup(stop)
	a.local().cl = cl

	var ctx *ui.Context
	tt := ui.NewTester(func(c *ui.Context) {
		ctx = c
		a.view(c)
	}, 1280, 720)
	tt.Frame()
	a.setFocus(s, "e1")
	a.focusPane("e1")
	tt.Frame()
	tt.Frame()
	if !a.paneRef("e1").FocusWithin(ctx) {
		t.Fatal("Editor Pane e1 did not receive keyboard focus")
	}
	return a, s, fv, tt, ctx, writes
}

func wroteTo(t *testing.T, writes chan proto.FSWriteParams, what string) proto.FSWriteParams {
	t.Helper()
	select {
	case p := <-writes:
		return p
	case <-time.After(time.Second):
		t.Fatalf("%s wrote nothing", what)
	}
	return proto.FSWriteParams{}
}

func TestEditorPaneSave(t *testing.T) {
	a, _, fv, tt, _, writes := saveTestApp(t)

	// Menu item for editor.save has localized title and default accelerator.
	if it := a.item("editor.save"); it == nil || it.Label != locales.ActionSave() || it.Accelerator == "" {
		t.Fatalf("item(editor.save) = %+v", it)
	}

	// editor.save writes the focused Editor Pane buffer.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// Auth.\n"})
	tt.Frame()
	a.run("editor.save", nil)
	if p := wroteTo(t, writes, "editor.save"); p.Path != "/tmp/demo/internal/auth.go" || p.Text != "// Auth.\npackage auth\n\nfunc SignIn() {}\n" {
		t.Errorf("editor.save wrote %+v", p)
	}
	fv.edits.saving = false // as the write answered, which no window runs here

	// Save's keys inside a focused Editor Pane also save the buffer.
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// More.\n"})
	tt.Frame()
	pressSave(tt, a)
	if p := wroteTo(t, writes, "Save's keys"); p.Path != "/tmp/demo/internal/auth.go" {
		t.Errorf("Save's keys wrote %q", p.Path)
	}
}

func TestEditorPaneFindAndEsc(t *testing.T) {
	a, s, fv, tt, ctx, _ := saveTestApp(t)
	fv.st.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "// SignIn signs in.\n"})
	tt.Frame()

	// find.open opens the editor's find bar, never the terminal's.
	a.run("find.open", nil)
	tt.Frame()
	if a.find.pane != "" {
		t.Fatalf("find.open opened terminal find bar on pane %q", a.find.pane)
	}
	// find.next and find.previous step the editor's matches.
	fv.st.Find("SignIn")
	n, first := fv.st.FindMatches()
	if n != 2 {
		t.Fatalf("%d matches, want 2", n)
	}
	a.run("find.next", nil)
	if _, cur := fv.st.FindMatches(); cur != (first+1)%n {
		t.Errorf("find.next left match %d current, want %d", cur, (first+1)%n)
	}
	a.run("find.previous", nil)
	if _, cur := fv.st.FindMatches(); cur != first {
		t.Errorf("find.previous left match %d current, want %d", cur, first)
	}
	if a.find.pane != "" {
		t.Fatalf("find.next/previous opened terminal find bar on pane %q", a.find.pane)
	}
	tt.Frame()

	// Esc closes editor Find and stays inside the Editor Pane (never jumps to terminal pane a).
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" {
		t.Fatalf("Esc jumped focus to %q, want e1", got)
	}
	if !a.paneRef("e1").FocusWithin(ctx) {
		t.Fatal("Esc moved keyboard focus out of Editor Pane e1")
	}
	// A second Esc with Find closed still stays in the Editor Pane.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if got := a.focusOf(s); got != "e1" || !a.paneRef("e1").FocusWithin(ctx) {
		t.Fatalf("second Esc jumped focus out of Editor Pane: focus=%q, within=%v", got, a.paneRef("e1").FocusWithin(ctx))
	}
}

// The Changes Diff Viewer coexists beside Session.Layout with open Editor
// Panes; editor.save saves the diff while the viewer has the keyboard.
func TestEditorPaneDiffViewerCoexistence(t *testing.T) {
	a, s, _, tt, _, writes := saveTestApp(t)
	cl := a.local().cl
	a.local().cl = nil
	a.prefs.Side = sideChanges
	a.openView(s)
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(s.Panes[0].Git)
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
	if p := wroteTo(t, writes, "editor.save in the Diff Viewer"); p.Path != "/tmp/demo/pkg/diff.go" {
		t.Errorf("editor.save in Diff Viewer wrote %q, want /tmp/demo/pkg/diff.go", p.Path)
	}
}

// A file of the Files tree dropped on an Editor Pane types nothing: only
// a terminal takes it, as its path.
func TestEditorPaneIgnoresFileDrop(t *testing.T) {
	a := testApp(t)
	s, fv := withEditorPane(a, "e1", "/tmp/demo/internal/auth.go", "internal/auth.go", false)
	a.prefs.Side = sideFiles
	// The tree of the terminal's directory, which the user is in.
	a.side.files.dirs = map[string]*dirList{
		filesKey(a.hostOf(s.ID), s.Panes[0].Dir): {entries: []proto.FSEntry{{Name: "notes.txt"}}},
	}
	tt := ui.NewTester(a.view, 1280, 720)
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
	tt.Frame()
	if got := bufferText(fv.st.Buffer); got != "package auth\n\nfunc SignIn() {}\n" || fv.st.Buffer.Modified() {
		t.Errorf("drop onto Editor Pane changed its text to %q", got)
	}
	if a.terms["e1"] != nil {
		t.Error("drop onto Editor Pane attached a terminal")
	}
}
