package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A new pane's terminal has the keyboard while its screen is still
// blank: showing it to assistive technology must not take the app down,
// and terminal.View's built-in AccessText updates live as output arrives.
func TestFocusedBlankTerminal(t *testing.T) {
	a, _, _ := pasteApp(t)
	tt := ui.NewTester(a.view, 1280, 720)
	defer tt.Close()
	tt.Frame()
	a.paneRef("a").Focus()
	tt.Frame()
	tt.Frame()

	// Verify terminal.View exposes native RoleTextField + live AccessText.
	a.terms["a"].term.Feed([]byte("hello kero\r\n"))
	tt.Frame()
	found := false
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTextField && strings.Contains(n.Value, "hello kero") {
			found = true
			break
		}
	}
	if !found {
		t.Error("terminal.View native AccessText did not expose live output")
	}
}
