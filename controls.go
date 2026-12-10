package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// kero's form controls, as macOS 27 draws its own: a pop-up button, its
// choice beside the up and down chevrons in a soft disc, which the whole
// button takes on as the pointer comes, opening its menu over itself with
// the current item, checked, on it; a search menu, the same button with a
// search field atop its menu, for long lists; and a text field, rounded,
// with a faint stroke inside and the accent's glow around it while it has
// the focus.

var (
	updownIcon = glyph("lucide-chevrons-up-down")
	checkIcon  = glyph("lucide-check")
)

const (
	controlH = 24 // the height of macOS's regular controls
	popupH   = 28 // a pop-up button's, its disc 22
	// A menu's padding, its items' height, and where their labels start,
	// past the check.
	menuPad, menuItemH, menuTextX = 5, 24, 22
)

// dialog bridges the pre-signal dialog state used by the callers to the
// signal-based DialogBase API. A dismissal inside the dialog is written
// back to open and redraws the view.
func (a *App) dialog(open *bool, fn func(backdrop, panel ui.Element)) {
	sig := ui.NewSignal(*open)
	ui.DialogBase(sig, fn)
	ui.Effect(func() {
		shown := sig.Get()
		if *open != shown {
			*open = shown
			a.bump()
		}
	})
}

// popupFace draws a pop-up button on trig: its text, and the chevrons in
// a disc, which the button's own tint takes the place of as the pointer
// comes, deepening while its menu is open.
func popupFace(trig ui.Element, text func() string, open func() bool, pal *palette, entered func()) {
	trig.Style(style.Height(popupH), style.Padding(0, 3, 0, 10), style.Gap(6), style.Radius(popupH/2), style.Align(style.Center), style.Cursor(style.CursorDefault))
	tint := pal.text.Alpha(0.065)
	if pal.dark {
		tint = style.RGBA(255, 255, 255, 0.09)
	}
	hover := ui.NewSignal(false)
	trig.OnHover(func(in bool) {
		hover.Set(in)
		if in && entered != nil {
			entered()
		}
	})
	trig.Style(
		style.Background(func() style.Color {
			switch {
			case open():
				return tint.Mix(pal.text, 0.06)
			case hover.Get():
				return tint
			}
			return style.Transparent
		}),
		style.Pressed(style.Background(tint.Mix(pal.text, 0.06))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
	)
	trig.Children(func() {
		ui.Text(text).Style(style.FontSize(13), style.TextColor(pal.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		d := ui.Box().Key("disc").Style(style.Width(22), style.Height(22), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
		d.Style(style.Background(func() style.Color {
			if open() || hover.Get() {
				return style.Transparent
			}
			return tint
		})).Children(func() {
			ui.Icon(updownIcon).Style(style.Width(16), style.Height(16), style.TextColor(pal.text.Alpha(0.85)))
		})
	})
}

// popup chooses *value among options, labeled by label, as a pop-up
// button no wider than width. It binds *value itself: the choice lands
// in it.
//
// The select's open signal outlives the build, by key, so that a menu
// stays open as the view rebuilds around it.
func (a *App) popup[T comparable](key string, value *T, options []T, label func(T) string, width float32, pal *palette) ui.Element {
	if a.ss.opens == nil {
		a.ss.opens = map[string]*ui.Signal[bool]{}
	}
	if a.ss.popupBounds == nil {
		a.ss.popupBounds = map[string]ui.Rect{}
	}
	openSig := a.ss.opens[key]
	if openSig == nil {
		openSig = ui.NewSignal(false)
		a.ss.opens[key] = openSig
	}
	selected := ui.NewSignal(*value)
	sel := ui.SelectBaseOpen(selected, openSig)
	trig := sel.Trigger.Key(key).Style(style.MaxWidth(width))
	// The button's bounds, as last laid out, to place the menu over it:
	// an element's bounds are not known while it is built, but they are
	// in the input callbacks that open it.
	record := func() {
		a.ss.popupBounds[key] = trig.Bounds()
	}
	popupFace(trig, func() string { return label(selected.Get()) }, openSig.Get, pal, func() {
		record()
	})
	trig.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			record()
			// Place the menu with the bounds the press recorded, over the
			// button, once the press has opened it.
			ui.Current().Post(a.bump)
		}
	})
	trig.OnFocus(func(in bool) {
		if in {
			record()
		}
	})
	const edge = 8
	win := ui.Current().Size().Peek()
	maxH := win.Height - 2*edge
	// Place the menu over the button, its current item on it, as macOS's
	// pop-up menus do, and move it into the window where it would hang
	// out: below the bottom or above the top.
	menuH := min(2*menuPad+float32(len(options))*menuItemH, maxH)
	at := max(slices.Index(options, *value), 0)
	b := a.ss.popupBounds[key]
	top := b.Y - (menuPad + float32(at)*menuItemH + (menuItemH-popupH)/2)
	top = max(edge, min(top, win.Height-edge-menuH))
	place := ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: top - (b.Y + b.H), EdgeMargin: edge}
	sel.Popup(func(panel ui.Element) {
		menuPanel(panel, pal)
		ui.ScrollView().Key("items").Style(style.MaxHeight(maxH - 2*menuPad)).Children(func() {
			for _, o := range options {
				item := sel.Item(o)
				item.OnClick(func() {
					*value = o
					a.bump()
				})
				menuRow(item, label(o), o == selected.Peek(), false, pal)
			}
		})
	}, place)
	return trig
}

