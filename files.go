package main

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"time"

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
// all. A click on a file opens it in the viewer, as text the user edits
// (edits.go), which follows the file as it changes.

// filesState is the Files tab's.
type filesState struct {
	// dirs are the folders listed, open the folders unfolded, by host and
	// path (filesKey); places the trees' places, by host and root.
	dirs   map[string]*dirList
	open   map[string]bool
	places map[string]*ui.ListState
	// gen counts the times the tab came to show, each of which lists its
	// folders anew; shown tells it shows this frame, and showed that it
	// did the frame before.
	gen           int
	shown, showed bool
	// edit is the name the user types in the tree (files_ops.go).
	edit *nameEdit
	// openGen guards async pane.editor responses so stale clicks do not
	// overwrite newer focus/state; skipClick swallows the release click
	// immediately following a double-click press on the same file row.
	openGen   uint64
	skipClick string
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

// fileView is a file the viewer shows, as its text, or an Editor Pane
// does (editor).
type fileView struct {
	pane  string // a pane of the host it is on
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
	editor              bool
	stamp               string
	fetched             time.Time
}

// editKind is what fv's edits are kept as (editTarget, unsavedKey).
func (fv *fileView) editKind() string {
	if fv.editor {
		return editorFiles
	}
	return sideFiles
}

// maxView bounds the files the viewer shows as text.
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
func (a *App) filesSide(c *ui.Context, pal *palette, s *proto.Session) {
	fs := &a.side.files
	if !fs.showed {
		fs.gen++
		fs.skipClick = ""
	}
	fs.shown, fs.showed = true, true
	p, root := a.filesRoot(s)
	if root == "" {
		a.sideMessage(c, pal, locales.FilesNoFolder(), "")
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
	if working {
		c.After(5 * time.Second)
	}
	asking := 0
	for _, l := range fs.dirs {
		if l.busy {
			asking++
		}
	}
	// The folders shown, listed again as the worktree's status changes,
	// as the tab shows anew, and every few seconds while an agent works,
	// a few at a time.
	list := func(dir string) *dirList {
		l := fs.dirs[filesKey(h, dir)]
		stale := l == nil || !l.busy && (l.stamp != stamp || l.gen != fs.gen || working && time.Since(l.fetched) > 5*time.Second)
		if stale && asking < 4 && h.cl != nil {
			asking++
			l = a.fetchDir(h, dir, p.Git != nil, stamp)
		}
		return l
	}
	var items []fileItem
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		l := list(dir)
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

	ui.Row(c.Key("root")).Height(28).Shrink(0).Padding(0, 10, 6, 16).Gap(0).AlignItems(ui.Center).Children(func() {
		ui.Text(c, h.shortDir(root)).FontSize(12.5).TextColor(pal.textFaint).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).Tooltip(root)
		iconButton(c, "new-file", newFileIcon, locales.FilesNewFile(), pal, func() { a.startCreate(s, p.ID, root, "", false) })
		iconButton(c, "new-folder", newFolderIcon, locales.FilesNewFolder(), pal, func() { a.startCreate(s, p.ID, root, "", true) })
		iconButton(c, "fold-folders", collapseIcon, locales.FilesCollapseFolders(), pal, func() {
			prefix := filesKey(h, root)
			for k := range fs.open {
				if strings.HasPrefix(k, prefix) {
					delete(fs.open, k)
				}
			}
		})
	})
	if l := fs.dirs[filesKey(h, root)]; l == nil || l.entries == nil {
		switch {
		case l != nil && l.err != "" && !l.busy:
			a.sideMessage(c, pal, locales.FilesCantReadFolder(), l.err)
		case h.cl != nil:
			ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c) })
		}
		return
	}

	if fs.places == nil {
		fs.places = map[string]*ui.ListState{}
	}
	ls := fs.places[filesKey(h, root)]
	if ls == nil {
		ls = &ui.ListState{}
		fs.places[filesKey(h, root)] = ls
	}
	if fs.skipClick != "" && !slices.ContainsFunc(items, func(it fileItem) bool { return !it.Dir && it.path == fs.skipClick }) {
		fs.skipClick = ""
	}
	ls.Key = func(i int) any { return treeKey{items[i].rel, items[i].Dir} }
	shown := a.focusedEditorFile(s)
	sid, pid := s.ID, p.ID
	tree := ui.List(c.Key("files"), ls, len(items), func(i int) {
		it := items[i]
		switch {
		case it.edit:
			a.nameRow(c, pal, it)
		case it.err != "":
			ui.Text(c, it.err).FontSize(12).TextColor(pal.textFaint).SingleLine().Ellipsis("…").Padding(4, 8, 4, 6+12*float32(it.depth)+28).Tooltip(it.err)
		case it.Dir:
			key := filesKey(h, it.path)
			row := a.treeFolder(c, pal, it.Name, it.rel, it.depth, it.open, it.Ignored, func() {
				if it.open {
					delete(fs.open, key)
				} else {
					fs.open[key] = true
				}
			})
			row.ContextMenu(func(m *ui.Menu) { a.entryMenu(m, s, pid, it) })
			row.Drag(fileDrag{host: h.name, path: it.path})
			a.dropTarget(row, pal, pid, it.path)
		default:
			row := a.treeEntry(c, pal, it, shown != "" && h.samePath(it.path, shown), func(pin bool) {
				if s := a.session(sid); s != nil {
					a.openEditorFile(s, it.path, it.rel, pin)
				}
			})
			row.ContextMenu(func(m *ui.Menu) { a.entryMenu(m, s, pid, it) })
			row.Drag(fileDrag{host: h.name, path: it.path})
			a.dropTarget(row, pal, pid, it.parent)
		}
	}).Grow(1).MinHeight(0).Padding(0, 10, 16, 10)
	// Dropped below the rows, files go into the root.
	a.dropTarget(tree, pal, pid, root)
}

