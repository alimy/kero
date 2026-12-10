package main

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/proto"

	"kero/locales"
)

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// folderPicker lists the folders of a host, to open a project in, as the
// system's dialog does this machine's: kerod there lists them (fs.list).
type folderPicker struct {
	open bool
	host *host
	// list is the folder listed, nil while it comes, and err why it did
	// not; gen tells the listing asked for last.
	list *proto.FSList
	err  string
	gen  int
	// query filters the folders, or, as ~/… or /…, names one to go to.
	query  string
	index  int
	hidden bool
	scroll *ui.ScrollState
	reveal bool // the chosen folder scrolls into view, once
}

// pickerItem is a folder the picker offers.
type pickerItem struct {
	name, path string
	repo, up   bool
}

// openProjectOn lists a host's folders, from its home, to open a project
// in one.
func (a *App) openProjectOn(h *host) {
	if h.cl == nil {
		a.toast(locales.HostNotConnected(h.name))
		return
	}
	gen := a.picker.gen
	a.picker = folderPicker{open: true, host: h, gen: gen}
	a.pickerGo("~")
	a.bump()
}

func (a *App) resetPicker() {
	gen := a.picker.gen + 1
	a.picker = folderPicker{gen: gen}
}

// pickerGo lists a folder of the picker's host.
func (a *App) pickerGo(dir string) {
	p := &a.picker
	p.gen++
	gen, hidden := p.gen, p.hidden
	p.err, p.query, p.index, p.reveal = "", "", 0, true
	cl := p.host.cl
	if cl == nil {
		p.err = locales.HostNotConnected(p.host.name)
		return
	}
	go func() {
		var l proto.FSList
		err := cl.Call("fs.list", proto.FSListParams{Dir: dir, Hidden: hidden}, &l)
		a.update(func() {
			if a.picker.gen != gen {
				return
			}
			if err != nil {
				a.picker.err = err.Error()
				return
			}
			// It shows from its first folder, whatever the last one's scroll.
			a.picker.list, a.picker.reveal = &l, true
		})
	}()
}

// pickerItems are the folders the picker shows: the parent, then those of
// the folder listed that the query matches.
func (a *App) pickerItems() []pickerItem {
	p := &a.picker
	if p.list == nil {
		return nil
	}
	var items []pickerItem
	q := strings.TrimSpace(p.query)
	if q == "" && p.list.Parent != "" {
		items = append(items, pickerItem{name: "..", path: p.list.Parent, up: true})
	}
	type scored struct {
		pickerItem
		score int
	}
	var found []scored
	for _, e := range p.list.Entries {
		if !e.Dir {
			continue
		}
		sc := fuzzy(q, e.Name)
		if sc < 0 {
			continue
		}
		found = append(found, scored{pickerItem{name: e.Name, path: p.host.joinPath(p.list.Dir, e.Name), repo: e.Repo}, sc})
	}
	if q != "" {
		slices.SortStableFunc(found, func(x, y scored) int { return y.score - x.score })
	}
	for _, f := range found {
		items = append(items, f.pickerItem)
	}
	return items
}

