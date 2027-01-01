package main

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/client"
	"kero/internal/git"
	"kero/internal/proto"

	"kero/locales"
)

// The Files tab is the tree of the worktree of the pane the user is in,
// else of its directory, as kerod lists it (fs.list), a folder at a time
// as the user unfolds it: what git ignores shows faded, and .git not at
// all. A click on a file opens it in an Editor Pane, as text the user edits
// (edits.go), which follows the file as it changes.

// filesState is the Files tab's.
type filesState struct {
	// dirs are the folders listed, open the folders unfolded, by host and
	// path (filesKey).
	dirs map[string]*dirList
	open map[string]bool
	// gen counts the times the tab came to show, each of which lists its
	// folders anew.
	gen int
	// edit is the name the user types in the tree (files_ops.go).
	edit *nameEdit
	// opens are the sessions' latest pane.editor calls (openEditorFile),
	// numbered by openGen.
	opens   map[string]editorOpen
	openGen uint64
	// swallowRelease is the file row whose double click's release is not
	// a click of its own.
	swallowRelease string

	dirsSig *ui.Signal[map[string]fileDirSnap]
	openSig *ui.Signal[map[string]bool]
	editSig *ui.Signal[*nameEdit]
	pollSig *ui.Signal[int64]
}

// editorOpen is a session's latest pane.editor call: gen tells its answer
// from an earlier call's, and cancel, set for a Preview's, takes it back
// while it waits its turn, as a later click replaces it. A Pinned one, as a
// double click or a new file asks, is never taken back.
type editorOpen struct {
	gen    uint64
	cancel context.CancelFunc
}

// dirList is a folder as kerod listed it.
type dirList struct {
	entries []proto.FSEntry
	err     string
	busy    bool
	stamp   string // the worktree's status it was listed at (gitStamp)
	gen     int
	fetched time.Time
}

// fileItem is a row of the tree: a file or a folder, depth folders in, or
// why a folder shows nothing, err, or the field the user types a name in,
// edit.
type fileItem struct {
	proto.FSEntry
	path      string // on the host
	rel       string // in the root, with slashes
	parent    string // the folder it is in, on the host
	parentRel string
	depth     int
	open      bool
	err       string
	edit      bool
}

// fileDrag is a file or folder of the tree dragged onto a pane, which
// types its path there (insertPath).
type fileDrag struct{ host, path string }

// editorFile is an Editor Pane's file state and text buffer.
type editorFile struct {
	pane  string // the Editor Pane's ID
	path  string // on the host
	rel   string // in the Files' root, which its header shows
	st    *editor.State
	hash  string // of the file as its text shows it (git.Hash)
	edits edited
	err   string
	// gone, large and binary say why it shows no text: there is no file
	// there any more, or one too large, or one that isn't text.
	gone, large, binary bool
	busy                bool
	stamp               string
	fetched             time.Time
}

// maxView bounds the files an Editor Pane shows as text.
const maxView = 4 << 20

// filesKey keys a path of a host.
func filesKey(h *host, p string) string { return h.name + "\x00" + p }

// filesRoot is the folder the Files tab shows, and the pane it is of: the
// worktree of the one the user is in, else its directory.
func (a *App) filesRoot(s *proto.Session) (*proto.Pane, string) {
	p := withGit(s, s.PaneByID(a.focusOf(s)))
	switch {
	case p == nil:
		return nil, ""
	case p.Git != nil:
		return p, p.Git.Root
	case p.ProcessDir != "":
		return p, p.ProcessDir
	}
	return p, p.Dir
}

