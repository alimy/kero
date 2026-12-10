package main

import (
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// findState is the find bar's: a search of a pane's output, its scrollback
// included, as Ghostty's find.
type findState struct {
	pane  string // the pane searched; "" while the bar is closed
	query string
	// focus has the field take the keyboard, its text selected, as the
	// bar opens.
	focus bool
	input ui.Element
}

// openFind opens the find bar over the pane the user is in, or gives the
// keyboard back to it, with the last query to type over.
func (a *App) openFind() {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	id := a.focusOf(s)
	if id == "" {
		return
	}
	if a.find.pane != id {
		if t := a.findTerm(); t != nil {
			t.EndSearch()
		}
	}
	a.find.pane, a.find.focus = id, true
}

// findStep goes to the next match, toward older output, or the previous
// one; with the bar closed it opens, the last query searched again.
func (a *App) findStep(back bool) {
	if a.find.pane == "" {
		a.openFind()
		return
	}
	if e := a.webs[a.find.pane]; e != nil {
		a.findInPage(e, true, back)
		return
	}
	t := a.findTerm()
	if t == nil {
		return
	}
	if back {
		t.SearchPrevious()
	} else {
		t.SearchNext()
	}
}

// closeFind closes the find bar, its highlights going, and gives the
// keyboard back to the pane.
func (a *App) closeFind() {
	if t := a.findTerm(); t != nil {
		t.EndSearch()
	}
	pane := a.find.pane
	if e := a.webs[pane]; e != nil && e.view != nil {
		e.findText, e.found = "", mygo.FindResult{}
		e.findSeq++
		go e.view.Page().StopFindInPage()
	}
	a.find.pane = ""
	if pane != "" {
		a.focusPane(pane)
	}
}

// findTerm returns the terminal of the pane searched.
func (a *App) findTerm() *terminal.Terminal {
	if e := a.terms[a.find.pane]; e != nil {
		return e.term
	}
	return nil
}

// findBar floats over the top right of the pane searched: the query, how
// many matches it has, and the buttons going through them.
func (a *App) findBar(pal *palette, p *proto.Pane, t *terminal.Terminal) {
	f := &a.find
	// A terminal attached anew, as settings change, searches again.
	if f.query != "" && t.SearchStatus().Text != f.query {
		t.Search(f.query)
	}
	// TODO(mygo 1.0): .Background(pal.popover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Key("find").Style(style.Position(style.Absolute), style.Top(8), style.Right(12), style.Height(36), style.Padding(0, 4, 0, 12), style.Gap(4), style.Align(style.Center), style.Radius(10), style.Background(pal.popover)).Label(locales.FindLabel())
	floating(bar, pal).Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(searchIcon).Style(style.Width(13), style.Height(13), style.TextColor(pal.textMuted), style.NoShrink(true))
		query := ui.NewSignal(f.query)
		in := ui.TextInputBase(query).Placeholder(locales.FindPlaceholder())
		in.Key("q")
		in.Style(style.Width(180), style.FontSize(13))
		in.Ref(&f.input)
		in.OnChange(func() {
			f.query = query.Peek()
			t.Search(f.query)
			a.bump()
		})
		if f.focus {
			f.focus = false
			in.Focus()
			in.SetTextSelection(0, utf8.RuneCountInString(f.query))
		}
		in.OnSubmit(func() {
			if ui.Current().Modifiers()&ui.Shift != 0 {
				t.SearchPrevious()
			} else {
				t.SearchNext()
			}
			f.focus = true
			a.bump()
		})
		st := t.SearchStatus()
		count := ""
		switch {
		case f.query == "":
		case st.Total == 0 && !st.Searching:
			count = locales.FindNoMatches()
		case st.Total > 0:
			count = locales.FindCount(itoa(st.Selected), itoa(st.Total))
		}
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(count).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.textFaint), style.SingleLine(true), style.MinWidth(56), style.TextAlign(style.End), style.Margin(0, 4, 0, 0))
		// Up goes back through the output, as Enter does, as in Ghostty.
		iconButton("next", chevronUpIcon, a.tip(locales.ActionFindNext(), "find.next"), pal, t.SearchNext)
		iconButton("previous", chevronDownIcon, a.tip(locales.ActionFindPrevious(), "find.previous"), pal, t.SearchPrevious)
		iconButton("close", closeIcon, locales.FindClose(), pal, func() { a.defer_(a.closeFind) })
	})
	// Escape closes it from its field and its buttons alike.
	bar.OnShortcut(0, ui.KeyEscape, func() {
		a.defer_(a.closeFind)
	})
}