// isPathQuery tells a query that names a folder rather than filters: on
// Windows, ~\…, a share's \\server\… and a drive's C:\… too.
func isPathQuery(q string, windows bool) bool {
	if strings.HasPrefix(q, "/") || q == "~" || strings.HasPrefix(q, "~/") {
		return true
	}
	drive := len(q) >= 3 && q[1] == ':' && (q[2] == '\\' || q[2] == '/') && ('A' <= q[0] && q[0] <= 'Z' || 'a' <= q[0] && q[0] <= 'z')
	return windows && (strings.HasPrefix(q, `~\`) || strings.HasPrefix(q, `\\`) || drive)
}

func (a *App) pickerView(pal *palette) {
	p := &a.picker
	if !p.open {
		return
	}
	h := p.host
	items := a.pickerItems()
	p.index = min(max(p.index, 0), max(len(items)-1, 0))
	a.dialog(&p.open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(pal.overlay), s.Justify(s.Start), s.Padding(84, 0, 0, 0))
		floating(panel.Style(s.Width(600), s.MaxHeight(500), s.Radius(14), s.Background(pal.popover)), pal).Style(s.Overflow(s.Clip)).
			Label(locales.PickerTitle(h.label()))
		ui.Row().Style(s.Height(42), s.NoShrink(true), s.Padding(0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.hostColor(h)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(hostIcon).Style(s.Width(14), s.Height(14), s.TextColor(pal.hostColor(h)))
			// The machine it lists, which any other can take the place of.
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(a.hosts) > 1 {
				a.pickerHosts(pal, h)
			} else {
				// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.PickerTitle(h.label())).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.text), s.SingleLine(true), s.NoShrink(true))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.list != nil {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(h.shortDir(p.list.Dir)).Style(s.FontSize(12.5), s.TextColor(pal.textFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
			}
			ui.Spacer()
			label := locales.PickerShowHidden()
			if p.hidden {
				label = locales.PickerHideHidden()
			}
			b := ui.ButtonBase().Key("hidden").Style(s.Height(22), s.Padding(0, 8), s.Radius(6)).Label(label)
			b.Style(s.Hover(s.Background(pal.rowHover)))
			b.Children(func() {
				// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.textMuted), s.SingleLine(true))
			})
			b.OnClick(func() {
				if p.list == nil {
					return
				}
				p.hidden = !p.hidden
				a.bump()
				a.pickerGo(p.list.Dir)
			})
		})
		ui.Row().Style(s.Height(44), s.NoShrink(true), s.Padding(0, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(folderIcon).Style(s.Width(16), s.Height(16), s.TextColor(pal.textMuted))
			query := ui.NewSignal(p.query)
			in := ui.TextInputBase(query).Placeholder(locales.PickerPlaceholder())
			in.Key("q")
			in.Style(s.Grow(1), s.FontSize(15))
			in.AutoFocus()
			in.OnChange(func() {
				p.query = query.Peek()
				p.index, p.reveal = 0, true
				a.bump()
			})
			in.OnShortcut(0, ui.KeyDown, func() {
				p.index, p.reveal = min(p.index+1, len(items)-1), true
				a.bump()
			})
			in.OnShortcut(ui.Ctrl, ui.KeyN, func() {
				p.index, p.reveal = min(p.index+1, len(items)-1), true
				a.bump()
			})
			in.OnShortcut(0, ui.KeyUp, func() {
				p.index, p.reveal = max(p.index-1, 0), true
				a.bump()
			})
			in.OnShortcut(ui.Ctrl, ui.KeyP, func() {
				p.index, p.reveal = max(p.index-1, 0), true
				a.bump()
			})
			q := strings.TrimSpace(p.query)
			choose := func() {
				switch {
				case isPathQuery(q, h.windows()):
					a.pickerGo(q)
				case len(items) > 0:
					a.pickerGo(items[p.index].path)
				}
			}
			openChosen := func() {
				dir := a.pickerChosen(items)
				if dir == "" {
					return
				}
				p.open = false
				a.bump()
				a.openProjectAt(h, dir)
			}
			in.OnShortcut(ui.Cmd, ui.KeyEnter, openChosen)
			in.OnSubmit(choose)
			in.OnShortcut(0, ui.KeyEnter, choose)
			in.OnShortcut(0, ui.KeyTab, choose)
		})
		if p.scroll == nil {
			p.scroll = ui.NewScrollState()
		}
		list := ui.ScrollView().Key("folders").Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).TrackScroll(p.scroll)
		reveal := p.reveal
		p.reveal = false
		list.Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case p.err != "":
				// TODO(mygo 1.0): .TextColor(pal.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(p.err).Style(s.FontSize(13), s.TextColor(pal.danger), s.Padding(12, 12)).Selectable()
			case p.list == nil:
				ui.Row().Style(s.Padding(12)).Children(func() { ui.Spinner() })
			case len(items) == 0:
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.PickerNoFolders()).Style(s.FontSize(13), s.TextColor(pal.textFaint), s.Padding(12, 12))
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, it := range items {
				row := ui.Row().Key(it.path).Style(s.Height(34), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(8))
				if i == p.index {
					row.Style(s.Background(pal.accent.Alpha(0.12)))
					if reveal {
						row.ScrollIntoView(ui.ScrollIntoViewOptions{})
					}
				} else {
					row.Style(s.Hover(s.Background(pal.rowHover)))
				}
				row.OnClick(func() {
					p.index = i
					a.bump()
				})
				row.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Clicks > 1 {
						a.pickerGo(it.path)
					}
				})
				row.Children(func() {
					glyph := folderIcon
					if it.repo {
						glyph = branchIcon
					}
					// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(glyph).Style(s.Width(14), s.Height(14), s.TextColor(pal.textFaint))
					// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(it.name).Style(s.FontSize(13.5), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})
			}
		})
		ui.Row().Style(s.Height(52), s.NoShrink(true), s.Padding(0, 16), s.Gap(10), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.PickerHint(actions.Glyphs("CmdOrCtrl+Enter"))).Style(s.FontSize(12), s.TextColor(pal.textFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
			a.button("cancel", locales.CommonCancel(), "esc", false, pal, func() { p.open = false })
			a.button("open", locales.CommonOpen(), "", true, pal, func() {
				dir := a.pickerChosen(items)
				if dir == "" {
					return
				}
				p.open = false
				a.bump()
				a.openProjectAt(h, dir)
			})
		})
	})

	if !p.open {
		a.resetPicker()
		a.focusTerminal()
	}
}

// pickerChosen is the folder Open opens: the one chosen in the list,
// else, as with the parent chosen, the folder listed.
func (a *App) pickerChosen(items []pickerItem) string {
	p := &a.picker
	if len(items) > 0 && !items[p.index].up {
		return items[p.index].path
	}
	if p.list != nil {
		return p.list.Dir
	}
	return ""
}

// pickerHosts is the picker's switch of machines: the one it lists, and
// each other, which a click lists instead.
func (a *App) pickerHosts(pal *palette, shown *host) {
	ui.Row().Key("hosts").Style(s.Gap(2), s.Align(s.Center), s.MinWidth(0), s.Shrink(1)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, h := range a.hosts {
			label := h.label()
			b := ui.ButtonBase().Key("host-"+h.name).Style(s.Height(24), s.Padding(0, 8), s.Radius(6), s.Align(s.Center)).
				Label(locales.PickerTitle(label))
			fg := pal.textMuted
			switch {
			case h == shown:
				b.Style(s.Background(pal.rowSelected), s.Shadow(s.BoxShadow{Blur: 0, Spread: 1, Color: pal.rowSelBorder, Inset: true}))
				fg = pal.text
			default:
				b.Style(s.Hover(s.Background(pal.rowHover)))
			}
			if h.remote() && h.conn != connReady {
				b.Style(s.Opacity(0.5))
			}
			b.Children(func() {
				// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(fg), s.SingleLine(true))
			})
			b.OnClick(func() {
				if h != shown {
					a.openProjectOn(h)
				}
			})
		}
	})
}
