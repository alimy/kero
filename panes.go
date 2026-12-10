package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

const paneGap = 8 // between panes, where the divider is

// paneRef returns the handle a pane's terminal binds, which its focus
// follows.
func (a *App) paneRef(id string) *ui.Element {
	if a.refs == nil {
		a.refs = map[string]*ui.Element{}
	}
	h := a.refs[id]
	if h == nil {
		h = &ui.Element{}
		a.refs[id] = h
	}
	return h
}

// focusOf returns the pane of a session the user is in.
func (a *App) focusOf(s *proto.Session) string {
	if id := a.focus[s.ID]; id != "" && s.PaneByID(id) != nil {
		return id
	}
	if p := s.FocusPane(); p != nil {
		return p.ID
	}
	return ""
}

// shownPanes returns the panes of a session the window shows, as panes
// lays them out: the zoomed one alone, or the one the user is in without
// a layout.
func shownPanes(s *proto.Session) []string {
	p := s.PaneByID(s.Zoomed)
	if p == nil && s.Layout != nil && len(s.Panes) > 1 {
		ids := make([]string, len(s.Panes))
		for i, p := range s.Panes {
			ids[i] = p.ID
		}
		return ids
	}
	if p == nil {
		p = s.FocusPane()
	}
	if p == nil {
		return nil
	}
	return []string{p.ID}
}

// setFocus moves the user into a pane, and tells kerod, which remembers it.
func (a *App) setFocus(s *proto.Session, pane string) {
	if a.focus == nil {
		a.focus = map[string]string{}
	}
	if a.focus[s.ID] == pane && s.Focus == pane {
		return
	}
	a.focus[s.ID] = pane
	s.Focus = pane
	if s.Zoomed != "" {
		s.Zoomed = pane
	}
	a.ensureTerm(pane)
	a.touch(pane)
	a.call(s.ID, "focus", proto.FocusParams{Session: s.ID, Pane: pane}, nil)
}

// focusPane gives the keyboard to a pane, and remembers which pane has
// it: a pane that goes away takes the keyboard with it (#390).
func (a *App) focusPane(id string) {
	a.keyPane = id
	a.paneRef(id).Focus()
}

// focusGone gives the keyboard to the pane the user is in, when the pane
// that had it is gone: a pane whose program exited, and that kerod closed,
// takes the keyboard with it (#390).
func (a *App) focusGone() {
	// The panes that are gone leave the focus to the pane that took their
	// place: kerod's, which the app follows.
	for i := range a.st.Sessions {
		s := &a.st.Sessions[i]
		id := a.focus[s.ID]
		if id == "" || s.PaneByID(id) != nil {
			continue
		}
		if p := s.FocusPane(); p != nil {
			a.focus[s.ID] = p.ID
		} else {
			delete(a.focus, s.ID)
		}
	}
	if a.keyPane == "" || a.paneAlive(a.keyPane) {
		return
	}
	// The keyboard the pane that is gone had goes to the pane the user is
	// in now.
	a.keyPane = ""
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.focusPane(id)
		}
	}
}

// paneAlive tells whether a pane is one the app knows.
func (a *App) paneAlive(id string) bool {
	for i := range a.st.Sessions {
		if a.st.Sessions[i].PaneByID(id) != nil {
			return true
		}
	}
	return false
}

// focusTerminal gives the keyboard to the pane the user is in.
func (a *App) focusTerminal() {
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.focusPane(id)
		}
		a.claimShown()
	}
}

// keepsFocus tells whether a drag should leave the keyboard in the pane
// the user is in. A browser's page cannot hold it while a button is
// down: given the keyboard back, it takes the mouse capture with it, and
// the drag ends (#394). So the drag gives the keyboard up, and
// restoreFocus gives it back when the drag is over.
func (a *App) keepsFocus() bool {
	s := a.session(a.selected)
	if s == nil {
		return true
	}
	id := a.focusOf(s)
	return id == "" || !a.isBrowser(id)
}

// restoreFocus gives the pane the user is in the keyboard a drag took.
func (a *App) restoreFocus() {
	if s := a.session(a.selected); s != nil {
		if id := a.focusOf(s); id != "" {
			a.paneRef(id).Focus()
		}
	}
}

// handlePress tells that a drag handle has the pointer, and gives the pane
// the user is in its keyboard back when the handle lets it go. A browser's
// page cannot hold the keyboard while the button is down (#394): the press
// takes it, and a click without a drag must not take it for good (#398).
func (a *App) handlePress(key string, down bool) {
	// The press lasts wherever the pointer goes, so a drag on its way
	// does not give the keyboard back before it is over.
	if down {
		a.pressHandle = key
		return
	}
	if a.pressHandle != key {
		return
	}
	a.pressHandle = ""
	if !a.keepsFocus() {
		// The pane the user is in takes the keyboard back, which the
		// press took from it.
		a.restoreFocus()
	}
}

