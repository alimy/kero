package main

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/proto"

	"kero/locales"
)

const (
	// barMid is the line the title bar's contents center on: the traffic
	// lights, the sidebar's buttons, the panes' headers. topBar is the
	// sidebar's title bar, centered on it, and headerH a header of a card,
	// which starts cardGap down, centered on it too.
	barMid  = 30
	topBar  = 2 * barMid
	headerH = 2 * (barMid - cardGap)
	cardGap = 8 // around the card
	rowH    = 34
	rowH2   = 48 // a detailed row, of two lines
	// rowInset is where a sidebar row's text starts: a session's name and
	// its group's.
	rowInset = 12
)

// chrome is where the sidebar's animation puts things, in whole pixels so
// that edges stay crisp. Each is rounded once, from one progress quantized
// to the sidebar's pixels, so that they move together: rounded apart,
// they would step at different frames, and a title, their sum, would
// shake by a pixel as the spring settles.
type chrome struct {
	shown     float32 // the sidebar's progress, 0 hidden to 1 shown
	sideW     float32 // the sidebar's width as shown
	mainPad   float32 // the left padding of the cards' column
	headerPad float32 // the left padding of the header at the left edge
}

// buttonsLeft places the sidebar's buttons that the header holds while
// the sidebar hides, in the header's coordinates, so that they stay where
// they are in the window, after the traffic lights, as the card slides.
func (ch chrome) buttonsLeft(bar ui.TitleBar) float32 {
	return lead(bar) - (ch.sideW + ch.mainPad)
}

// lead is where the sidebar's buttons start in the window, with the sidebar
// shown or not: after the traffic lights on macOS; elsewhere inside the
// card's edge, which they come over as the sidebar hides.
func lead(bar ui.TitleBar) float32 {
	if ownControls {
		return bar.Left + 2*cardGap
	}
	return bar.Left + cardGap
}

var sidebarMotion = ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}

func chromeFor(progress, width float32, bar ui.TitleBar) chrome {
	round := func(v float32) float32 { return float32(math.Round(float64(v))) }
	w := round(width * min(max(progress, 0), 1))
	s := w / width
	pad := round(cardGap * (1 - s))
	// Where the header's title starts in the window, rounded once: after
	// the traffic lights and the sidebar's buttons with the sidebar
	// hidden, 16 into the card with it shown.
	hidden, shown := lead(bar)+16+60, width+16
	x := round(hidden + (shown-hidden)*s)
	return chrome{shown: s, sideW: w, mainPad: pad, headerPad: x - w - pad}
}

