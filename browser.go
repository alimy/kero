package main

import (
	"errors"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// webEntry is a browser pane's web view in the app: kerod keeps the pane's
// place and page, the app the page itself, which it loads where kerod
// last had it and tells kerod of as the user goes to others.
type webEntry struct {
	view *mygo.WebView
	err  string
	// url and title are the page's, as it last committed; told is what
	// kerod was last told.
	url, title string
	told       [2]string
	loading    bool
	back, fwd  bool
	// address is the address bar's text: the page's URL, unless the user
	// is typing in it (editing); focusAddress has it take the keyboard,
	// its text selected, as Command-L does.
	address      string
	editing      bool
	focusAddress bool
	// focused tells that the web view was given the keyboard since its
	// element took the focus, which a press on its page takes back.
	focused bool
	// The find bar's matches: a search runs off the main thread, and the
	// last asked for wins.
	found    mygo.FindResult
	findSeq  int
	findText string
	// loads are kero browser's calls waiting for the page's load to end.
	loads []chan error
	// iconURL is the URL of the icon the page told: until it does, its
	// site's last shows.
	iconURL string
	// staged lays the page out unseen, for kero browser screenshot of a
	// pane never shown, which has no size, and so no picture.
	staged bool
}

// browserUA makes the page look like Safari's on macOS: sites serve a bare
// WKWebView, whose user agent names no browser, older pages.
func browserUA() string {
	if runtime.GOOS == "darwin" {
		return "Version/18.0 Safari/605.1.15"
	}
	return ""
}

// ensureWeb makes the web view of a browser pane, on the page kerod has.
func (a *App) ensureWeb(p *proto.Pane) *webEntry {
	if e := a.webs[p.ID]; e != nil {
		return e
	}
	e := &webEntry{url: p.URL, title: p.Title, address: p.URL, told: [2]string{p.URL, p.Title}}
	if p.URL == proto.BlankURL {
		e.address, e.focusAddress = "", true
	}
	a.webs[p.ID] = e
	if a.win == nil {
		return e
	}
	v, err := a.win.NewWebView(mygo.WebViewOptions{
		Page: mygo.PageOptions{DevTools: mygo.DevToolsEnabled, UserAgentSuffix: browserUA(), ContentRules: a.adRules()},
	})
	if err != nil {
		e.err = err.Error()
		return e
	}
	e.view = v
	id := p.ID
	page := v.Page()
	// The page's events come on the main thread: they change what the
	// pane shows, and what kerod keeps.
	page.OnDidNavigate(func(url string) {
		a.update(func() {
			if a.webs[id] != e {
				return
			}
			e.url, e.err, e.iconURL = url, "", ""
			if !e.editing {
				e.address = url
			}
			e.syncNav()
			a.tellPage(id, e)
		})
	})
	page.OnPageTitleUpdated(func(t *mygo.TitleEvent) {
		a.update(func() {
			if a.webs[id] != e {
				return
			}
			e.title = t.Title
			// A page of an app changes its URL without navigating, and its
			// title with it.
			if url := page.URL(); url != "" {
				e.url = url
				if !e.editing {
					e.address = url
				}
			}
			e.syncNav()
			a.tellPage(id, e)
			// A page of an app changes its icon as it does its title.
			a.findFavicon(e)
		})
	})
	page.OnDidFinishLoad(func() {
		a.update(func() {
			e.syncNav()
			e.loadEnded(nil)
			a.findFavicon(e)
		})
	})
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		a.update(func() {
			e.syncNav()
			// A navigation the user left before it ended fails too: the
			// one that left it ends later.
			if err.Code != -999 && err.Description != "" {
				e.err = err.Description
				e.loadEnded(errors.New(err.Description))
			}
		})
	})
	page.OnRenderProcessGone(func(string) { page.Reload() })
	if p.URL != proto.BlankURL {
		e.load(p.URL)
	}
	return e
}

// syncNav reads where the page can go and whether it loads.
func (e *webEntry) syncNav() {
	if e.view == nil || e.view.IsDestroyed() {
		return
	}
	page := e.view.Page()
	e.back, e.fwd, e.loading = page.CanGoBack(), page.CanGoForward(), page.IsLoading()
}

// load goes to what the user typed, as a URL or a search.
func (e *webEntry) load(text string) {
	url := proto.BrowserURL(text)
	e.url, e.address, e.err = url, url, ""
	if e.view == nil {
		return
	}
	if err := e.view.Page().LoadURL(url); err != nil {
		e.err = err.Error()
	}
	e.loading = true
}

