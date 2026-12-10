package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"
)

// The Changes tab's tree is the files changed, in their folders: a click
// on a file opens the viewer on their diffs, scrolled to it, one on a
// folder folds it, and while the viewer shows them the file whose diff is
// at the top shows as the one there, the tree scrolling along to it. It
// lists them in the diffs' order, the worktree's paths', so that it reads
// down as they do.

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
			items = append(items, treeItem{n, depth, open})
			if open {
				walk(n.kids, depth+1)
			}
		}
	}
	walk(nodes, 0)
	return items
}

// changesTree is the tree of the files the Changes tab lists.
func (a *App) changesTree(pal *palette, s *proto.Session, cf *changesFrame) {
	ch := &a.side.changes
	res, scope := cf.list, cf.scope
	if ch.treeOf != res {
		ch.tree, ch.treeOf = fileTree(res.Files), res
	}
	items := treeItems(ch.tree, func(dir string) bool { return ch.treeClosed[scope+"|"+dir] })

	// The file there, while the viewer shows the diffs: the one whose diff
	// is at the top; at the end of the list, where the file chosen last
	// may not come to the top, that one while it shows.
	cur := ""
	ls := cf.ls
	rows, heads := cf.rows, cf.heads
	if ch.lastLs != nil {
		ls, rows, heads = ch.lastLs, ch.lastRows, ch.lastHeads
	}
	if ls != nil {
		first, last := ls.Visible()
		if first >= 0 && first < len(rows) {
			cur = rows[first].f.Path
		}
		if ch.picked != "" && ls.AtEnd() {
			for i, f := range res.Files {
				if f.Path == ch.picked && heads[i] >= first && heads[i] <= last {
					cur = f.Path
				}
			}
		}
	}

	if ch.treePlaces == nil {
		ch.treePlaces = map[string]*ui.ListElement[treeItem, treeKey]{}
	}
	curIndex := -1
	if cur != ch.current {
		ch.current = cur
		for i, it := range items {
			if it.file >= 0 && it.path == cur {
				curIndex = i
			}
		}
	}
	list := ui.List(items, func(it treeItem) treeKey { return treeKey{it.path, it.file < 0} }, func(it treeItem, row ui.ListRow) {
		if it.file < 0 {
			a.treeFolder(pal, it.name, it.path, it.depth, it.open, false, func() {
				if ch.treeClosed == nil {
					ch.treeClosed = map[string]bool{}
				}
				ch.treeClosed[scope+"|"+it.path] = it.open
			})
			return
		}
		f := res.Files[it.file]
		a.treeFile(pal, it, f, f.Path == cur, func() {
			ch.picked = f.Path
			a.focusViewer()
			ch.reveal = f.Path
			a.openView(s, sideChanges, nil)
		})
	})
	list.Key("tree").Style(style.Grow(1), style.MinHeight(0), style.Padding(0, 10, 16, 10))
	list.TrackScroll(a.treeScroll(scope))
	ch.treePlaces[scope] = list
	if curIndex >= 0 {
		list.ScrollTo(curIndex, style.Start)
	}
}

// treeKey is what a row of a tree is, as its list keeps its state by: a
// file and a folder may have the same path, as one became the other.
type treeKey struct {
	path string
	dir  bool
}

// treeRow is a row of a tree, depth folders in, the one there chosen as
// a session's row is.
func treeRow(pal *palette, depth int, current bool) ui.Element {
	row := ui.Row().Key("row").Style(style.Height(26), style.Padding(0, 8, 0, 6+12*float32(depth)), style.Gap(5), style.Align(style.Center), style.Radius(7))
	if pal.dark {
		// Room for the chosen row's edge in every row.
		row.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
	}
	if current {
		row.Style(style.Background(pal.rowSelected))
		chosen(row, pal)
	} else {
		row.Style(style.Hover(style.Background(pal.rowHover)))
	}
	return row
}

// treeFolder is a folder of a tree, which a click folds or unfolds;
// faded, it is one git ignores.
func (a *App) treeFolder(pal *palette, name, tip string, depth int, open, faded bool, toggle func()) ui.Element {
	row := treeRow(pal, depth, false).Tooltip(tip)
	if faded {
		row.Style(style.Opacity(0.55))
	}
	row.OnClick(func() {
		toggle()
		a.bump()
	})
	row.Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		chev := ui.Icon(chevronIcon).Style(style.Width(9), style.Height(9), style.TextColor(pal.textFaint), style.NoShrink(true))
		chev.Style(style.Rotate(90*b2f(open)), ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}))
		fileIconImage(pal, name, true, open)
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(name).Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	})
	return row
}

// treeFile is a changed file of the tree: its icon, its name, and its
// change as a letter in its color at the right, as VS Code shows them.
func (a *App) treeFile(pal *palette, it treeItem, f proto.GitFile, current bool, pick func()) {
	tip := f.Path
	if f.OldPath != "" {
		tip = f.OldPath + " → " + f.Path
	}
	row := treeRow(pal, it.depth, current).Tooltip(tip)
	row.OnClick(func() {
		pick()
		a.bump()
	})
	row.Children(func() {
		ui.Box().Style(style.Width(9), style.Height(9), style.NoShrink(true))
		fileIconImage(pal, it.name, false, false)
		fg := pal.text
		if f.Status == "deleted" {
			fg = pal.textMuted
		}
		// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(it.name).Style(style.FontSize(12.5), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
		letter, col := a.statusLetter(pal, f.Status)
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(letter).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(col), style.SingleLine(true), style.NoShrink(true))
	})
}
