package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kero/internal/git"
	"kero/internal/proto"
)

// Two hosts may have a worktree of the same path: their changes are not
// each other's, and the list of one is not the list of the other.
func TestChangesScopeByHost(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Git = &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main"}
	local := a.changesScopeOf(s)
	// A remote host with a worktree of the same path.
	h := &host{name: "box"}
	a.hosts = append(a.hosts, h)
	a.owner = map[string]*host{"a": h}
	remote := a.changesScopeOf(s)
	if local == remote {
		t.Fatalf("the changes of two hosts are one list: %q", local)
	}
}

// Resolving the Changes tab only reads, as memos and keys call it; syncing
// commits the base it fell back to and the scope it shows.
func TestChangesFrameIsPure(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Git = &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1}
	ch := &a.side.changes
	ch.base = "gone" // a base this worktree no longer offers
	now := time.Now()

	cf := a.changesFrameOf(s, now)
	if cf.base != git.BaseHead {
		t.Fatalf("frame base %q, want %q", cf.base, git.BaseHead)
	}
	if ch.base != "gone" || ch.shown != "" || !ch.switched.IsZero() || ch.busy {
		t.Fatalf("changesFrameOf wrote state: base %q shown %q switched %v busy %v", ch.base, ch.shown, ch.switched, ch.busy)
	}

	baseBefore := ch.baseSignal().Peek()
	synced := a.syncChanges(s, now)
	if ch.base != git.BaseHead || ch.shown != synced.scope || !ch.switched.Equal(now) {
		t.Fatalf("syncChanges: base %q shown %q switched %v, want %q %q %v", ch.base, ch.shown, ch.switched, git.BaseHead, synced.scope, now)
	}
	if ch.baseSignal().Peek() == baseBefore {
		t.Fatal("syncChanges changed the base without notifying the Changes tab")
	}
	if again := a.changesFrameOf(s, now); again.scope != synced.scope || again.base != synced.base {
		t.Fatalf("frame after sync %+v differs from the synced one %+v", again, synced)
	}
}

// The diff of a file is asked of the pane that is in the worktree now: the
// one it was asked of before may be gone, with the session it was in.
func TestChangesPaneRefreshed(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	g := &proto.GitInfo{Root: "/tmp/demo", Branch: "main", Default: "main", Files: 1, Added: 10}
	s.Panes[0].Git = g
	a.toggleSide(sideChanges)
	ch := &a.side.changes
	scope := changesScope(&s.Panes[0], git.BaseHead)
	ch.base, ch.scope, ch.stamp = git.BaseHead, scope, gitStamp(g)
	ch.res = &proto.GitChanges{Root: "/tmp/demo", Files: []proto.GitFile{{Path: "a.go", Status: "modified", Added: 1}}}
	ch.fetched = time.Now()
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	tt.Frame()
	sf := ch.files[scope+"|a.go"]
	if sf == nil {
		t.Fatal("the file's diff was not asked for")
	}
	if sf.pane != "a" {
		t.Fatalf("the diff is of the pane %q", sf.pane)
	}
	// The session is closed and opened again: the pane is another.
	s.Panes[0].ID, s.Focus = "c", "c"
	a.syncModel()
	tt.Frame()
	tt.Frame()
	if sf.pane != "c" {
		t.Fatalf("the diff is still of the pane %q", sf.pane)
	}
}