// filesSide is the Files tab: the root's tree, a folder listed as it
// unfolds, and again as the worktree changes.
func (a *App) filesSide() {
	c := ui.Current()
	fs := &a.side.files
	// Mounting the Files tab bumps gen so folders list anew.
	mounted := false

	var cancelPoll func()
	ui.Watch(func() bool {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		fs.pollSignal().Get()
		s := a.workSession()
		return s != nil && sessionWorking(s)
	}, func(working, _ bool) {
		if !mounted {
			mounted = true
			fs.gen++
			fs.swallowRelease = ""
		}
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if working {
			cancelPoll = c.After(5*time.Second, func() { fs.pollSignal().Set(time.Now().UnixNano()) })
		}
	})
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	type filesRootKey struct {
		sid, pid, root string
		loaded         bool
		err            string
	}
	// Sync directory fetches off the reactive render pass.
	ui.Watch(func() int {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		fs.dirsSignal().Get()
		fs.openSignal().Get()
		fs.pollSignal().Get()
		return len(fs.dirs) + len(fs.open)
	}, func(_, _ int) {
		s := a.workSession()
		if s == nil {
			return
		}
		p, root := a.filesRoot(s)
		if root == "" {
			return
		}
		h := a.hostOf(p.ID)
		if fs.dirs == nil || len(fs.dirs) > 2000 {
			fs.dirs = map[string]*dirList{}
		}
		if fs.open == nil {
			fs.open = map[string]bool{}
		}
		stamp := gitStamp(p.Git)
		working := sessionWorking(s)
		asking := 0
		for _, l := range fs.dirs {
			if l.busy {
				asking++
			}
		}
		var fetch func(dir string)
		fetch = func(dir string) {
			l := fs.dirs[filesKey(h, dir)]
			stale := l == nil || !l.busy && (l.stamp != stamp || l.gen != fs.gen || working && time.Since(l.fetched) > 5*time.Second)
			if stale && asking < 4 && h.cl != nil {
				asking++
				l = a.fetchDir(h, dir, p.Git != nil, stamp)
			}
			if l == nil || l.entries == nil {
				return
			}
			for _, e := range l.entries {
				if e.Dir && e.Name != ".git" {
					child := h.joinPath(dir, e.Name)
					if fs.open[filesKey(h, child)] {
						fetch(child)
					}
				}
			}
		}
		fetch(root)
	})

	ui.DynamicOn(func() filesRootKey {
		a.stateSt().Get()
		a.selectedSignal().Get()
		a.focusSignal().Get()
		fs.dirsSignal().Get()
		s := a.workSession()
		if s == nil {
			return filesRootKey{}
		}
		p, root := a.filesRoot(s)
		if root == "" {
			return filesRootKey{sid: s.ID}
		}
		h := a.hostOf(p.ID)
		l := fs.dirs[filesKey(h, root)]
		k := filesRootKey{sid: s.ID, pid: p.ID, root: root, loaded: l != nil && l.entries != nil}
		if l != nil && !l.busy {
			k.err = l.err
		}
		return k
	}, func(k filesRootKey) {
		if k.sid == "" {
			return
		}
		if k.root == "" {
			a.sideMessage(locales.FilesNoFolder(), "")
			return
		}
		sid, pid, root := k.sid, k.pid, k.root
		h := a.hostOf(pid)
		ui.Row().Key("root").Style(style.Height(28), style.NoShrink(true), style.Padding(0, 10, 6, 16), style.Gap(0), style.Align(style.Center)).Children(func() {
			ui.Text(h.shortDir(root)).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).Tooltip(root)
			iconButton("new-file", newFileIcon, locales.FilesNewFile(), func() {
				if cur := a.session(sid); cur != nil {
					a.startCreate(cur, pid, root, "", false)
				}
			})
			iconButton("new-folder", newFolderIcon, locales.FilesNewFolder(), func() {
				if cur := a.session(sid); cur != nil {
					a.startCreate(cur, pid, root, "", true)
				}
			})
			iconButton("fold-folders", collapseIcon, locales.FilesCollapseFolders(), func() {
				prefix := filesKey(h, root)
				for fk := range fs.open {
					if strings.HasPrefix(fk, prefix) {
						delete(fs.open, fk)
					}
				}
				a.syncSide()
			})
		})
		if !k.loaded {
			switch {
			case k.err != "":
				a.sideMessage(locales.FilesCantReadFolder(), k.err)
			case h.cl != nil:
				ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
			}
			return
		}

		itemsMemo := ui.NewMemoFunc(func() []fileItem {
			fs.dirsSignal().Get()
			fs.openSignal().Get()
			fs.editSignal().Get()
			var items []fileItem
			var walk func(dir, rel string, depth int)
			walk = func(dir, rel string, depth int) {
				l := fs.dirs[filesKey(h, dir)]
				if l == nil || l.entries == nil && l.err == "" {
					return
				}
				if l.err != "" && l.entries == nil {
					items = append(items, fileItem{path: dir, rel: rel + "/!", depth: depth, err: l.err})
					return
				}
				// A new entry's name, at the top of its folder.
				if e := fs.edit; e != nil && e.op != editRename && e.host == h.name && e.dir == dir {
					items = append(items, fileItem{FSEntry: proto.FSEntry{Dir: e.op == editNewFolder}, rel: rel + "/+", parent: dir, parentRel: rel, depth: depth, edit: true})
				}
				for _, e := range l.entries {
					if e.Dir && e.Name == ".git" {
						continue
					}
					it := fileItem{FSEntry: e, path: h.joinPath(dir, e.Name), rel: path.Join(rel, e.Name), parent: dir, parentRel: rel, depth: depth}
					it.open = e.Dir && fs.open[filesKey(h, it.path)]
					it.edit = fs.edit != nil && fs.edit.op == editRename && fs.edit.host == h.name && fs.edit.path == it.path
					items = append(items, it)
					if it.open {
						walk(it.path, it.rel, depth+1)
					}
				}
			}
			walk(root, "", 0)
			return items
		}, nil)

		tree := ui.List(itemsMemo, func(it fileItem) treeKey {
			k := it.rel
			if it.edit {
				k += "\x00edit"
			}
			return treeKey{k, it.Dir}
		}, func(it fileItem, _ ui.ListRow) {
			switch {
			case it.edit:
				a.nameRow(it)
			case it.err != "":
				ui.Text(it.err).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"), style.Padding(4, 8, 4, 6+12*float32(it.depth)+28)).Tooltip(it.err)
			case it.Dir:
				key := filesKey(h, it.path)
				openFn := func() bool {
					return fs.openSignal().Get()[key]
				}
				row := a.treeFolder(it.Name, it.rel, it.depth, openFn, it.Ignored, func() {
					if fs.open == nil {
						fs.open = map[string]bool{}
					}
					if fs.open[key] {
						delete(fs.open, key)
					} else {
						fs.open[key] = true
					}
					a.syncSide()
				})
				row.ContextMenu(func(m *ui.Menu) {
					if cur := a.session(sid); cur != nil {
						a.entryMenu(m, cur, pid, it)
					}
				})
				row.Drag(fileDrag{host: h.name, path: it.path})
				a.dropTarget(row, pid, it.path)
			default:
				row := a.treeEntry(it, func() bool {
					a.stateSt().Get()
					a.focusSignal().Get()
					if cur := a.session(sid); cur != nil {
						if ep := a.focusedEditorPane(cur); ep != nil {
							return h.samePath(it.path, ep.File)
						}
					}
					return false
				}, func(pin bool) {
					if cur := a.session(sid); cur != nil {
						a.openEditorFile(cur, it.path, it.rel, pin)
					}
				})
				row.ContextMenu(func(m *ui.Menu) {
					if cur := a.session(sid); cur != nil {
						a.entryMenu(m, cur, pid, it)
					}
				})
				row.Drag(fileDrag{host: h.name, path: it.path})
				a.dropTarget(row, pid, it.parent)
			}
		}).Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 10, 16, 10))
		tree.Key("files").Label(locales.SideFiles())
		// Dropped below the rows, files go into the root.
		a.dropTarget(tree.Element, pid, root)
	})
}