// panes shows a session's panes in their layout: the zoomed one alone.
// right tells that they reach the window's right edge, which the side
// panel takes while it shows.
func (a *App) panes(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, right bool) {
	multi := len(s.Panes) > 1
	if z := s.PaneByID(s.Zoomed); z != nil || s.Layout == nil || !multi {
		p := z
		if p == nil {
			p = s.FocusPane()
		}
		if p != nil {
			a.paneCard(pal, bar, shown, s, p, true, true, right, multi)
		}
		return
	}
	a.layoutNode(pal, bar, shown, s, s.Layout, "", true, true, right)
}

func (a *App) layoutNode(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, l *proto.Layout, path string, top, left, right bool) {
	if l.Leaf() {
		if p := s.PaneByID(l.Pane); p != nil {
			a.paneCard(pal, bar, shown, s, p, top, left, right, true)
		}
		return
	}
	ratio := float32(l.Ratio)
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	// Row and Column each build an element, so make only the one used: a
	// Row made and replaced would stay, an empty sibling under the key.
	key := "split-" + s.ID + path
	var box ui.Element
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if l.Row {
		box = ui.Row().Key(key)
	} else {
		box = ui.Column().Key(key)
	}
	box.Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Ref(a.paneRef(key))
	ratioSig := a.layoutRatio(key, ratio)
	box.Children(func() {
		ui.Column().Key("a").Style(style.Grow(ratioSig), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.layoutNode(pal, bar, shown, s, l.A, path+"a", top, left, right && !l.Row)
		})
		a.divider(pal, s, l, key, ratioSig)
		ui.Column().Key("b").Style(style.Grow(func() float32 { return 1 - ratioSig.Get() }), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.layoutNode(pal, bar, shown, s, l.B, path+"b", top && l.Row, left && !l.Row, right)
		})
	})
}

// layoutRatio keeps a split's ratio in a signal the view follows, so that
// dragging its divider moves it without rebuilding the view.
func (a *App) layoutRatio(key string, initial float32) *ui.Signal[float32] {
	if a.layoutRatios == nil {
		a.layoutRatios = map[string]*ui.Signal[float32]{}
	}
	ratio := a.layoutRatios[key]
	if ratio == nil {
		ratio = ui.NewSignal(initial)
		a.layoutRatios[key] = ratio
	}
	return ratio
}

// divider is the gap between two panes, which a drag moves.
func (a *App) divider(pal *palette, s *proto.Session, l *proto.Layout, key string, ratio *ui.Signal[float32]) {
	// A drag leaves the keyboard in the pane the user is in, unless that
	// pane is a browser: its page cannot hold it while the button is down.
	d := ui.Box().Key("div").Style(style.NoShrink(true))
	if a.keepsFocus() {
		d.KeepFocus()
	}
	if l.Row {
		d.Style(style.Width(paneGap), style.Cursor(style.CursorResizeColumn))
	} else {
		d.Style(style.Height(paneGap), style.Cursor(style.CursorResizeRow))
	}
	// A short grip, so the gap shows it moves.
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	d.OnHover(hovered.Set)
	d.Draw(func(p *ui.Painter, r ui.Rect) {
		if !hovered.Peek() && !pressed.Peek() {
			return
		}
		if l.Row {
			p.Fill(ui.Rect{X: r.X + r.W/2 - 1.5, Y: r.Y + r.H/2 - 18, W: 3, H: 36}, pal.textFaint.Alpha(0.7), 1.5)
		} else {
			p.Fill(ui.Rect{X: r.X + r.W/2 - 18, Y: r.Y + r.H/2 - 1.5, W: 36, H: 3}, pal.textFaint.Alpha(0.7), 1.5)
		}
	})
	ui.Effect(func() {
		hovered.Get()
		pressed.Get()
		d.Repaint()
	})
	reset := func() {
		l.Ratio = 0.5
		ratio.Set(0.5)
		a.call(s.ID, "layout", proto.LayoutParams{Session: s.ID, Layout: s.Layout.Clone()}, nil)
	}
	d.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			pressed.Set(true)
			a.handlePress(key, true)
			if ev.Clicks > 1 {
				reset()
				return
			}
			r := ratio.Peek()
			if r <= 0 || r >= 1 {
				r = 0.5
			}
			a.layoutDrag.session, a.layoutDrag.split = s.ID, key
			a.layoutDrag.ratio, a.layoutDrag.x, a.layoutDrag.y = float64(r), ev.Window.X, ev.Window.Y
		case ui.PointerMove:
			if a.layoutDrag.split != key {
				return
			}
			// The ratio shares out the room the panes take, the split's
			// less the divider's. The window's coordinates keep the drag
			// steady as the divider moves under the pointer.
			b := a.paneRef(key).Bounds()
			size, delta := b.W-paneGap, ev.Window.X-a.layoutDrag.x
			if !l.Row {
				size, delta = b.H-paneGap, ev.Window.Y-a.layoutDrag.y
			}
			if size <= 0 {
				return
			}
			// The ratio goes on past its bounds, unclamped, so the divider
			// comes back as the pointer comes back to it.
			a.layoutDrag.ratio += float64(delta / size)
			r := float32(math.Min(math.Max(a.layoutDrag.ratio, 0.12), 0.88))
			l.Ratio = float64(r)
			ratio.Set(r)
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
			if ev.Kind == ui.PointerCancel {
				a.handlePress(key, false)
				return
			}
			// Only the divider dragged saves the layout: another of the same
			// session would save it every frame of the drag.
			if a.layoutDrag.split == key {
				a.layoutDrag.session, a.layoutDrag.split = "", ""
				a.call(s.ID, "layout", proto.LayoutParams{Session: s.ID, Layout: s.Layout.Clone()}, nil)
			}
			// The handle has the pointer, or had it and let it go: the pane
			// the user is in takes the keyboard back, which the press took
			// from it (#398).
			a.handlePress(key, false)
		}
	})
}