// dropTarget makes an element of the Files tab take files dropped from
// the file manager, which go into dir (dropInto), showing it would while
// they are over it.
func (a *App) dropTarget(e ui.Element, pal *palette, pane, dir string) {
	if a.confirm != nil && a.confirm.open {
		return
	}
	if files := e.DroppedFiles(); len(files) > 0 {
		files = slices.Clone(files)
		a.defer_(func() { a.dropInto(pane, dir, files) })
	}
	if e.FileDragOver() {
		e.Background(pal.accent.Alpha(0.12))
	}
}

// treeEntry is a file of the Files tab's tree, which a single click opens
// as a Preview Editor Pane and a double click opens or pins as a Pinned
// Editor Pane; faded, it is one git ignores.
func (a *App) treeEntry(c *ui.Context, pal *palette, it fileItem, current bool, open func(pin bool)) ui.Element {
	row := treeRow(c, pal, it.depth, current).Tooltip(it.rel)
	if it.Ignored {
		row.Opacity(0.55)
	}
	fs := &a.side.files
	if row.DoubleClicked() {
		if row.Pressed() {
			fs.skipClick = it.path
		}
		open(true)
	} else if row.Clicked() {
		if fs.skipClick == it.path {
			fs.skipClick = ""
		} else {
			open(false)
		}
	} else if !row.Pressed() && fs.skipClick == it.path {
		fs.skipClick = ""
	}
	row.Children(func() {
		ui.Box(c).Size(9, 9).Shrink(0)
		fileIconImage(c, pal, it.Name, false, false)
		ui.Text(c, it.Name).FontSize(12.5).TextColor(pal.text).SingleLine().Ellipsis("…").MinWidth(0)
	})
	return row
}

