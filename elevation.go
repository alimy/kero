package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Surfaces stand out by their color and an edge, crisp, on whole pixels.
// In the light, the edge is a small soft shadow and no line, but for the
// panes', a hairline (paned); in the dark,
// where shadows hardly show, a hairline a little lighter than the
// surface, over a dark shadow, as a lit edge. These are kero's levels.

// raised lifts a surface off what is under it a little: the card, the
// selected row, buttons.
func raised(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return darkShadow(litEdge(e, pal))
	}
	return e.Style(s.Shadow(
		s.BoxShadow{X: 0, Y: 1, Blur: 2, Color: pal.cardShadow},
		s.BoxShadow{X: 0, Y: 1, Blur: 6, Color: pal.cardShadow2},
	))
}

// paned edges a pane's card, and the settings', flat on the wash: in the
// light a hairline and no shadow, as Rex's panes; in the dark, as raised.
func paned(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return raised(e, pal)
	}
	// Measured from Rex's at 2x: a darker outer pixel, a lighter inner.
	return e.Style(
		s.BorderWidth(0.5), s.BorderColor(s.RGBA(0, 0, 0, 0.106)),
		s.Shadow(s.BoxShadow{Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.063), Inset: true}),
	)
}

// chosen lifts the chosen row of a list, the sidebars', a hair: an even
// ring a shade darker than what is under it, and a faint shadow close
// under it, as Rex's rows, lighter than a card's. In the dark, as raised.
func chosen(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return raised(e, pal)
	}
	return e.Style(s.Shadow(
		s.BoxShadow{Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)},
		s.BoxShadow{Y: 0.5, Blur: 2, Color: s.RGBA(0, 0, 0, 0.05)},
	))
}

// menu lifts a menu as macOS 27 does, measured from its own: a fill a
// shade off white, lighter at the top; a dark hairline, a pixel of about
// 30% black, with a pixel of white inside it top and bottom; and a soft
// shadow, a little
// below, darkening what is under the menu's edge by about 9% at its sides
// and 16% under it, gone some 9 DIPs out.
func menu(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return e.Style(
			s.Background(pal.popover),
			s.Shadow(
				s.BoxShadow{Spread: 1, Color: s.RGBA(255, 255, 255, 0.12), Inset: true},
				s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.25)},
				s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.4)},
			),
		)
	}
	return e.Style(
		ui.GradientFill(ui.LinearGradient{Angle: 180, From: s.Hex("#fbfbfb"), To: s.Hex("#f4f4f5")}),
		s.Shadow(
			s.BoxShadow{Y: 1, Color: s.RGBA(255, 255, 255, 0.9), Inset: true},
			s.BoxShadow{Y: -1, Color: s.RGBA(255, 255, 255, 0.9), Inset: true},
			s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.3), Inset: true},
			s.BoxShadow{Y: 5, Blur: 10, Color: s.RGBA(0, 0, 0, 0.22)},
		),
	)
}

// floating lifts a surface above the window: the palette, dialogs.
func floating(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return darkShadow(litEdge(e, pal)).Style(s.Shadow(s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: 0, Color: pal.floatShadow}))
	}
	return e.Style(s.Shadow(
		s.BoxShadow{Y: 1, Blur: 3, Color: pal.cardShadow},
		s.BoxShadow{Y: 16, Blur: 40, Color: pal.floatShadow},
	))
}

// litEdge draws a dark surface's edge as Rex's docs draw their code
// blocks: a 1px border in the text's color, 18% at the top fading
// evenly to 6% at the bottom, as if lit from above.
func litEdge(e ui.Element, pal *palette) ui.Element {
	return e.Style(
		s.BorderWidth(1), s.BorderColor(pal.text.Alpha(0.12)),
		ui.BorderGradient(ui.LinearGradient{Angle: 180, From: pal.text.Alpha(0.18), To: pal.text.Alpha(0.06)}),
	)
}

// darkShadow is Rex's surface shadow in the dark: three tight layers.
func darkShadow(e ui.Element) ui.Element {
	return e.Style(s.Shadow(
		s.BoxShadow{Y: 1, Blur: 1, Color: s.RGBA(0, 0, 0, 0.2)},
		s.BoxShadow{Y: 2, Blur: 2, Spread: -1, Color: s.RGBA(0, 0, 0, 0.2)},
		s.BoxShadow{Y: 4, Blur: 6, Spread: -3, Color: s.RGBA(0, 0, 0, 0.24)},
	))
}