func b2f(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func (a *App) view() {
	a.looks()
	pal := paletteFor()
	c := ui.Current()
	c.SetTheme(borderless(pal))
	// Made once, out of the body: it animates the sidebar in and out as
	// the user shows it, and shows it at once as the app opens with it.
	if a.side.slide == nil {
		a.side.slide = ui.AnimateTo(func() float32 {
			a.rev.Get()
			leftW := float32(0)
			if !a.prefs.SidebarHidden {
				leftW = a.prefs.SidebarWidth
			}
			winW := c.Size().Get().Width
			crowded := winW > 0 && winW-leftW-a.rightWidth() < minCards
			a.side.crowded = crowded
			if !crowded {
				a.side.forced = false
			}
			return b2f(a.prefs.Side != "" && (!crowded || a.side.forced))
		}, sidebarMotion)
		ui.OnCleanup(func() { a.side.slide = nil })
	}
	a.dynamic(func() { a.viewBody(pal) })
}

func (a *App) dynamic(fn func()) {
	ui.Dynamic(func() {
		a.rev.Get()
		fn()
	})
}

func (a *App) bump() {
	if a.rev != nil {
		a.rev.Update(func(v int) int { return v + 1 })
	}
}

// copy puts text on the clipboard at the next build of the view, which
// shortcuts writes as it runs once.
func (a *App) copy(text string) {
	a.copyText = text
	a.bump()
}

func (a *App) bumpLater(c *ui.Context, d time.Duration) {
	_, file, line, _ := runtime.Caller(1)
	site := fmt.Sprintf("%p:%s:%d", c, file, line)
	if a.afterPending == nil {
		a.afterPending = map[string]bool{}
	}
	if a.afterPending[site] {
		return
	}
	a.afterPending[site] = true
	c.After(d, func() {
		delete(a.afterPending, site)
		c.Post(a.bump)
	})
}

func (a *App) viewBody(pal *palette) {
	c := ui.Current()
	wasViewerFocused := a.side.focused
	if a.pendingToast != "" {
		c.Toast(a.pendingToast)
		a.pendingToast = ""
	}
	a.shortcuts()

	// TODO(mygo 1.0): c.TitleBar() returns a ui.Reader[ui.TitleBar] in 1.0: read it with Get in a binding to follow it
	bar := c.TitleBar().Get()
	row := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch))
	backdrop(row)
	// A curve, not a spring: a spring's long tail crawls under a pixel a
	// frame, which whole pixels turn into hops and holds, a shake as it
	// settles. This one lands in about 13 frames, moving in every one.
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or animate the element's style with ui.Animate(…)
	progress := b2f(!a.prefs.SidebarHidden)
	a.chrome = chromeFor(progress, a.prefs.SidebarWidth, bar)
	shown := a.chrome.shown
	// The right sidebar, beside a session's panes, comes and goes as the
	// left one does, in whole pixels, as the user shows or hides it: it
	// shows at once as the app opens with it shown, without a session for
	// a moment, and goes at once with the panes.
	work := a.workSession()
	rightW := a.rightWidth()
	// In a window too narrow for it beside the cards, it gets out of their
	// way, coming back as the window widens, unless shown anyway.
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	winW := c.Size().Get().Width
	leftW := float32(0)
	if !a.prefs.SidebarHidden {
		leftW = a.prefs.SidebarWidth
	}
	a.side.crowded = winW > 0 && winW-leftW-rightW < minCards
	if !a.side.crowded {
		a.side.forced = false
	}
	right := float32(0)
	p := b2f(a.rightShown())
	if a.side.slide != nil {
		p = a.side.slide.Get()
	}
	if work != nil {
		right = float32(math.Round(float64(rightW * min(max(p, 0), 1))))
	}
	a.side.barW = right
	// The gaps around the cards move the window too; the right one closes
	// as the sidebar comes beside the cards.
	rightPad := float32(math.Round(float64(cardGap * (1 - right/rightW))))
	a.side.edge = rightPad
	// The cards' row's width in this frame, which the viewer's comes of:
	// the last frame's would lag a frame as the window resizes, and shake.
	a.side.rowW = winW - a.chrome.sideW - right - a.chrome.mainPad - rightPad
	a.side.cf = nil
	a.side.files.showed, a.side.files.shown = a.side.files.shown, false
	row.Children(func() {
		w := a.chrome.sideW
		// TODO(mygo 1.0): .Width(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		side := ui.Row().Style(style.Width(w), style.NoShrink(true), style.Align(style.Stretch), style.Overflow(style.ClipX))
		if h := a.local(); h.conn == connReady && h.cl != nil && !a.prefs.SidebarHidden && !a.pal.open && !a.picker.open && (a.confirm == nil || !a.confirm.open) {
			dragOver := ui.NewSignal(false)
			side.OnFileDrop(func(files []string) {
				dragOver.Set(false)
				go a.openProjectDirs(h, h.cl, slices.Clone(files), true)
			})
			side.OnFileDragOver(dragOver.Set)
			side.Style(style.Background(func() style.Color {
				if dragOver.Get() {
					return pal.accent.Alpha(0.08)
				}
				return style.Transparent
			}))
			side.Draw(func(p *ui.Painter, r ui.Rect) {
				if dragOver.Peek() {
					p.Border(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}, pal.accent.Alpha(0.55), 1, 8)
				}
			})
			ui.Effect(func() { dragOver.Get(); side.Repaint() })
		}
		side.Children(func() {
			// TODO(mygo 1.0): .Width(a.prefs.SidebarWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Margin(w - a.prefs.SidebarWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Opacity(0.4 + 0.6*shown) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Width(a.prefs.SidebarWidth), style.NoShrink(true), style.Margin(0, 0, 0, w-a.prefs.SidebarWidth), style.Opacity(0.4+0.6*shown)).Children(func() { a.sidebar(pal, bar) })
		})
		// TODO(mygo 1.0): .Padding(rightPad) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		main := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(cardGap, rightPad, cardGap, a.chrome.mainPad)).DragWindow()
		main.Children(func() {
			if shown > 0.01 {
				a.resizeHandle(pal)
			}
			a.card(pal, bar, shown)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if right > 0 && work != nil {
			// Its content stays at its width as it slides in from the
			// window's edge.
			ui.Row().Key("right").Style(style.Width(right), style.NoShrink(true), style.Align(style.Stretch), style.Overflow(style.ClipX)).Children(func() {
				// TODO(mygo 1.0): .Width(rightW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Opacity(0.4 + 0.6*right/rightW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Opacity(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(style.Width(rightW), style.NoShrink(true), style.Align(style.Stretch), style.Opacity(0.4+0.6*right/rightW)).
					Children(func() { a.rightSidebar(pal, work) })
			})
			// Over the cards and the sidebar both, which would take the
			// pointer from it on either side of their edge.
			a.rightHandle(right)
		}
	})
	a.mainControls(pal, rightPad)
	// A page staged for a screenshot takes the window's size, under its
	// content, which hides it: at no opacity, it paints no hole there.
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for id, e := range a.webs {
		if e.staged && e.view != nil {
			ui.Box().Key("staged-"+id).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Align(style.Stretch), style.Opacity(0)).Children(func() {
				ui.WebView(e.view).Key("web").Style(style.Grow(1))
			})
		}
	}
	a.paletteView(pal)
	a.pickerView(pal)
	a.confirmView(pal)
	a.worktreeView(pal)
	// A preview that showed no more fades in anew next time.
	if !a.previewShown {
		a.previewKey = ""
	}
	a.previewShown = false
	// An image previewed no more closes, and lets go of its bitmap.
	if !a.peek.shown {
		a.closePeek()
		a.peek = peek{}
	}
	a.peek.shown = false
	a.backupEdits()
	if a.focusViewerPending || wasViewerFocused {
		a.focusViewerPending = false
		if card := a.paneRef("side-card"); card.Valid() {
			card.Focus()
			a.side.focused = true
		} else if !a.focusViewerPending {
			a.side.focused = false
		}
	}
	if later := a.later; len(later) > 0 {
		a.later = nil
		for _, fn := range later {
			fn()
		}
		c.Post(a.bump)
	}
}

// resizeHandle is the sidebar's edge, which a drag moves.
func (a *App) resizeHandle(pal *palette) {
	// A drag leaves the keyboard in the pane the user is in, unless that
	// pane is a browser: its page cannot hold it while the button is down.
	h := ui.Box().Key("resize").Style(style.Position(style.Absolute), style.Left(-4), style.Top(0), style.Bottom(0), style.Width(9), style.Cursor(style.CursorResizeColumn))
	if a.keepsFocus() {
		h.KeepFocus()
	}
	var x float32
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Clicks > 1 {
				a.prefs.SidebarWidth = defaultSidebar
				a.savePrefs()
				a.bump()
				return
			}
			a.sideDrag, x = a.prefs.SidebarWidth, ev.Window.X
			a.handlePress("resize", true)
		case ui.PointerMove:
			if a.sideDrag == 0 {
				return
			}
			a.prefs.SidebarWidth = min(max(a.sideDrag+(ev.Window.X-x), minSidebar), maxSidebar)
			a.bump()
		case ui.PointerRelease, ui.PointerCancel:
			if a.sideDrag != 0 {
				a.sideDrag = 0
				a.savePrefs()
			}
			a.handlePress("resize", false)
		}
	})
}

// iconButton is a quiet square button with an icon, as in a toolbar.
func iconButton(key string, svg *ui.SVG, label string, pal *palette, fn func()) {
	// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Key(key).Style(style.Width(28), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted)).Label(label).Tooltip(label)
	b.Style(style.Pressed(style.Background(pal.rowHover.Alpha(0.12))), style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)))
	b.Children(func() { ui.Icon(svg).Style(style.Width(16), style.Height(16)) })
	b.OnClick(func() {
		fn()
	})
}

// pointerTip is a tip pointerTooltip shows, by its key.
type pointerTip struct {
	c    *ui.Context
	at   *ui.Signal[ui.Point]
	open *ui.Signal[bool]
	wait func()
}

// tipsAt are pointerTooltip's tips, by key: where the pointer rested as
// each came, which they keep while they show.
var tipsAt = map[string]*pointerTip{}