// menuPanel styles a menu: rounded, lifted off the window.
func menuPanel(panel ui.Element, pal *palette) ui.Element {
	return menu(panel.Style(style.Padding(menuPad), style.Radius(13)), pal)
}

// menuItem styles an item of a menu: a check by the current one, and the
// accent behind the one the pointer or the arrows are on.
func menuItem(item ui.Element, label string, current bool, pal *palette) {
	menuRow(item, label, current, false, pal)
}

func menuRow(item ui.Element, label string, current, highlighted bool, pal *palette) {
	menuRowSignal(item, label, current, pal, func() bool { return highlighted })
}

// menuRowSignal is menuRow whose highlight is read as a binding, so that
// the pointer moving from one row to another repaints them without
// making the list again.
func menuRowSignal(item ui.Element, label string, current bool, pal *palette, highlighted func() bool) {
	item.Style(style.Height(menuItemH), style.Padding(0, 12, 0, 6), style.Gap(5), style.Radius(7), style.Align(style.Center))
	item.Style(
		style.Background(func() style.Color {
			if highlighted() {
				return pal.accent
			}
			return style.Transparent
		}),
		style.TextColor(func() style.Color {
			if highlighted() {
				return style.Hex("#ffffff")
			}
			return pal.text
		}),
		style.Hover(style.Background(pal.accent), style.TextColor(style.Hex("#ffffff"))),
		style.Focused(style.Background(pal.accent), style.TextColor(style.Hex("#ffffff"))),
	).Children(func() {
		mark := ui.Icon(checkIcon).Style(style.Width(12), style.Height(12), style.NoShrink(true))
		if !current {
			mark.Style(style.Opacity(0))
		}
		ui.Text(label).Style(style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	})
}

// searchMenu is a search menu's state: open, what is typed, and the item
// the arrows or the pointer are on.
type searchMenu struct {
	open    *ui.Signal[bool]
	query   *ui.Signal[string]
	hi      *ui.Signal[int]
	scroll  *ui.ScrollState
	hovered string  // the item the pointer came to last
	at      ui.Rect // the button's bounds as the menu opened
}

// show scrolls the list so that item i shows, if it does not.
func (m *searchMenu) show(i int, view float32) {
	if m.scroll == nil || view <= 0 {
		return
	}
	top := float32(i) * menuItemH
	y := m.scroll.Y()
	switch {
	case top < y:
		m.scroll.ScrollTo(0, top)
	case top+menuItemH > y+view:
		m.scroll.ScrollTo(0, top+menuItemH-view)
	}
}

// searchPopup chooses value among options as a pop-up button, whose menu
// opens below it with a search field atop, for lists too long to scroll
// through: typing filters them, the arrows move, Return chooses and
// Escape closes. With custom set, a query no option is offers itself, as
// custom labels it: "Use “%s”". choose gets the choice.
func (a *App) searchPopup(key, value string, options []string, width float32, custom func(string) string, pal *palette, choose func(string)) {
	c := ui.Current()
	if a.ss.menus == nil {
		a.ss.menus = map[string]*searchMenu{}
	}
	m := a.ss.menus[key]
	if m == nil {
		m = &searchMenu{open: ui.NewSignal(false), query: ui.NewSignal(""), hi: ui.NewSignal(0), scroll: ui.NewScrollState()}
		a.ss.menus[key] = m
	}
	var listH float32
	trig := ui.ButtonBase().Key(key).Style(style.MaxWidth(width)).Label(value)
	trig.OnClick(func() {
		on := !m.open.Peek()
		m.open.Set(on)
		m.query.Set("")
		m.hovered = ""
		m.hi.Set(max(slices.Index(options, value), 0))
		if on {
			m.show(m.hi.Peek(), listH)
		}
		m.at = trig.Bounds()
	})
	// The window resizing closes the menu, which would follow the button
	// off where it opened.
	if b := trig.Bounds(); m.open.Peek() && (abs(b.X-m.at.X) > 0.5 || abs(b.Y-m.at.Y) > 0.5) {
		c.Post(func() { m.open.Set(false) })
	}
	popupFace(trig, func() string { return value }, m.open.Get, pal, nil)
	// The list takes what the window has below the button, or above it,
	// where the menu goes when there is more room there, less the search
	// field and the menu's padding.
	const edge, gap, inset = 8, 4, 3 // the window's edge kept; the gap to the button; the field's inset past menuPad
	b := trig.Bounds()
	h := c.Size().Peek().Height
	room := max(h-(b.Y+b.H)-gap-edge, b.Y-gap-edge)
	listH = min(300, room-(2*menuPad+2*inset+controlH+2+menuPad))
	ui.Show(m.open, func() {
		// As a menu of macOS's, the menu holds the window while it is
		// open: a backdrop under it takes the wheel, so the page does not
		// scroll, and a press, which closes the menu and goes no further.
		ui.Overlay(func() {
			back := ui.Box().Key(key+"-back").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).Modal()
			back.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress {
					m.open.Set(false)
				}
			})
			ui.AttachTo(trig, ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: gap}, func(panel ui.Element) {
				panel.Key(key + "-menu")
				menuPanel(panel, pal).Style(style.Width(max(width, 260)))
				panel.OnKey(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						m.open.Set(false)
						return true
					}
					return false
				})
				filter := func(query string) (shown, labels []string) {
					q := strings.ToLower(strings.TrimSpace(query))
					exact := false
					for _, o := range options {
						if q == "" || strings.Contains(strings.ToLower(o), q) {
							shown = append(shown, o)
						}
						exact = exact || strings.ToLower(o) == q
					}
					labels = slices.Clone(shown)
					if custom != nil && q != "" && !exact {
						shown = append(shown, strings.TrimSpace(query))
						labels = append(labels, custom(strings.TrimSpace(query)))
					}
					return shown, labels
				}
				pick := func(i int) {
					shown, _ := filter(m.query.Peek())
					i = min(max(i, 0), len(shown)-1)
					if i < 0 || i >= len(shown) {
						return
					}
					m.open.Set(false)
					if shown[i] != value {
						choose(shown[i])
					}
				}
				var in *ui.TextInputElement
				// Inset past the items, so that its focus glow keeps clear of
				// the menu's edge.
				frame := ui.Row().Key("search").Style(style.Margin(inset, inset, menuPad+inset, inset), style.Cursor(style.CursorText))
				frame.Children(func() {
					// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(searchIcon).Style(style.Width(12), style.Height(12), style.TextColor(pal.textFaint), style.NoShrink(true))
					in = ui.TextInputBase(m.query).Placeholder(locales.CommonSearch())
					in.Label(locales.CommonSearch())
					in.Key("q")
					in.Style(style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch), style.FontSize(13))
					in.AutoFocus()
					in.OnChange(func() {
						m.hi.Set(0)
						m.scroll.ScrollTo(0, 0)
					})
				})
				field(frame, pal)
				in.OnShortcut(0, ui.KeyDown, func() {
					shown, _ := filter(m.query.Peek())
					m.hi.Set(min(m.hi.Peek()+1, len(shown)-1))
					m.show(m.hi.Peek(), listH)
				})
				in.OnShortcut(0, ui.KeyUp, func() {
					m.hi.Set(max(m.hi.Peek()-1, 0))
					m.show(m.hi.Peek(), listH)
				})
				in.OnSubmit(func() { pick(m.hi.Peek()) })
				// The filtered list follows what is typed and the item the arrows
				// move to, inside the menu that was made once as it opened.
				ui.Dynamic(func() {
					shown, labels := filter(m.query.Get())
					if len(shown) == 0 {
						// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(locales.CommonNoResults()).Style(style.FontSize(13), style.TextColor(pal.textFaint), style.Padding(6, 12))
						return
					}
					// TODO(mygo 1.0): .MaxHeight(max(listH, menuItemH)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.ScrollView().Key("items").Style(style.MaxHeight(max(listH, menuItemH))).TrackScroll(m.scroll).Children(func() {
						for i, o := range shown {
							row := ui.Row().Key(o).Label(labels[i])
							i, o := i, o
							row.OnHover(func(in bool) {
								if in && m.hovered != o {
									m.hovered = o
									m.hi.Set(i)
								}
							})
							row.OnClick(func() {
								pick(i)
							})
							menuRowSignal(row, labels[i], o == value, pal, func() bool { return m.hi.Get() == i })
						}
					})
				})
			})
		})
	})

}

