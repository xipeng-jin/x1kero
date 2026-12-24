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

// An editor pane is one with a file, and goes by the file's name, a
// Windows host's as well; a pane with a page and a file, which kerod never
// makes, is a browser's, whichever asks.
func TestEditorPane(t *testing.T) {
	term := Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero"}
	browser := Pane{ID: "b1", URL: "https://kero.sh", Title: "Kero"}
	unixEditor := Pane{ID: "e1", File: "/src/kero/internal/proto/proto.go", Rel: "internal/proto/proto.go", Dir: "/src/kero", Preview: true}
	winEditor := Pane{ID: "e2", File: `C:\src\kero\main.go`, Rel: "main.go", Dir: `C:\src\kero`}

	if term.Editor() || browser.Editor() || !unixEditor.Editor() || !winEditor.Editor() {
		t.Error("Editor() tells a pane of a file wrong")
	}
	for _, c := range []struct {
		pane Pane
		want PaneKind
	}{
		{term, TerminalPane}, {browser, BrowserPane}, {unixEditor, EditorPane},
		{Pane{URL: "https://kero.sh", File: "/src/a.go"}, BrowserPane},
	} {
		if got := c.pane.PaneKind(); got != c.want {
			t.Errorf("PaneKind() of %+v = %v, want %v", c.pane, got, c.want)
		}
	}
	if got := unixEditor.PaneName(); got != "proto.go" {
		t.Errorf("editor pane named %q, want proto.go", got)
	}
	if got := winEditor.PaneName(); got != "main.go" {
		t.Errorf("Windows editor pane named %q, want main.go", got)
	}
}

// Editor panes, like browser panes, are no terminal of their session's.
func TestSessionOfEditorsHasNoTerminal(t *testing.T) {
	term := Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero"}
	browser := Pane{ID: "b1", URL: "https://kero.sh"}
	editor := Pane{ID: "e1", File: "/src/kero/a.go", Dir: "/src/kero"}
	for _, c := range []struct {
		panes []Pane
		want  bool
	}{
		{[]Pane{editor}, false},
		{[]Pane{browser, editor}, false},
		{[]Pane{term, editor}, true},
	} {
		s := Session{Panes: c.panes}
		if got := s.hasTerminal(); got != c.want {
			t.Errorf("hasTerminal() of %+v = %v, want %v", c.panes, got, c.want)
		}
	}
}

// A session of editors alone goes by its focused editor's file, else its
// first's; beside a terminal, an editor names it no more than a shell
// does; and a session of browsers alone still goes by its lead's page,
// focused or not.
func TestSessionOfEditorsName(t *testing.T) {
	term := Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero"}
	unixEditor := Pane{ID: "e1", File: "/src/kero/internal/proto/proto.go", Dir: "/src/kero"}
	winEditor := Pane{ID: "e2", File: `C:\src\kero\main.go`, Dir: `C:\src\kero`}

	editorOnly := Session{Pane: unixEditor, Panes: []Pane{unixEditor, winEditor}, Focus: "e2"}
	if got := editorOnly.DisplayName(NameFocused); got != "main.go" {
		t.Errorf("focused name %q, want main.go", got)
	}
	if got := editorOnly.DisplayName(NameLead); got != "main.go" {
		t.Errorf("lead name %q, want main.go", got)
	}
	if got := editorOnly.DisplayName(NameFolder); got != "kero" {
		t.Errorf("folder name %q, want kero", got)
	}
	if got := (&Session{Panes: []Pane{unixEditor, winEditor}}).DisplayName(NameFocused); got != "proto.go" {
		t.Errorf("unfocused name %q, want the first editor's, proto.go", got)
	}
	browser := Pane{ID: "b1", URL: "https://kero.sh", Title: "Kero"}
	besideBrowser := Session{Pane: unixEditor, Panes: []Pane{browser, unixEditor}, Focus: "b1"}
	if got := besideBrowser.DisplayName(NameFocused); got != "proto.go" {
		t.Errorf("name beside a browser %q, want the editor's, proto.go", got)
	}
	named := editorOnly
	named.Name = "Review"
	if got := named.DisplayName(NameFocused); got != "Review" {
		t.Errorf("named session's name %q, want Review", got)
	}

	mixed := Session{Pane: unixEditor, Panes: []Pane{term, unixEditor}, Focus: "e1"}
	if got := mixed.DisplayName(NameFocused); got != "kero" {
		t.Errorf("name beside a terminal %q, want kero", got)
	}
	agent := Pane{ID: "a1", Process: "claude", Agent: "claude", Title: "Fix bug", Dir: "/src/kero", Status: Working}
	mixedAgent := Session{Pane: agent, Panes: []Pane{agent, unixEditor}, Lead: "a1", Focus: "e1"}
	if got := mixedAgent.DisplayName(NameFocused); got != "Fix bug" {
		t.Errorf("name beside an agent %q, want Fix bug", got)
	}

	docs := Pane{ID: "b2", URL: "https://kero.sh/docs", Title: "Docs", Unread: true}
	browsers := Session{Pane: docs, Panes: []Pane{browser, docs}, Lead: "b2", Focus: "b1"}
	if got := browsers.DisplayName(NameFocused); got != "Docs" {
		t.Errorf("browsers' name %q, want the lead's page, Docs", got)
	}
}
