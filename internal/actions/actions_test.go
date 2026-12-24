package actions

import "testing"

// The keys an action had by default are gone while another action holds
// them, and come back when it lets them go.
func TestKeysTakenComeBack(t *testing.T) {
	down, ok := Find("pane.split.down")
	if !ok {
		t.Fatal("no such action")
	}
	right, ok := Find("pane.split.right")
	if !ok {
		t.Fatal("no such action")
	}
	// Split Right takes Split Down's keys.
	overrides := map[string]string{right.ID: down.Keys}
	if got := Keys(down, overrides); got != "" {
		t.Errorf("Split Down kept its keys: %q", got)
	}
	// Split Right lets them go: Split Down has its own again.
	delete(overrides, right.ID)
	if got := Keys(down, overrides); got != down.Keys {
		t.Errorf("Split Down did not get its keys back: %q", got)
	}
}

// The keys the user gave an action are its own, and the keys another
// action holds are not its own, whatever it had by default.
func TestKeysAreTheUsersOwn(t *testing.T) {
	down, ok := Find("pane.split.down")
	if !ok {
		t.Fatal("no such action")
	}
	right, ok := Find("pane.split.right")
	if !ok {
		t.Fatal("no such action")
	}
	overrides := map[string]string{down.ID: "Ctrl+Alt+K"}
	if got := Keys(down, overrides); got != "Ctrl+Alt+K" {
		t.Errorf("Split Down's own keys: %q", got)
	}
	if got := Keys(right, overrides); got != right.Keys {
		t.Errorf("Split Right's keys: %q", got)
	}
}

func TestEditorSaveActionRegistered(t *testing.T) {
	save, ok := Find("editor.save")
	if !ok {
		t.Fatal("editor.save is not registered in actions.All")
	}
	if save.Menu != "Edit" {
		t.Errorf("editor.save menu = %q, want Edit", save.Menu)
	}
	if save.Keys == "" {
		t.Fatal("editor.save has no default shortcut")
	}
	if got := Keys(save, nil); got != save.Keys {
		t.Errorf("Keys(editor.save, nil) = %q, want %q", got, save.Keys)
	}
	if glyphs := Glyphs(save.Keys); glyphs != "⌘S" && glyphs != "Ctrl+Shift+S" {
		t.Errorf("Glyphs(%q) = %q, want ⌘S or Ctrl+Shift+S", save.Keys, glyphs)
	}
	overrides := map[string]string{"editor.save": "Ctrl+Alt+S"}
	if got := Keys(save, overrides); got != "Ctrl+Alt+S" {
		t.Errorf("rebound editor.save = %q, want Ctrl+Alt+S", got)
	}
}