// editorRatio is the initial root-right share for a new Editor Pane in a
// row of width w: half when too narrow for panes and editor side by side,
// else defaultSide of w clamped to [proto.MinRatio, proto.MaxRatio].
func editorRatio(w float32) float64 {
	if w < minPanes+minSide+paneGap {
		return 0.5
	}
	r := float64(defaultSide) / float64(w)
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

// isUnknownMethod reports whether err is kerod refusing an RPC method it
// does not implement yet (e.g., an outdated remote kerod).
func isUnknownMethod(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unknown method")
}

// toastEditorErr surfaces an Editor Pane RPC error, prompting to update
// kerod when an outdated host does not support the method.
func (a *App) toastEditorErr(h *host, err error) {
	if err == nil {
		return
	}
	if isUnknownMethod(err) {
		a.toast(locales.HostUpdateForEditor(h.label()))
		return
	}
	a.toast(err.Error())
}

// openEditorFile asks s's kerod to open file in an Editor Pane (Preview
// when !pin, Pinned when pin), anchored to the session's Files root.
func (a *App) openEditorFile(s *proto.Session, file, rel string, pin bool) {
	if s == nil || file == "" {
		return
	}
	h := a.hostOf(s.ID)
	cl := h.cl
	if cl == nil {
		a.toast(locales.HostNotConnected(h.label()))
		return
	}
	_, root := a.filesRoot(s)
	a.side.files.openGen++
	gen := a.side.files.openGen
	params := proto.EditorParams{
		Session: s.ID,
		File:    file,
		Rel:     rel,
		Dir:     root,
		Ratio:   editorRatio(a.panesRowWidth(s)),
		Pin:     pin,
	}
	go func() {
		var ns proto.Session
		err := cl.Call("pane.editor", params, &ns)
		a.update(func() {
			if gen != a.side.files.openGen {
				return
			}
			if err != nil {
				a.toastEditorErr(h, err)
				return
			}
			a.replaceSession(h, ns)
			a.prunePanes()
			if cur := a.session(ns.ID); cur != nil {
				if a.focus == nil {
					a.focus = map[string]string{}
				}
				target := ns.Focus
				if target == "" {
					target = ns.CreatedPane
				}
				if target != "" {
					a.focus[ns.ID] = target
					if a.selected == ns.ID {
						a.focusPane(target)
					}
				}
			}
		})
	}()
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

// fileViewer is the viewer of a file of Files: its text, which it reads
// again as the worktree changes, and every few seconds while an agent
// works, while the user has no edits of it to save.
func (a *App) fileViewer(c *ui.Context, pal *palette, s *proto.Session, fv *fileView) {
	editing := a.refreshFile(c, s, fv)
	h := a.hostOf(fv.pane)
	dir, name := path.Split(fv.rel)
	a.viewerHeader(c, pal, s, fileIcon, name, editing, func() {
		if dir = strings.TrimSuffix(dir, "/"); dir != "" {
			paneDir(c, pal, dir).Tooltip(fv.path)
		}
	}, func() {
		a.wrapButton(c, pal)
		if !h.remote() && !fv.gone {
			full := fv.path
			iconButton(c, "open", openFileIcon, locales.ChangesOpenFile(), pal, func() { openPath(full) })
		}
	})
	a.fileBody(c, pal, fv, a.codeThemes(c, pal).card, nil)
}

// refreshFile reads fv's file again as its worktree changes, and every
// few seconds while an agent works, unless the user has edits of it to
// save, which it reports.
func (a *App) refreshFile(c *ui.Context, s *proto.Session, fv *fileView) (editing bool) {
	h := a.hostOf(fv.pane)
	stamp := ""
	if p := withGit(s, s.PaneByID(fv.pane)); p != nil {
		stamp = gitStamp(p.Git)
	}
	working := sessionWorking(s)
	if working {
		c.After(3 * time.Second)
	}
	editing = fv.st != nil && (fv.st.Buffer.Modified() || fv.edits.saving)
	if !fv.busy && !editing && h.cl != nil && (fv.fetched.IsZero() || fv.stamp != stamp || working && time.Since(fv.fetched) > 3*time.Second) {
		a.loadFile(h.cl, fv, stamp)
	}
	return editing
}

// fileBody is a file's text in its editor, or what says why it shows
// none. With ref, an Editor Pane's handle, what shows takes the pane's
// keyboard: the editor, or the column around what it says.
func (a *App) fileBody(c *ui.Context, pal *palette, fv *fileView, theme *editor.Theme, ref *ui.Handle) {
	h := a.hostOf(fv.pane)
	say := func(fn func()) {
		box := ui.Column(c.Key("msg")).Grow(1).MinHeight(0).AlignSelf(ui.Stretch)
		if ref != nil {
			box.Focusable().FocusRing(false).Bind(ref)
		}
		box.Children(fn)
	}
	switch {
	case fv.gone:
		say(func() { a.sideMessage(c, pal, locales.FilesGone(), fv.rel) })
	case fv.large:
		say(func() { a.sideMessage(c, pal, locales.ChangesTooLarge(), "") })
	case fv.binary:
		say(func() { a.sideMessage(c, pal, locales.ChangesBinary(), "") })
	case fv.st == nil && h.remote() && h.conn != connReady:
		// Shown as it was, until its host is back.
		say(func() { a.hostWaiting(c, pal, h) })
	case fv.st == nil && fv.err != "":
		say(func() { a.sideMessage(c, pal, locales.FilesCantReadFile(), fv.err) })
	case fv.st == nil:
		say(func() { ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c) }) })
	default:
		fv.st.Font = ui.Font{Family: a.termFamily(), Size: max(a.set.FontSize-1, 10)}
		fv.st.Theme = theme
		fv.st.NoScrollPastEnd = true
		fv.st.SoftWrap = a.set.WrapLines
		ed := editor.View(c.Key("text-"+fv.path), fv.st).Grow(1).FillWidth().MinHeight(0)
		if ref != nil {
			ed.Bind(ref)
		}
	}
}

