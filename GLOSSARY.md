# Kero

Kero is a native desktop terminal and agent workspace organizing work into projects, sessions, and split panes.

## Language

**Project**:
A folder on a local or remote host that groups related **Sessions** in the sidebar.

**Session**:
A unit of work within a **Project** containing one or more **Panes** arranged in a split layout.
_Avoid_: Workspace, tab

**Pane**:
A single card inside a **Session**'s split layout—either a **Terminal Pane**, a **Browser Pane**, or an **Editor Pane**.
_Avoid_: Split, tile, panel

**Terminal Pane**:
A **Pane** running a shell or program inside a **Session**.

**Browser Pane**:
A **Pane** displaying a web page inside a **Session**.

**Editor Pane**:
A **Pane** displaying and editing a single file inside a **Session**.
_Avoid_: File viewer, code viewer, viewer card, peek pane

**Preview Editor Pane**:
A replaceable **Editor Pane** opened by single-clicking a file in the Files tree, indicated by an italic file title; at most one exists per **Session**.
_Avoid_: Temporary pane, transient pane, peek

**Pinned Editor Pane**:
A permanent **Editor Pane** with a regular (non-italic) file title that is never replaced when opening other files.
_Avoid_: Permanent pane, fixed pane

**Right Sidebar**:
The collapsible panel on the right edge of the window housing the Changes and Files trees.

**Diff Viewer**:
The side card beside a **Session**'s **Panes** that displays git diffs opened from the Changes tab of the **Right Sidebar**.
_Avoid_: Changes pane, file viewer

**Image Peek**:
The floating hover-preview flyout shown when hovering an image path in a **Terminal Pane**.
_Avoid_: Preview pane
