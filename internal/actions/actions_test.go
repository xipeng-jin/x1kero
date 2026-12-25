package actions

import (
	"runtime"
	"testing"
)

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

// Pin Pane is in the Pane menu, kero do may run it, and it takes no keys
// until the user gives it some.
func TestPanePinActionRegistered(t *testing.T) {
	pin, ok := Find("pane.pin")
	if !ok {
		t.Fatal("pane.pin is not registered in actions.All")
	}
	if pin.Menu != "Pane" || !pin.Remote {
		t.Errorf("pane.pin = %+v, want the Pane menu's and Remote", pin)
	}
	if got := Keys(pin, nil); got != "" {
		t.Errorf("pane.pin has default keys %q", got)
	}
}

// Save takes Control+S in editors on Windows and Linux, where its menu
// shortcut leaves Control+S to the terminals; on macOS ⌘S is the menu's.
func TestEditorKeys(t *testing.T) {
	save, _ := Find("editor.save")
	want := "Ctrl+S"
	if runtime.GOOS == "darwin" {
		want = ""
	}
	if got := EditorKeys(save, nil); got != want {
		t.Fatalf("EditorKeys(editor.save) = %q, want %q", got, want)
	}
	if want == "" {
		return
	}
	if EditorKeys(save, nil) == save.Keys {
		t.Errorf("editor keys %q are also Save's menu shortcut", save.Keys)
	}
	// Rebinding Save's menu shortcut keeps its keys in editors.
	if got := EditorKeys(save, map[string]string{save.ID: "Ctrl+Alt+S"}); got != want {
		t.Errorf("rebound Save lost its editor keys: %q", got)
	}
	// Another action given them takes them: the menus get keys first.
	if got := EditorKeys(save, map[string]string{"pane.close": "ctrl+s"}); got != "" {
		t.Errorf("editor keys held by another action are still Save's: %q", got)
	}
	// An action without editor keys has none.
	if split, _ := Find("pane.split.right"); EditorKeys(split, nil) != "" {
		t.Errorf("Split Right has editor keys %q", EditorKeys(split, nil))
	}
}