// tellPage tells kerod the page a browser pane shows, which it keeps for
// a restore, and the title that names the pane.
func (a *App) tellPage(id string, e *webEntry) {
	if e.url == "" || e.told == [2]string{e.url, e.title} {
		return
	}
	e.told = [2]string{e.url, e.title}
	if s := a.sessionOfPane(id); s != nil {
		if p := s.PaneByID(id); p != nil {
			p.URL, p.Title = e.url, e.title
		}
	}
	a.call(id, "pane.page", proto.PageParams{ID: id, URL: e.url, Title: e.title}, nil)
}

func (a *App) dropWeb(id string) {
	if e := a.webs[id]; e != nil {
		if e.view != nil {
			e.view.Destroy()
		}
		delete(a.webs, id)
	}
}

// sessionOfPane returns the session a pane is of.
func (a *App) sessionOfPane(id string) *proto.Session {
	for i := range a.st.Sessions {
		if a.st.Sessions[i].PaneByID(id) != nil {
			return &a.st.Sessions[i]
		}
	}
	return nil
}

// isBrowser reports whether a pane is a browser's.
func (a *App) isBrowser(id string) bool {
	if s := a.sessionOfPane(id); s != nil {
		return s.PaneByID(id).Browser()
	}
	return false
}

// openBrowser opens a browser pane beside the pane the user is in, or the
// address bar of the browser they are in.
func (a *App) openBrowser(url string) {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	at := a.focusOf(s)
	if e := a.webs[at]; e != nil && url == "" {
		e.focusAddress = true
		return
	}
	if url == "" {
		url = proto.BlankURL
	}
	a.split(s, proto.CreateParams{Split: at, Direction: "right", URL: url})
}

// focusAddress gives the address bar of the browser the user is in the
// keyboard.
func (a *App) focusAddress() {
	if s := a.session(a.selected); s != nil {
		if e := a.webs[a.focusOf(s)]; e != nil {
			e.focusAddress = true
		}
	}
}

// paneBrowser is a browser pane: its toolbar, which is its header, over
// its page; it reports whether the pane is being dragged by its toolbar.
func (a *App) paneBrowser(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, p *proto.Pane, top, left, right, multi, focused bool, hovered func() bool) *ui.Signal[bool] {
	e := a.ensureWeb(p)
	ref := a.paneRef(p.ID)
	// What the page was as the build began: the address bar, which holds
	// the pane's handle while there is no page, may go to one as it
	// builds, and the page then takes the handle in the next build.
	blank := e.url == proto.BlankURL
	_, dragging := a.browserBar(pal, bar, shown, s, p, e, top, left, right, multi, focused, hovered)
	if blank && e.url != proto.BlankURL {
		a.bump()
	}
	ui.Box().Key("body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case blank:
			// Nothing to show yet: the address bar asks.
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(globeIcon).Style(style.Width(36), style.Height(36), style.TextColor(pal.textFaint))
				// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.BrowserBlank()).Style(style.FontSize(13), style.TextColor(pal.textMuted))
			})
		case e.view == nil:
			a.message(pal, locales.BrowserCantShow(), e.err, "", nil)
		default:
			web := ui.WebView(e.view).Key("web").Style(style.Grow(1)).Ref(ref)
			// The page took the keyboard as it was clicked: the pane is
			// the one the user is in.
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
			web.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && a.focusOf(s) != p.ID {
					a.setFocus(s, p.ID)
				}
			})
			// The focus came to its element, from the keyboard or the
			// app: the page takes it.
			ui.Effect(func() {
				switch {
				case ref.Focused() && !e.focused:
					e.focused = true
					e.view.Focus()
					if a.focusOf(s) != p.ID {
						a.setFocus(s, p.ID)
					}
				case !ref.Focused():
					e.focused = false
				}
			})
			if e.err != "" {
				a.browserError(pal, e)
			}
			if a.find.pane == p.ID {
				a.browserFind(pal, e)
			}
		}
	})
	return dragging
}