// loadFile reads a file of the viewer: its text into its editor, anew for
// its first, else as an edit, so that it stays scrolled where it was.
func (a *App) loadFile(cl *client.Client, fv *fileView, stamp string) {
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
			if !a.fileViewLive(fv) {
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

// showFile puts a file as read in its viewer, and with its first text the
// user's edit of it backed up as the app last quit, if any.
func (a *App) showFile(fv *fileView, data []byte) {
	first := fv.st == nil
	fv.hash = git.Hash(data)
	showFileText(fv, string(data))
	if first {
		a.restoreEdit(fv.editKind(), a.hostOf(fv.pane), "", fv.path, fv.st.Buffer, &fv.hash)
	}
}

// editorPane is the app's side of an Editor Pane: its file's text, which
// it reads and saves as the viewer does its file, the host it was opened
// on, whether its editor had the keyboard as last built, and prevPath
// while an optimistic rename awaits pane.file confirmation from kerod.
type editorPane struct {
	file     *fileView
	host     string
	focused  bool
	prevPath string
}

// ensureEditor returns an Editor Pane's state, made anew as its file
// changes, as a Preview Editor Pane's does as another file replaces it.
func (a *App) ensureEditor(p *proto.Pane) *editorPane {
	ep := a.editors[p.ID]
	if ep != nil && ep.file.path != p.File && (ep.prevPath == "" || ep.prevPath != p.File) {
		a.dropEditor(p.ID)
		ep = nil
	}
	if ep == nil {
		ep = &editorPane{file: &fileView{pane: p.ID, path: p.File, editor: true}, host: a.hostOf(p.ID).name}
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

// focusedEditorFile returns the file path shown by the session's focused
// Editor Pane, or "" when no Editor Pane has focus.
func (a *App) focusedEditorFile(s *proto.Session) string {
	if s == nil {
		return ""
	}
	if p := s.PaneByID(a.focusOf(s)); p != nil && p.Editor() {
		return p.File
	}
	return ""
}

// focusedEditor returns the state of the Editor Pane the user is in, nil
// while they are in another kind of pane.
func (a *App) focusedEditor(s *proto.Session) *editorPane {
	if s == nil {
		return nil
	}
	if p := s.PaneByID(a.focusOf(s)); p != nil && p.Editor() {
		return a.editors[p.ID]
	}
	return nil
}

// paneUnsaved tells that a pane has edits to save: an Editor Pane's text.
func (a *App) paneUnsaved(id string) bool {
	ep := a.editors[id]
	return ep != nil && ep.file.st != nil && ep.file.st.Buffer.Modified()
}

// fileViewLive reports whether fv is still an Editor Pane's or the
// viewer's, so that a read of it that comes after it went is dropped.
func (a *App) fileViewLive(fv *fileView) bool {
	if ep := a.editors[fv.pane]; ep != nil && ep.file == fv {
		return true
	}
	for _, v := range a.side.views {
		if v.file == fv {
			return true
		}
	}
	return false
}

// pinPane makes a Preview Editor Pane a Pinned one.
func (a *App) pinPane(p *proto.Pane) {
	if p == nil || !p.Editor() || !p.Preview {
		return
	}
	p.Preview = false
	h := a.hostOf(p.ID)
	a.call(p.ID, "pane.pin", proto.PinParams{ID: p.ID}, func(err error) {
		a.toastEditorErr(h, err)
	})
}

// maybePinModified promotes a Preview Editor Pane to Pinned as soon as its
// buffer has unsaved edits.
func (a *App) maybePinModified(p *proto.Pane, ep *editorPane) bool {
	if p == nil || !p.Editor() || !p.Preview || ep == nil || ep.file.st == nil || !ep.file.st.Buffer.Modified() {
		return false
	}
	a.pinPane(p)
	return true
}

// paneEditor is an Editor Pane: its header over its file's text, which it
// reads again as the viewer does; it reports whether the pane is being
// dragged by its title.
func (a *App) paneEditor(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, f paneFrame) (dragging bool) {
	ep := a.ensureEditor(p)
	a.refreshFile(c, s, ep.file)
	if a.maybePinModified(p, ep) {
		c.Invalidate()
	}
	dragging = a.editorHeader(c, pal, s, p, ep.file, f)
	ref := a.paneRef(p.ID)
	ui.Column(c.Key("body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		a.fileBody(c, pal, ep.file, a.codeThemes(c, pal).clear, ref)
	})
	if a.maybePinModified(p, ep) {
		c.Invalidate()
	}
	a.onEditorKeys(c, ref, "editor.save")
	// The keyboard came to the pane, from a click or the app: it is the
	// one the user is in.
	focused := ref.Focused(c) || ref.FocusWithin(c)
	if focused && !ep.focused && a.focusOf(s) != p.ID {
		a.setFocus(s, p.ID)
	}
	ep.focused = focused
	return dragging
}

// editorHeader is an Editor Pane's header, as a terminal's is: its file's
// icon and name, italic while the pane is a Preview one, which a double
// click pins, and its folder; then the file's buttons by the pane's.
func (a *App) editorHeader(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, fv *fileView, f paneFrame) (dragging bool) {
	dir, name := path.Split(p.Rel)
	if name == "" {
		name = p.PaneName()
	}
	dir = strings.TrimSuffix(dir, "/")
	return a.paneTop(c, pal, s, p, f, headerParts{
		// Never the session's rename, which a terminal's title takes.
		doubleClick: func() { a.pinPane(p) },
		title: func(dragging bool) {
			fileIconImage(c, pal, name, false, false)
			title := paneTitle(c, pal, name, f, dragging).MinWidth(0)
			if p.Preview {
				title.Italic()
			}
			// Alone in its session the pane has no close button to say it.
			if !f.multi && a.paneUnsaved(p.ID) {
				unsavedDot(c, pal).Description(locales.ViewerUnsaved())
			}
			if dir != "" {
				paneDir(c, pal, dir).Tooltip(p.File)
			}
		},
		tools: func(show bool) {
			show = show || !f.multi
			fileActions := ui.Row(c.Key("file-actions")).AlignItems(ui.Center)
			fileActions.Opacity(fileActions.Animate("shown", b2f(show), 120*time.Millisecond)).Children(func() {
				if !show {
					return
				}
				a.wrapButton(c, pal)
				if !a.hostOf(p.ID).remote() && !fv.gone {
					full := fv.path
					iconButton(c, "open", openFileIcon, locales.ChangesOpenFile(), pal, func() { openPath(full) })
				}
			})
		},
	})
}

// refreshFileLanguage updates fv's syntax language from its current filename.
func refreshFileLanguage(fv *fileView) {
	if fv == nil || fv.st == nil || fv.st.Buffer == nil {
		return
	}
	name := pathBase(fv.path)
	if name == "" {
		name = pathBase(fv.rel)
	}
	fv.st.Buffer.SetLanguage(editor.LanguageFor(name))
}

// showFileText puts a file's text in its viewer's editor, as saved.
func showFileText(fv *fileView, text string) {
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