// paneCard is a pane: a card with a header and the terminal. top, left and
// right tell that it touches the window's edges, where the header drags
// the window, keeps clear of the traffic lights on macOS, and keeps room
// for the window controls elsewhere (controlsRoom).
func (a *App) paneCard(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, p *proto.Pane, top, left, right, multi bool) {
	focused := p.ID == a.focusOf(s)
	bg := pal.card
	// A browser's page stays opaque, so its toolbar does too, and neither
	// fades: a page is read, not typed into, from beside it.
	if multi && !focused && !p.Browser() && a.set.DimUnfocused {
		bg = pal.cardDim
	}
	card := ui.Column().Key("pane-"+p.ID).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Radius(14), style.Overflow(style.Clip), style.Background(bg), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond}, Colors: true})).Ref(a.paneRef("card-" + p.ID))
	paned(card, pal)
	hovered, overControls := ui.NewSignal(false), ui.NewSignal(false)
	card.OnHover(func(in bool) {
		hovered.Set(in)
		if !in {
			overControls.Set(false)
			if a.hoverPane == p.ID {
				a.hoverPane = ""
			}
		}
	})
	card.OnPointerMove(func(x, y float32) {
		// As the window controls over its header were its own
		// (underControls).
		if top && right {
			overControls.Set(y < headerH && x >= a.paneRef("card-"+p.ID).Bounds().W-(controlsW+10))
		}
		if a.set.FocusFollowsMouse && multi {
			a.followMouse(s, p, card, x, y, hovered.Peek(), focused)
		}
	})
	hoveredNow := func() bool { return hovered.Get() || overControls.Get() }
	// The card takes presses: one on its padding, beside the terminal,
	// focuses the pane, rather than going on to what drags the window.
	card.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && !focused {
			a.setFocus(s, p.ID)
			a.focusPane(p.ID)
			a.bump()
		}
	})

	// Another pane dragged over this one: where it would go.
	zone := ui.NewSignal(zoneNone)
	if multi {
		card.OnDragOver(func(d paneDrag, over bool) {
			if !over || d.session != s.ID || d.pane == p.ID {
				zone.Set(zoneNone)
			}
		})
		card.OnDragMove(func(d paneDrag, at ui.Point) {
			if d.session != s.ID || d.pane == p.ID {
				zone.Set(zoneNone)
				return
			}
			b := a.paneRef("card-" + p.ID).Bounds()
			z := zoneAt((at.X-b.X)/max(b.W, 1), (at.Y-b.Y)/max(b.H, 1))
			a.lastZone = z
			zone.Set(z)
		})
		card.OnDrop(func(d paneDrag, at ui.Point) {
			if d.session != s.ID || d.pane == p.ID {
				zone.Set(zoneNone)
				return
			}
			b := a.paneRef("card-" + p.ID).Bounds()
			drop := zoneAt((at.X-b.X)/max(b.W, 1), (at.Y-b.Y)/max(b.H, 1))
			zone.Set(zoneNone)
			sid, target := s.ID, p.ID
			a.defer_(func() { a.movePane(sid, d.pane, target, drop) })
		})
	}

	var dragging *ui.Signal[bool]
	card.Children(func() {
		if p.Browser() {
			// A browser's address bar is its header.
			dragging = a.paneBrowser(pal, bar, shown, s, p, top, left, right, multi, focused, hoveredNow)
		} else {
			dragging = a.paneHeader(pal, bar, shown, s, p, top, left, right, multi, focused, hoveredNow)
			a.paneTerminal(pal, s, p)
		}
		if multi && !p.Browser() && a.set.DimUnfocused {
			// The terminals the user is not in fade, text and all.
			ui.Box().Key("veil").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(pal.veil), style.Opacity(b2f(!focused)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 160 * time.Millisecond}, Opacity: true})).PassThrough(true)
		}
		ui.Dynamic(func() {
			if z := zone.Get(); z != zoneNone {
				a.dropPreview(pal, p.ID, z)
			}
		})
	})

	// The pane dragged sinks back where it was; one just moved springs in
	// at its new place.
	pose := style.Transform{}
	switch {
	case a.arrived[p.ID]:
		pose = style.Transform{Scale: 0.985}
		delete(a.arrived, p.ID)
		a.bump()
	}
	card.Style(style.Pose(func() style.Transform {
		if dragging != nil && dragging.Get() {
			return style.Transform{Scale: 0.985}
		}
		return pose
	}), ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 420 * time.Millisecond, Bounce: 0.18}}, Pose: true}))
}

