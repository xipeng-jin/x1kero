---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific lifetime, identity, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go`, `docs/ui/views.md`, `docs/ui/data.md`, and relevant implementation comments. Read `docs/ui/migration.md` for major-version upgrades. Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui` (retained MyGo 1.0); preserve a web app's frontend and typed Go/TypeScript bindings.

## UI lifetime and identity

- Views are `func()` passed to `ui.View(fn)` and run **once** on mount; retrieve the current window context with `ui.Current()` inside the view or component body. Capture `c := ui.Current()` before starting a goroutine and dispatch signal updates back with `c.Post(fn)` or `Window.Update(fn)`.
- `ui.Element` lasts as long as the mounted element. Capture references with `.Ref(&el)` (or track in a map cleaned up via `ui.OnCleanup`). `el.Valid()` reports whether the element is still mounted.
- Reactive state uses `ui.NewSignal(v)`, `ui.NewMemo(fn)` / `ui.NewMemoFunc(fn, eq)`, `ui.Effect(fn)`, and `ui.Watch(compute, apply)`. Use `ui.Show`, `ui.For`, `ui.Dynamic`, and `ui.DynamicOn` for conditional or structural changes.
- Give elements stable keys with `.Key(key)` for automation and diffing. Note that `ui.List` row functions run once per row key — any per-row state that changes without changing the key must read signals inside bindings or styles.
- Never write a signal inside a view body, memo, or `ui.Effect` (`OwnedWrites`); initialize local signals with `ui.NewSignal(init)` and write signals only in event handlers, `ui.Watch`'s `apply` callback, or `c.Post`/`Window.Update`.
- `Draw` callbacks must not read signals directly (`mygo vet` enforces this); read signals in a `ui.Effect`, store plain values, and call `el.Repaint()`.

## Styling, input, and actions

- Use `github.com/egoist/mygo/style` (`s.Background`, `s.TextColor`, `s.Hover`, `s.Pressed`, `s.Dynamic`, etc.). Never put dynamic/function attributes (`s.Dynamic`, `func() s.Color`, `ui.LiveOpacity`) inside state wrappers like `s.Hover(...)` or `s.Pressed(...)` — put `s.Dynamic` on the outside and concrete state styles inside.
- Never construct `style.Color{R, G, B, A}` struct literals directly (its unexported `set` flag stays false); use `style.RGB`, `style.RGBA`, `style.Hex`, `style.Oklch`, or `style.Transparent`.
- Use `c.SetThemes(light, dark)` (not `c.SetTheme(...)`) so windows continue following system and user light/dark appearance changes.
- On `*ui.TextInputElement`, call input-specific methods (`Placeholder`, `OnChange`, `OnSubmit`, `Password`) before `ui.Element` methods (`Key`, `Style`, `Label`) that return plain `ui.Element`, or bind to a typed variable first.
- Use `ui.Shortcut(mods, key, fn)` for window-scoped shortcuts, `el.OnKey(fn)` when intercepting keys before a focused widget (such as a terminal or editor) consumes them, `el.OnDragMove` for pointer coordinates during an active drag, and `el.TooltipAtPointer()` for pointer-anchored tooltips.

## State, work, and rendering

- Keep memos, `ui.Show` predicates, and `ui.DynamicOn` keys pure — trigger external RPCs, timers, or state writes in event handlers or `ui.Watch`'s untracked `apply` callback, and register timer/subscription cleanup with `ui.OnCleanup`.
- Remember `ui.Watch(compute, apply)` runs `apply` only when `compute`'s return value changes under `==`: include every reactive input that must trigger `apply` in the returned comparable value (or use `ui.WatchFunc(..., nil)`).
- Keep slow I/O and expensive computation off the UI thread. Publish results through `Window.Update` or `c.Post`. Cancel obsolete jobs or discard stale results after source changes or window closure.

## Verification

- Reproduce UI failures with `ui.NewTester(view, w, h)` (`ui.Point` coordinates, `MoveTo`, `ClickAt`, `ClickCount`, `Press`, `Release`, `Resize`, `Key`, `Type`). When a test mutates non-signal app fields directly, notify retained views before `tt.Frame()`.
- Assert `tt.Untracked()`, `tt.OwnedWrites()`, `tt.StaticEffects()`, and `tt.DisposedMemos()` are empty in UI tests.
- Run targeted tests with `-race`, `go tool mygo vet .`, and `go vet ./...`. For visual changes, build with `go build -tags e2e` and verify light and dark screenshots via `mygo-automation`.