// pointerTooltip shows s as el's tooltip, as Element.Tooltip does, but
// where macOS shows its tooltips: below the pointer where it came to rest,
// clear of the arrow, rather than centered above el, which a long row
// puts far from where the user looks.
func pointerTooltip(el ui.Element, key, s string) func(bool) {
	c := ui.Current()
	t := tipsAt[key]
	if t == nil || t.c != c {
		t = &pointerTip{c: c, at: ui.NewSignal(ui.Point{}), open: ui.NewSignal(false)}
		tipsAt[key] = t
	}
	el.OnPointerMove(func(x, y float32) {
		if !t.open.Peek() {
			t.at.Set(ui.Point{X: x, Y: y})
		}
	})
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			if t.wait != nil {
				t.wait()
				t.wait = nil
			}
			t.open.Set(false)
		}
	})
	var spot ui.Element
	el.Children(func() {
		spot = ui.Box().Style(style.Position(style.Absolute), style.Left(func() float32 { return t.at.Get().X }),
			style.Top(func() float32 { return t.at.Get().Y }), style.Width(0), style.Height(0)).PassThrough(true)
	})
	ui.Show(t.open, func() {
		ui.AttachTo(spot, ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 18}, func(tip ui.Element) {
			th := ui.Untrack(func() *ui.Theme { return ui.Current().Theme() })
			fill, text := style.Palette.Inverse, style.Palette.InverseText
			if fill == style.Transparent {
				fill = style.Palette.Text
			}
			if text == style.Transparent {
				text = style.Palette.Background
			}
			tip.Style(style.MaxWidth(th.Space(80)), style.Padding(th.Space(1.25), th.Space(2)), style.Radius(th.Space(1.25)),
				style.Background(fill), style.TextColor(text), style.FontSize(th.FontSize-1), style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Color: style.RGBA(0, 0, 0, 0.2)}))
			tip.Children(func() { ui.Text(s) })
		})
	})
	return func(in bool) {
		if in {
			if t.open.Peek() || t.wait != nil {
				return
			}
			delay := c.Theme().TooltipDelay
			switch {
			case delay < 0:
				delay = 0
			case delay == 0:
				delay = 600 * time.Millisecond
			}
			if delay == 0 {
				t.open.Set(true)
				return
			}
			t.wait = c.After(delay, func() {
				t.wait = nil
				t.open.Set(true)
			})
			return
		}
		if t.wait != nil {
			t.wait()
			t.wait = nil
		}
		t.open.Set(false)
	}
}

func kbd(pal *palette, keys string) {
	// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(pal.kbd) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(keys).Style(style.FontSize(11), style.TextColor(pal.textMuted), style.Padding(1, 5), style.Radius(4), style.Background(pal.kbd), style.SingleLine(true))
}

// --- the sidebar ---

func (a *App) sidebar(pal *palette, bar ui.TitleBar) {
	c := ui.Current()
	// TODO(mygo 1.0): .Padding(lead(bar)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Height(topBar), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 12, 0, lead(bar)), style.Gap(2)).DragWindow().Children(func() {
		// After the traffic lights on macOS, at the right; elsewhere the
		// window controls are at the right, and the buttons at the left,
		// where they stay as the sidebar hides (chrome.buttonsLeft).
		if runtime.GOOS == "darwin" {
			ui.Spacer()
		}
		iconButton("hide-sidebar", sidebarIcon, a.tip(locales.SidebarHide(), "sidebar.toggle"), pal, a.toggleSidebar)
		iconButton("new-session", plusIcon, a.tip(locales.ActionNewSession(), "session.new"), pal, func() { a.newSession("") })
	})
	// The space between and below the rows moves the window, as the top
	// bar does, and a double click there starts a session, as ⌘T does.
	list := ui.ScrollView().Key("sessions").Style(style.Grow(1), style.Padding(0, 10, 16, 10)).DragWindow()
	list.OnWindowDoubleClick(func() {
		a.defer_(func() { a.newSession("") })
	})
	list.Children(func() {
		n := 0  // the rows shown, for ⌘1–9 (Ctrl+1–9 elsewhere)
		gi := 0 // the groups shown, the first of which sits higher
		// Where the project dragged would go, as the last frame found it;
		// this frame's groups find it again.
		at := a.projMove.at
		a.projMove.at = -1
		// This machine's projects first, unlabeled; then each host's,
		// under its name.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if local := a.local(); local.loaded {
			for _, g := range a.hostGroups(local) {
				a.groupView(pal, g, gi, at, &n)
				gi++
			}
			if len(a.st.Sessions) == 0 && local.conn == connReady && len(a.hosts) == 1 {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SidebarNoSessions()).Style(style.FontSize(12.5), style.TextColor(pal.textFaint), style.Padding(8, 10))
			}
		}
		// Then each host's, flat, tagged with its name: a host has a row
		// of its own only while it needs one (hostNeedsRow).
		for _, h := range a.hosts[1:] {
			groups := a.hostGroups(h)
			if a.hostNeedsRow(h) {
				top := float32(18)
				if gi == 0 {
					top = 2
				}
				a.hostLine(pal, h, top)
				gi++
			}
			for i, g := range groups {
				g.first = i == 0
				a.groupView(pal, g, gi, at, &n)
				gi++
			}
		}
		if a.set.SessionHistory {
			a.endedSections(pal)
		}
	})
	a.sidebarFooter(pal)
	a.bumpLater(c, 20*time.Second) // times ago move on
}

func (a *App) groupView(pal *palette, g group, gi, at int, n *int) {
	// The group, its header and its rows, takes a project dragged to
	// another place: a line shows where it would go.
	grp := ui.Column().Key("group-" + g.key()).Style(style.NoShrink(true))
	a.projectTarget(grp, g, at)
	moving := g.project.ID != "" && a.projMove.id == g.project.ID
	grp.Style(style.Opacity(1-0.6*b2f(moving)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Opacity: true}))
	grp.Children(func() {
		a.groupBody(pal, g, gi, moving, n)
		if a.projMove.id != "" && a.projMove.host == g.host && at >= 0 {
			a.insertionLine(pal, g, gi, at)
		}
	})
}