// followMouse focuses the pane the pointer moves into. Only the pointer
// moving does: a pane that comes under a pointer standing still, as another
// session shows or the layout changes, leaves the focus where the keyboard
// put it. And only going in does, so the keyboard can take the focus from
// the pane the pointer rests in.
func (a *App) followMouse(s *proto.Session, p *proto.Pane, card ui.Element, x, y float32, hovered, focused bool) {
	b := a.paneRef("card-" + p.ID).Bounds()
	at := [2]float32{b.X + x, b.Y + y}
	moved := at != a.hoverAt
	a.hoverAt = at
	// A press begun in another pane, as a selection dragged on past its
	// edge, does not hover this one.
	if !hovered || a.hoverPane == p.ID {
		return
	}
	a.hoverPane = p.ID
	if moved && !focused {
		a.setFocus(s, p.ID)
		a.focusPane(p.ID)
		a.bump()
	}
}

// paneDrag is a pane dragged by its title to another place.
type paneDrag struct{ session, pane string }

// dropZone is where a pane dropped on another goes: beside it, on a side,
// or in its place, which the other takes (swap).
type dropZone int

const (
	zoneNone dropZone = iota
	zoneLeft
	zoneRight
	zoneUp
	zoneDown
	zoneSwap
)

// zoneAt returns the zone under the pointer, at u, v of a pane (0 to 1):
// its middle swaps, else the nearest edge.
func zoneAt(u, v float32) dropZone {
	if u > 0.3 && u < 0.7 && v > 0.3 && v < 0.7 {
		return zoneSwap
	}
	best, zone := u, zoneLeft
	for _, e := range []struct {
		d float32
		z dropZone
	}{{1 - u, zoneRight}, {v, zoneUp}, {1 - v, zoneDown}} {
		if e.d < best {
			best, zone = e.d, e.z
		}
	}
	return zone
}

func (z dropZone) side() string {
	return [...]string{"", "left", "right", "up", "down", ""}[z]
}

// dropPreview shows, over the pane under the pointer, the room the
// dragged pane would take, gliding from zone to zone, with what dropping
// does.
func (a *App) dropPreview(pal *palette, target string, zone dropZone) {
	c := ui.Current()
	key := target
	a.previewShown = true
	if a.previewKey != key {
		a.previewKey, a.previewSince = key, c.Now()
	}
	// left, top, width, height in percent of the pane
	r := [...][4]float32{
		zoneLeft:  {0, 0, 50, 100},
		zoneRight: {50, 0, 50, 100},
		zoneUp:    {0, 0, 100, 50},
		zoneDown:  {0, 50, 100, 50},
		zoneSwap:  {0, 0, 100, 100},
	}[zone]
	label, glyph := map[dropZone]string{
		zoneLeft: locales.PaneSplitLeft(), zoneRight: locales.ActionSplitRight(), zoneUp: locales.PaneSplitUp(), zoneDown: locales.ActionSplitDown(), zoneSwap: locales.PaneSwap(),
	}[zone], splitRightIcon
	if zone == zoneUp || zone == zoneDown {
		glyph = splitDownIcon
	}
	if zone == zoneSwap {
		glyph = swapIcon
	}
	fadeIn := min(float32(c.Now().Sub(a.previewSince))/float32(140*time.Millisecond), 1)
	o := ui.Column().Key("drop").Style(
		style.Position(style.Absolute), style.Padding(8), style.Opacity(fadeIn),
		style.Left(style.Percent(r[0])), style.Top(style.Percent(r[1])),
		style.Width(style.Percent(r[2])), style.Height(style.Percent(r[3])),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.12}}, Opacity: true, Position: true, Size: true}),
	).PassThrough(true)
	o.Children(func() {
		room := ui.Column().Style(style.Grow(1), style.Radius(10), style.Align(style.Center), style.Background(pal.accent.Alpha(0.10)), style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 28, Spread: 0, Color: pal.accent.Alpha(0.22), Inset: true}))
		room.Children(func() {
			// The label sits high in the room, clear of the title the
			// pointer carries through its middle.
			ui.Box().Style(style.Height(style.Percent(22)), style.NoShrink(true))
			pill := ui.Row().Style(style.Height(30), style.Padding(0, 12), style.Gap(7), style.Radius(15), style.Align(style.Center), style.Background(pal.accent), style.TextColor(style.Hex("#ffffff")))
			floating(pill, pal).Children(func() {
				ui.Icon(glyph).Style(style.Width(14), style.Height(14))
				ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(600), style.SingleLine(true))
			})
			pill.Style(style.Scale(0.9+0.1*fadeIn), ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}))
		})
	})
}