// browserBar is a browser pane's header: back, forward, reload and the
// address bar, which the pane is dragged by, then the pane's buttons. As
// a terminal's header, it drags the window where it is empty, and keeps
// clear of the traffic lights and the sidebar's buttons.
func (a *App) browserBar(pal *palette, bar ui.TitleBar, shown float32, s *proto.Session, p *proto.Pane, e *webEntry, top, left, right, multi, focused bool, hovered func() bool) (ui.Element, *ui.Signal[bool]) {
	c := ui.Current()
	pad := float32(16)
	if top && left {
		pad = a.chrome.headerPad
	}
	// The first button's icon starts where a header's title does.
	h := ui.Row().Key("hdr").Style(style.Height(headerH), style.NoShrink(true), style.Align(style.Center), style.Padding(0, 10, 0, pad-6), style.Gap(2))
	h.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && !focused {
			a.setFocus(s, p.ID)
			a.focusPane(p.ID)
		}
	})
	dragging := ui.NewSignal(false)
	h.Children(func() {
		if top && left {
			a.sidebarButtons(pal, bar, shown)
		}
		navButton("back", chevronLeftIcon, locales.BrowserBack(), e.back, pal, func() { e.view.Page().GoBack() })
		navButton("forward", chevronIcon, locales.BrowserForward(), e.fwd, pal, func() { e.view.Page().GoForward() })
		if e.loading {
			navButton("stop", closeIcon, locales.BrowserStop(), true, pal, func() { e.view.Page().Stop(); e.loading = false })
			// Loading ends with an event, which a page that never ends
			// loading sends late: look again meanwhile.
			a.bumpLater(c, 500*time.Millisecond)
			e.syncNav()
		} else {
			navButton("reload", reloadIcon, locales.BrowserReload(), e.view != nil && e.url != proto.BlankURL, pal, func() {
				e.view.Page().Reload()
				e.loading = true
			})
		}
		gap := ui.Box().Key("drag-l").Style(style.Width(8), style.NoShrink(true), style.AlignSelf(style.Stretch))
		dragging = a.addressBar(pal, s, p, e, multi)
		// The room the address bar leaves moves the window, and zooms it
		// on a double click.
		rest := ui.Box().Key("drag").Style(style.Grow(1), style.MinWidth(8), style.AlignSelf(style.Stretch))
		if top {
			gap.DragWindow()
			rest.DragWindow()
		}
		// The room past the address bar takes the buttons as they show.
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
			a.controlsRoom(2)
		}
	})
	return h, dragging
}

// navButton is a toolbar's button, faint while it can do nothing.
func navButton(key string, svg *ui.SVG, label string, enabled bool, pal *palette, fn func()) {
	b := ui.ButtonBase().Key(key).Style(style.Width(28), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted)).Label(label).Tooltip(label).Disabled(!enabled)
	b.Style(
		style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)),
		style.Pressed(style.Background(pal.rowHover.Alpha(0.12))),
		style.Disabled(style.TextColor(pal.textFaint.Alpha(0.6))),
	)
	b.Children(func() { ui.Icon(svg).Style(style.Width(15), style.Height(15)) })
	b.OnClick(func() {
		if enabled {
			fn()
		}
	})
}

// addressBar is where the page's URL shows, and the user types another, or
// words to search for. With several panes, its globe is the pane's handle,
// as a terminal's title is: it reports whether it is being dragged.
func (a *App) addressBar(pal *palette, s *proto.Session, p *proto.Pane, e *webEntry, multi bool) *ui.Signal[bool] {
	blank := e.url == proto.BlankURL
	drag := ui.NewSignal(false)
	// It takes the room up to a width that reads well, and leaves the
	// rest to move the window by.
	// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	frame := ui.Row().Key("address").Style(style.Grow(100), style.MinWidth(120), style.MaxWidth(760), style.Height(28), style.Padding(0, 10, 0, 4), style.Gap(3), style.Radius(8), style.Align(style.Center), style.Background(pal.chip), style.Cursor(style.CursorText))
	var in *ui.TextInputElement
	frame.Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		grip := ui.Row().Key("grip").Style(style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.TextColor(pal.textFaint))
		if multi {
			grip.Drag(paneDrag{s.ID, p.ID}).Tooltip(locales.PaneDragTip())
			grip.OnDragging(func(in bool) { drag.Set(in); a.bump() })
			grip.Style(
				style.Cursor(style.CursorGrab),
				style.Hover(style.Background(pal.rowHover), style.TextColor(pal.textMuted)),
				style.Dynamic(func() style.Attr {
					if drag.Get() {
						return style.Of(style.Background(pal.popover))
					}
					return style.Of()
				}),
			)
		}
		grip.Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if icon := a.favicon(e); icon != nil && !blank {
				ui.Image(func() ui.ImageSource { return icon }).Style(style.Width(14), style.Height(14), style.Radius(3))
			} else {
				ui.Icon(globeIcon).Style(style.Width(13), style.Height(13))
			}
		})
		address := ui.NewSignal(e.address)
		in = ui.TextInputBase(address).Placeholder(locales.BrowserAddress())
		in.Key("in")
		in.Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5))
		in.Label(locales.BrowserAddress())
		in.OnChange(func() { e.address = address.Peek() })
		if blank {
			// With no page, the pane's keyboard is the address bar's.
			in.Ref(a.paneRef(p.ID))
		}
	})
	ui.Effect(func() {
		e.editing = in.Focused()
		if e.editing && a.focusOf(s) != p.ID {
			a.setFocus(s, p.ID)
		}
	})
	frame.Style(
		style.FocusWithin(style.Shadow(style.BoxShadow{Blur: 3, Spread: 0, Color: pal.accent.Alpha(0.3)})),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true, Shadow: true}),
	)
	frame.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && !in.Focused() {
			in.Focus()
		}
	})
	if e.focusAddress {
		e.focusAddress = false
		in.Focus()
		in.SetTextSelection(0, utf8.RuneCountInString(e.address))
		if a.focusOf(s) != p.ID {
			a.setFocus(s, p.ID)
		}
	}
	in.OnSubmit(func() {
		if e.address == "" {
			return
		}
		e.load(e.address)
		// The page takes the keyboard, through its element, which the
		// field gives the focus up to.
		e.focused = false
		a.focusPane(p.ID)
		a.tellPage(p.ID, e)
		a.bump()
	})
	// Escape gives the field back the page's URL, as a browser's does.
	frame.OnShortcut(0, ui.KeyEscape, func() {
		e.address = e.url
		if e.url == proto.BlankURL {
			e.address = ""
		}
		a.bump()
	})
	if !e.editing && e.url != proto.BlankURL {
		e.address = e.url
	}
	return drag
}

