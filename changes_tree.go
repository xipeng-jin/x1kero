package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"
	"kero/locales"
)

// The Changes tab's tree is the files changed, in their folders: a click
// on a file opens the viewer on their diffs, scrolled to it, one on a
// folder folds it, and while the viewer shows them the file whose diff is
// at the top shows as the one there, the tree scrolling along to it. It
// lists them in the diffs' order, the worktree's paths', so that it reads
// down as they do. Dragged onto a pane, a row types its path there, as a
// row of the Files tab does.

// treeNode is a folder of the tree, or a file: a folder with a folder
// alone in it is one, named "internal/auth", as GitHub shows them.
type treeNode struct {
	name string
	path string // the folder's, or the file's
	file int    // the file's index in the list, -1 for a folder
	kids []*treeNode
}

// treeItem is a row of the tree as it shows, its folders' folds as the
// user left them.
type treeItem struct {
	*treeNode
	depth int
	open  bool
	git   proto.GitFile
}

// fileTree makes the tree of a list's files, in their order.
func fileTree(files []proto.GitFile) []*treeNode {
	root := &treeNode{file: -1}
	dirs := map[string]*treeNode{}
	for i, f := range files {
		parent := root
		parts := strings.Split(f.Path, "/")
		for j, name := range parts[:len(parts)-1] {
			p := strings.Join(parts[:j+1], "/")
			d := dirs[p]
			if d == nil {
				d = &treeNode{name: name, path: p, file: -1}
				dirs[p] = d
				parent.kids = append(parent.kids, d)
			}
			parent = d
		}
		parent.kids = append(parent.kids, &treeNode{name: parts[len(parts)-1], path: f.Path, file: i})
	}
	var squash func(n *treeNode)
	squash = func(n *treeNode) {
		for _, k := range n.kids {
			for k.file < 0 && len(k.kids) == 1 && k.kids[0].file < 0 {
				only := k.kids[0]
				k.name, k.path, k.kids = k.name+"/"+only.name, only.path, only.kids
			}
			squash(k)
		}
	}
	squash(root)
	return root.kids
}

// treeItems are the rows of a tree, but those inside a folder closed.
func treeItems(nodes []*treeNode, closed func(dir string) bool) []treeItem {
	var items []treeItem
	var walk func(nodes []*treeNode, depth int)
	walk = func(nodes []*treeNode, depth int) {
		for _, n := range nodes {
			open := n.file < 0 && !closed(n.path)
			items = append(items, treeItem{treeNode: n, depth: depth, open: open})
			if open {
				walk(n.kids, depth+1)
			}
		}
	}
	walk(nodes, 0)
	return items
}

