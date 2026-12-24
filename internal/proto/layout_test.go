package proto

import (
	"math"
	"slices"
	"testing"
)

func TestLayoutSplitRemove(t *testing.T) {
	var l *Layout
	l = l.Split("a", "b", "right", 0)
	l = l.Split("b", "c", "down", 0)
	l = l.Split("a", "d", "left", 0)
	if got := l.Panes(); !slices.Equal(got, []string{"d", "a", "b", "c"}) {
		t.Fatalf("panes %v", got)
	}
	if n := l.Neighbor("a", "right"); n != "b" && n != "c" {
		t.Errorf("right of a: %q", n)
	}
	if n := l.Neighbor("b", "down"); n != "c" {
		t.Errorf("below b: %q", n)
	}
	if n := l.Neighbor("d", "left"); n != "" {
		t.Errorf("left of d: %q", n)
	}
	l = l.Remove("b")
	if got := l.Panes(); !slices.Equal(got, []string{"d", "a", "c"}) {
		t.Fatalf("after removing b: %v", got)
	}
	l = l.Remove("d").Remove("c")
	if !l.Leaf() || l.Pane != "a" {
		t.Fatalf("last pane: %+v", l)
	}
	if l.Remove("a") != nil {
		t.Fatal("no pane left, a layout remains")
	}
}

func TestLead(t *testing.T) {
	panes := []Pane{{ID: "a", Status: Working}, {ID: "b", Status: Idle, Unread: true}, {ID: "c", Status: Waiting}}
	if i := Lead(panes, "a"); panes[i].ID != "c" {
		t.Fatalf("lead %s, want the one waiting", panes[i].ID)
	}
	panes[2].Status = Idle
	if i := Lead(panes, "a"); panes[i].ID != "b" {
		t.Fatalf("lead %s, want the unread one", panes[i].ID)
	}
}

func TestDisplayNameFollowsFocus(t *testing.T) {
	agent := Pane{ID: "a", Process: "claude", Agent: "claude", Title: "✳ Fix login", Status: Working}
	shell := Pane{ID: "b", Shell: "fish", Dir: "/src/web", Status: Idle}
	s := Session{Pane: agent, Panes: []Pane{agent, shell}, Lead: "a", Focus: "b"}
	if n := s.DisplayName(NameFocused); n != "Fix login" {
		t.Fatalf("name %q, want the agent's title over an idle shell", n)
	}
	s.Panes[1].Process, s.Panes[1].Title = "vim", "main.go"
	if n := s.DisplayName(NameFocused); n != "main.go" {
		t.Fatalf("name %q, want the focused program's title", n)
	}
	if n := s.DisplayName(NameLead); n != "Fix login" {
		t.Fatalf("name %q, want the lead's title", n)
	}
	s.Panes[0].Dir = "/src/api"
	if n := s.DisplayName(NameFolder); n != "api" {
		t.Fatalf("name %q, want the first pane's folder", n)
	}
	s.Focus = "a"
	if n := s.DisplayName(NameFocused); n != "Fix login" {
		t.Fatalf("name %q, want the agent's title", n)
	}
}

func TestLayoutMoveSwap(t *testing.T) {
	var l *Layout
	l = l.Split("a", "b", "right", 0).Split("b", "c", "down", 0) // a | (b / c)
	m := l.Move("c", "a", "left")                                // c | a | b
	if got := m.Panes(); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("move: %v", got)
	}
	if n := m.Neighbor("a", "left"); n != "c" {
		t.Errorf("left of a after the move: %q", n)
	}
	if got := l.Swap("a", "c").Panes(); !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("swap: %v", got)
	}
	if got := l.Panes(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("swap changed the original: %v", got)
	}
	if l.Move("a", "a", "up") != l {
		t.Error("a pane moved onto itself")
	}
}

// A pane wrapped beside a layout goes right of all of it, taking the
// ratio asked, half for none, within MinRatio and MaxRatio; the layout
// wrapped is left as it was.
func TestLayoutWrapRight(t *testing.T) {
	leaf := &Layout{Pane: "a"}
	w := leaf.WrapRight("e1", 0.4)
	if !w.Row || math.Abs(w.Ratio-0.6) > 1e-9 || !w.A.Leaf() || w.A.Pane != "a" || !w.B.Leaf() || w.B.Pane != "e1" {
		t.Fatalf("a leaf wrapped: %+v", w)
	}

	root := leaf.Split("a", "b", "down", 0.5)
	wrapped := root.WrapRight("e1", 0.35)
	if !wrapped.Row || math.Abs(wrapped.Ratio-0.65) > 1e-9 {
		t.Fatalf("wrapped root: row=%v ratio=%v", wrapped.Row, wrapped.Ratio)
	}
	if !wrapped.A.SameShape(root) || !wrapped.B.Leaf() || wrapped.B.Pane != "e1" {
		t.Fatalf("wrapped children: A=%+v B=%+v", wrapped.A, wrapped.B)
	}
	if got := wrapped.Panes(); !slices.Equal(got, []string{"a", "b", "e1"}) {
		t.Fatalf("wrapped panes = %v", got)
	}
	wrapped.A.Ratio = 0.9
	if root.Ratio == 0.9 {
		t.Error("the wrapped layout shares its nodes with the original")
	}

	for _, r := range []float64{0, -0.5, 1, 1.5} {
		if got := leaf.WrapRight("e1", r); math.Abs(got.Ratio-0.5) > 1e-9 {
			t.Errorf("ratio %v: root Ratio %v, want 0.5", r, got.Ratio)
		}
	}
	if got := leaf.WrapRight("e1", 0.01); math.Abs(got.Ratio-(1-MinRatio)) > 1e-9 {
		t.Errorf("tiny ratio: root Ratio %v, want %v", got.Ratio, 1-MinRatio)
	}
	if got := leaf.WrapRight("e1", 0.99); math.Abs(got.Ratio-(1-MaxRatio)) > 1e-9 {
		t.Errorf("huge ratio: root Ratio %v, want %v", got.Ratio, 1-MaxRatio)
	}
}