// browserError shows why the page failed to load, over its top.
func (a *App) browserError(pal *palette, e *webEntry) {
	// TODO(mygo 1.0): .Background(pal.popover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	bar := ui.Row().Key("error").Style(style.Position(style.Absolute), style.Top(8), style.Left(12), style.Right(12), style.Padding(8, 8, 8, 12), style.Gap(8), style.Align(style.Center), style.Radius(10), style.Background(pal.popover))
	floating(bar, pal).Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(e.err).Style(style.FontSize(12.5), style.TextColor(pal.danger), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.SingleLine(true))
		a.button("retry", locales.CommonTryAgain(), "", false, pal, func() { e.load(e.url) })
		iconButton("dismiss", closeIcon, locales.FindClose(), pal, func() { e.err = "" })
	})
}

// browserFind is the find bar over a browser's page, as over a terminal.
func (a *App) browserFind(pal *palette, e *webEntry) {
	c := ui.Current()
	f := &a.find
	if e.findText != f.query {
		a.findInPage(e, false, false)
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
			a.findInPage(e, false, false)
			a.bump()
		})
		if f.focus {
			f.focus = false
			in.Focus()
			in.SetTextSelection(0, utf8.RuneCountInString(f.query))
		}
		in.OnSubmit(func() {
			a.findInPage(e, true, c.Modifiers()&ui.Shift != 0)
		})
		count := ""
		switch {
		case f.query == "":
		case e.found.Matches == 0:
			count = locales.FindNoMatches()
		default:
			count = locales.FindCount(itoa(e.found.Active), itoa(e.found.Matches))
		}
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(count).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.textFaint), style.SingleLine(true), style.MinWidth(56), style.TextAlign(style.End), style.Margin(0, 4, 0, 0))
		iconButton("previous", chevronUpIcon, a.tip(locales.ActionFindPrevious(), "find.previous"), pal, func() { a.findInPage(e, true, true) })
		iconButton("next", chevronDownIcon, a.tip(locales.ActionFindNext(), "find.next"), pal, func() { a.findInPage(e, true, false) })
		iconButton("close", closeIcon, locales.FindClose(), pal, func() { a.defer_(a.closeFind) })
	})
	bar.OnShortcut(0, ui.KeyEscape, func() {
		a.defer_(a.closeFind)
	})
}

// findInPage searches the page for the find bar's query, off the main
// thread, where the page answers: next goes on from the match shown.
func (a *App) findInPage(e *webEntry, next, back bool) {
	if e.view == nil {
		return
	}
	q := a.find.query
	e.findText = q
	e.findSeq++
	seq, page := e.findSeq, e.view.Page()
	if q == "" {
		e.found = mygo.FindResult{}
		go page.StopFindInPage()
		return
	}
	go func() {
		res, err := page.FindInPage(q, mygo.FindOptions{FindNext: next, Backward: back})
		a.update(func() {
			if err == nil && e.findSeq == seq {
				e.found = res
			}
		})
	}()
}
