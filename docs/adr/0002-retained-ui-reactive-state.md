# Retained-UI Reactive State Model

We store Kero's desktop UI state directly in MyGo 1.0 reactive primitives instead of plain `App` fields guarded by revision counters: daemon and configuration snapshots (`proto.State`, `prefs`, `settings.Settings`) live in `ui.Store` and reconcile wholesale `kerod` pushes by ID via `ui.Reconcile`, ephemeral UI/overlay/selection domains live in fine-grained `*ui.Signal` and `ui.NewSelector` values, and each window's resolved `*look` is attached to `*ui.Theme` via `ui.NewThemeKey[*look]()` rather than package-level globals. Structural **Pane** split-tree changes (split, close, swap, zoom) remain on `ui.DynamicOn(layoutShapeKey)` while **Diff Viewer** visibility and split ratios stay purely reactive without remounting **Panes**.

## Considered Options

- **Domain revision counters (`stateRev`, `sideRev`, …) + global `syncUI()`**: The initial MyGo 1.0 port kept model state in plain `App` structs and announced mutations through nine `uint64` counters. Every write had to bump the right counter and every binding had to read it (silent stale UI when mismatched), `syncUI()` woke every binding on every daemon push, and views wrapped whole subtrees in `ui.Dynamic`, tearing down inline renames, animations, and scroll positions.
- **Manual per-session / per-pane signal maps**: Mirroring `proto.State` into hand-maintained maps of `*ui.Signal`s per **Project**, **Session**, and **Pane** would achieve fine-grained updates, but would duplicate every `proto` field and require bespoke diff/cleanup code whenever `kerod` sends a fresh snapshot. `ui.Store` + `ui.Reconcile` gives keyed structural diffing directly over `proto.State`.
- **Single monolithic `ui.Store[AppModel]`**: Putting transient overlays, focus refs, and daemon snapshots in one store would mix incompatible lifetimes (e.g., Settings window state vs main window overlays) and encourage broad subscriptions.
- **Custom `Element.ReparentTo` split-tree reconciler**: Reparenting mounted **Pane** elements across split-tree restructures would avoid remounting view wrappers on split/close/zoom, but underlying `terminal.Terminal`, `editor.State`, and `mygo.WebView` instances already persist in `App`'s maps; keeping `ui.DynamicOn(layoutShapeKey)` avoids tree-reconciler complexity while still keeping **Diff Viewer** toggles and divider drags remount-free.

## Consequences

- Daemon `state` pushes reconcile into the `proto.State` store by project/session/pane ID so updating one **Pane**'s status or title only wakes bindings reading that **Pane** and never tears down sibling rows, active inline renames, or animations.
- Value signals must always be constructed via `ui.NewSignal` / `ui.NewSignalFunc` (never zero-value `ui.Signal[T]` struct fields, whose `nil` equality wakes subscribers on identical writes).
- View bodies, `ui.DynamicOn` key functions, and memos stay pure reads: terminal/editor/webview setup, timers, and filesystem I/O (such as `cli.SkillStates()`) run in handlers, `ui.Watch` apply callbacks, or background goroutines posting back on the main thread.
- Multiple windows and parallel `ui.Tester` instances are isolated because themes carry `*look` via `ui.NewThemeKey` and UI state has no package-level mutable globals.