// movePane puts a pane dropped on another beside it, or in its place.
func (a *App) movePane(sid, pane, target string, zone dropZone) {
	s := a.session(sid)
	if s == nil || s.Layout == nil || zone == zoneNone {
		return
	}
	if zone == zoneSwap {
		s.Layout = s.Layout.Swap(pane, target)
		a.arrived[target] = true
	} else {
		s.Layout = s.Layout.Move(pane, target, zone.side())
	}
	a.arrived[pane] = true
	s.Zoomed = ""
	a.setFocus(s, pane)
	a.focusPane(pane)
	a.call(sid, "layout", proto.LayoutParams{Session: sid, Layout: s.Layout.Clone()}, nil)
}

// paneHeader builds a pane's header, and reports whether its title is
// being dragged.
func (a *App) paneHeader(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, p *proto.Pane, top, left, right, multi, focused bool, hovered func() bool) *ui.Signal[bool] {
	pad := float32(16)
	if top && left {
		// With the sidebar hidden, the header at the window's top left
		// starts after the traffic lights and the sidebar's buttons,
		// which come here.
		pad = a.chrome.headerPad
	}
	h := ui.Row().Key("hdr").Style(style.Height(headerH), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 10, 0, pad), style.Gap(8))
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && !focused {
			a.setFocus(s, p.ID)
			a.focusPane(p.ID)
			a.bump()
		}
	})
	dragging := ui.NewSignal(false)
	h.Children(func() {
		if top && left {
			a.sidebarButtons(pal, bar, shown)
		}
		// The title is the pane's handle: dragged, it takes the pane to
		// another place in the session.
		grip := ui.Row().Key("grip").Style(style.Gap(8), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), style.Height(28), style.Padding(0, 8), style.Margin(0, 0, 0, -8), style.Radius(8))
		if multi {
			grip.Drag(paneDrag{s.ID, p.ID}).Tooltip(locales.PaneDragTip())
			grip.OnDragging(func(in bool) { dragging.Set(in); a.bump() })
			grip.Style(
				style.Cursor(style.CursorGrab),
				style.Hover(style.Background(pal.rowHover)),
				style.Background(func() style.Color {
					if dragging.Get() {
						return pal.popover
					}
					return style.Transparent
				}),
			)
		}
		grip.Children(func() {
			if multi {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if p.Status != proto.Idle || p.Unread {
					statusIconP(pal, p.Status, p.Unread, p.Progress, 13)
				} else {
					// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(programIcon(p)).Style(style.Width(14), style.Height(14), style.TextColor(pal.textFaint))
				}
			}
			title, size := p.PaneName(), float32(13.5)
			if !multi {
				title, size = s.DisplayName(a.set.SessionName), 14
			}
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			name := ui.Text(title).Style(style.FontSize(size), style.FontWeight(600), style.TextColor(pal.text), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(30))
			if multi && !focused && !dragging.Peek() {
				name.Style(style.TextColor(pal.textMuted))
			}
			if !multi {
				name.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Clicks > 1 {
						a.startRename(s.ID)
					}
				})
			}
			// The home directory names itself "~", which the title may
			// already say; another machine's, as scp writes it: devbox:~/api.
			h := a.hostOf(p.ID)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if dir := h.shortDir(p.WorkDir()); dir != title || h.remote() {
				if !h.remote() {
					// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(dir).Style(style.FontSize(13), style.TextColor(pal.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(2), style.MinWidth(0))
				} else {
					// The host's name in its color, as the sidebar's strip
					// marks it: no pane passes for another machine's.
					ui.Row().Key("where").Style(style.Shrink(2), style.MinWidth(0), style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(pal.hostColor(h)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(h.name+":").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(pal.hostColor(h)), style.SingleLine(true), style.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(dir).Style(style.FontSize(13), style.TextColor(pal.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					})
				}
			}
		})
		if p.Git != nil {
			a.gitChip(pal, s, p)
		}
		// The header's empty stretch moves the window, as a title bar
		// does, and zooms it on a double click: the header around it
		// takes clicks, which focus the pane.
		gap := ui.Box().Key("drag").Style(style.Grow(1), style.AlignSelf(style.Stretch))
		if top {
			gap.DragWindow()
		}
		a.paneChips(pal, p, !multi)
		// The button that shows the right sidebar sits by the pane's own,
		// as one row of buttons.
		ui.Row().Key("buttons").Style(style.Align(style.Center)).Children(func() {
			a.paneControls(pal, s, p, func() bool {
				return (hovered() || focused && multi) && !dragging.Get()
			}, multi)
			if top && right {
				a.showRightButton(pal)
			}
		})
		if top && right {
			a.controlsRoom(8)
		}
	})
	return dragging
}