// dropTarget makes an element of the Files tab take files dropped from
// the file manager, which go into dir (dropInto), showing it would while
// they are over it.
func (a *App) dropTarget(e ui.Element, pane, dir string) {
	overSig := ui.NewSignal(false)
	canDrop := func() bool {
		return a.confirm == nil || !a.confirm.open
	}
	e.Style(style.Dynamic(func() style.Attr {
		if overSig.Get() && canDrop() {
			return style.Background(paletteFor().accent.Alpha(0.12))
		}
		return style.Attr{}
	}))
	e.OnFileDragOver(func(over bool) {
		overSig.Set(over && canDrop())
	})
	e.OnFileDrop(func(files []string) {
		overSig.Set(false)
		if len(files) == 0 || !canDrop() {
			return
		}
		a.dropInto(pane, dir, slices.Clone(files))
	})
}

// treeEntry is a file of the Files tab's tree, which a single click opens
// as a Preview Editor Pane and a double click opens or pins as a Pinned
// Editor Pane; faded, it is one git ignores.
func (a *App) treeEntry(it fileItem, current func() bool, open func(pin bool)) ui.Element {
	row := treeRow(it.depth, current).Role(ui.RoleTreeItem).Level(it.depth + 1).AccessSelected(current).Tooltip(it.rel)
	if it.Ignored {
		row.Style(style.Opacity(0.55))
	}
	fs := &a.side.files
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			fs.swallowRelease = it.path
			open(true)
		}
	})
	row.OnClick(func() {
		if fs.swallowRelease == it.path {
			fs.swallowRelease = ""
			return
		}
		open(false)
	})
	row.Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.NoShrink(true))
		fileIconImage(it.Name, false, false)
		ui.Text(it.Name).Style(style.FontSize(12.5), style.TextColor(cText), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	})
	return row
}

