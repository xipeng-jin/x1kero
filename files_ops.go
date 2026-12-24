package main

import (
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// The Files tab makes files and folders, renames and deletes them, as
// VS Code's explorer does: New File and New Folder, in its header for the
// root and in a row's menu for its folder, put a field for the name in
// the tree, where the entry will be, which Return makes, as does leaving
// it, and Escape leaves; a name with slashes makes the folders in it.
// Rename puts the field in the entry's place. Delete asks first, and moves
// a file of this machine to the trash, but deletes a remote host's for
// good, as kerod has no trash there to move it to.

// nameEdit is the name the user types in the tree: of a file or a folder
// to make in dir, or for an entry to rename.
type nameEdit struct {
	op      string // editNewFile, editNewFolder or editRename
	session string
	pane    string // a pane of the host
	host    string // its name
	dir     string // the folder it is in, on the host
	rel     string // that folder's, in the root
	path    string // the entry renamed, and its rel
	oldRel  string
	dirEnt  bool // the entry renamed is a folder
	name    string
	frames  int
}

const (
	editNewFile   = "file"
	editNewFolder = "folder"
	editRename    = "rename"
)

// startCreate puts the field for a new file's name, or a new folder's, at
// the top of a folder, which it unfolds.
func (a *App) startCreate(s *proto.Session, pane, dir, rel string, folder bool) {
	h := a.hostOf(pane)
	op := editNewFile
	if folder {
		op = editNewFolder
	}
	a.side.files.edit = &nameEdit{op: op, session: s.ID, pane: pane, host: h.name, dir: dir, rel: rel}
	a.side.files.open[filesKey(h, dir)] = true
}

// startRenameEntry puts the field for an entry's new name in its place.
func (a *App) startRenameEntry(s *proto.Session, pane string, it fileItem) {
	a.side.files.edit = &nameEdit{op: editRename, session: s.ID, pane: pane, host: a.hostOf(pane).name, dir: it.parent, rel: it.parentRel,
		path: it.path, oldRel: it.rel, dirEnt: it.Dir, name: it.Name}
}

// nameRow is the field the user types a name in, in the tree.
func (a *App) nameRow(c *ui.Context, pal *palette, it fileItem) {
	fs := &a.side.files
	e := fs.edit
	row := treeRow(c, pal, it.depth, true)
	row.Children(func() {
		ui.Box(c).Size(9, 9).Shrink(0)
		// The icon of the name as typed.
		fileIconImage(c, pal, strings.TrimSpace(e.name), e.op == editNewFolder || e.op == editRename && e.dirEnt, false)
		in := ui.TextInputBase(c.Key("name"), &e.name).Grow(1).MinWidth(0).FontSize(12.5).AutoFocus().Label(it.Name)
		switch {
		case in.Shortcut(0, ui.KeyEscape):
			fs.edit = nil
		case in.Submitted():
			a.commitName()
		case !in.Focused() && !in.Pressed() && in.Valid():
			// Leaving it makes the entry, once it took the focus.
			if e.frames < 3 {
				e.frames++
				c.Invalidate()
			} else {
				a.commitName()
			}
		}
	})
}

// commitName makes the file or folder named, or renames the entry.
func (a *App) commitName() {
	fs := &a.side.files
	e := fs.edit
	fs.edit = nil
	if e == nil {
		return
	}
	name := strings.TrimSpace(e.name)
	if name == "" || e.op == editRename && name == path.Base(e.oldRel) {
		return
	}
	// A new entry's name may name folders too; a renamed one's not.
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' })
	bad := len(parts) == 0 || e.op == editRename && len(parts) > 1
	for _, p := range parts {
		bad = bad || p == "." || p == ".."
	}
	if bad {
		a.toast(locales.FilesBadName(name))
		return
	}
	h := a.hostOf(e.pane)
	cl := h.cl
	if cl == nil {
		return
	}
	to := e.dir
	for _, p := range parts {
		to = h.joinPath(to, p)
	}
	rel := path.Join(append([]string{e.rel}, parts...)...)
	go func() {
		var err error
		if e.op == editRename {
			err = cl.Call("fs.rename", proto.FSRenameParams{From: e.path, To: to}, nil)
		} else {
			err = cl.Call("fs.create", proto.FSCreateParams{Path: to, Dir: e.op == editNewFolder}, nil)
		}
		a.update(func() {
			if err != nil {
				msg := locales.FilesCreateFailed(name, err.Error())
				if e.op == editRename {
					msg = locales.FilesRenameFailed(path.Base(e.oldRel), err.Error())
				}
				a.toast(msg)
				return
			}
			fs.gen++ // the folders list anew
			switch e.op {
			case editRename:
				a.renamed(h, e.path, to, e.oldRel, rel)
			case editNewFolder:
				fs.open[filesKey(h, to)] = true
			default:
				// A new file opens directly as a Pinned Editor Pane.
				if s := a.session(e.session); s != nil {
					a.openEditorFile(s, to, rel, true)
				}
			}
		})
	}()
}

// renamed follows an entry of a host renamed, from to to: open Editor
// Panes (both locally and in kerod via pane.file), legacy viewers, edits
// and syntax language, and its folders unfolded.
func (a *App) renamed(h *host, from, to, fromRel, toRel string) {
	rewriteRel := func(rel string) (string, bool) {
		switch {
		case fromRel == "":
			return rel, false
		case rel == fromRel:
			return toRel, true
		case strings.HasPrefix(rel, fromRel+"/"):
			return toRel + rel[len(fromRel):], true
		}
		return rel, false
	}
	type pendingRename struct {
		ep   *editorPane
		prev string
	}
	var pending []pendingRename
	for i := range a.st.Sessions {
		if a.hostOf(a.st.Sessions[i].ID) != h {
			continue
		}
		for j := range a.st.Sessions[i].Panes {
			p := &a.st.Sessions[i].Panes[j]
			if !p.Editor() {
				continue
			}
			newFile, ok := h.rewritePath(p.File, from, to)
			if !ok {
				continue
			}
			oldFile := p.File
			if newDir, ok := h.rewritePath(p.Dir, from, to); ok {
				p.Dir = newDir
			}
			p.File = newFile
			if rel := h.relPath(p.Dir, p.File); rel != "" {
				p.Rel = rel
			} else if rel, ok := rewriteRel(p.Rel); ok && toRel != "" && h.samePath(pathBase(rel), pathBase(p.File)) {
				p.Rel = rel
			} else {
				p.Rel = ""
			}
			if ep := a.editors[p.ID]; ep != nil {
				if ep.prevPath == "" {
					ep.prevPath = oldFile
				}
				pending = append(pending, pendingRename{ep: ep, prev: ep.prevPath})
				ep.file.path = p.File
				ep.file.rel = p.Rel
				refreshFileLanguage(ep.file)
			}
		}
	}
	if h.cl != nil {
		a.callOn(h, "pane.file", proto.FileRenameParams{
			From:    from,
			To:      to,
			FromRel: fromRel,
			ToRel:   toRel,
		}, func(err error) {
			for _, pr := range pending {
				if pr.ep.prevPath == pr.prev {
					pr.ep.prevPath = ""
				}
			}
			if err != nil && !isUnknownMethod(err) {
				a.toast(err.Error())
			}
		})
	} else {
		for _, pr := range pending {
			if pr.ep.prevPath == pr.prev {
				pr.ep.prevPath = ""
			}
		}
	}
	for _, v := range a.side.views {
		fv := v.file
		if fv == nil || a.hostOf(fv.pane) != h {
			continue
		}
		if p, ok := h.rewritePath(fv.path, from, to); ok {
			fv.path = p
			if rel, ok := rewriteRel(fv.rel); ok {
				fv.rel = rel
			}
			refreshFileLanguage(fv)
		}
	}
	fs := &a.side.files
	prefix := filesKey(h, "")
	for k := range fs.open {
		if strings.HasPrefix(k, prefix) {
			if p, ok := h.rewritePath(strings.TrimPrefix(k, prefix), from, to); ok {
				delete(fs.open, k)
				fs.open[filesKey(h, p)] = true
			}
		}
	}
}

// deleted invalidates cached file reads for open Editor Panes and legacy
// viewers showing deletedPath (or a file inside it) on h: unmodified ones
// reload and show "The file is gone", while dirty buffers keep their edits.
func (a *App) deleted(h *host, deletedPath string) {
	for _, v := range a.side.views {
		if fv := v.file; fv != nil && a.hostOf(fv.pane) == h && h.withinPath(fv.path, deletedPath) {
			fv.fetched = time.Time{}
		}
	}
	for _, ep := range a.editors {
		if ep != nil && ep.file != nil && ep.host == h.name && h.withinPath(ep.file.path, deletedPath) {
			ep.file.fetched = time.Time{}
		}
	}
}

// askDelete asks to delete a file or folder: to the trash for one of this
// machine, for good for a remote host's.
func (a *App) askDelete(pane string, it fileItem) {
	h := a.hostOf(pane)
	title := locales.FilesDeleteFileTitle(it.Name)
	if it.Dir {
		title = locales.FilesDeleteFolderTitle(it.Name)
	}
	detail, action := locales.FilesDeleteTrashDetail(), locales.FilesMoveToTrash()
	if runtime.GOOS == "windows" {
		detail, action = locales.FilesDeleteRecycleDetail(), locales.FilesMoveToRecycleBin()
	}
	if h.remote() {
		detail, action = locales.FilesDeleteForGoodDetail(), locales.FilesDelete()
	}
	a.confirm = &confirmation{
		open:    true,
		title:   title,
		detail:  detail,
		action:  action,
		destroy: true,
		run:     func() { a.deleteEntry(h, it) },
	}
}

// deleteEntry deletes a file or folder, as askDelete says.
func (a *App) deleteEntry(h *host, it fileItem) {
	cl := h.cl
	if cl == nil && h.remote() {
		return
	}
	go func() {
		var err error
		if h.remote() {
			err = cl.Call("fs.delete", proto.FSDeleteParams{Path: it.path}, nil)
		} else {
			err = mygo.Shell.TrashItem(it.path)
		}
		a.update(func() {
			if err != nil {
				a.toast(locales.FilesDeleteFailed(it.Name, err.Error()))
				return
			}
			a.side.files.gen++
			a.deleted(h, it.path)
		})
	}()
}

// entryMenu is a row's menu: opening it in the app the system opens it
// with and showing it in the file manager, for one of this machine,
// copying its path, sending that path to the agent in the pane, a new
// file or folder in its folder, the folder's own for a folder, and the
// row's rename and delete.
func (a *App) entryMenu(m *ui.Menu, s *proto.Session, pane string, it fileItem) {
	h := a.hostOf(pane)
	if !h.remote() {
		if m.Item(locales.FilesOpenDefault()).Chosen() {
			openPath(it.path)
		}
		if m.Item(locales.FilesRevealIn(fileManager())).Chosen() {
			revealPath(it.path)
		}
		m.Separator()
	}
	if m.Item(locales.FilesCopyPath()).Chosen() {
		a.copyText = it.path
	}
	if m.Item(locales.FilesCopyRelPath()).Chosen() {
		a.copyText = it.rel
	}
	m.Separator()
	if m.Item(locales.FilesSendToAgent()).Chosen() {
		a.insertPath(s.ID, pane, fileDrag{host: h.name, path: it.path})
	}
	dir, rel := it.parent, it.parentRel
	if it.Dir {
		dir, rel = it.path, it.rel
	}
	if m.Item(locales.FilesNewFile()).Chosen() {
		a.startCreate(s, pane, dir, rel, false)
	}
	if m.Item(locales.FilesNewFolder()).Chosen() {
		a.startCreate(s, pane, dir, rel, true)
	}
	m.Separator()
	if m.Item(locales.FilesRename()).Chosen() {
		a.startRenameEntry(s, pane, it)
	}
	if m.Item(locales.FilesDeleteItem()).Chosen() {
		a.askDelete(pane, it)
	}
}