// sidebarButtons are the sidebar's buttons, which the header at the
// window's top left holds while the sidebar hides.
func (a *App) sidebarButtons(pal *palette, bar ui.TitleBar, shown float32) {
	if shown >= 0.5 {
		return
	}
	// TODO(mygo 1.0): .Left(a.chrome.buttonsLeft(bar)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Position(style.Absolute), style.Left(a.chrome.buttonsLeft(bar)), style.Top(0), style.Bottom(0), style.Align(style.Center), style.Gap(2), style.Opacity(1-2*shown)).Children(func() {
		iconButton("show-sidebar", sidebarIcon, a.tip(locales.SidebarShow(), "sidebar.toggle"), pal, a.toggleSidebar)
		iconButton("new-session-2", plusIcon, a.tip(locales.ActionNewSession(), "session.new"), pal, func() { a.newSession("") })
	})
}

// paneControls are a header's buttons acting on its pane, which show while
// the pointer is over it.
func (a *App) paneControls(pal *palette, s *proto.Session, p *proto.Pane, show func() bool, multi bool) {
	ctl := ui.Row().Key("controls").Style(style.Gap(0), style.Align(style.Center))
	ctl.Children(func() {
		ui.Show(show, func() {
			iconButton("split-r", splitRightIcon, a.tip(locales.ActionSplitRight(), "pane.split.right"), pal, func() { a.splitPane(s, p.ID, "right") })
			iconButton("split-d", splitDownIcon, a.tip(locales.ActionSplitDown(), "pane.split.down"), pal, func() { a.splitPane(s, p.ID, "down") })
			if multi {
				sid, pid := s.ID, p.ID
				zoom := func() { a.defer_(func() { a.zoomPane(a.session(sid), pid) }) }
				if s.Zoomed == p.ID {
					iconButton("zoom", unzoomIcon, a.tip(locales.PaneShowAll(), "pane.zoom"), pal, zoom)
				} else {
					iconButton("zoom", zoomIcon, a.tip(locales.ActionZoomPane(), "pane.zoom"), pal, zoom)
				}
				iconButton("close", closeIcon, a.tip(locales.PaneClose(), "pane.close"), pal, func() { a.defer_(func() { a.closePane(a.session(sid), pid, true) }) })
			}
		})
	})
}