// editorRatio is the share of a row w wide that a new Editor Pane takes at
// the root's right: half of a row too narrow for panes and editor side by
// side, else as wide as the viewer is (sideWidth: the width the user gave
// it, defaultSide by default, leaving the panes minPanes), clamped to
// [proto.MinRatio, proto.MaxRatio].
func (a *App) editorRatio(w float32) float64 {
	if w < minPanes+minSide+paneGap {
		return 0.5
	}
	r := float64(a.sideWidth(w)) / float64(w)
	return min(max(r, proto.MinRatio), proto.MaxRatio)
}

// panesRowWidth is the width available to s's split layout, excluding an
// open side viewer card (e.g., Changes Diff Viewer) when present.
func (a *App) panesRowWidth(s *proto.Session) float32 {
	w := a.side.rowW
	if a.viewOf(s) != nil && w > 0 {
		w -= a.sideWidth(w) + paneGap
	}
	return w
}

// toastEditorErr surfaces an Editor Pane RPC error, prompting to update
// kerod when an outdated host does not support the method.
func (a *App) toastEditorErr(h *host, err error) {
	if err == nil {
		return
	}
	if proto.IsUnknownMethod(err) {
		a.toast(locales.HostUpdateForEditor(h.label()))
		return
	}
	a.toast(err.Error())
}

// openEditorFile asks s's kerod to open file in an Editor Pane (Preview
// when !pin, Pinned when pin), anchored to the session's Files root. The
// call waits its turn behind the host's other Editor Pane calls
// (callInOrder); a Preview's still waiting when the session opens another
// file is not made, and only the session's latest answer is shown, while
// any answer's error is said.
func (a *App) openEditorFile(s *proto.Session, file, rel string, pin bool) {
	if s == nil || file == "" {
		return
	}
	h, sid := a.hostOf(s.ID), s.ID
	_, root := a.filesRoot(s)
	params := proto.EditorParams{
		Session: sid,
		File:    file,
		Rel:     rel,
		Dir:     root,
		Ratio:   a.editorRatio(a.panesRowWidth(s)),
		Pin:     pin,
	}
	fs := &a.side.files
	if fs.opens == nil {
		fs.opens = map[string]editorOpen{}
	}
	if prev := fs.opens[sid]; prev.cancel != nil {
		prev.cancel()
	}
	fs.openGen++
	ctx, cancel := context.WithCancel(context.Background())
	open := editorOpen{gen: fs.openGen}
	if !pin {
		open.cancel = cancel
	}
	fs.opens[sid] = open
	var ns proto.Session
	a.callInOrder(ctx, h, "pane.editor", params, &ns, func(err error) {
		cancel()
		latest := fs.opens[sid].gen == open.gen
		if latest {
			delete(fs.opens, sid)
		}
		switch {
		case errors.Is(err, context.Canceled):
			return
		case err != nil:
			a.toastEditorErr(h, err)
			return
		case !latest:
			return
		}
		a.replaceSession(h, ns)
		a.prunePanes()
		if a.session(ns.ID) == nil {
			return
		}
		target := ns.Focus
		if target == "" {
			target = ns.CreatedPane
		}
		if target == "" {
			return
		}
		if a.focus == nil {
			a.focus = map[string]string{}
		}
		a.focus[ns.ID] = target
		if a.selected == ns.ID {
			a.focusPane(target)
		}
	})
}

// fetchDir asks kerod for a folder's entries, dotfiles too, marking what
// git ignores in a worktree.
func (a *App) fetchDir(h *host, dir string, ignored bool, stamp string) *dirList {
	fs := &a.side.files
	key := filesKey(h, dir)
	l := fs.dirs[key]
	if l == nil {
		l = &dirList{}
		fs.dirs[key] = l
	}
	l.busy = true
	gen, cl := fs.gen, h.cl
	go func() {
		var res proto.FSList
		err := cl.Call("fs.list", proto.FSListParams{Dir: dir, Hidden: true, Ignored: ignored}, &res)
		a.update(func() {
			l.busy, l.fetched, l.stamp, l.gen = false, time.Now(), stamp, gen
			if err != nil {
				l.err = err.Error()
				return
			}
			l.entries, l.err = res.Entries, ""
		})
	}()
	return l
}