// face styles a control's face: see palette.control.
func face(e ui.Element, pal *palette, bg s.Color) ui.Element {
	e.Style(s.Background(bg))
	if pal.controlShadow {
		return e.Style(s.Shadow(
			s.BoxShadow{Y: 0.5, Blur: 1.5, Color: s.RGBA(0, 0, 0, 0.13)},
			s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.05)},
		))
	}
	return darkShadow(litEdge(e, pal))
}

// button is kero's button: a raised surface, or the accent's for the
// primary one, with a label and, optionally, its keys.
func (a *App) button(key, label, keys string, primary bool, pal *palette, onClick func()) ui.Element {
	return sizedButton(key, label, keys, primary, 30, 8, pal, func() { onClick(); a.bump() })
}

// defaultButton is button, focused when its dialog first appears, so that
// Return presses it.
func (a *App) defaultButton(key, label, keys string, primary bool, pal *palette, onClick func()) ui.Element {
	return sizedButtonAt(key, label, keys, primary, 30, 8, pal, true, func() { onClick(); a.bump() })
}

// fieldButton is a button beside a text field, of the field's height and
// corners, as a form's Add.
func (a *App) fieldButton(key, label string, primary bool, pal *palette, onClick func()) ui.Element {
	return sizedButton(key, label, "", primary, controlH+2, 7, pal, func() { onClick(); a.bump() })
}

func sizedButton(key, label, keys string, primary bool, height, radius float32, pal *palette, onClick func()) ui.Element {
	return sizedButtonAt(key, label, keys, primary, height, radius, pal, false, onClick)
}

func sizedButtonAt(key, label, keys string, primary bool, height, radius float32, pal *palette, focus bool, onClick func()) ui.Element {
	b := ui.ButtonBase().Key(key).Style(s.Height(height), s.Padding(0, 14), s.Gap(8), s.Radius(radius), s.Align(s.Center)).Label(label)
	if focus {
		b.AutoFocus()
	}
	bg, fg := pal.control, pal.text
	if primary {
		bg, fg = pal.accent, s.Hex("#ffffff")
	}
	hover := pal.controlHover
	if primary {
		hover = bg.Mix(s.Hex("#ffffff"), 0.08)
	}
	pressed := bg.Mix(s.Hex("#000000"), 0.08)
	face(b, pal, bg).Style(s.TextColor(fg), s.Hover(s.Background(hover)), s.Pressed(s.Background(pressed)))
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(500), s.SingleLine(true))
		if keys != "" {
			ui.Text(keys).Style(s.FontSize(12), s.TextColor(fg.Alpha(0.55)), s.SingleLine(true))
		}
	})
	b.OnClick(onClick)
	return b
}

// borderless returns the theme with kero's look: its accent, and no lines
// around controls, which stand out by their fill: white fields and
// buttons on soft panels.
func borderless(pal *palette) *ui.Theme {
	t := *ui.Untrack(func() *ui.Theme { return ui.Current().Theme() })
	t.Accent = pal.accent
	t.Selection = pal.accent.Alpha(0.25)
	t.Border = s.Transparent
	t.Surface = pal.control
	t.SurfaceHover = pal.controlHover
	t.SurfacePressed = pal.controlHover.Mix(pal.text, 0.06)
	return &t
}

// toggle is kero's switch: a track that shows on and off alike, the
// accent's when on, with a knob that springs across. It returns the
// switch, for OnChange.
func toggle(on *bool, pal *palette) ui.Element {
	value := ui.NewSignal(*on)
	track := s.Background(s.Palette.SurfacePressed)
	if pal.dark {
		track = s.Background(s.RGBA(255, 255, 255, 0.2))
	}
	sw := ui.SwitchBase(value).Style(s.Width(38), s.Height(22), s.Radius(11), s.Padding(2), s.NoShrink(true), track, s.Checked(s.Background(pal.accent)))
	sw.OnChange(func() { *on = value.Peek() })
	sw.Children(func() {
		ui.Box().Style(
			s.Width(18), s.Height(18), s.Radius(9), s.Background(s.Hex("#ffffff")),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: s.RGBA(0, 0, 0, 0.22)}, s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)}),
			s.X(func() float32 { return b2f(value.Get()) * 16 }),
		)

	})
	return sw
}