// field styles a text field's frame, around its input.
func field(frame ui.Element, pal *palette) ui.Element {
	frame.Style(style.Height(controlH+2), style.Padding(0, 8), style.Gap(6), style.Radius(7), style.Align(style.Center))
	stroke := style.RGBA(0, 0, 0, 0.13)
	bg := style.Hex("#ffffff")
	if pal.dark {
		stroke, bg = style.RGBA(255, 255, 255, 0.13), style.RGBA(255, 255, 255, 0.06)
	}
	frame.Style(
		style.Background(bg),
		style.Shadow(style.BoxShadow{Blur: 0, Spread: 1, Color: stroke, Inset: true}),
		style.FocusWithin(style.Shadow(
			style.BoxShadow{Blur: 0, Spread: 1, Color: pal.accent.Alpha(0.75), Inset: true},
			style.BoxShadow{Blur: 3.5, Spread: 0, Color: pal.accent.Alpha(0.32)},
		)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true, Shadow: true}),
	)
	return frame
}

// textField edits *value in a field, returning its input, for
// Submitted, OnSubmit and Focused.
func textField(key string, value *string, placeholder string, width float32, pal *palette) *ui.TextInputElement {
	var in *ui.TextInputElement
	frame := ui.Row().Key(key).Style(style.Cursor(style.CursorText))
	if width > 0 {
		frame.Style(style.Width(width))
	} else {
		frame.Style(style.Grow(1))
	}
	frame.Children(func() {
		// The input fills the field, its padding its own, so that a click
		// anywhere in the field lands in it.
		sig := ui.NewSignal(*value)
		in = ui.TextInputBase(sig).Placeholder(placeholder)
		in.Label(placeholder)
		in.Key("in")
		in.Style(style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch), style.Padding(0, 8), style.FontSize(13))
		in.OnChange(func() { *value = sig.Peek() })
	})
	field(frame, pal).Style(style.Padding(0))
	return in
}