// refreshFile reads fv's file again as its worktree changes, and every
// few seconds while an agent works, unless the user has edits of it to
// save, which it reports.
func (a *App) refreshFile(s *proto.Session, fv *editorFile) (editing bool) {
	if s == nil || fv == nil {
		return false
	}
	h := a.hostOf(fv.pane)
	stamp := ""
	if p := withGit(s, s.PaneByID(fv.pane)); p != nil {
		stamp = gitStamp(p.Git)
	}
	working := sessionWorking(s)
	editing = fv.st != nil && (fv.st.Buffer.Modified() || fv.edits.saving)
	if !fv.busy && !editing && h.cl != nil && (fv.fetched.IsZero() || fv.stamp != stamp || working && time.Since(fv.fetched) > 3*time.Second) {
		a.loadFile(h.cl, fv, stamp)
	}
	return editing
}

type fileBodyKey struct {
	st       *editor.State
	path     string
	gone     bool
	large    bool
	binary   bool
	err      string
	hostConn connState
	hostBusy string
}

// fileBody is a file's text in its editor, or what says why it shows
// none. What shows takes the pane's keyboard (bound under pid).
func (a *App) fileBody(sid, pid string) {
	// Ensure the editor buffer is created/reloaded off the render pass.
	ui.Watch(func() string {
		a.stateSt().Get()
		a.editorsSignal().Get()
		if p := a.paneOf(pid); p != nil {
			return p.File + "\x00" + p.Rel
		}
		return ""
	}, func(_, _ string) {
		if p := a.paneOf(pid); p != nil {
			a.ensureEditor(p)
			a.editorsSignal().Set(a.snapshotEditors())
		}
	})
	ui.DynamicOn(func() fileBodyKey {
		a.editorsSignal().Get()
		ep := a.editors[pid]
		if ep == nil {
			return fileBodyKey{}
		}
		fv := ep.file
		h := a.hostOf(pid)
		st := h.statusSignal().Get()
		k := fileBodyKey{
			st:     fv.st,
			path:   fv.path,
			gone:   fv.gone,
			large:  fv.large,
			binary: fv.binary,
			err:    fv.err,
		}
		if fv.st == nil && h.remote() && st.conn != connReady {
			k.hostConn = st.conn
			k.hostBusy = st.busy
		}
		return k
	}, func(k fileBodyKey) {
		ep := a.editors[pid]
		if ep == nil {
			return
		}
		fv := ep.file
		h := a.hostOf(pid)
		say := func(fn func()) {
			box := a.bindRef(pid, ui.Column().Key("msg").Style(style.Grow(1), style.MinHeight(0), style.AlignSelf(style.Stretch)).Focusable().FocusRing(false))
			a.onEditorKeys(box, "editor.save")
			box.Children(fn)
		}
		switch {
		case k.gone:
			say(func() { a.sideMessage(locales.FilesGone(), fv.rel) })
		case k.large:
			say(func() { a.sideMessage(locales.ChangesTooLarge(), "") })
		case k.binary:
			say(func() { a.sideMessage(locales.ChangesBinary(), "") })
		case k.st == nil && h.remote() && h.conn != connReady:
			// Shown as it was, until its host is back.
			say(func() { a.hostWaiting(h) })
		case k.st == nil && k.err != "":
			say(func() { a.sideMessage(locales.FilesCantReadFile(), k.err) })
		case k.st == nil:
			say(func() {
				ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner() })
			})
		default:
			applyOpts := func(pal *palette) {
				k.st.Font = editor.Font{Family: a.termFamily(), Size: max(a.set.FontSize-1, 10)}
				k.st.Theme = a.codeThemes(pal).clear
				k.st.NoScrollPastEnd = true
				k.st.SoftWrap = a.set.WrapLines
			}
			applyOpts(ui.Untrack(paletteFor))
			ed := a.bindRef(pid, editor.View(k.st).Key("text-"+k.path).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)))
			a.onEditorKeys(ed, "editor.save")
			type editorOptsKey struct {
				family string
				size   float32
				wrap   bool
				look   *look
			}
			ui.Watch(func() editorOptsKey {
				s := a.setSt().Get().Settings
				return editorOptsKey{
					family: a.termFamily(),
					size:   s.FontSize,
					wrap:   s.WrapLines,
					look:   lookFor(),
				}
			}, func(_, _ editorOptsKey) {
				applyOpts(paletteFor())
				k.st.Refresh()
			})
			ui.Watch(func() bool {
				return ed.Focused() || ed.FocusWithin()
			}, func(focused, _ bool) {
				if focused && !ep.focused {
					if cur := a.session(sid); cur != nil && a.focusOf(cur) != pid {
						a.setFocus(cur, pid)
					}
				}
				ep.focused = focused
			})
			off := k.st.Buffer.OnEdit(func(_, _ editor.Snapshot, _ []editor.Change) {
				if curPane := a.paneOf(pid); curPane != nil {
					a.pinOnEdit(curPane, ep)
				}
				a.syncState()
				a.syncSide()
			})
			ui.OnCleanup(off)
		}
	})
}

