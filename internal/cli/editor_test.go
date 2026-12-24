package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kero/internal/proto"
)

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
		t.Fatalf("expected 5 lines (header + s1 + 2 panes + s2), got %d:\n%s", len(lines), out)
	}
	// Mixed session's Editor Pane row: shows filename, "editor" program, and file path.
	edLine := lines[3]
	for _, want := range []string{"e1", "proto.go", "editor", editorFile} {
		if !strings.Contains(edLine, want) {
			t.Errorf("editor pane row %q missing %q", edLine, want)
		}
	}
	// Editor-only session row: shows filename, "editor" program, and shortened file path.
	soloLine := lines[4]
	for _, want := range []string{"s2", "todo.md", "editor", proto.ShortDir(homeFile)} {
		if !strings.Contains(soloLine, want) {
			t.Errorf("editor-only session row %q missing %q", soloLine, want)
		}
	}
}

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

	type rpcCall struct {
		method string
		params json.RawMessage
	}
	var mu sync.Mutex
	var calls []rpcCall

	sock := filepath.Join(t.TempDir(), "kerod.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				if _, err := r.ReadBytes('\n'); err != nil {
					return
				}
				fmt.Fprintf(conn, `{"version":%d}`+"\n", proto.Version)
				for {
					line, err := r.ReadBytes('\n')
					if err != nil {
						return
					}
					var req struct {
						ID     int64           `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if json.Unmarshal(line, &req) != nil {
						return
					}
					mu.Lock()
					calls = append(calls, rpcCall{method: req.Method, params: req.Params})
					mu.Unlock()

					var res any
					switch req.Method {
					case "state":
						res = st
					case "select":
						res = true
					case "pane.close", "close":
						res = true
					case "read":
						var p proto.ReadParams
						_ = json.Unmarshal(req.Params, &p)
						if p.ID == "e1" {
							res = proto.ReadResult{Text: editorFile + "\n"}
						} else {
							res = proto.ReadResult{Text: soloFile + "\n"}
						}
					}
					b, _ := json.Marshal(res)
					fmt.Fprintf(conn, `{"id":%d,"result":%s}`+"\n", req.ID, b)
				}
			}()
		}
	}()
	t.Setenv("KERO_SOCKET", sock)

	// kero focus e1 resolves Editor Pane in mixed session.
	if err := run([]string{"focus", "e1"}, ""); err != nil {
		t.Fatalf("kero focus e1: %v", err)
	}
	// kero read e1 prints the Editor Pane's file path.
	var readErr error
	readOut := captureStdout(t, func() { readErr = run([]string{"read", "e1"}, "") })
	if readErr != nil {
		t.Fatalf("kero read e1: %v", readErr)
	}
	if readOut != editorFile+"\n" {
		t.Errorf("kero read e1 output = %q, want %q", readOut, editorFile+"\n")
	}
	// kero close e1 in multi-pane session calls pane.close for e1.
	if err := run([]string{"close", "e1"}, ""); err != nil {
		t.Fatalf("kero close e1: %v", err)
	}
	// kero close e2 (sole Editor Pane in s2) closes the session cleanly.
	if err := run([]string{"close", "e2"}, ""); err != nil {
		t.Fatalf("kero close e2: %v", err)
	}

	mu.Lock()
	got := append([]rpcCall(nil), calls...)
	mu.Unlock()

	var methods []string
	for _, c := range got {
		if c.method == "state" {
			continue
		}
		methods = append(methods, c.method)
		switch c.method {
		case "select":
			var p proto.FocusParams
			if err := json.Unmarshal(c.params, &p); err != nil || p.Session != "s1" || p.Pane != "e1" {
				t.Errorf("select params = %s", c.params)
			}
		case "read":
			var p proto.ReadParams
			if err := json.Unmarshal(c.params, &p); err != nil || p.ID != "e1" {
				t.Errorf("read params = %s", c.params)
			}
		case "pane.close":
			var p proto.IDParams
			if err := json.Unmarshal(c.params, &p); err != nil || p.ID != "e1" {
				t.Errorf("pane.close params = %s", c.params)
			}
		case "close":
			var p proto.CloseParams
			if err := json.Unmarshal(c.params, &p); err != nil || p.ID != "s2" {
				t.Errorf("close params = %s", c.params)
			}
		}
	}
	wantMethods := []string{"select", "read", "pane.close", "close"}
	if strings.Join(methods, ",") != strings.Join(wantMethods, ",") {
		t.Errorf("RPC methods = %v, want %v", methods, wantMethods)
	}
}