func (a *App) groupBody(pal *palette, g group, gi int, moving bool, n *int) {
	id, key := g.project.ID, g.key()
	collapsed := a.prefs.Collapsed[key]
	needs := 0
	for _, s := range g.sessions {
		if s.Status == proto.Waiting {
			needs++
		}
	}
	top := float32(18)
	if gi == 0 {
		top = 2
	}
	// Its name starts where its sessions' names do (sessionRow), past the
	// edge a row keeps in dark mode.
	inset := float32(rowInset)
	if pal.dark {
		inset++
	}
	hdr := ui.Row().Key("project-"+key).Style(style.Height(28), style.Margin(top, 0, 3, 0), style.Padding(0, 6, 0, inset), style.Gap(6), style.Align(style.Center), style.Radius(6))
	// While a project is dragged, the headers it passes do not light up.
	hovered := ui.NewSignal(false)
	hdr.Style(style.Hover(style.Background(pal.rowHover)))
	renaming := id != "" && a.renamingProject == id
	// Dragged, the header takes its project to another place among its
	// host's: a chip of it follows the pointer, and its group fades where
	// it was.
	if id != "" && !renaming && len(a.hostProjects(g.host)) > 1 {
		hdr.Drag(projectDrag{g.host, id})
		dragging := ui.NewSignal(false)
		hdr.OnDragging(func(in bool) {
			dragging.Set(in)
			if in {
				a.projMove.host, a.projMove.id = g.host, id
			} else if moving {
				a.defer_(func() {
					if a.projMove.id == id {
						a.projMove = projectMove{at: -1}
					}
				})
			}
		})
		hdr.Style(style.Background(func() style.Color {
			if dragging.Get() {
				return pal.popover
			}
			return style.Transparent
		}))
	}
	hdr.OnClick(func() {
		if !renaming {
			a.toggleProject(key)
			a.bump()
		}
	})
	tipHover := pointerTooltip(hdr, "tip-project-"+key, g.host.shortDir(g.project.Dir))
	hdr.OnHover(func(in bool) {
		if a.projMove.id == "" {
			hovered.Set(in)
		}
		tipHover(in)
	})
	hdr.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.ActionNewSession()).OnClick(func() {
			a.newSessionOn(g.host, id)
		})
		label := locales.SidebarCollapse()
		if collapsed {
			label = locales.SidebarExpand()
		}
		m.Item(label).OnClick(func() {
			a.toggleProject(key)
		})
		m.Item(locales.SessionRename()).Disabled(id == "").OnClick(func() {
			a.startProjectRename(id)
		})
		a.projectMenu(m, g)
		m.Separator()
		// A remote group's menu has its host's, as the host has no header.
		if g.host.remote() {
			m.Submenu(g.host.name, func(m *ui.Menu) { a.hostMenu(m, g.host) })
		}
		// Close All Sessions ends the sessions the project holds, not the
		// project itself, asking first as closing the project does: what
		// runs in them ends with them.
		// TODO(mygo 1.0): this handler changes a.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.Item(locales.SidebarCloseAllSessions()).Disabled(len(g.sessions) == 0).OnClick(func() {
			name, count := g.project.Name, len(g.sessions)
			a.confirm = &confirmation{
				open:    true,
				title:   locales.ConfirmCloseAllSessionsTitle(name),
				detail:  locales.ConfirmCloseAllSessionsDetail(count),
				action:  locales.SidebarCloseAllSessions(),
				destroy: true,
				run:     func() { a.closeAllSessions(g) },
			}
		})
		m.Item(locales.SidebarCloseProjectMenu()).Disabled(id == "").OnClick(func() {
			name, count := g.project.Name, len(g.sessions)
			a.confirm = &confirmation{
				open:    true,
				title:   locales.ConfirmCloseTitle(name),
				detail:  locales.ConfirmCloseProjectDetail(count),
				action:  locales.SidebarCloseProject(),
				destroy: true,
				run:     func() { a.call(id, "project.close", proto.IDParams{ID: id}, nil) },
			}
		})
	})
	hdr.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if renaming {
			a.renameField("rename", 12.5, 600, func() {
				a.renamingProject = ""
				a.focusTerminal()
			}, a.commitProjectRename)
			return
		}
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(g.project.Name).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if g.host.remote() {
			a.hostTag(pal, g.host)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.set.SidebarCount {
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%d", len(g.sessions)).Style(style.FontSize(12.5), style.TextColor(pal.textFaint), style.FontFeatures("tnum"))
		}
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		chev := ui.Icon(chevronIcon).Style(style.Width(11), style.Height(11), style.TextColor(pal.textFaint))
		chev.Style(
			style.Rotate(90*(1-b2f(collapsed))),
			style.Opacity(func() float32 {
				if hovered.Get() || collapsed {
					return 1
				}
				return 0
			}),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true, Opacity: true}),
		)
		ui.Spacer()
		// A host with no row of its own tells how the app stands with it
		// here: reconnecting, or wanting an update or restart.
		if g.first && g.host.remote() && !a.hostNeedsRow(g.host) {
			a.hostState(pal, g.host)
		}
		if needs > 0 {
			// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.SidebarNeedsYou(needs)).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(pal.attention), style.SingleLine(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		ui.Show(hovered, func() {
			b := ui.ButtonBase().Key("add").Style(style.Width(20), style.Height(20), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted)).Label(locales.NewSessionIn(g.project.Name)).Tooltip(locales.ActionNewSession())
			b.Style(style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)))
			b.Children(func() { ui.Icon(plusIcon).Style(style.Width(13), style.Height(13)) })
			b.OnClick(func() {
				a.newSessionOn(g.host, id)
			})
		})
	})
	if collapsed {
		// The session shown stays in view.
		for _, s := range g.sessions {
			if s.ID == a.selected {
				a.sessionRow(pal, s, n)
			}
		}
		return
	}
	for _, s := range g.sessions {
		a.sessionRow(pal, s, n)
	}
}