// loadFile reads an Editor Pane's file: its text into its editor, anew for
// its first, else as an edit, so that it stays scrolled where it was.
func (a *App) loadFile(cl *client.Client, fv *editorFile, stamp string) {
	fv.busy = true
	filePath := fv.path
	go func() {
		var st proto.FSStat
		var data []byte
		err := cl.Call("fs.stat", proto.FSStatParams{Path: filePath}, &st)
		if err == nil && st.Exists && !st.Dir && st.Size <= maxView {
			var r proto.FSRead
			err = cl.Call("fs.read", proto.FSReadParams{Path: filePath, Max: maxView}, &r)
			data = r.Data
		}
		a.update(func() {
			if !a.editorFileLive(fv) {
				fv.busy = false
				return
			}
			fv.busy, fv.fetched, fv.stamp = false, time.Now(), stamp
			if err != nil {
				fv.err = err.Error()
				return
			}
			fv.err = ""
			fv.gone = !st.Exists || st.Dir
			fv.large = !fv.gone && st.Size > maxView
			fv.binary = !fv.gone && !fv.large && isBinary(data)
			if fv.gone || fv.large || fv.binary {
				return
			}
			// Not over what the user typed as it came.
			if fv.st != nil && (fv.st.Buffer.Modified() || fv.edits.saving) {
				return
			}
			a.showFile(fv, data)
		})
	}()
}

// showFile puts a file as read in its Editor Pane, and with its first
// text the user's edit of it backed up as the app last quit, if any.
func (a *App) showFile(fv *editorFile, data []byte) {
	first := fv.st == nil
	fv.hash = git.Hash(data)
	showFileText(fv, string(data))
	if first {
		a.restoreEditorEdit(a.hostOf(fv.pane), fv)
	}
	// The text as loaded, edits restored and all, is no edit of the user's
	// (pinOnEdit).
	if ep := a.editors[fv.pane]; ep != nil && ep.file == fv {
		ep.version = fv.st.Buffer.Version()
	}
}

// editorPane is the app's side of an Editor Pane: its file's text, which
// it reads and saves, the host it was opened on, and whether its editor
// had the keyboard as last built.
type editorPane struct {
	file    *editorFile
	host    string
	focused bool
	// version is its text's Buffer.Version as last built, or as it loaded
	// (pinOnEdit).
	version uint64
	// renames are the paths its file had before renames kerod has yet to
	// hear of (pane.file), oldest first, and dir the pane's directory after
	// them: a state kerod sent before it heard of them still names them.
	renames []string
	dir     string
}

// shows reports whether the pane shows file: its file's path, or one the
// file had before a rename kerod has yet to hear of.
func (ep *editorPane) shows(file string) bool {
	return ep.file.path == file || slices.Contains(ep.renames, file)
}

// rename follows the pane's file, from, renamed as p now has it, edits
// and all; the file's language follows its name.
func (ep *editorPane) rename(from string, p *proto.Pane) {
	ep.renames = append(ep.renames, from)
	ep.file.path, ep.file.rel, ep.dir = p.File, p.Rel, p.Dir
	if pathBase(from) != pathBase(p.File) {
		refreshFileLanguage(ep.file)
	}
}

// renameHeard forgets from, kerod having heard of its rename.
func (ep *editorPane) renameHeard(from string) {
	if i := slices.Index(ep.renames, from); i >= 0 {
		ep.renames = slices.Delete(ep.renames, i, i+1)
	}
}

// keepRename makes p, as kerod sent it before it heard of the pane's
// renames, show the file as renamed.
func (ep *editorPane) keepRename(p *proto.Pane) {
	if p.File != ep.file.path && slices.Contains(ep.renames, p.File) {
		p.File, p.Rel, p.Dir = ep.file.path, ep.file.rel, ep.dir
	}
}

// keepRenames makes a session kerod sent show its Editor Panes' files as
// the app renamed them before kerod heard of it, as a dragged divider
// keeps its ratios (setState): kerod's state catches up as it hears.
func (a *App) keepRenames(s *proto.Session) {
	for j := range s.Panes {
		if ep := a.editors[s.Panes[j].ID]; ep != nil {
			ep.keepRename(&s.Panes[j])
		}
	}
}

