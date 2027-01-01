---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific lifetime, identity, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go`, `docs/ui/views.md`, `docs/ui/data.md`, and relevant implementation comments. MyGo ships its own maintenance skill at `cmd/mygo/skills/maintenance/SKILL.md` in that directory; this one adds Kero's conventions to it. Read `docs/ui/migration.md` for major-version upgrades. Confirm API availability against the pinned source.

The native UI rules below apply where the app uses package `ui` (retained MyGo 1.0); preserve a web app's frontend and typed Go/TypeScript bindings.

## UI lifetime and identity

- Views are `func()` passed to `ui.View(fn)` and run **once** on mount; components are plain functions that run once as their elements are made. Never make elements in a handler, goroutine, `init` or package variable; change state and let `ui.Show`, `ui.For`, `ui.Dynamic` or `ui.DynamicOn` make them.
- Retrieve the window's services with `c := ui.Current()` inside the view, a component body, handler, effect or timer — never in a goroutine. Capture `c` before starting one and dispatch updates back with `c.Post(fn)` or `Window.Update(fn)`.
- Reactive state uses `ui.Store[T]` (with `ui.Reconcile` for ID-keyed collections), fine-grained `*ui.Signal[T]` via `ui.NewSignal`/`ui.NewSignalFunc`, `ui.NewSelector`, `ui.NewMemo`/`ui.NewMemoFunc`, `ui.Effect`, and `ui.Watch(compute, apply)` (see [docs/adr/0002-retained-ui-reactive-state.md](../../../docs/adr/0002-retained-ui-reactive-state.md)). A signal read in a component body outside a binding is read once and never updates: pass the signal, memo, or a function to the property, or read it in `Show`/`For`/`DynamicOn`/`Effect`/`Watch`. `Peek` reads once on purpose.
- Kero keeps daemon state (`stateStore` via `a.stateSt()`), preferences (`prefsStore` via `a.prefsSt()`), and settings (`setStore` via `a.setSt()`) in `ui.Store`s, plus per-domain signals (`selectedSignal()`, `focusSignal()`, `hostsSignal()`, `side.changes.*Signal()`, `side.files.*Signal()`, `ss.*Signal()`, …) and per-window theme looks via `ui.NewThemeKey[*look]()` (`theme.go`). Never reintroduce coarse revision counters (`*Rev`), `syncUI()`, or package-level mutable UI globals; prefer `ui.Show`, `ui.For`, `ui.List`, `ui.NewSelector`, and narrowly-keyed `ui.DynamicOn` over broad `ui.Dynamic`.
- `ui.Element` lasts as long as the mounted element. Capture references with `.Ref(&el)` (or track in a map cleaned up via `ui.OnCleanup`). `el.Valid()` reports whether the element is still mounted, but fix the ownership rather than relying on validity guards.
- Give elements stable keys with `.Key(key)` for automation and diffing. `ui.For`/`ui.List` keys come from the item, never a constant or an address; row functions run once per key, so per-row state that changes without changing the key must be read inside bindings or styles.

## Styling, input, and actions

- Use `github.com/egoist/mygo/style` (`s.Background`, `s.TextColor`, `s.Hover`, `s.Pressed`, `s.Dynamic`, etc.) with Kero's `palette` tokens from `theme.go` (`paletteFor()`, `palColor`, `palAttr`, the `cX` getters) rather than literal colors. Never put dynamic/function attributes (`s.Dynamic`, `func() s.Color`, `ui.LiveOpacity`) inside state wrappers like `s.Hover(...)` or `s.Pressed(...)` — put `s.Dynamic` on the outside and concrete state styles inside.
- Never construct `style.Color{R, G, B, A}` struct literals directly (its unexported `set` flag stays false); use `style.RGB`, `style.RGBA`, `style.Hex`, `style.Oklch`, or `style.Transparent`.
- Use `c.SetThemes(light, dark)` (not `c.SetTheme(...)`) so windows continue following system and user light/dark appearance changes.
- Prefer MyGo widgets and base widgets (`ButtonBase`, `SwitchBase`, `SliderBase`, `TextInputBase`, …) to preserve keyboard, focus, disabled, and accessibility behavior; give custom interactive elements a `.Label`. Follow the app's theme and sizing conventions.
- On `*ui.TextInputElement`, call input-specific methods (`Placeholder`, `OnChange`, `OnSubmit`, `Password`) before `ui.Element` methods (`Key`, `Style`, `Label`) that return plain `ui.Element`, or bind to a typed variable first.
- Use `ui.Shortcut(mods, key, fn)` for window-scoped shortcuts (registered through `actions.All`), `el.OnKey(fn)` when intercepting keys before a focused widget (such as a terminal or editor) consumes them, `el.OnPointer` for pointer presses, moves and drags, `el.OnDragMove`/`el.OnDrop` only for in-app drag-and-drop values over a drop target, and `el.TooltipAtPointer()` for pointer-anchored tooltips.

## State, work, and rendering

- Never write a signal or app state inside a view body, binding, memo, `ui.Show` predicate, `ui.DynamicOn` key or `ui.Effect` (`OwnedWrites`). Write only in event handlers, `ui.Watch`'s untracked `apply` callback, or `c.Post`/`Window.Update`. Trigger external RPCs and timers there too, and register timer/subscription cleanup with `ui.OnCleanup`. When a resolver is needed both by bindings and by a sync step, split it into a pure function and a sync function called only from `apply` (see `changesFrameOf`/`syncChanges` in `side.go`).
- Remember `ui.Watch(compute, apply)` runs `apply` on mount and then only when `compute`'s return value changes under `==`: include every reactive input that must trigger `apply` in the returned comparable value (or use `ui.WatchFunc(..., nil)`).
- Keep slow I/O and expensive computation off the UI thread. Publish results through `Window.Update` or `c.Post`; never read or set a signal in a goroutine. Cancel obsolete jobs or discard stale results after source changes or window closure.
- `Draw` callbacks only paint and follow no signal: read signals with `Peek` (or plain values an `Effect` stores), and call `el.Repaint()` from a `ui.Effect` or `ui.Watch` when what they paint changes.

## Verification

- Reproduce UI failures with `ui.NewTester(view, w, h)` (`ui.Point` coordinates, `MoveTo`, `ClickAt`, `ClickCount`, `Press`, `Release`, `Resize`, `Key`, `Type`, `Advance` — never sleep). Exercise extra frames while elements disappear and return, plus relevant focus, typing, and shortcut behavior. When a test mutates plain `App` fields directly, call the matching sync helper (`syncState()`, `syncPrefs()`, `syncSide()`, or `syncModel()` for all) before `tt.Frame()`.
- Assert `tt.Untracked()`, `tt.OwnedWrites()`, `tt.StaticEffects()`, `tt.StoreWrites()`, and `tt.DisposedMemos()` are empty in UI tests.
- Run targeted tests with `-race`, `go tool mygo vet .`, `go vet ./...`, and `CGO_ENABLED=0 go test ./...` where the platform allows. For visual changes, build with `go build -tags e2e` and verify light and dark screenshots via `mygo-automation` (see `docs/agents/ui-verification.md`).
- For upgrades, preview with `go tool mygo migrate-ui .`, apply with `-write`, work through the `// TODO(mygo 1.0)` comments it leaves, and run `go tool mygo vet .`. Verify affected API/lifecycle assumptions against the new pinned source and rerun relevant UI tests. Report remaining platform-specific verification limits.
