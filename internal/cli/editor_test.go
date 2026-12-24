package cli

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kero/internal/proto"
)

// kero ls shows an editor pane by its file's name, "editor" for its
// program, and its file for its place, beside a terminal or alone.
func TestListSessionsEditorPane(t *testing.T) {
	t.Setenv("KERO_CONFIG", filepath.Join(t.TempDir(), "config"))

	editorFile := "/src/kero/internal/proto/proto.go"
	homeFile := filepath.Join(proto.Home(), "notes", "todo.md")

	termPane := proto.Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero", Status: proto.Idle, Progress: -1}
	edPane := proto.Pane{ID: "e1", File: editorFile, Rel: "internal/proto/proto.go", Dir: "/src/kero", Preview: true, Status: proto.Idle, Progress: -1}
	soloEd := proto.Pane{ID: "e2", File: homeFile, Rel: "todo.md", Dir: filepath.Join(proto.Home(), "notes"), Status: proto.Idle, Progress: -1}

	st := proto.State{
		Projects: []proto.Project{{ID: "pr1", Name: "kero", Dir: "/src/kero"}},
		Sessions: []proto.Session{
			{ID: "s1", Project: "pr1", Pane: termPane, Panes: []proto.Pane{termPane, edPane}, Focus: "e1"},
			{ID: "s2", Project: "pr1", Pane: soloEd, Panes: []proto.Pane{soloEd}, Focus: "e2"},
		},
	}

	out := captureStdout(t, func() { listSessions(st) })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d lines, want 5 (header, s1 and its 2 panes, s2):\n%s", len(lines), out)
	}
	for _, c := range []struct {
		line string
		want []string
	}{
		{lines[3], []string{"e1", "proto.go", "editor", editorFile}},
		{lines[4], []string{"s2", "todo.md", "editor", proto.ShortDir(homeFile)}},
	} {
		for _, want := range c.want {
			if !strings.Contains(c.line, want) {
				t.Errorf("row %q has no %q", c.line, want)
			}
		}
	}
}

// kero focus, read and close take an editor pane as they take any pane:
// read prints its file, and closing a session's last pane closes it.
func TestEditorPaneCLICommands(t *testing.T) {
	t.Setenv("KERO_CONFIG", filepath.Join(t.TempDir(), "config"))

	editorFile := "/src/kero/internal/proto/proto.go"
	soloFile := "/src/kero/README.md"
	termPane := proto.Pane{ID: "t1", Shell: "zsh", Dir: "/src/kero", Status: proto.Idle, Progress: -1}
	edPane := proto.Pane{ID: "e1", File: editorFile, Rel: "internal/proto/proto.go", Dir: "/src/kero", Preview: true, Status: proto.Idle, Progress: -1}
	soloEd := proto.Pane{ID: "e2", File: soloFile, Rel: "README.md", Dir: "/src/kero", Status: proto.Idle, Progress: -1}
	st := proto.State{
		Projects: []proto.Project{{ID: "pr1", Name: "kero", Dir: "/src/kero"}},
		Sessions: []proto.Session{
			{ID: "s1", Project: "pr1", Pane: termPane, Panes: []proto.Pane{termPane, edPane}, Focus: "t1"},
			{ID: "s2", Project: "pr1", Pane: soloEd, Panes: []proto.Pane{soloEd}, Focus: "e2"},
		},
	}
	sock, requests := fakeDaemonAnswering(t, proto.Version, func(method string, params json.RawMessage) any {
		switch method {
		case "state":
			return st
		case "read":
			var p proto.ReadParams
			json.Unmarshal(params, &p)
			if p.ID == "e1" {
				return proto.ReadResult{Text: editorFile + "\n"}
			}
			return proto.ReadResult{Text: soloFile + "\n"}
		}
		return true
	})
	t.Setenv("KERO_SOCKET", sock)

	if err := run([]string{"focus", "e1"}, ""); err != nil {
		t.Fatalf("kero focus e1: %v", err)
	}
	var readErr error
	readOut := captureStdout(t, func() { readErr = run([]string{"read", "e1"}, "") })
	if readErr != nil {
		t.Fatalf("kero read e1: %v", readErr)
	}
	if readOut != editorFile+"\n" {
		t.Errorf("kero read e1 printed %q, want %q", readOut, editorFile+"\n")
	}
	if err := run([]string{"close", "e1"}, ""); err != nil {
		t.Fatalf("kero close e1: %v", err)
	}
	if err := run([]string{"close", "e2"}, ""); err != nil {
		t.Fatalf("kero close e2: %v", err)
	}

	var methods []string
	for _, req := range requests() {
		if req.Method == "state" {
			continue
		}
		methods = append(methods, req.Method)
		var ok bool
		switch req.Method {
		case "select":
			var p proto.FocusParams
			ok = json.Unmarshal(req.Params, &p) == nil && p.Session == "s1" && p.Pane == "e1"
		case "read":
			var p proto.ReadParams
			ok = json.Unmarshal(req.Params, &p) == nil && p.ID == "e1"
		case "pane.close":
			var p proto.IDParams
			ok = json.Unmarshal(req.Params, &p) == nil && p.ID == "e1"
		case "close":
			var p proto.CloseParams
			ok = json.Unmarshal(req.Params, &p) == nil && p.ID == "s2"
		}
		if !ok {
			t.Errorf("%s with %s", req.Method, req.Params)
		}
	}
	if want := []string{"select", "read", "pane.close", "close"}; !slices.Equal(methods, want) {
		t.Errorf("calls %v, want %v", methods, want)
	}
}
