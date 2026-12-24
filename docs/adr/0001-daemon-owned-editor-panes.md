# Daemon-Owned Editor Panes

We make **Editor Panes** a first-class **Pane** kind owned by `kerod` inside `Session.Panes` and `Session.Layout`, following the same pattern as **Browser Panes**, while keeping live editor buffers and hot-exit unsaved edits in the desktop app (`unsaved.json`). `kerod` stores each **Editor Pane**'s layout position, file path, anchored working directory, and **Preview** / **Pinned** state in `state.json`, exposed through dedicated RPC methods (`pane.editor`, `pane.pin`, `pane.file`) so `proto.Version` stays at `3`. The Changes **Diff Viewer** remains a separate right-side card outside `Session.Layout`.

## Considered Options

- **Desktop-app-only layout overlay**: Stitching **Editor Panes** into the layout client-side would keep `kerod` untouched, but would duplicate split, drag/swap, resize, zoom, focus, left-sidebar pane list, and restart-persistence logic—and diverge from `kerod` whenever **Terminal Panes** are closed or restored.
- **Adding file fields to the existing `split` RPC or bumping `proto.Version` to 4**: `kerod`'s `"split"` / `"create"` RPCs decode `proto.CreateParams` ignoring unknown JSON fields, so sending a new file field to an outdated remote `kerod` speaking protocol v3 would silently spawn a shell **Terminal Pane** instead of opening a file. Bumping `proto.Version` would avoid that, but would disconnect every existing remote host until upgraded. Dedicated RPCs fail cleanly with `unknown method` on outdated remote daemons without breaking connections.
- **Unifying the Changes Diff Viewer into `Session.Layout` at the same time**: Converting both Files and Changes together would broaden scope across git-scope caching, multi-file sticky diff lists, and turn-review flows; keeping the **Diff Viewer** as a separate side card lets **Editor Panes** ship cleanly and coexist alongside diffs.

## Consequences

- **Editor Panes** automatically inherit drag-to-reorder/swap, split-tree resizing, zoom, keyboard navigation, `FocusFollowsMouse`, unfocused dimming, restart persistence, and editor-only **Sessions** (closing all **Terminal Panes** while at least one **Pane** remains).
- Because `kerod` does not hold editor buffers, unsaved edits remain owned by the desktop app: closing a dirty **Pinned Editor Pane** or a **Session** containing one must prompt to save in the app before calling `kerod`, while quitting (`Cmd+Q`) preserves buffers in `unsaved.json` and restores them as reopened **Editor Panes** load.
- Outdated remote `kerod` daemons remain connected for **Terminal Panes** and **Browser Panes** and surface an explicit update message when asked to open an **Editor Pane**.
- Every **Editor Pane** anchors its stored `Dir` to the **Session**'s Files root (worktree root or active pane directory) rather than the opened file's parent folder, so `kerod`'s git polling, the **Right Sidebar** (Files and Changes), and splitting a new **Terminal Pane** continue to work in editor-only **Sessions**.