func (a *App) sessionRow(pal *palette, s *proto.Session, n *int) {
	c := ui.Current()
	*n++
	index := *n
	selected := s.ID == a.selected
	detailed := a.set.SidebarRows != "compact"
	h := float32(rowH)
	if detailed {
		h = rowH2
	}
	row := ui.Row().Key(s.ID).Style(style.Height(h), style.Padding(0, 10, 0, rowInset), style.Gap(10), style.Align(style.Center), style.Radius(8), style.Margin(0, 0, 1, 0))
	hovered := ui.NewSignal(false)
	if pal.dark {
		// Room for the chosen row's edge in every row, so that choosing
		// one moves no text.
		row.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
	}
	bg := style.Transparent
	if selected {
		bg = pal.rowSelected
		chosen(row, pal)
	}
	row.Style(style.Background(bg), style.Hover(style.Background(pal.rowHover)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}))
	// A session of a host the app lost shows as it was, faded, until the
	// host is back.
	if h := a.hostOf(s.ID); h.remote() && h.conn != connReady {
		row.Style(style.Opacity(0.55))
	}
	row.OnClick(func() {
		if !selected {
			a.selectSession(s.ID)
			a.bump()
		}
	})
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Clicks > 1 {
			a.startRename(s.ID)
			a.bump()
		}
	})
	expanded := len(s.Panes) > 1 && a.prefs.Expanded[s.ID]
	tip := a.hostOf(s.ID).shortDir(s.WorkDir())
	if s.Process != "" {
		tip = s.Process + " · " + tip
	}
	if s.Message != "" {
		tip = s.Message + "\n" + tip
	}
	g := sessionGit(s)
	if g != nil {
		tip += "\n" + gitSummary(g)
	}
	tipHover := pointerTooltip(row, "tip-"+s.ID, tip)
	row.OnHover(func(in bool) {
		hovered.Set(in)
		tipHover(in)
	})
	row.ContextMenu(func(m *ui.Menu) { a.sessionMenu(m, s) })
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.renaming == s.ID {
			a.renameField("rename", 13.5, 0, func() {
				a.renaming = ""
				a.focusTerminal()
			}, a.commitRename)
			return
		}
		// The program the lead pane runs, whose status the row shows.
		size := float32(14)
		if detailed {
			size = 16
		}
		// TODO(mygo 1.0): .TextColor(programColor(pal, &s.Pane)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(programIcon(&s.Pane)).Style(style.Width(size), style.Height(size), style.TextColor(programColor(pal, &s.Pane)), style.NoShrink(true))
		name := func() {
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			name := ui.Text(s.DisplayName(a.set.SessionName)).Style(style.FontSize(13.5), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0), style.TextColor(pal.text))
			if s.Unread {
				name.Style(style.FontWeight(650))
			}
			if s.Status == proto.Exited && !s.Unread {
				name.Style(style.TextColor(pal.textMuted))
			}
			if len(s.Panes) > 1 {
				a.panesToggle(pal, s, expanded)
			}
		}
		when := func() {
			// The shortcut shows as the modifiers change, without
			// building the whole view anew, which would take the
			// keyboard from a field the user types in.
			ui.Show(func() bool { return c.Modifiers() == ui.Cmd && index <= 9 }, func() {
				// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(actions.Glyphs(fmt.Sprintf("CmdOrCtrl+%d", index))).Style(style.FontSize(12), style.TextColor(pal.textMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			}, func() {
				// The name gives way to these, never they to the name.
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(ago(s.Since, c.Now())).Style(style.FontSize(12.5), style.TextColor(pal.textFaint), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
			})
		}
		trailing := func() {
			// Close takes the status's fixed slot, so hovering moves no text.
			ui.Box().Key("trailing").Style(style.Width(20), style.Height(20), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Show(func() bool { return !hovered.Get() }, func() {
					statusIconP(pal, s.Status, s.Unread, s.Progress, 15)
				}, func() {
					b := ui.ButtonBase().Key("close").Style(style.Width(20), style.Height(20), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted), style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text))).
						Label(locales.ActionCloseSession()).Tooltip(locales.ActionCloseSession())
					b.Children(func() { ui.Icon(closeIcon).Style(style.Width(13), style.Height(13)) })
					b.OnClick(func() {
						id := s.ID
						a.defer_(func() { a.closeSession(id, true) })
					})
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if detailed {
			// The name, the time and the status over what the session is
			// at, on a line of the whole row's width, so that a long
			// branch reads as far as it can.
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					name()
					ui.Spacer()
					when()
					trailing()
				})
				line, msg := rowDetail(s, g, a.hostOf(s.ID).shortDir(s.WorkDir()))
				fg := pal.textFaint
				if msg {
					fg = pal.textMuted
				}
				// TODO(mygo 1.0): .TextColor(fg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(line).Style(style.FontSize(12), style.TextColor(fg), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			})
		} else {
			name()
			// A branch of its own, as an agent's in a worktree, by the name.
			// It gives way in a narrow row, down to its ellipsis, rather
			// than push the time and the status out of the row: a time
			// reads wider in some languages than in English.
			if b := offBranch(g); b != "" {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(b).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(3), style.MinWidth(0), style.MaxWidth(120))
			}
			ui.Spacer()
			when()
			trailing()
		}
	})
	if expanded {
		for i := range s.Panes {
			a.paneRow(pal, s, &s.Panes[i], detailed)
		}
	}
}

// panesToggle is a split session's count of panes by its name, which
// shows or hides them under its row.
func (a *App) panesToggle(pal *palette, s *proto.Session, expanded bool) {
	label := locales.SidebarShowPanes()
	if expanded {
		label = locales.SidebarHidePanes()
	}
	// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	b := ui.ButtonBase().Key("panes").Style(style.Height(18), style.Padding(0, 4), style.Gap(2), style.Radius(5), style.Align(style.Center), style.NoShrink(true), style.TextColor(pal.textFaint)).Label(label).Tooltip(label)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	b.Style(style.Hover(style.Background(pal.chip), style.TextColor(pal.text)))
	b.OnClick(func() {
		id := s.ID
		a.defer_(func() { a.toggleSessionPanes(id) })
	})
	b.Children(func() {
		ui.Textf("%d", len(s.Panes)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.SingleLine(true))
		chev := ui.Icon(chevronIcon).Style(style.Width(9), style.Height(9))
		chev.Style(style.Rotate(90*b2f(expanded)), ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}))
	})
}