// changesTree is the tree of the files the Changes tab lists.
func (a *App) changesTree(scope string, frameFn func() *changesFrame) {
	ch := &a.side.changes
	var cachedOf *proto.GitChanges
	var cachedTree []*treeNode

	itemsMemo := ui.NewMemoFunc(func() []treeItem {
		closed := ch.treeClosedSignal().Get()
		cf := frameFn()
		if cf == nil || cf.list == nil {
			return nil
		}
		res := cf.list
		if cachedOf != res {
			cachedTree, cachedOf = fileTree(res.Files), res
		}
		items := treeItems(cachedTree, func(dir string) bool { return closed[scope+"|"+dir] })
		for i := range items {
			if idx := items[i].file; idx >= 0 && idx < len(res.Files) {
				items[i].git = res.Files[idx]
			}
		}
		return items
	}, nil)

	// The file there, while the viewer shows the diffs: the one whose diff
	// is at the top; at the end of the list, where the file chosen last
	// may not come to the top, that one while it shows.
	currentFile := func() string {
		ch.scrollSignal().Get()
		ch.listSignal().Get()
		cf := frameFn()
		cur := ""
		if ch.diffScope == scope && ch.diffList != nil {
			first, last := ch.diffList.Visible()
			if first >= 0 && first < len(ch.diffRows) {
				cur = ch.diffRows[first].f.Path
			}
			if ch.picked != "" && ch.diffList.AtEnd() && cf != nil && cf.list != nil {
				for i, f := range cf.list.Files {
					if f.Path == ch.picked && i < len(ch.diffHeads) && ch.diffHeads[i] >= first && ch.diffHeads[i] <= last {
						cur = f.Path
					}
				}
			}
		}
		return cur
	}

	drag := func(row ui.Element, rel string) {
		cf := ui.Untrack(frameFn)
		if cf == nil || cf.list == nil || cf.list.Root == "" || cf.pane == nil {
			return
		}
		h := a.hostOf(cf.pane.ID)
		if h.windows() {
			rel = strings.ReplaceAll(rel, "/", `\`)
		}
		row.Drag(fileDrag{host: h.name, path: h.joinPath(cf.list.Root, rel)})
	}
	tl := ui.List(itemsMemo, func(it treeItem) treeKey {
		return treeKey{it.path, it.file < 0}
	}, func(it treeItem, _ ui.ListRow) {
		if it.file < 0 {
			folderKey := scope + "|" + it.path
			openFn := func() bool {
				return !ch.treeClosedSignal().Get()[folderKey]
			}
			row := a.treeFolder(it.name, it.path, it.depth, openFn, false, func() {
				if ch.treeClosed == nil {
					ch.treeClosed = map[string]bool{}
				}
				ch.treeClosed[folderKey] = !ch.treeClosed[folderKey]
				a.syncSide()
			})
			drag(row, it.path)
			return
		}
		f := it.git
		row := a.treeFile(it, f, func() bool { return f.Path == currentFile() }, func() {
			ch.picked = f.Path
			a.focusViewer()
			if ch.diffScope == scope && ch.diffList != nil && it.file < len(ch.diffHeads) {
				ch.diffList.ScrollTo(ch.diffHeads[it.file], style.Start)
				ch.scrollSignal().Set(ch.scrollSignal().Peek() + 1)
				return
			}
			ch.reveal = f.Path
			if curSess := a.workSession(); curSess != nil {
				a.openView(curSess)
			}
		})
		drag(row, f.Path)
	}).Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 10, 16, 10))
	tl.Key("tree").Label(locales.SideChanges())

	ui.Watch(currentFile, func(cur, _ string) {
		if cur != ch.current {
			ch.current = cur
			for i, it := range itemsMemo.Peek() {
				if it.file >= 0 && it.path == cur {
					tl.ScrollTo(i, 0)
				}
			}
		}
	})
}

// treeKey is what a row of a tree is, as its list keeps its state by: a
// file and a folder may have the same path, as one became the other.
type treeKey struct {
	path string
	dir  bool
}

// treeRow is a row of a tree, depth folders in, the one there chosen as
// a session's row is.
func treeRow(depth int, current func() bool) ui.Element {
	return ui.Row().Key("row").Style(
		style.Height(26),
		style.Padding(0, 8, 0, 6+12*float32(depth)),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(7),
		style.Dynamic(func() style.Attr {
			pal := paletteFor()
			var attrs []style.Attr
			if pal.dark {
				// Room for the chosen row's edge in every row.
				attrs = append(attrs, style.BorderWidth(1), style.BorderColor(style.Transparent))
			}
			if current != nil && current() {
				attrs = append(attrs, style.Background(pal.rowSelected), chosenAttr(pal))
			} else {
				attrs = append(attrs, style.Hover(style.Background(pal.rowHover)))
			}
			return style.Of(attrs...)
		}),
	)
}

// treeFolder is a folder of a tree, which a click folds or unfolds;
// faded, it is one git ignores.
func (a *App) treeFolder(name, tip string, depth int, open func() bool, faded bool, toggle func()) ui.Element {
	row := treeRow(depth, nil).Role(ui.RoleTreeItem).Level(depth + 1).Expanded(open).Tooltip(tip)
	if faded {
		row.Style(style.Opacity(0.55))
	}
	row.OnClick(toggle)
	row.Children(func() {
		ui.Icon(chevronIcon).Style(
			style.Width(9),
			style.Height(9),
			style.TextColor(cTextFaint),
			style.NoShrink(true),
			style.Rotate(func() float32 { return 90 * b2f(open()) }),
		)
		fileIconImageFunc(func() string { return name }, true, open)
		ui.Text(name).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	})
	return row
}

// treeFile is a changed file of the tree: its icon, its name, and its
// change as a letter in its color at the right, as VS Code shows them.
func (a *App) treeFile(it treeItem, f proto.GitFile, current func() bool, pick func()) ui.Element {
	tip := f.Path
	if f.OldPath != "" {
		tip = f.OldPath + " → " + f.Path
	}
	row := treeRow(it.depth, current).Role(ui.RoleTreeItem).Level(it.depth + 1).AccessSelected(current).Tooltip(tip)
	row.OnClick(pick)
	row.Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.NoShrink(true))
		fileIconImage(it.name, false, false)
		fg := cText
		if f.Status == "deleted" {
			fg = cTextMuted
		}
		ui.Text(it.name).Style(style.FontSize(12.5), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
		letter, _ := a.statusLetter(&lightPalette, f.Status)
		status := f.Status
		ui.Text(letter).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(func() style.Color {
			_, col := a.statusLetter(paletteFor(), status)
			return col
		}), style.SingleLine(true), style.NoShrink(true))
	})
	return row
}