// paneChips says what the pane is doing. With several panes the title
// already leads with the status icon, so the chips go without (icon false).
func (a *App) paneChips(pal *palette, p *proto.Pane, icon bool) {
	c := ui.Current()
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch p.Status {
	case proto.Waiting:
		msg := p.Message
		if msg == "" {
			msg = map[string]string{"permission": locales.PaneNeedsPermission(), "question": locales.PaneHasQuestion(), "auth": locales.PaneNeedsSignIn()}[p.Kind]
		}
		if msg == "" {
			msg = locales.StatusNeedsYou()
		}
		chip(pal, pal.attnSoft, pal.attention, func() {
			if icon {
				statusIcon(pal, p.Status, p.Unread, 11)
			}
			ui.Text(msg).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
		})
	case proto.Working:
		chip(pal, pal.chip, pal.textMuted, func() {
			if icon {
				statusIconP(pal, p.Status, false, p.Progress, 11)
			}
			label := ago(p.Since, c.Now())
			if p.Progress >= 0 {
				label = itoa(p.Progress) + "%"
			}
			if p.Message != "" {
				label = p.Message + " · " + label
			}
			ui.Text(label).Style(style.FontSize(12), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
		})
	case proto.Failed:
		chip(pal, pal.danger.Alpha(0.1), pal.danger, func() {
			if icon {
				statusIcon(pal, p.Status, true, 11)
			}
			msg := p.Message
			if msg == "" {
				msg = locales.StatusFailed()
			}
			ui.Text(msg).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
		})
	case proto.Exited:
		chip(pal, pal.danger.Alpha(0.1), pal.danger, func() {
			ui.Text(locales.PaneExited(itoa(p.ExitCode))).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true))
		})
		a.button("restart-"+p.ID, locales.CommonRestart(), "", false, pal, func() { a.restartSession(p.ID) })
	case proto.Idle:
		if p.Message != "" {
			chip(pal, pal.chip, pal.textMuted, func() {
				if icon {
					statusIcon(pal, p.Status, p.Unread, 11)
				}
				ui.Text(p.Message).Style(style.FontSize(12), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(320))
			})
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if p.Process != "" && p.Status != proto.Exited {
		chip(pal, pal.chip, pal.textMuted, func() {
			ui.Text(p.Process).Style(style.FontSize(12), style.SingleLine(true))
		}).Tooltip(locales.PaneForegroundTip())
	}
}

func (a *App) paneTerminal(pal *palette, s *proto.Session, p *proto.Pane) {
	c := ui.Current()
	e := a.terms[p.ID]
	if e == nil {
		a.ensureTerm(p.ID)
		e = a.terms[p.ID]
	}
	// The terminal fills the card under the header: its own padding
	// takes the colors of the cells beside it, so that a full-screen
	// program's background reaches the card's edges.
	body := ui.Box().Key("body").Style(style.Grow(1), style.MinHeight(0))
	// A file or folder of the Files tab dropped on the terminal: its
	// path, as a file dropped from the file manager types it.
	fileOver := ui.NewSignal(false)
	body.OnDragOver(func(_ fileDrag, over bool) { fileOver.Set(over) })
	body.OnDrop(func(d fileDrag, _ ui.Point) {
		fileOver.Set(false)
		sid, pid := s.ID, p.ID
		a.defer_(func() { a.insertPath(sid, pid, d) })
	})
	body.Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case e != nil && e.term != nil:
			ref := a.paneRef(p.ID)
			termAccess(terminal.View(e.term).Key("term").Style(style.Width(style.Fill), style.Height(style.Fill)).Ref(ref), e.term, ref.Focused)
			if link, isPath, at := e.term.HoveredLink(); isPath {
				a.imagePeek(p.ID, link, at, ref.Bounds())
			} else if path, ok := filePeekPath(link, a.hostOf(p.ID).windows()); ok {
				a.imagePeek(p.ID, path, at, ref.Bounds())
			}
			ui.Effect(func() {
				if ref.Focused() && a.focusOf(s) != p.ID {
					a.setFocus(s, p.ID)
				}
			})
			if a.find.pane == p.ID {
				a.findBar(pal, p, e.term)
			}
		case e == nil && a.hostOf(p.ID).remote() && a.hostOf(p.ID).conn != connReady:
			// Shown as it was, until its host is back.
			h := a.hostOf(p.ID)
			switch {
			case h.conn == connConnecting || h.busy != "":
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
					ui.Spinner()
					// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.HostReconnectingTo(h.name)).Style(style.FontSize(12.5), style.TextColor(pal.textFaint))
				})
			default:
				a.message(pal, a.hostProblem(h), h.err, locales.CommonTryAgain(), func() { a.reconnectHost(h) })
			}
		case e != nil && e.err != "":
			a.message(pal, locales.PaneCantShow(), e.err, locales.CommonTryAgain(), func() {
				a.dropTerm(p.ID)
				a.ensureTerm(p.ID)
			})
		default:
			// Attaching takes a moment for a long scrollback: a spinner
			// only once it is a noticeable one. Without an entry to
			// attach, the host's state comes to show it, not a poll:
			// rebuilding the view every few hundred milliseconds would
			// take the hover from every tooltip.
			if e != nil && time.Since(e.started) <= 250*time.Millisecond {
				a.bumpLater(c, 260*time.Millisecond)
			} else {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Spinner().Label(locales.PaneAttaching()) })
			}
		}
		ui.Show(fileOver, func() {
			// Over the terminal, drawn after it.
			ui.Box().Key("file-over").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Radius(10), style.Background(pal.accent.Alpha(0.06)), style.BorderWidth(2), style.BorderColor(pal.accent.Alpha(0.55))).PassThrough(true)
		})
	})
}

// --- pane actions ---

func (a *App) splitPane(s *proto.Session, at, direction string) {
	if s == nil {
		return
	}
	if at == "" {
		at = a.focusOf(s)
	}
	a.split(s, proto.CreateParams{Split: at, Direction: direction})
}

// split makes a pane beside another, as p asks, on the session's host,
// and puts the user in it.
func (a *App) split(s *proto.Session, p proto.CreateParams) {
	if s == nil {
		return
	}
	h := a.hostOf(s.ID)
	if pane := s.PaneByID(p.Split); pane != nil && !pane.Browser() {
		p.Cols, p.Rows = pane.Cols, pane.Rows
		if p.Direction == "down" || p.Direction == "up" {
			p.Rows = max(p.Rows/2, 4)
		} else {
			p.Cols = max(p.Cols/2, 10)
		}
	}
	cl := h.cl
	if cl == nil {
		return
	}
	go func() {
		var ns proto.Session
		err := cl.Call("split", p, &ns)
		a.update(func() {
			if err != nil {
				a.toast(err.Error())
				return
			}
			a.replaceSession(h, ns)
			if cur := a.session(ns.ID); cur != nil {
				if a.focus == nil {
					a.focus = map[string]string{}
				}
				a.focus[ns.ID] = ns.Focus
				a.ensureTerm(ns.Focus)
				a.touch(ns.Focus)
				if !a.isBrowser(ns.Focus) {
					// A browser takes the keyboard in its address bar, or
					// its page once it has one.
					a.focusPane(ns.Focus)
				}
			}
		})
	}()
}