// paneRow is a pane of an expanded split session, under its row: its
// program, its name, where it works and its status. A click shows the
// session with that pane focused.
func (a *App) paneRow(pal *palette, s *proto.Session, p *proto.Pane, detailed bool) {
	sid, pid := s.ID, p.ID
	h := a.hostOf(sid)
	// The pane's program under the session's, its name under the
	// session's name.
	inset := float32(rowInset + 14 + 10)
	if detailed {
		inset += 2
	}
	row := ui.Row().Key(sid+"/"+pid).Style(style.Height(28), style.Padding(0, 10, 0, inset), style.Gap(8), style.Align(style.Center), style.Radius(7), style.Margin(0, 0, 1, 0))
	focused := s.ID == a.selected && a.focusOf(s) == pid
	if focused {
		row.Style(style.Background(pal.rowSelected))
	} else {
		row.Style(style.Hover(style.Background(pal.rowHover)))
	}
	if pal.dark {
		row.Style(style.BorderWidth(1), style.BorderColor(style.Transparent))
	}
	if h.remote() && h.conn != connReady {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		row.Style(ui.LiveOpacity(0.55))
	}
	row.OnClick(func() {
		a.defer_(func() {
			s := a.session(sid)
			if s == nil || s.PaneByID(pid) == nil {
				return
			}
			a.setFocus(s, pid)
			a.selectSession(sid)
			a.focusPane(pid)
		})
	})
	// Where it works: a branch other than the default, else a folder
	// other than the session's.
	dir := h.shortDir(p.WorkDir())
	where := ""
	if b := offBranch(p.Git); b != "" {
		where = b
	} else if p.WorkDir() != s.WorkDir() && p.WorkDir() != "" {
		where = proto.DirName(p.WorkDir())
	}
	tip := dir
	if p.Message != "" {
		tip = p.Message + "\n" + tip
	}
	row.OnHover(pointerTooltip(row, "tip-"+sid+"/"+pid, tip))
	row.ContextMenu(func(m *ui.Menu) {
		if s.Zoomed != pid {
			m.Item(locales.ActionZoomPane()).OnClick(func() {
				a.defer_(func() {
					if s := a.session(sid); s != nil && s.PaneByID(pid) != nil {
						a.zoomPane(s, pid)
						a.selectSession(sid)
					}
				})
			})
		}
		m.Item(locales.PaneClose()).OnClick(func() {
			a.defer_(func() { a.closePane(a.session(sid), pid, true) })
		})
	})
	row.Children(func() {
		ui.Icon(programIcon(p)).Style(style.Width(13), style.Height(13), style.TextColor(programColor(pal, p)), style.NoShrink(true))
		nameColor := pal.textMuted
		if focused || p.Unread {
			nameColor = pal.text
		}
		ui.Text(p.PaneName()).Style(style.FontSize(12.5), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0), style.TextColor(nameColor))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if where != "" && where != p.PaneName() {
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(where).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(3), style.MinWidth(24), style.MaxWidth(100))
		}
		ui.Spacer()
		statusIconP(pal, p.Status, p.Unread, p.Progress, 13)
	})
}

// rowDetail is the second line of a session's detailed row: its program's
// status message, else its worktree's branch and changes, else its folder,
// dir. msg tells it is a message, which reads stronger than the others.
func rowDetail(s *proto.Session, g *proto.GitInfo, dir string) (line string, msg bool) {
	if s.Message != "" {
		// A notification's text can run over lines: the row has one.
		return strings.Join(strings.Fields(s.Message), " "), true
	}
	if g != nil {
		return gitSummary(g), false
	}
	return dir, false
}

// renameStarted keeps a rename from ending in the frame it began in,
// before its input took the focus.
func (a *App) renameStarted() bool {
	if a.renameFrames < 3 {
		a.renameFrames++
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		a.bump()
		return false
	}
	return true
}

// renameField is the in-place field that edits a session's or project's
// name. It keeps the name in a signal so typing does not rebuild the view,
// and commits when the field is submitted or loses the focus.
func (a *App) renameField(key string, size float32, weight int, cancel, commit func()) *ui.TextInputElement {
	sig := ui.NewSignal(a.renameBuf)
	done := func(fn func()) {
		fn()
		a.bump()
	}
	in := ui.TextInputBase(sig)
	in.Key(key).Style(style.Grow(1), style.MinWidth(0), style.FontSize(size)).AutoFocus()
	if weight != 0 {
		in.Style(style.FontWeight(weight))
	}
	in.OnChange(func() { a.renameBuf = sig.Peek() })
	in.OnSubmit(func() { done(commit) })
	in.OnShortcut(0, ui.KeyEscape, func() { done(cancel) })
	in.OnFocusLeave(func() {
		if a.renameStarted() {
			done(commit)
		}
	})
	return in
}

func (a *App) sessionMenu(m *ui.Menu, s *proto.Session) {
	id := s.ID
	a.menuShortcut(m.Item(locales.SessionRename()).OnClick(func() { a.startRename(id) }), "session.rename")
	if s.Status == proto.Exited {
		m.Item(locales.CommonRestart()).OnClick(func() {
			a.restartSession(id)
		})
	}
	if s.Unread {
		m.Item(locales.SessionMarkRead()).OnClick(func() {
			a.call(id, "view", proto.ViewParams{ID: id}, func(error) { a.hostOf(id).viewSent = nil; a.reportView() })
		})
	}
	h := a.hostOf(id)
	m.Submenu(locales.SessionMoveToProject(), func(m *ui.Menu) {
		// A session moves among its host's projects alone.
		for _, p := range a.projectsOf(h) {
			m.Item(p.Name).Checked(p.ID == s.Project).Disabled(p.ID == s.Project).OnClick(func() {
				pid := p.ID
				a.defer_(func() { a.moveSession(id, pid) })
			})
		}
	})
	m.Separator()
	// TODO(mygo 1.0): this handler changes a.copyText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	m.Item(locales.SessionCopyId()).OnClick(func() {
		a.copy(id)
	})
	m.Item(locales.SessionCopyDirectory()).Disabled(s.WorkDir() == "").OnClick(func() {
		a.copy(s.WorkDir())
	})
	m.Item(locales.SessionRevealIn(fileManager())).Disabled(s.WorkDir() == "" || h.remote()).OnClick(func() {
		a.openLink(id, s.WorkDir())
	})
	m.Separator()
	a.menuShortcut(m.Item(locales.ActionCloseSession()).OnClick(func() {
		a.defer_(func() { a.closeSession(id, true) })
	}), "session.close")
}

// sidebarFooter is the sidebar's foot: the buttons for projects, the
// palette and Settings; then, at the right, what across the sessions
// wants a look, each a button going to the next session of it, and
// nothing while nothing does, or the connection to kerod while there is
// none.
func (a *App) sidebarFooter(pal *palette) {
	ui.Row().Style(style.Height(36), style.NoShrink(true), style.Padding(0, 12, 4, 12), style.Gap(2), style.Align(style.Center)).DragWindow().Children(func() {
		iconButton("open-project", folderIcon, a.tip(locales.ActionOpenProject(), "project.open"), pal, a.openProject)
		iconButton("palette", searchIcon, a.tip(locales.ActionGoToSession(), "palette.open"), pal, a.openPalette)
		iconButton("settings", gearIcon, a.tip(locales.SettingsTitle(), "settings.open"), pal, func() { a.openSettings("") })
		ui.Spacer()
		switch a.local().conn {
		case connReady:
			if a.daemonStale() {
				a.restartChip(pal)
			}
			waiting := func(s *proto.Session) bool { return s.Status == proto.Waiting }
			working := func(s *proto.Session) bool { return s.Status == proto.Working }
			done := func(s *proto.Session) bool { return s.Status == proto.Idle && s.Unread }
			a.footerChip(pal, proto.Waiting, false, waiting, pal.attention, locales.FooterNeedsYou, a.tip(locales.FooterGoToIt(), "session.attention"), a.jumpToAttention)
			a.footerChip(pal, proto.Working, false, working, pal.textMuted, locales.FooterWorking, locales.FooterGoToIt(), nil)
			a.footerChip(pal, proto.Idle, true, done, pal.textMuted, locales.FooterDone, locales.FooterGoToIt(), nil)
		case connConnecting:
			a.footerNote(pal, pal.textFaint, locales.StatusConnecting())
		default:
			a.footerNote(pal, pal.danger, locales.StatusDisconnected())
		}
	})
}