// ensureEditor returns an Editor Pane's state, made anew as its file
// changes, as a Preview Editor Pane's does as another file replaces it.
func (a *App) ensureEditor(p *proto.Pane) *editorPane {
	ep := a.editors[p.ID]
	if ep != nil && !ep.shows(p.File) {
		a.dropEditor(p.ID)
		ep = nil
	}
	if ep == nil {
		ep = &editorPane{file: &editorFile{pane: p.ID, path: p.File}, host: a.hostOf(p.ID).name}
		a.editors[p.ID] = ep
	}
	if ep.file.path == p.File {
		ep.file.rel = p.Rel
	}
	return ep
}

// dropEditor lets an Editor Pane's state go. Its edits not saved stay
// backed up (keepUnsaved): closing the pane asks to save them first, but
// a pane closed without asking, or whose file another replaced, leaves them.
func (a *App) dropEditor(id string) {
	ep := a.editors[id]
	if ep == nil {
		return
	}
	delete(a.editors, id)
	if t := a.editorTarget(ep); t.dirty() {
		a.keepUnsaved(t)
	}
}

// focusedEditorPane returns the Editor Pane of s the user is in, nil while
// they are in another kind of pane.
func (a *App) focusedEditorPane(s *proto.Session) *proto.Pane {
	if s == nil {
		return nil
	}
	if p := s.PaneByID(a.focusOf(s)); p != nil && p.Editor() {
		return p
	}
	return nil
}

// focusedEditor returns the state of the Editor Pane the user is in, nil
// while they are in another kind of pane.
func (a *App) focusedEditor(s *proto.Session) *editorPane {
	if p := a.focusedEditorPane(s); p != nil {
		return a.editors[p.ID]
	}
	return nil
}

// loadedEditor returns an Editor Pane's state once its text has loaded,
// nil before: until then, as in a session not yet shown since launch, or
// while its file can't be read, what it has to save is the edit backed up
// of its file, if any (backupEditFor).
func (a *App) loadedEditor(id string) *editorPane {
	if ep := a.editors[id]; ep != nil && ep.file.st != nil {
		return ep
	}
	return nil
}

// paneUnsaved tells that a pane has edits to save: an Editor Pane's text,
// or the edit backed up of its file while no text of it has loaded.
func (a *App) paneUnsaved(id string) bool {
	if ep := a.loadedEditor(id); ep != nil {
		return a.editorTarget(ep).dirty()
	}
	_, _, ok := a.backupEditFor(a.paneOf(id))
	return ok
}

// editorFileLive reports whether fv is still an open Editor Pane's, so that
// a read of it that comes after it went is dropped.
func (a *App) editorFileLive(fv *editorFile) bool {
	ep := a.editors[fv.pane]
	return ep != nil && ep.file == fv
}

// pinPane makes a Preview Editor Pane a Pinned one.
func (a *App) pinPane(p *proto.Pane) {
	if p == nil || !p.Editor() || !p.Preview {
		return
	}
	p.Preview = false
	a.syncState()
	// In turn with the host's other Editor Pane calls: a click on another
	// file right after must not find the pane still a Preview one.
	h := a.hostOf(p.ID)
	a.callInOrder(context.Background(), h, "pane.pin", proto.PinParams{ID: p.ID}, nil, func(err error) {
		a.toastEditorErr(h, err)
	})
}

// pinOnEdit makes a Preview Editor Pane a Pinned one as the user edits it:
// as its text changes to one with edits to save. Not as it loads, edits
// restored and all, nor as a state kerod sent before it heard of the pin
// says Preview again.
func (a *App) pinOnEdit(p *proto.Pane, ep *editorPane) {
	st := ep.file.st
	if st == nil {
		return
	}
	v := st.Buffer.Version()
	edited := v != ep.version && st.Buffer.Modified()
	ep.version = v
	if edited && p.Preview {
		a.pinPane(p)
	}
}