// replaceSession puts a session as kerod answered into the state, before
// the state that has it comes.
func (a *App) replaceSession(h *host, ns proto.Session) {
	// Its new pane is the host's from now, as its terminal attaches there.
	a.own(h, ns)
	for i := range a.st.Sessions {
		if a.st.Sessions[i].ID == ns.ID {
			a.st.Sessions[i] = ns
			return
		}
	}
	a.addPending(h, ns)
}

func (a *App) closePane(s *proto.Session, pane string, ask bool) {
	if s == nil {
		return
	}
	if len(s.Panes) <= 1 {
		a.closeSession(s.ID, ask)
		return
	}
	p := s.PaneByID(pane)
	if p == nil {
		return
	}
	if ask && a.set.ConfirmClose && p.Status != proto.Exited && p.Process != "" {
		sid := s.ID
		a.confirm = &confirmation{
			open:    true,
			title:   locales.ConfirmClosePaneTitle(),
			detail:  locales.ConfirmClosePaneDetail(p.Process),
			action:  locales.PaneClose(),
			destroy: true,
			run: func() {
				if s := a.session(sid); s != nil {
					a.closePane(s, pane, false)
				}
			},
		}
		return
	}
	// The neighbor taking the room takes the focus, as kerod does.
	if a.focusOf(s) == pane && s.Layout != nil {
		for _, dir := range []string{"left", "up", "right", "down"} {
			if n := s.Layout.Neighbor(pane, dir); n != "" {
				a.focus[s.ID] = n
				break
			}
		}
	}
	s.Layout = s.Layout.Remove(pane)
	if s.Layout.Leaf() {
		s.Layout = nil
	}
	if s.Zoomed == pane {
		s.Zoomed = ""
	}
	for i := range s.Panes {
		if s.Panes[i].ID == pane {
			s.Panes = append(s.Panes[:i], s.Panes[i+1:]...)
			break
		}
	}
	a.dropTerm(pane)
	a.dropWeb(pane)
	a.call(pane, "pane.close", proto.IDParams{ID: pane}, nil)
	a.focusTerminal()
}

func (a *App) zoomPane(s *proto.Session, pane string) {
	if s == nil || len(s.Panes) < 2 {
		return
	}
	if pane == "" {
		pane = a.focusOf(s)
	}
	if s.Zoomed == pane {
		s.Zoomed = ""
	} else {
		s.Zoomed = pane
		a.setFocus(s, pane)
	}
	a.call(s.ID, "zoom", proto.FocusParams{Session: s.ID, Pane: pane}, nil)
	a.focusPane(pane)
}

// focusDirection moves into the pane next to the focused one.
func (a *App) focusDirection(dir string) {
	s := a.session(a.selected)
	if s == nil || s.Layout == nil || s.Zoomed != "" {
		return
	}
	if n := s.Layout.Neighbor(a.focusOf(s), dir); n != "" {
		a.setFocus(s, n)
		a.focusPane(n)
	}
}

// cyclePane moves to the next or previous pane, in the layout's order.
func (a *App) cyclePane(d int) {
	s := a.session(a.selected)
	if s == nil || len(s.Panes) < 2 {
		return
	}
	order := s.Layout.Panes()
	i := 0
	for j, id := range order {
		if id == a.focusOf(s) {
			i = j
		}
	}
	n := order[(i+d+len(order))%len(order)]
	a.setFocus(s, n)
	a.focusPane(n)
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// defer_ runs fn once the view is built: for actions that change the
// panes or sessions being built. The view is built again for it, by the
// bump it posts, as the view it changes is never the one running.
func (a *App) defer_(fn func()) {
	a.later = append(a.later, fn)
	ui.Current().Post(a.bump)
}

func chip(pal *palette, bg, fg style.Color, fn func()) ui.Element {
	return ui.Row().Style(style.Height(22), style.Padding(0, 9), style.Gap(6), style.Radius(11), style.Align(style.Center), style.Background(bg), style.TextColor(fg)).Children(fn)
}

// closeFocused closes what the user is in: the viewer while it has the
// keyboard, else the pane, or the session with its last pane. While a
// question shows, as the viewer's to save its edits, the keyboard is the
// question's: Close waits on its answer, as the window's keys do. A program
// asking through kero do means the pane, wherever the keyboard happens to be.
func (a *App) closeFocused() {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	if a.confirm != nil && a.from == nil {
		return
	}
	if a.side.focused && a.from == nil && a.viewOf(s) != nil {
		a.closeView(s)
		return
	}
	a.closePane(s, a.focusOf(s), true)
}