// footerChip counts the sessions that are, by is, as their rows' status
// icon and the count, in fg; a click goes to the next of them, by jump,
// or else after the one shown. one and many word its label and tooltip,
// as "%d session needs you". It shows nothing while none is.
func (a *App) footerChip(pal *palette, st proto.Status, unread bool, is func(*proto.Session) bool, fg style.Color, say func(int) string, hint string, jump func()) {
	n := 0
	for i := range a.st.Sessions {
		// A host the app lost says nothing new, as for the Dock's badge.
		if h := a.hostOf(a.st.Sessions[i].ID); h.remote() && h.conn != connReady {
			continue
		}
		if is(&a.st.Sessions[i]) {
			n++
		}
	}
	if n == 0 {
		return
	}
	words := say(n)
	b := ui.ButtonBase().Key("chip-"+string(st)).Style(style.Height(24), style.Padding(0, 8, 0, 6), style.Gap(5), style.Radius(12), style.Align(style.Center)).
		Label(words).Tooltip(words + " · " + hint)
	b.Style(style.Hover(style.Background(pal.rowHover)))
	b.Children(func() {
		statusIcon(pal, st, unread, 12)
		ui.Textf("%d", n).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(fg), style.FontFeatures("tnum"))
	})
	// TODO(mygo 1.0): this handler changes jump, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		if jump == nil {
			jump = func() { a.jumpTo(is) }
		}
		jump()
	})
}

// restartChip offers to restart kerod into this version of Kero, while it
// runs another.
func (a *App) restartChip(pal *palette) {
	b := ui.ButtonBase().Key("chip-restart").Style(style.Height(24), style.Padding(0, 8, 0, 8), style.Gap(6), style.Radius(12), style.Align(style.Center)).
		Label(locales.CommonRestartService()).Tooltip(locales.UpdateRestartTip())
	b.Style(style.Hover(style.Background(pal.rowHover)))
	b.Children(func() {
		// TODO(mygo 1.0): .Background(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.attention))
		// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.CommonRestartService()).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(pal.attention), style.SingleLine(true))
	})
	b.OnClick(func() {
		a.offerRestart()
	})
}

// footerNote says how the connection to kerod is, by a dot.
func (a *App) footerNote(pal *palette, dot style.Color, label string) {
	ui.Row().Style(style.Gap(7), style.Padding(0, 6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.SingleLine(true)).
			Tooltip(locales.FooterServiceTip())
	})
}

// ago is how long ago a time in Unix milliseconds was, shortly, as
// proto.Ago writes it, in the language the app shows.
func ago(ms int64, now time.Time) string {
	if ms == 0 {
		return ""
	}
	d := now.Sub(time.UnixMilli(ms))
	switch {
	case d < time.Minute:
		return locales.AgoNow()
	case d < time.Hour:
		return locales.AgoMinutes(int(d / time.Minute))
	case d < 24*time.Hour:
		return locales.AgoHours(int(d / time.Hour))
	case d < 7*24*time.Hour:
		return locales.AgoDays(int(d / (24 * time.Hour)))
	}
	return locales.AgoWeeks(int(d / (7 * 24 * time.Hour)))
}

// statusIcon draws a session's status, as the sidebar shows it: a ring
// turning while it works, an amber ring when it needs the user, a filled
// check when it finished unseen, a faint check once seen.
func statusIcon(pal *palette, st proto.Status, unread bool, size float32) ui.Element {
	return statusIconP(pal, st, unread, -1, size)
}

// statusIconP is statusIcon with a program's progress (OSC 7501), 0–100,
// which a working ring fills instead of turning; -1 for none.
func statusIconP(pal *palette, st proto.Status, unread bool, progress int, size float32) ui.Element {
	box := ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true))
	switch {
	case st == proto.Working:
		box.Label(locales.StatusWorking())
	case st == proto.Waiting:
		box.Label(locales.StatusNeedsYou())
	case st == proto.Exited:
		box.Label(locales.StatusExited())
	case st == proto.Failed:
		box.Label(locales.StatusFailed())
	case unread:
		box.Label(locales.StatusDone())
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H)/2 - 1
		switch {
		case st == proto.Working && progress >= 0:
			var track ui.Path
			track.Circle(cx, cy, rad)
			p.StrokePath(&track, 1.7, pal.text.Alpha(0.13))
			// From the top, clockwise: the circle starts at 3 o'clock.
			p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, max(0.02, float32(progress)/100)), 1.7, pal.text)
			})
		case st == proto.Working:
			var track ui.Path
			track.Circle(cx, cy, rad)
			p.StrokePath(&track, 1.7, pal.text.Alpha(0.13))
			p.AnimationFrame()
			deg := float32(p.Now().UnixMilli()%1000) / 1000 * 360
			p.Transform(ui.Rotation(deg).Around(cx, cy), func() {
				var arc ui.Path
				arc.Circle(cx, cy, rad)
				p.StrokePath(arc.Trim(0, 0.3), 1.7, pal.text)
			})
		case st == proto.Waiting:
			var ring ui.Path
			ring.Circle(cx, cy, rad)
			p.StrokePath(&ring, 1.7, pal.attention)
			p.AnimationFrame()
			pulse := float32(0.5 + 0.5*math.Sin(float64(p.Now().UnixMilli()%1600)/1600*2*math.Pi))
			var dot ui.Path
			dot.Circle(cx, cy, rad*0.42)
			p.FillPath(&dot, pal.attention.Alpha(0.65+0.35*pulse))
		case st == proto.Failed:
			var disc ui.Path
			disc.Circle(cx, cy, rad+0.5)
			col := pal.danger
			if !unread {
				col = pal.danger.Alpha(0.75)
			}
			p.FillPath(&disc, col)
			p.Line(cx, cy-rad*0.45, cx, cy+rad*0.08, 1.7, pal.onDone)
			var dot ui.Path
			dot.Circle(cx, cy+rad*0.42, 1)
			p.FillPath(&dot, pal.onDone)
		case st == proto.Exited:
			col := pal.textFaint
			if unread {
				col = pal.danger
			}
			var ring ui.Path
			ring.Circle(cx, cy, rad)
			p.StrokePath(&ring, 1.5, col)
			k := rad * 0.38
			p.Line(cx-k, cy-k, cx+k, cy+k, 1.5, col)
			p.Line(cx+k, cy-k, cx-k, cy+k, 1.5, col)
		case unread:
			var disc ui.Path
			disc.Circle(cx, cy, rad+0.5)
			p.FillPath(&disc, pal.done)
			check := (&ui.Path{}).MoveTo(cx-rad*0.42, cy+0.2).LineTo(cx-rad*0.08, cy+rad*0.36).LineTo(cx+rad*0.46, cy-rad*0.34)
			p.StrokePath(check, 1.6, pal.onDone)
		default:
			check := (&ui.Path{}).MoveTo(cx-rad*0.62, cy+0.4).LineTo(cx-rad*0.12, cy+rad*0.5).LineTo(cx+rad*0.66, cy-rad*0.46)
			p.StrokePath(check, 1.5, pal.textFaint)
		}
	})
	return box
}