// paneEditor is an Editor Pane: its header over its file's text, which it
// reads again as it changes.
func (a *App) paneEditor(sid, pid string, f paneFrame) {
	c := ui.Current()
	pollSig := ui.NewSignal[int64](0)
	var cancelPoll func()
	ui.Watch(func() string {
		a.stateSt().Get()
		a.editorsSignal().Get()
		pollSig.Get()
		s := a.session(sid)
		if s == nil {
			return ""
		}
		p := s.PaneByID(pid)
		if p == nil {
			return ""
		}
		stamp := ""
		if gp := withGit(s, p); gp != nil {
			stamp = gitStamp(gp.Git)
		}
		return p.File + "\x00" + stamp
	}, func(_, _ string) {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		s := a.session(sid)
		if s == nil {
			return
		}
		p := s.PaneByID(pid)
		if p == nil {
			return
		}
		ep := a.ensureEditor(p)
		a.refreshFile(s, ep.file)
		a.editorsSignal().Set(a.snapshotEditors())
		if sessionWorking(s) {
			cancelPoll = c.After(3*time.Second, func() { pollSig.Set(time.Now().UnixNano()) })
		}
	})
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	a.editorHeader(sid, pid, f)
	ui.Column().Key("body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		a.fileBody(sid, pid)
	})
}

// editorHeader is an Editor Pane's header, as a terminal's is: its file's
// icon and name, italic while the pane is a Preview one, which a double
// click pins, and its folder; then the file's buttons by the pane's.
func (a *App) editorHeader(sid, pid string, f paneFrame) {
	nameFn := func() string {
		a.stateSt().Get()
		p := a.paneOf(pid)
		if p == nil {
			return ""
		}
		_, name := path.Split(p.Rel)
		if name == "" {
			name = p.PaneName()
		}
		return name
	}
	dirFn := func() string {
		a.stateSt().Get()
		p := a.paneOf(pid)
		if p == nil {
			return ""
		}
		dir, _ := path.Split(p.Rel)
		return strings.TrimSuffix(dir, "/")
	}
	a.paneTop(sid, pid, f, headerParts{
		// Never the session's rename, which a terminal's title takes.
		doubleClick: func() { a.pinPane(a.paneOf(pid)) },
		title: func() {
			fileIconImageFunc(nameFn, false, nil)
			paneTitle(nameFn, f).Style(style.MinWidth(0), style.Italic(func() bool {
				a.stateSt().Get()
				p := a.paneOf(pid)
				return p != nil && p.Preview
			}))
			// Alone in its session the pane has no close button to say it.
			if !f.multi {
				ui.Show(func() bool {
					a.stateSt().Get()
					a.editorsSignal().Get()
					return a.paneUnsaved(pid)
				}, func() {
					unsavedDot().Label(locales.ViewerUnsaved()).Tooltip(locales.ViewerUnsaved())
				})
			}
			ui.Show(func() bool { return dirFn() != "" }, func() {
				paneDir(dirFn).Tooltip(func() string {
					a.stateSt().Get()
					if p := a.paneOf(pid); p != nil {
						return p.File
					}
					return ""
				})
			})
		},
		tools: func(show func() bool) {
			showTools := func() bool { return show() || !f.multi }
			op := ui.AnimateTo(func() float32 { return b2f(showTools()) }, ui.Animation{Duration: 120 * time.Millisecond})
			ui.Row().Key("file-actions").Style(style.Align(style.Center), style.Opacity(op.Get)).Children(func() {
				ui.Show(func() bool { return showTools() || op.Get() > 0 }, func() {
					a.wrapButton()
					ui.Show(func() bool {
						a.stateSt().Get()
						a.editorsSignal().Get()
						if a.hostOf(pid).remote() {
							return false
						}
						ep := a.editors[pid]
						return ep == nil || !ep.file.gone
					}, func() {
						iconButton("open", openFileIcon, locales.ChangesOpenFile(), func() {
							if ep := a.editors[pid]; ep != nil {
								openPath(ep.file.path)
							}
						})
					})
				})
			})
		},
	})
}

// refreshFileLanguage updates fv's syntax language from its current filename.
func refreshFileLanguage(fv *editorFile) {
	if fv == nil || fv.st == nil || fv.st.Buffer == nil {
		return
	}
	name := pathBase(fv.path)
	if name == "" {
		name = pathBase(fv.rel)
	}
	fv.st.Buffer.SetLanguage(editor.LanguageFor(name))
}

// showFileText puts a file's text in its Editor Pane's editor, as saved.
func showFileText(fv *editorFile, text string) {
	if fv.st == nil {
		fv.st = &editor.State{Buffer: editor.NewBuffer(text)}
		refreshFileLanguage(fv)
		return
	}
	replaceText(fv.st.Buffer, text)
	fv.st.Buffer.MarkSaved()
}

// isBinary tells a file that isn't text, as git does: a NUL in its first
// 8000 bytes.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}