// slider sets *value between lo and hi, as macOS's slider: a thin track,
// the accent's up to a white knob, which the pointer and the arrows move.
// Held, the knob grows into a lens of glass that the track shows through,
// as AppKit's does, and as MyGo's own slider draws it. The knob's half
// width pads the track, so that the value spans the knob's travel.
func slider(key string, value *float64, lo, hi float64, width float32, pal *palette) ui.Element {
	const knobW, knobH, trackH = 20, 16, 4
	sig := ui.NewSignal(*value)
	el := ui.SliderBase(sig, lo, hi).Key(key).Style(style.Width(width), style.Height(controlH), style.Padding(0, knobW/2)).FocusRing(false)
	el.OnChange(func() { *value = sig.Peek() })
	track := pal.text.Alpha(0.14)
	if pal.dark {
		track = style.RGBA(255, 255, 255, 0.18)
	}
	held := ui.NewSignal(false)
	el.OnPress(held.Set)
	accent, dark := pal.accent, pal.dark
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		f := float32(0)
		if hi > lo {
			f = float32((sig.Peek() - lo) / (hi - lo))
		}
		f = min(max(f, 0), 1)
		h := b2f(held.Peek())
		x0, x1 := r.X+knobW/2, r.X+r.W-knobW/2
		cy := r.Y + r.H/2
		x := x0 + (x1-x0)*f
		g := 1 + 0.35*h
		knob := ui.Rect{X: x - knobW*g/2, Y: cy - knobH*g/2, W: knobW * g, H: knobH * g}
		rad := knob.H / 2
		if h > 0 {
			// The lens lightens what is behind it, under the track.
			p.Fill(knob, style.RGBA(255, 255, 255, 0.1*h), rad)
		}
		p.Fill(ui.Rect{X: x0 - trackH/2, Y: cy - trackH/2, W: x1 - x0 + trackH, H: trackH}, track, trackH/2)
		p.Fill(ui.Rect{X: x0 - trackH/2, Y: cy - trackH/2, W: x - x0 + trackH, H: trackH}, accent, trackH/2)
		face, rim, drop := style.Hex("#ffffff"), style.RGBA(0, 0, 0, 0.22), style.RGBA(0, 0, 0, 0.14)
		if dark {
			face, rim, drop = style.Hex("#e0e1e1"), style.RGBA(0, 0, 0, 0.7), style.RGBA(0, 0, 0, 0.3)
		}
		if h > 0 {
			p.Shadow(knob, rad, 0, 8, 14, -3, drop.Alpha(h))
		}
		if h < 1 {
			// A tight shadow edges the knob, a soft one lifts it.
			p.Shadow(knob, rad, 0, 0.5, 1, 0, style.RGBA(0, 0, 0, 0.08*(1-h)))
			p.Shadow(knob, rad, 0, 1.5, 7, 0, style.RGBA(0, 0, 0, 0.1*(1-h)))
			p.Fill(knob, face.Alpha(1-h), rad)
		}
		if h > 0 {
			// The lens's rim, lit on the inside.
			p.Border(knob, rim.Alpha(h), 1, rad)
			p.Border(ui.Rect{X: knob.X + 1, Y: knob.Y + 1, W: knob.W - 2, H: knob.H - 2}, style.RGBA(255, 255, 255, 0.25*h), 1, rad-1)
		}
		if el.FocusVisible() {
			p.FocusRing(knob, rad)
		}
	})
	return el
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
