package proto

import (
	"path/filepath"
	"testing"
)

// A console's default title, its program's path, names nothing: the pane
// goes by its program.
func TestConsoleTitle(t *testing.T) {
	for title, want := range map[string]bool{
		`管理员: C:\Program Files\WindowsApps\Microsoft.PowerShell_7.6.7.0_x64__8wekyb3d8bbwe\pwsh.exe`: true,
		`Administrator: C:\Windows\system32\cmd.exe - ping  -n 6 127.0.0.1`:                          true,
		`C:\Program Files\PowerShell\7\pwsh.exe`:                                                     true,
		`C:\src\kero`:                                                                                true,
		`Fix the build`:                                                                              false,
		`Deploying: C:\deploy.ps1 running`:                                                           false,
	} {
		if got := looksLikePath(title); got != want {
			t.Errorf("looksLikePath(%q) = %v", title, got)
		}
	}
	p := Pane{Process: "node", Title: `管理员: C:\Program Files\PowerShell\7\pwsh.exe`}
	if got := p.PaneName(); got != "node" {
		t.Errorf("pane named %q", got)
	}
}

func TestWithin(t *testing.T) {
	sep := string(filepath.Separator)
	home := sep + "home" + sep + "me"
	for path, want := range map[string]bool{home: true, home + sep + "src": true, home + "2": false, sep + "home": false} {
		if got := Within(path, home); got != want {
			t.Errorf("Within(%q, %q) = %v", path, home, got)
		}
	}
}

// A Windows host's directory names its pane by its last element on any
// system the app runs on.
func TestDirName(t *testing.T) {
	for dir, want := range map[string]string{
		`C:\Users\egoist\dev\mygo`: "mygo",
		`C:\src\kero\`:             "kero",
		`C:\`:                      `C:\`,
		"/home/me/src":             "src",
		"/":                        "/",
	} {
		if got := DirName(dir); got != want {
			t.Errorf("DirName(%q) = %q", dir, got)
		}
	}
	p := Pane{Dir: `C:\Users\egoist\dev\mygo`}
	if got := p.PaneName(); got != "mygo" {
		t.Errorf("pane named %q", got)
	}
}

func TestEditorPaneModel(t *testing.T) {
	if Version != 3 {
		t.Fatalf("Version = %d, want 3", Version)
	}

	term := Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero"}
	browser := Pane{ID: "b1", URL: "https://kero.sh", Title: "Kero", Dir: "/src/kero"}
	unixEditor := Pane{ID: "e1", File: "/src/kero/internal/proto/proto.go", Rel: "internal/proto/proto.go", Dir: "/src/kero", Preview: true}
	winEditor := Pane{ID: "e2", File: `C:\src\kero\main.go`, Rel: "main.go", Dir: `C:\src\kero`}

	if term.Editor() || browser.Editor() {
		t.Error("terminal or browser pane reported Editor() = true")
	}
	if !unixEditor.Editor() || !winEditor.Editor() {
		t.Error("editor pane reported Editor() = false")
	}
	if got := unixEditor.PaneName(); got != "proto.go" {
		t.Errorf("unix editor PaneName() = %q, want %q", got, "proto.go")
	}
	if got := winEditor.PaneName(); got != "main.go" {
		t.Errorf("windows editor PaneName() = %q, want %q", got, "main.go")
	}

	// hasTerminal excludes both Browser and Editor panes.
	editorOnly := Session{Pane: unixEditor, Panes: []Pane{unixEditor, winEditor}, Focus: "e2"}
	if editorOnly.hasTerminal() {
		t.Error("editor-only session reported hasTerminal() = true")
	}
	browserAndEditor := Session{Pane: unixEditor, Panes: []Pane{browser, unixEditor}, Focus: "e1"}
	if browserAndEditor.hasTerminal() {
		t.Error("browser+editor session reported hasTerminal() = true")
	}
	mixed := Session{Pane: unixEditor, Panes: []Pane{term, unixEditor}, Focus: "e1"}
	if !mixed.hasTerminal() {
		t.Error("mixed session reported hasTerminal() = false")
	}

	// Editor-only session DisplayName falls back to focused (or first) Editor Pane's PaneName.
	if got := editorOnly.DisplayName(NameFocused); got != "main.go" {
		t.Errorf("editor-only focused DisplayName = %q, want %q", got, "main.go")
	}
	editorOnlyNoFocus := Session{Panes: []Pane{unixEditor, winEditor}}
	if got := editorOnlyNoFocus.DisplayName(NameFocused); got != "proto.go" {
		t.Errorf("editor-only first DisplayName = %q, want %q", got, "proto.go")
	}
	editorOnlyNamed := editorOnly
	editorOnlyNamed.Name = "Review"
	if got := editorOnlyNamed.DisplayName(NameFocused); got != "Review" {
		t.Errorf("named editor-only DisplayName = %q, want %q", got, "Review")
	}
	if got := editorOnly.DisplayName(NameFolder); got != "kero" {
		t.Errorf("editor-only folder DisplayName = %q, want %q", got, "kero")
	}

	// Mixed session: Editor Pane must not override terminal/folder session name.
	if got := mixed.DisplayName(NameFocused); got != "kero" {
		t.Errorf("mixed focused DisplayName = %q, want %q", got, "kero")
	}
	agent := Pane{ID: "a1", Process: "claude", Agent: "claude", Title: "Fix bug", Dir: "/src/kero", Status: Working}
	mixedAgent := Session{Pane: agent, Panes: []Pane{agent, unixEditor}, Lead: "a1", Focus: "e1"}
	if got := mixedAgent.DisplayName(NameFocused); got != "Fix bug" {
		t.Errorf("mixed agent DisplayName = %q, want %q", got, "Fix bug")
	}
}