// --- the card ---

// workSession is the session whose panes the window shows, nil for none:
// a message shows in their place.
func (a *App) workSession() *proto.Session {
	s := a.session(a.selected)
	if s == nil || a.hostOf(s.ID).conn == connVersion || !a.loaded {
		return nil
	}
	return s
}

func (a *App) card(pal *palette, bar ui.TitleBar, shown float32) {
	s := a.session(a.selected)
	h := a.local()
	if s != nil {
		h = a.hostOf(s.ID)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s := a.workSession(); s != nil {
		v := a.viewOf(s)
		if v == nil {
			a.panes(pal, bar, shown, s, true)
			return
		}
		// The panes, then the viewer.
		row := ui.Row().Key("with-side").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Ref(a.paneRef("with-side"))
		w := a.side.rowW
		row.Children(func() {
			ui.Column().Key("panes").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
				a.panes(pal, bar, shown, s, false)
			})
			a.sideEdge(pal, w)
			a.viewerCard(pal, s, v, a.sideWidth(w))
		})
		return
	}
	// No session: one card, for what the app has to say.
	// TODO(mygo 1.0): .Background(pal.card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	card := paned(ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Radius(14), style.Background(pal.card)), pal).Style(style.Overflow(style.Clip))
	card.Children(func() {
		left := a.chrome.headerPad
		// TODO(mygo 1.0): .Padding(left) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Height(headerH), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 10, 0, left)).DragWindow().Children(func() {
			if shown < 0.5 {
				// TODO(mygo 1.0): .Left(a.chrome.buttonsLeft(bar)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(style.Position(style.Absolute), style.Left(a.chrome.buttonsLeft(bar)), style.Top(0), style.Bottom(0), style.Align(style.Center), style.Gap(2), style.Opacity(1-2*shown)).Children(func() {
					iconButton("show-sidebar", sidebarIcon, a.tip(locales.SidebarShow(), "sidebar.toggle"), pal, a.toggleSidebar)
					iconButton("new-session-2", plusIcon, a.tip(locales.ActionNewSession(), "session.new"), pal, func() { a.newSession("") })
				})
			}
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Kero").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(pal.text))
			ui.Spacer()
			a.controlsRoom(0)
		})
		ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case h.conn == connVersion && h.remote():
				a.message(pal, locales.HostVersionTitle(h.name), a.hostVersionDetail(h), locales.HostUpdateAction(h.name), func() { a.offerHostUpdate(h) })
			case h.conn == connVersion:
				a.message(pal, locales.UpdatedTitle(), locales.UpdatedDetail(), locales.CommonRestartService(), a.restartDaemon)
			case h.conn == connFailed && h.cl == nil && !h.remote():
				a.message(pal, locales.ConnCantReach(), h.err, locales.CommonTryAgain(), func() { h.retries = 0; h.conn = connConnecting; a.connect() })
			case !a.loaded:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Spinner().Label(locales.StatusConnectingLabel())
				})
			default:
				a.emptyState(pal)
			}
		})
	})
}

func (a *App) message(pal *palette, title, detail, action string, fn func()) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24)).Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(style.FontSize(17), style.FontWeight(600), style.TextColor(pal.text))
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(detail).Style(style.FontSize(13), style.TextColor(pal.textMuted), style.MaxWidth(420), style.TextAlign(style.Center), style.LineHeight(1.4))
		if action != "" {
			ui.Box().Style(style.Height(8))
			a.button("msg-action", action, "", true, pal, fn)
		}
	})
}

func (a *App) emptyState(pal *palette) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(0), style.Padding(24)).Children(func() {
		// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(52), style.Height(52), style.Radius(14), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.chip), style.TextColor(pal.textMuted), style.Margin(0, 0, 18, 0)).Children(func() {
			ui.Icon(terminalIcon).Style(style.Width(26), style.Height(26))
		})
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.EmptyTitle()).Style(style.FontSize(19), style.FontWeight(650), style.TextColor(pal.text))
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.EmptyDetail()).
			Style(style.FontSize(13.5), style.TextColor(pal.textMuted), style.MaxWidth(380), style.TextAlign(style.Center), style.LineHeight(1.45), style.Margin(8, 0, 22, 0))
		ui.Row().Style(style.Gap(10)).Children(func() {
			a.button("empty-new", locales.ActionNewSession(), a.keys("session.new"), true, pal, func() { a.newSession("") })
			a.button("empty-open", locales.ActionOpenProject(), a.keys("project.open"), false, pal, a.openProject)
		})
		// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Margin(40, 0, 0, 0), style.Padding(14, 16), style.Gap(6), style.Radius(10), style.Background(pal.chip), style.MaxWidth(420)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.EmptyForAgents()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.textMuted))
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("kero new -n review -- claude\nkero prompt review \"run the tests and fix them\"\nkero wait review && kero read review").
				Style(style.Font("monospace"), style.FontSize(12), style.TextColor(pal.text), style.LineHeight(1.5)).Selectable()
		})
	})
}
