package main

import (
	"cmp"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/actions"
	"kero/internal/adblock"
	"kero/internal/cli"
	"kero/internal/client"
	"kero/internal/proto"
	"kero/internal/settings"
	"kero/internal/shell"

	"kero/locales"
)

// settingsPage is a page of the Settings window.
type settingsPage struct {
	id           string
	title        func() string
	icon         *ui.SVG
	experimental bool // tagged so beside its title
}

var settingsPages = []settingsPage{
	{"general", locales.PageGeneral, glyph("f7-gear-alt"), false},
	{"appearance", locales.PageAppearance, glyph("f7-paintbrush"), false},
	{"terminal", locales.PageTerminal, terminalIcon, false},
	{"shell", locales.PageShell, glyph("f7-chevron-left-slash-chevron-right"), false},
	{"browser", locales.PageBrowser, globeIcon, false},
	{"notifications", locales.PageNotifications, glyph("f7-bell"), false},
	{"keyboard", locales.PageKeyboard, glyph("f7-keyboard"), false},
	{"agents", locales.PageAgents, glyph("f7-sparkles"), false},
	{"hosts", locales.PageHosts, hostIcon, true},
	{"advanced", locales.PageAdvanced, glyph("f7-slider-horizontal-3"), false},
}

// settingsState is what the Settings window keeps besides the settings.
type settingsState struct {
	page       string
	recording  string // the action whose shortcut is being typed
	recordRef  ui.Element
	filter     string // the keyboard page's search
	query      string // the sidebar's search, of every page
	searchRef  ui.Element
	revealed   string // the query and page the search last scrolled to
	draft      map[string]string
	envDraft   string
	shellDraft string
	// dirBefore is where new sessions started before Custom was picked,
	// to go back to when its dialog is cancelled; choosingDir, that the
	// dialog is open.
	dirBefore   string
	choosingDir bool
	// featuresDraft is font-feature as the field has it, while
	// featuresEditing.
	featuresDraft   string
	featuresEditing bool
	shellEditing    bool
	loginOpen       bool // open at login, as the system says
	updates         updatePrefs
	cliPath         string
	service         string // kerod, as last asked
	notice          string // a line under the keyboard page, as of a conflict
	toast           string
	menus           map[string]*searchMenu      // the search menus', by key
	opens           map[string]*ui.Signal[bool] // the pop-up buttons' open state, by key
	popupBounds     map[string]ui.Rect          // the pop-up buttons' bounds as last laid out, by key
	problems        []string                    // what the configuration file got wrong
	scrolls         map[string]*ui.ScrollState  // each page's, for its scroll edge
	host            hostDraft                   // the Hosts page's form
	hostEdit        hostDraft                   // a host's, as the user edits it
	tailnet         tailnetLook                 // this machine on the tailnet, for the Hosts page
	confirm         *confirmation               // a question, asked in this window
	// preview is the Terminal page's sample terminal, made once
	// previewLoad, which waits for terminal.Load off the main thread,
	// gives its result; previewText is its text, for assistive technology.
	preview      *terminal.Terminal
	previewLoad  chan error
	previewText  string
	previewFont  terminal.Font
	previewTheme terminal.Theme
	previewError error
}

// openSettings shows the Settings window, on a page.
func (a *App) openSettings(page string) {
	if page != "" {
		a.ss.page = page
	}
	if a.ss.page == "" {
		a.ss.page = "general"
	}
	if a.setWin != nil {
		a.setWin.Show()
		a.setWin.Focus()
		return
	}
	a.ss.loginOpen = mygo.App.OpenAtLogin()
	a.refreshUpdates()
	offUpdates := updater.OnChange(func() {
		a.refreshUpdates()
		if a.setWin != nil {
			a.bump()
		}
	})
	a.ss.draft = map[string]string{}
	a.refreshAgents()
	a.refreshService()
	a.setWin = mygo.NewWindow(framed(mygo.WindowOptions{
		Title: locales.SettingsTitle(), Width: 820, Height: 620, MinWidth: 700, MinHeight: 480,
		StateKey: "settings",
		Vibrancy: vibrancyFor(a.set),
		Content:  ui.View(a.settingsView),
	}))
	a.setWin.OnClosed(func() {
		offUpdates()
		if a.ss.preview != nil {
			a.ss.preview.Close()
			a.ss.preview = nil
		}
		a.ss.previewLoad, a.ss.previewText, a.ss.previewError = nil, "", nil
		a.setWin = nil
		a.setRecording("") // the menus take their shortcuts back
		a.ss.query = ""
	})
}

// updatePrefs are the updater's, as last read: the page reads these, not
// the updater, which needs the running app.
type updatePrefs struct {
	enabled     bool // this copy of Kero can update itself
	automatic   bool // checks in the background
	download    bool // and installs what it finds without asking
	lastChecked time.Time
}

func (a *App) refreshUpdates() {
	a.ss.updates = updatePrefs{
		enabled:     mygo.Updater.Enabled(),
		automatic:   updater.AutomaticChecks(),
		download:    updater.AutomaticDownloads(),
		lastChecked: updater.LastCheck(),
	}
}

func (a *App) refreshAgents() {
	a.ss.cliPath = cliInstalled()
}

// refreshService asks kerod how it is, off the main thread.
func (a *App) refreshService() {
	go func() {
		line := serviceLine()
		a.update(func() {
			a.ss.service = line
			if a.setWin != nil {
				a.bump()
			}
		})
	}()
}

// serviceLine asks kerod how it is and says so, for the Settings window.
func serviceLine() string {
	c, err := client.Connect(true)
	switch {
	case errors.Is(err, client.ErrVersion):
		// kerod runs, of a version this one cannot talk to.
		return locales.SvcAnotherVersion()
	case err != nil:
		return locales.SvcNotRunning()
	}
	defer c.Close()
	up := time.Since(time.UnixMilli(c.Welcome.Started)).Round(time.Minute)
	pid := strconv.Itoa(c.Welcome.PID)
	var st proto.State
	if err := c.Call("state", nil, &st); err != nil {
		// kerod runs, but its state could not be read: "0 sessions"
		// would tell the user theirs were gone.
		return locales.SvcRunningUnreadable(pid, durationWords(up))
	}
	panes := 0
	for _, s := range st.Sessions {
		panes += len(s.Panes)
	}
	line := locales.SvcRunning(pid, durationWords(up), len(st.Sessions), panes)
	if kerodStale(c.Welcome.App, c.Welcome.Build) {
		line += locales.SvcStale()
	}
	return line
}

func durationWords(d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.DurUnderMinute()
	case d < time.Hour:
		return locales.DurMinutes(int(d.Minutes()))
	case d < 48*time.Hour:
		return locales.DurHours(int(math.Round(d.Hours())))
	}
	return locales.DurDays(int(d.Hours() / 24))
}

func (a *App) settingsView() {
	a.looks()
	pal := paletteFor()
	ui.Current().SetTheme(borderless(pal))
	a.dynamic(func() { a.settingsViewBody(pal) })
}

func (a *App) settingsViewBody(pal *palette) {
	c := ui.Current()
	if a.ss.toast != "" {
		c.Toast(a.ss.toast)
		a.ss.toast = ""
	}
	found := a.searchSettings()
	ui.Shortcut(ui.Cmd, ui.KeyF, func() { a.ss.searchRef.Focus() })
	row := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch))
	backdrop(row)
	row.Children(func() {
		// Under the traffic lights on macOS; elsewhere the search starts
		// the sidebar, centered on barMid as the page's title and the
		// window controls are.
		top := float32(topBar)
		if ownControls {
			top = barMid - (controlH+2)/2
		}
		ui.Column().Style(style.Width(212), style.NoShrink(true), style.Padding(top, 10, 12, 10), style.Gap(2)).DragWindow().Children(func() {
			a.settingsSearch(pal)
			for _, p := range settingsPages {
				if found == nil || found[p.id] != nil {
					a.settingsNav(pal, p)
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if found != nil && len(found) == 0 {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.CommonNoResults()).Style(style.FontSize(13), style.TextColor(pal.textFaint), style.Padding(8, 10))
			}
			ui.Spacer()
			link := ui.ButtonBase().Key("open-config").Style(style.Padding(6, 10), style.Gap(6), style.Radius(7), style.Align(style.Center), style.TextColor(pal.textMuted), style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text))).Label(locales.SettingsOpenConfigLabel())
			link.Tooltip(proto.ShortDir(settings.Path())).Children(func() {
				ui.Icon(glyph("f7-chevron-left-slash-chevron-right")).Style(style.Width(13), style.Height(13))
				ui.Text(locales.SettingsOpenConfig()).Style(style.FontSize(12.5), style.SingleLine(true))
			})
			link.OnClick(func() {
				a.openConfig()
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(cardGap, cardGap, cardGap, 0)).Children(func() {
			// TODO(mygo 1.0): .Background(pal.card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			card := paned(ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Radius(14), style.Background(pal.card)), pal).Style(style.Overflow(style.Clip))
			card.Children(func() {
				page := settingsPages[0]
				for _, p := range settingsPages {
					if p.id == a.ss.page {
						page = p
					}
				}
				// The page scrolls under its header, which macOS 27's hard
				// scroll edge frosts it under, as System Settings does.
				// The edge shows, as AppKit's, once content is under the bar,
				// or while the pointer is over it.
				if a.ss.scrolls == nil {
					a.ss.scrolls = map[string]*ui.ScrollState{}
				}
				sc := a.ss.scrolls[page.id]
				if sc == nil {
					sc = ui.NewScrollState()
					a.ss.scrolls[page.id] = sc
				}
				overEdge := ui.NewSignal(false)
				box := ui.Box().Key("page").Style(style.Grow(1), style.MinHeight(0))
				box.OnPointerMove(func(_, y float32) { overEdge.Set(y < headerH) })
				box.OnHover(func(in bool) {
					if !in {
						overEdge.Set(false)
					}
				})
				box.Children(func() {
					ui.ScrollView().Key("page-"+page.id).Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(headerH+16, 24, 28, 24)).ScrollbarInsets(style.Pad(headerH, 0, 0, 0)).TrackScroll(sc).Children(func() {
						ui.Column().Style(style.Gap(22), style.MaxWidth(620)).Children(func() {
							switch page.id {
							case "general":
								a.generalPage(pal)
							case "appearance":
								a.appearancePage(pal)
							case "terminal":
								a.terminalPage(pal)
							case "shell":
								a.shellPage(pal)
							case "browser":
								a.browserPage(pal)
							case "notifications":
								a.notificationsPage(pal)
							case "keyboard":
								a.keyboardPage(pal)
							case "agents":
								a.agentsPage(pal)
							case "hosts":
								a.hostsPage(pal)
							case "advanced":
								a.advancedPage(pal)
							}
						})
					})
					edge := ui.Box().Key("edge").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(headerH)).PassThrough(true).
						Material(glass.ScrollEdge{Hard: true, Background: pal.card})
					edge.Style(
						style.Opacity(func() float32 {
							if sc.Y() > 0.5 || overEdge.Get() {
								return 1
							}
							return 0
						}),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 160 * time.Millisecond}, Opacity: true}),
					)
					ui.Row().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(headerH), style.Align(style.Center), style.Padding(0, 10, 0, 24)).DragWindow().Children(func() {
						// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(page.title()).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(pal.text))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if page.experimental {
							// TODO(mygo 1.0): .Background(pal.attention.Alpha(0.14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Row().Key("experimental").Style(style.Height(18), style.Margin(0, 0, 0, 8), style.Padding(0, 6), style.Radius(5), style.Align(style.Center), style.NoShrink(true), style.Background(pal.attention.Alpha(0.14))).Children(func() {
								// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(locales.PageExperimental()).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.attention), style.SingleLine(true))
							})
						}
						ui.Spacer()
						windowControls(pal, a.setWin)
					})
				})
			})
		})
	})
	if a.ss.confirm != nil {
		a.confirmDialog(pal, &a.ss.confirm)
	}
	// The controls edit a.set: what changed applies, and saves.
	if !reflect.DeepEqual(a.set, a.applied) {
		if err := a.applySettings(a.set); err != nil {
			// The Settings window is where the change was made, and
			// it says so there: the main window's toast is behind it.
			a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
		}
	}
}

// searchSettings applies the sidebar's search: it shows a page with
// finds, when the page shown has none, and sets what the pages highlight.
// It returns what searchResults does.
func (a *App) searchSettings() map[string][]string {
	found := searchResults(a.ss.query, a.set.Shortcuts)
	searchHits, searchReveal = nil, ""
	if found == nil {
		a.ss.revealed = ""
		return nil
	}
	if found[a.ss.page] == nil {
		for _, p := range settingsPages {
			if found[p.id] != nil {
				a.ss.page = p.id
				a.setRecording("")
				break
			}
		}
	}
	labels := found[a.ss.page]
	searchHits = map[string]bool{}
	for _, l := range labels {
		searchHits[l] = true
	}
	// The first find comes into view once for each query and page, after
	// which the page scrolls as the user likes.
	if at := a.ss.query + "\x00" + a.ss.page; len(labels) > 0 && a.ss.revealed != at {
		a.ss.revealed, searchReveal = at, labels[0]
	}
	return found
}

// settingsSearch is the sidebar's search field, which finds settings in
// every page by their labels, their keys in the configuration file, and
// words for them.
func (a *App) settingsSearch(pal *palette) {
	sig := ui.NewSignal(a.ss.query)
	frame := ui.Row().Key("search").Style(style.Cursor(style.CursorText), style.Margin(0, 0, 10, 0))
	frame.Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(searchIcon).Style(style.Width(13), style.Height(13), style.TextColor(pal.textFaint), style.NoShrink(true))
		input := ui.TextInputBase(sig)
		input.Placeholder(locales.CommonSearch()).Key("in").Ref(&a.ss.searchRef).Style(style.Grow(1), style.MinWidth(0), style.AlignSelf(style.Stretch), style.FontSize(13)).
			Label(locales.SettingsSearchLabel())
		input.OnChange(func() {
			a.ss.query = sig.Peek()
			a.bump()
		})
		input.OnShortcut(0, ui.KeyEscape, func() {
			a.ss.query = ""
			a.bump()
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.ss.query != "" {
			// TODO(mygo 1.0): .Background(pal.textFaint.Alpha(0.55)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(pal.card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			x := ui.ButtonBase().Key("clear").Style(style.Width(16), style.Height(16), style.Radius(8), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Background(pal.textFaint.Alpha(0.55)), style.TextColor(pal.card), style.Hover(style.Background(pal.textMuted))).Label(locales.SettingsClearSearch())
			x.Children(func() { ui.Icon(closeIcon).Style(style.Width(8), style.Height(8)) })
			// TODO(mygo 1.0): this handler changes a.ss.query, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			x.OnClick(func() {
				a.ss.query = ""
				a.bump()
				a.ss.searchRef.Focus()
			})
		}
	})
	field(frame, pal)
}

func (a *App) settingsNav(pal *palette, p settingsPage) {
	sel := a.ss.page == p.id
	item := ui.Row().Key(p.id).Style(style.Height(32), style.Padding(0, 10), style.Gap(10), style.Align(style.Center), style.Radius(8))
	if pal.dark {
		item.Style(style.BorderWidth(1), style.BorderColor(style.Transparent)) // room for the chosen item's edge
	}
	if sel {
		item.Style(style.Background(pal.rowSelected), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}))
		chosen(item, pal)
	} else {
		item.Style(
			style.Background(style.Transparent),
			style.Hover(style.Background(pal.rowHover)),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
		)
	}
	item.OnClick(func() {
		if !sel {
			a.ss.page = p.id
			a.setRecording("")
			a.bump()
		}
	})
	item.Children(func() {
		col := pal.textMuted
		if sel {
			col = pal.accent
		}
		ui.Icon(p.icon).Style(style.Width(15), style.Height(15), style.TextColor(col))
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(p.title()).Style(style.FontSize(13.5), style.TextColor(pal.text), style.SingleLine(true))
	})
}

// groupTitle is a group's title, which the search highlights as it does
// a setting.
func groupTitle(pal *palette, title string) {
	row := ui.Row().Key("title-" + title).Style(style.Padding(0, 4))
	row.Children(func() {
		searchHighlight(row, title, pal, 2, 3)
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.textMuted))
	})
}

// group is a titled set of settings, on a soft panel.
func settingsGroup(pal *palette, title, note string, fn func()) {
	ui.Column().Style(style.Gap(8)).Children(func() {
		if title != "" {
			groupTitle(pal, title)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if fn != nil { // a group of a note alone has no panel
			groupRows = 0
			// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Radius(12), style.Background(pal.chip), style.Padding(4, 16)).Children(fn)
		}
		if note != "" {
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(note).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.LineHeight(1.4), style.Padding(0, 4))
		}
	})
}

// groupRows counts the rows of the group being built, so that a divider
// goes between them, as in macOS's Settings.
var groupRows int

// setting is a row of a group: a label, what it does, and its control.
func settingRow(pal *palette, label, detail string, control func()) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if groupRows++; groupRows > 1 {
		// TODO(mygo 1.0): .Background(pal.text.Alpha(0.07)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(pal.text.Alpha(0.07)))
	}
	row := ui.Row().Key("row-"+label).Style(style.Padding(11, 0), style.Gap(16), style.Align(style.Center))
	row.Children(func() {
		searchHighlight(row, label, pal, 10, -2)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(style.FontSize(13.5), style.TextColor(pal.text))
			if detail != "" {
				// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.textMuted), style.LineHeight(1.35))
			}
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(control)
	})
}

// segmented chooses one of ids into value, as macOS's segmented control
// shows it: a soft track, the choice a lighter fill raised a hair, thin
// separators between the others, and labels of one weight.
func (a *App) segmented(key string, value *string, ids, labels []string) {
	a.segmentedIn(key, value, ids, labels, false)
}

// toggle is toggle, and asks the window to rebuild, so that the settings
// it changes are applied and saved.
func (a *App) toggle(on *bool, pal *palette) ui.Element {
	sw := toggle(on, pal)
	sw.OnChange(a.bump)
	return sw
}

// segmentedIn is segmented, across the width it has when fill is set,
// its segments sharing it.
func (a *App) segmentedIn(key string, value *string, ids, labels []string, fill bool) {
	pal := paletteFor()
	i := max(slices.Index(ids, *value), 0)
	selected := ui.NewSignal(i)
	track, thumb := style.RGBA(0, 0, 0, 0.06), style.Hex("#ffffff")
	if pal.dark {
		track, thumb = style.RGBA(255, 255, 255, 0.07), style.RGBA(255, 255, 255, 0.2)
	}
	seg := ui.SegmentedBase(selected)
	seg.Group.Key(key)
	groupStyle := []style.Attr{style.Height(24), style.Padding(2), style.Radius(7), style.Background(track), style.Align(style.Center)}
	if fill {
		groupStyle = append(groupStyle, style.Width(style.Fill))
	}
	seg.Group.Style(groupStyle...).Children(func() {
		for n, label := range labels {
			if n > 0 {
				// A separator, where neither segment beside it is chosen.
				sepStyle := []style.Attr{style.Width(1), style.Height(12), style.NoShrink(true)}
				if n != i && n-1 != i {
					sepStyle = append(sepStyle, style.Background(pal.text.Alpha(0.14)))
				}
				ui.Box().Style(sepStyle...)
			}
			segStyle := []style.Attr{style.Height(style.Fill), style.Padding(0, 12), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)}
			if fill {
				// Each its share of the width as its label's.
				segStyle = append(segStyle, style.Grow(float32(utf8.RuneCountInString(label))), style.Basis(0), style.MinWidth(0), style.Padding(0, 6))
			}
			if n == i {
				segStyle = append(segStyle, style.Background(thumb))
				if pal.dark {
					segStyle = append(segStyle, style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 1, Color: style.RGBA(0, 0, 0, 0.25)}))
				} else {
					segStyle = append(segStyle, style.Shadow(
						style.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Color: style.RGBA(0, 0, 0, 0.16)},
						style.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: style.RGBA(0, 0, 0, 0.04)},
					))
				}
			}
			seg.Segment().Style(segStyle...).Children(func() {
				ui.Text(label).Style(style.FontSize(12.5), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(pal.text))
			})
		}
	})
	// The choice lands after this runs: take it then.
	seg.Group.OnChange(func() {
		*value = ids[selected.Peek()]
		a.bump()
	})
}

func (a *App) generalPage(pal *palette) {
	s := &a.set
	settingsGroup(pal, locales.SetSessions(), locales.SetSessionsDetail(a.tip(strings.TrimSuffix(actionTitle("app.quitAll"), "…"), "app.quitAll")), func() {
		settingRow(pal, locales.SetNewSessionsStartIn(), "", func() {
			a.segmented("newdir", &s.NewSessionDir, []string{"current", "project", "home", "custom"},
				[]string{locales.SetDirCurrent(), locales.SetDirProject(), locales.SetDirHome(), locales.SetDirCustom()})
		})
		// Custom, picked with no folder yet, asks for one.
		if s.NewSessionDir == "custom" && s.NewSessionPath == "" {
			a.chooseNewSessionDir()
		}
		if s.NewSessionDir != "custom" {
			a.ss.dirBefore = s.NewSessionDir
		} else {
			settingRow(pal, s.NewSessionPath, locales.SetNewSessionFolderDetail(), func() {
				a.button("newdir-choose", locales.SetChooseFolder(), "", false, pal, a.chooseNewSessionDir)
			})
		}
		settingRow(pal, locales.SetSessionName(), locales.SetSessionNameDetail(), func() {
			a.segmented("sessionname", &s.SessionName, []string{proto.NameFocused, proto.NameLead, proto.NameFolder},
				[]string{locales.SetNameFocused(), locales.SetNameLead(), locales.SetNameFolder()})
		})
		settingRow(pal, locales.SetSidebarRows(), locales.SetSidebarRowsDetail(), func() {
			a.segmented("sidebar-rows", &s.SidebarRows, []string{"detailed", "compact"}, []string{locales.SetRowsDetailed(), locales.SetRowsCompact()})
		})
		settingRow(pal, locales.SetSidebarCount(), locales.SetSidebarCountDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.SidebarCount, pal)
		})
		settingRow(pal, locales.SetFocusFollowsMouse(), locales.SetFocusFollowsMouseDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.FocusFollowsMouse, pal)
		})
		settingRow(pal, locales.SetAskBeforeClosing(), locales.SetAskBeforeClosingDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.ConfirmClose, pal)
		})
		settingRow(pal, locales.SetQuitEndsSessions(), locales.SetQuitEndsSessionsDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.QuitEndsSessions, pal)
		})
		settingRow(pal, locales.SetRestoreSessions(), locales.SetRestoreSessionsDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.RestoreSessions, pal)
		})
		if s.RestoreSessions {
			settingRow(pal, locales.SetResumeAgents(), locales.SetResumeAgentsDetail(), func() {
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				a.toggle(&s.ResumeAgents, pal)
			})
		}
		settingRow(pal, locales.SetSessionHistory(), locales.SetSessionHistoryDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.SessionHistory, pal)
		})
	})
	settingsGroup(pal, locales.SetGit(), locales.SetGitDetail(), func() {
		settingRow(pal, locales.SetGitStatus(), locales.SetGitStatusDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.GitStatus, pal)
		})
		settingRow(pal, locales.SetDiffLayout(), locales.SetDiffLayoutDetail(), func() {
			a.segmented("diff-layout", &s.DiffLayout, []string{"auto", "unified", "split"},
				[]string{locales.SetDiffAuto(), locales.ChangesUnified(), locales.ChangesSplit()})
		})
		settingRow(pal, locales.SetWrapLines(), locales.SetWrapLinesDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.WrapLines, pal)
		})
	})
	settingsGroup(pal, "", "", func() {
		settingRow(pal, locales.AwakeTitle(), locales.AwakeDetail(), func() {
			a.popup("keep-awake", &s.KeepAwake, settings.KeepAwakeModes, awakeModeName, 200, pal)
		})
		if awakeDisplay && s.KeepAwake != awakeOff {
			settingRow(pal, locales.AwakeDisplay(), locales.AwakeDisplayDetail(), func() {
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				a.toggle(&s.KeepDisplayOn, pal)
			})
		}
	})
	// Windows and Linux always show the icon, in the notification area.
	if runtime.GOOS == "darwin" {
		detail := ""
		if s.AppIcon != "dock" {
			detail = locales.SetAppIconDetail()
		}
		settingsGroup(pal, "", "", func() {
			settingRow(pal, locales.SetAppIcon(), detail, func() {
				a.popup("app-icon", &s.AppIcon, settings.AppIcons, appIconName, 180, pal)
			})
		})
	}
	settingsGroup(pal, locales.SetStartup(), "", func() {
		settingRow(pal, locales.SetOpenAtLogin(), "", func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&a.ss.loginOpen, pal).OnChange(func() {
				if err := mygo.App.SetOpenAtLogin(a.ss.loginOpen); err != nil {
					a.ss.loginOpen = !a.ss.loginOpen
					a.ss.toast = locales.SetLoginFailed(err.Error())
				}
			})
		})
	})
	a.updatesGroup(pal)
}

// browserPage is Settings › Browser: what browser panes block.
func (a *App) browserPage(pal *palette) {
	s := &a.set
	lists := ""
	if s.BlockAds {
		lists = locales.SetAdListsNote()
	}
	settingsGroup(pal, locales.SetAdBlocking(), lists, func() {
		settingRow(pal, locales.SetBlockAds(), locales.SetBlockAdsDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.BlockAds, pal)
		})
		if s.BlockAds {
			a.adListRows(pal, s)
		}
	})
}

// adListRows are the filter lists to block with: those Kero offers, and
// those of other URLs the configuration names.
func (a *App) adListRows(pal *palette, s *settings.Settings) {
	sources := slices.Clone(adblock.Catalog)
	for _, id := range s.AdLists {
		if src, ok := adblock.Find(id); ok && !slices.ContainsFunc(sources, func(c adblock.Source) bool { return c.ID == id }) {
			sources = append(sources, src)
		}
	}
	for _, src := range sources {
		on := slices.Contains(s.AdLists, src.ID)
		settingRow(pal, src.Name, adListDetail(src), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			toggle(&on, pal).OnChange(func() {
				// In the order of the rows, whatever order the file had.
				var lists []string
				for _, other := range sources {
					if other.ID == src.ID && on || other.ID != src.ID && slices.Contains(s.AdLists, other.ID) {
						lists = append(lists, other.ID)
					}
				}
				if lists == nil {
					lists = []string{}
				}
				s.AdLists = lists
				a.bump()
			})
		})
	}
}

// adListDetail says what a filter list blocks, or where it is.
func adListDetail(src adblock.Source) string {
	switch src.ID {
	case "easylist":
		return locales.SetAdListEasylist()
	case "easyprivacy":
		return locales.SetAdListEasyprivacy()
	case "peter-lowe":
		return locales.SetAdListPeterLowe()
	case "easylist-china":
		return locales.SetAdListEasylistChina()
	case "fanboy-cookie":
		return locales.SetAdListFanboyCookie()
	case "fanboy-social":
		return locales.SetAdListFanboySocial()
	case "fanboy-annoyance":
		return locales.SetAdListFanboyAnnoyance()
	}
	return src.URL
}

func (a *App) updatesGroup(pal *palette) {
	u := &a.ss.updates
	version := "Kero " + mygo.App.Version()
	switch {
	case !u.enabled:
		version += locales.SetVersionNoUpdate()
	case u.lastChecked.IsZero():
		version += locales.SetVersionNotChecked()
	default:
		version += locales.SetVersionLastChecked(durationWords(time.Since(u.lastChecked)))
	}
	settingsGroup(pal, locales.SetUpdates(), "", func() {
		settingRow(pal, locales.SetVersion(), version, func() {
			a.button("check-updates", locales.SetCheckForUpdates(), "", false, pal, updater.CheckForUpdates)
		})
		settingRow(pal, locales.SetAutoCheck(), locales.SetAutoCheckDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&u.automatic, pal).OnChange(func() { updater.SetAutomaticChecks(u.automatic) })
		})
		settingRow(pal, locales.SetAutoInstall(), locales.SetAutoInstallDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&u.download, pal).OnChange(func() { updater.SetAutomaticDownloads(u.download) })
		})
	})
}

func (a *App) appearancePage(pal *palette) {
	s := &a.set
	settingsGroup(pal, "", "", func() {
		settingRow(pal, locales.SetAppearance(), "", func() {
			a.segmented("appearance", &s.Appearance, []string{"system", "light", "dark"}, []string{locales.SetThemeSystem(), locales.SetThemeLight(), locales.SetThemeDark()})
		})
		settingRow(pal, locales.SetLanguage(), "", func() {
			a.popup("language", &s.Language, append([]string{"system"}, settings.Languages...), languageName, 180, pal)
		})
		settingRow(pal, locales.SetTranslucent(), locales.SetTranslucentDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.Vibrancy, pal)
		})
	})
	ui.Column().Style(style.Gap(8)).Children(func() {
		groupTitle(pal, locales.SetBackground())
		// A theme for each appearance: the tiles of one show its colors.
		for _, dark := range []bool{false, true} {
			label := locales.SetLightWindows()
			if dark {
				label = locales.SetDarkWindows()
			}
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.Padding(4, 4, 0, 4))
			ui.Row().Style(style.Gap(12), style.Wrap(true)).Children(func() {
				for _, t := range settings.KeroThemes {
					a.backgroundTile(pal, t.ID, backgroundName(t.ID, t.Name), dark)
				}
			})
		}
	})
	// A Ghostty theme in place of kero's: none goes back to kero's default.
	none := locales.SetThemeNone()
	themes := append([]string{none}, terminal.GhosttyThemes()...)
	ghostty := func(key, value string, choose func(string)) {
		if keroID(value) != "" {
			value = none
		}
		a.searchPopup(key, value, themes, 240, nil, pal, func(v string) {
			if v == none {
				v = settings.Default().LightTheme
			}
			choose(v)
		})
	}
	settingsGroup(pal, locales.SetColors(), locales.SetColorsDetail(themesDir()), func() {
		settingRow(pal, locales.SetLightWindows(), "", func() {
			ghostty("light", s.LightTheme, func(v string) { a.set.LightTheme = v })
		})
		settingRow(pal, locales.SetDarkWindows(), "", func() {
			ghostty("dark", s.DarkTheme, func(v string) { a.set.DarkTheme = v })
		})
	})
}

// themesDir is the directory of the user's Ghostty themes, which the
// Colors row names: mygo reads them from $XDG_CONFIG_HOME, on Windows
// from %LOCALAPPDATA% when that is unset, else from ~/.config, as
// Ghostty finds them. The home goes as ~.
func themesDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return themesDirFor(runtime.GOOS, os.Getenv("XDG_CONFIG_HOME"), os.Getenv("LOCALAPPDATA"), home)
}

// themesDirFor is themesDir's logic on its own, for a GOOS and the
// environment of the machine: no home directory gives no directory.
func themesDirFor(goos, xdg, localappdata, home string) string {
	dir := xdg
	if dir == "" && goos == "windows" {
		dir = localappdata
	}
	if dir == "" {
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	path := filepath.Join(dir, "ghostty", "themes")
	// The home goes as ~, but only when the path is under it: a sibling
	// directory that starts with the same letters is not under it.
	if home != "" && (path == home || strings.HasPrefix(path, home+string(filepath.Separator))) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// languageName names a language in itself, as "简体中文", so that whoever
// reads it finds theirs; "system" in the language the app shows.
func languageName(tag string) string {
	if tag == "system" {
		return locales.SetLanguageSystem()
	}
	return i18n.Autonym(tag)
}

// appIconName names a place the app's icon shows (settings.AppIcons).
func appIconName(id string) string {
	switch id {
	case "dock":
		return locales.SetAppIconDock()
	case "menubar":
		return locales.SetAppIconMenuBar()
	}
	return locales.SetAppIconBoth()
}

// localeTag is the tag of a language setting for App.SetLocale: "" follows
// the system's languages.
func localeTag(language string) string {
	if language == "system" {
		return ""
	}
	return language
}

// backgroundName is a wash's name in the language the app shows.
func backgroundName(id, name string) string {
	if t, ok := map[string]func() string{
		"rex": locales.BgPetal, "mist": locales.BgMist, "meadow": locales.BgMeadow, "dusk": locales.BgDusk,
		"tide": locales.BgTide, "apricot": locales.BgApricot, "aurora": locales.BgAurora, "dune": locales.BgDune, "paper": locales.BgPaper, "plain": locales.BgPlain,
	}[id]; ok {
		return t()
	}
	return name
}

// backgroundTile previews one of kero's themes as windows of an
// appearance show it, choosing it for them on a click: a card of its
// colors on its wash, with text, a prompt, the cursor and the programs'
// colors.
func (a *App) backgroundTile(pal *palette, id, name string, dark bool) {
	slot, key, windows := &a.set.LightTheme, "bg-light-", locales.SetLightWindows()
	if dark {
		slot, key, windows = &a.set.DarkTheme, "bg-dark-", locales.SetDarkWindows()
	}
	sel := keroID(*slot) == id
	tile := ui.ButtonBase().Key(key+id).Style(style.Direction(style.Vertical), style.Width(124), style.Gap(8), style.Align(style.Stretch)).Label(name + ", " + windows)
	// TODO(mygo 1.0): this handler changes *slot, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	tile.OnClick(func() {
		*slot = keroName(id)
		a.bump()
	})
	tile.Children(func() {
		l := keroLook(id, dark)
		th := l.term
		ui.Box().Children(func() {
			sw := raised(ui.Box().Style(style.Width(124), style.Height(80), style.Radius(12)), pal).Style(style.Overflow(style.Clip))
			sw.Style(ui.GradientFill(l.base))
			sw.Children(func() {
				// TODO(mygo 1.0): .LinearGradient(l.glow) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, ui.GradientFill(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), ui.GradientFill(l.glow))
				// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(style.Position(style.Absolute), style.Top(8), style.Left(8), style.Right(8), style.Bottom(8), style.Radius(8), style.Background(th.Background), style.Padding(8, 9), style.Justify(style.SpaceBetween)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
						// TODO(mygo 1.0): .TextColor(th.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Aa").Style(style.FontSize(17), style.TextColor(th.Foreground), style.Grow(1))
						// TODO(mygo 1.0): .Background(th.Selection) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Radius(4), style.Padding(1, 4), style.Background(th.Selection)).Children(func() {
							// TODO(mygo 1.0): .Font(a.termFamily()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Font(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(th.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("~/").Style(style.Font(a.termFamily()), style.FontSize(10), style.TextColor(th.Foreground))
						})
						// TODO(mygo 1.0): .Background(th.Cursor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(6), style.Height(13), style.Radius(1.5), style.Background(th.Cursor))
					})
					ui.Row().Style(style.Gap(3)).Children(func() {
						for i := range 8 {
							// TODO(mygo 1.0): .Background(th.Palette[i]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(th.Palette[i]))
						}
					})
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if sel {
				// The ring, a gap off the tile and around it, so that
				// nothing in the tile moves for it.
				// TODO(mygo 1.0): .Border(l.pal.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Position(style.Absolute), style.Top(-5), style.Left(-5), style.Right(-5), style.Bottom(-5), style.Radius(17), style.BorderWidth(2), style.BorderColor(l.pal.accent))
			}
		})
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		lblColor, lblWeight := pal.textMuted, 400
		if sel {
			lblColor, lblWeight = pal.text, 600
		}
		ui.Text(name).Style(style.FontSize(12.5), style.TextColor(lblColor), style.FontWeight(lblWeight), style.TextAlign(style.Center))
	})
}

// fontChoices are the fonts the picker offers: kero's own first, then
// the system's, then common coding fonts the user may have installed.
var fontChoices = []string{
	"JetBrains Mono Nerd Font", "System", "SF Mono", "Menlo", "Monaco", "JetBrains Mono", "Fira Code", "Cascadia Code",
	"Iosevka", "Berkeley Mono", "Geist Mono", "IBM Plex Mono", "Source Code Pro", "Hack", "Maple Mono",
}

// fontOptions are the families the font menu offers: kero's own, the
// system's, the common coding fonts, and every monospaced family the
// machine has, so that a font installed with the system is there to pick.
// Fonts installed while kero runs show after a restart, as MyGo lists
// them once. The system's is named in the language the app shows now.
func fontOptions() []string {
	return append([]string{fontChoices[0], locales.SetFontSystem()}, otherFonts()...)
}

// otherFonts are the families of fontOptions after kero's own and the
// system's, listed once.
var otherFonts = sync.OnceValue(func() []string {
	var opts []string
	seen := map[string]bool{fontChoices[0]: true, bundledFont: true}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		opts = append(opts, name)
	}
	for _, name := range fontChoices[2:] {
		add(name)
	}
	for _, f := range ui.FontFamilies() {
		if f.Monospaced {
			add(f.Name)
		}
	}
	return opts
})

func (a *App) terminalPage(pal *palette) {
	s := &a.set
	a.terminalPreview(pal)
	settingsGroup(pal, locales.SetText(), "", func() {
		settingRow(pal, locales.SetFont(), locales.SetFontDetail(), func() {
			// The picker's names for the settings' values: "" is kero's
			// font, "monospace" the system's.
			family := s.FontFamily
			switch family {
			case "":
				family = "JetBrains Mono Nerd Font"
			case "monospace":
				family = locales.SetFontSystem()
			}
			opts := fontOptions()
			if !slices.Contains(opts, family) {
				opts = append([]string{family}, opts...)
			}
			a.searchPopup("font", family, opts, 240, locales.SetUseFont, pal, func(v string) {
				switch v {
				case "JetBrains Mono Nerd Font":
					v = ""
				case locales.SetFontSystem():
					v = "monospace"
				}
				a.set.FontFamily = v
			})
		})
		settingRow(pal, locales.SetSize(), locales.SetSizeDetail(a.keys("text.bigger"), a.keys("text.smaller")), func() {
			sizes := []float32{10, 11, 12, 13, 14, 15, 16, 18, 20, 22, 24, 28}
			if !slices.Contains(sizes, s.FontSize) {
				sizes = append(sizes, s.FontSize)
				slices.Sort(sizes)
			}
			a.popup("size", &s.FontSize, sizes, func(v float32) string { return strconv.FormatFloat(float64(v), 'f', -1, 32) + " pt" }, 90, pal)
		})
		settingRow(pal, locales.SetCellWidth(), locales.SetCellWidthDetail(), func() {
			v := float64(s.CellWidth)
			slider("cw", &v, 0.8, 2, 160, pal).OnChange(func() {
				a.set.CellWidth = float32(int(v*100+0.5)) / 100
				a.bump()
			})
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%.2f×", s.CellWidth).Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.Width(40), style.FontFeatures("tnum"))
		})
		settingRow(pal, locales.SetLineHeight(), "", func() {
			v := float64(s.LineHeight)
			slider("lh", &v, 1, 2, 160, pal).OnChange(func() {
				a.set.LineHeight = float32(int(v*100+0.5)) / 100
				a.bump()
			})
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%.2f×", s.LineHeight).Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.Width(40), style.FontFeatures("tnum"))
		})
		weights := []int{300, 400, 500, 600}
		if !slices.Contains(weights, s.FontWeight) {
			weights = append(weights, s.FontWeight)
			slices.Sort(weights)
		}
		// The usual weights are named; a configured one between them shows
		// its number rather than a blank face.
		weightNames := map[int]string{
			300: locales.SetWeightLight(), 400: locales.SetWeightRegular(),
			500: locales.SetWeightMedium(), 600: locales.SetWeightSemibold(),
		}
		settingRow(pal, locales.SetWeight(), "", func() {
			a.popup("weight", &s.FontWeight, weights, func(w int) string {
				if name, ok := weightNames[w]; ok {
					return name
				}
				return strconv.Itoa(w)
			}, 140, pal)
		})
		settingRow(pal, locales.SetLigatures(), locales.SetLigaturesDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.Ligatures, pal)
		})
		settingRow(pal, locales.SetFontFeatures(), locales.SetFontFeaturesDetail(), func() {
			a.fontFeaturesField(pal)
		})
		settingRow(pal, locales.SetThicken(), locales.SetThickenDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.Thicken, pal)
		})
	})
	settingsGroup(pal, "", "", func() {
		settingRow(pal, locales.SetDimUnfocused(), locales.SetDimUnfocusedDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.DimUnfocused, pal)
		})
	})
	settingsGroup(pal, locales.SetCursor(), "", func() {
		settingRow(pal, locales.SetShape(), locales.SetShapeDetail(), func() {
			a.segmented("cursor", &s.Cursor, []string{"block", "bar", "underline"}, []string{locales.SetCursorBlock(), locales.SetCursorBar(), locales.SetCursorUnderline()})
		})
		settingRow(pal, locales.SetBlink(), "", func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.CursorBlink, pal)
		})
	})
	settingsGroup(pal, locales.SetInput(), "", func() {
		settingRow(pal, locales.SetOptionMeta(), locales.SetOptionMetaDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.OptionAsAlt, pal)
		})
		settingRow(pal, locales.SetCopyOnSelect(), locales.SetCopyOnSelectDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.CopyOnSelect, pal)
		})
		settingRow(pal, locales.SetRightClick(), "", func() {
			a.popup("rc", &s.RightClick, []string{"menu", "paste", "copyOrPaste"}, func(id string) string {
				return map[string]string{"menu": locales.SetRightClickMenu(), "paste": locales.SetRightClickPaste(), "copyOrPaste": locales.SetRightClickCopyOrPaste()}[id]
			}, 170, pal)
		})
		settingRow(pal, locales.SetClipboardRead(), locales.SetClipboardReadDetail(), func() {
			a.segmented("clip", &s.Clipboard, []string{"ask", "allow", "deny"}, []string{locales.SetAsk(), locales.SetAllow(), locales.SetDeny()})
		})
	})
	// mouse-scroll-multiplier's discrete: and precision:.
	settingsGroup(pal, locales.SetScrolling(), "", func() {
		settingRow(pal, locales.SetWheelScroll(), locales.SetWheelScrollDetail(), func() {
			rows := []float32{1, 2, 3, 4, 5, 6, 8, 10}
			if !slices.Contains(rows, s.ScrollDiscrete) {
				rows = append(rows, s.ScrollDiscrete)
				slices.Sort(rows)
			}
			a.popup("wheel", &s.ScrollDiscrete, rows, func(n float32) string {
				if n == float32(int(n)) {
					return locales.SetScrollRows(int(n))
				}
				return strconv.FormatFloat(float64(n), 'f', -1, 32)
			}, 110, pal)
		})
		settingRow(pal, locales.SetTrackpadScroll(), locales.SetTrackpadScrollDetail(), func() {
			v := float64(s.ScrollPrecision)
			slider("trackpad", &v, 0.25, 3, 160, pal).OnChange(func() {
				a.set.ScrollPrecision = float32(int(v*20+0.5)) / 20
				a.bump()
			})
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%.2f×", s.ScrollPrecision).Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.Width(40), style.FontFeatures("tnum"))
		})
	})
}

// terminalPreview uses the terminals' renderer for the font, cell geometry,
// and colors of the window's appearance.
func (a *App) terminalPreview(pal *palette) {
	light, dark := a.termThemes()
	th := light
	if pal.dark {
		th = dark
	}
	font := a.termFont()
	if a.ss.preview == nil && a.ss.previewError == nil {
		a.makePreview(font, th)
	}
	if a.ss.preview != nil {
		if !reflect.DeepEqual(font, a.ss.previewFont) {
			a.ss.preview.SetFont(font)
			a.ss.previewFont = font
		}
		if *th != a.ss.previewTheme {
			a.ss.preview.SetTheme(th, th)
			a.ss.previewTheme = *th
		}
	}
	// TODO(mygo 1.0): .Background(th.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	box := raised(ui.Column().Style(style.Radius(12), style.Padding(16, 18), style.Gap(0), style.Background(th.Background)), pal)
	box.Children(func() {
		metrics := (ui.Font{Family: font.Family, Size: font.Size, Weight: font.Weight, Thicken: font.Thicken}).Metrics()
		rowHeight := float32(math.Ceil(float64((metrics.Ascent + metrics.Descent + metrics.LineGap) * font.LineHeight)))
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case a.ss.previewError != nil:
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.ss.previewError.Error()).Style(style.TextColor(pal.textMuted))
		case a.ss.preview != nil:
			terminal.View(a.ss.preview).Key("terminal-preview").Style(style.Height(3*rowHeight), style.NoShrink(true)).IgnoreInput(true).
				Role(ui.RoleText).Label(a.ss.previewText)
		default: // libghostty-vt is loading
			// TODO(mygo 1.0): .Height(3 * rowHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Height(3*rowHeight), style.NoShrink(true))
		}
		ui.Row().Style(style.Gap(4), style.Margin(10, 0, 0, 0)).Children(func() {
			for i := range 16 {
				// TODO(mygo 1.0): .Background(th.Palette[i]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(16), style.Height(10), style.Radius(3), style.Background(th.Palette[i]))
			}
		})
	})
}

// makePreview makes the Terminal page's sample terminal once terminal.Load
// returns, which it waits for off the main thread: a development build
// downloads libghostty-vt the first time.
func (a *App) makePreview(font terminal.Font, th *terminal.Theme) {
	c := ui.Current()
	if a.ss.previewLoad == nil {
		loaded := make(chan error, 1)
		a.ss.previewLoad = loaded
		go func() {
			loaded <- terminal.Load()
			c.Post(a.bump)
		}()
	}
	var err error
	select {
	case err = <-a.ss.previewLoad:
		a.ss.previewLoad = nil
	default:
		return
	}
	var preview *terminal.Terminal
	if err == nil {
		conn := &previewConn{done: make(chan struct{})}
		preview, err = terminal.New(terminal.Options{
			Conn: conn, ResizeByConn: true,
			Font: font, Theme: th, DarkTheme: th,
			Padding: terminal.Padding{X: -1, Y: -1}, Scrollback: -1,
		})
		if err != nil {
			conn.Close()
		}
	}
	if err != nil {
		a.ss.previewError = err
		return
	}
	preview.Resize(80, 3)
	// Nerd Fonts' folder and branch icons expose missing font coverage.
	preview.Feed([]byte("\x1b[?25l\x1b[34m\uf07b ~/dev/kero \x1b[35m\ue0a0 main \x1b[32m❯ \x1b[0mgit status\r\n" +
		"modified:   \x1b[31msettings_view.go\x1b[0m\r\n" +
		"\x1b[35mfunc \x1b[34mmain\x1b[0m() { x := a != b && c >= d => ok }"))
	a.ss.preview = preview
	a.ss.previewText = strings.TrimSpace(preview.Text())
	a.ss.previewFont = font
	a.ss.previewTheme = *th
}

// previewConn holds a static terminal open without starting a shell.
type previewConn struct {
	done chan struct{}
	once sync.Once
}

func (p *previewConn) Read([]byte) (int, error) {
	<-p.done
	return 0, io.EOF
}

func (p *previewConn) Write(data []byte) (int, error) { return len(data), nil }

func (p *previewConn) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

// Resize keeps the sample's fixed grid while its view clips to the space available.
func (p *previewConn) Resize(cols, rows int) error { return nil }

// fontFeaturesField edits font-feature as a comma-separated list. What
// it can read applies as it is submitted or loses the focus; a tag it
// can't is left in the field, marked, for the user to fix.
func (a *App) fontFeaturesField(pal *palette) {
	wasEditing := a.ss.featuresEditing
	if !wasEditing {
		a.ss.featuresDraft = strings.Join(a.set.FontFeatures, ", ")
	}
	in := textField("features", &a.ss.featuresDraft, "ss01, cv05=2, -calt", 200, pal)
	in.Style(style.Font("monospace"))
	_, err := settings.ParseFontFeatures(a.ss.featuresDraft)
	if err != nil {
		in.Style(style.TextColor(pal.danger))
	}
	keep := func() {
		if fs, err := settings.ParseFontFeatures(a.ss.featuresDraft); err == nil && !slices.Equal(fs, a.set.FontFeatures) {
			a.set.FontFeatures = fs
		}
	}
	in.OnSubmit(keep)
	ui.Watch(in.Focused, func(editing, _ bool) {
		if !editing && a.ss.featuresEditing {
			keep()
		}
		a.ss.featuresEditing = editing
	})
	if !wasEditing {
		keep()
	}
}

func (a *App) shellPage(pal *palette) {
	s := &a.set
	login := shell.Login()
	note := locales.SetShellGroupDetail()
	if len(a.hosts) > 1 {
		note += " " + locales.SetShellThisComputer()
	}
	settingsGroup(pal, locales.SetShellGroup(), note, func() {
		settingRow(pal, locales.SetShell(), locales.SetShellDetail(proto.ShortDir(login)), func() {
			wasEditing := a.ss.shellEditing
			if !wasEditing {
				a.ss.shellDraft = s.Shell
			}
			in := textField("shell", &a.ss.shellDraft, proto.ShortDir(login), 220, pal)
			// Kept as it is submitted, or as the field loses the focus.
			in.OnSubmit(func() { a.set.Shell = strings.TrimSpace(a.ss.shellDraft) })
			ui.Watch(in.Focused, func(editing, _ bool) {
				if !editing && a.ss.shellEditing {
					a.set.Shell = strings.TrimSpace(a.ss.shellDraft)
				}
				a.ss.shellEditing = editing
			})
			if !wasEditing && strings.TrimSpace(a.ss.shellDraft) != s.Shell {
				a.set.Shell = strings.TrimSpace(a.ss.shellDraft)
			}
		})
		settingRow(pal, locales.SetScrollback(), locales.SetScrollbackDetail(), func() {
			sizes := []int{0, 1, 4, 16, 64}
			if !slices.Contains(sizes, s.Scrollback) {
				sizes = append(sizes, s.Scrollback)
			}
			a.popup("sb", &s.Scrollback, sizes, func(mb int) string {
				if mb == 0 {
					return locales.CommonNone()
				}
				return strconv.Itoa(mb) + " MB"
			}, 130, pal)
		})
		settingRow(pal, locales.SetImageLimit(), locales.SetImageLimitDetail(), func() {
			sizes := []int{0, 64, 256, 1024}
			if !slices.Contains(sizes, s.ImageLimit) {
				sizes = append(sizes, s.ImageLimit)
			}
			a.popup("il", &s.ImageLimit, sizes, func(mb int) string {
				if mb == 0 {
					return locales.CommonUnlimited()
				}
				return strconv.Itoa(mb) + " MB"
			}, 130, pal)
		})
	})
	settingsGroup(pal, locales.SetEnvironment(), locales.SetEnvironmentDetail(), func() {
		// A switch's label tells its entry apart: two entries of one
		// name would read alike to a screen reader, and a test's Click
		// would always find the first. The value tells same-name entries
		// apart; a counter does it for identical entries.
		dups := map[string]int{}
		for _, kv := range s.Env {
			dups[kv]++
		}
		for _, kv := range s.DisabledEnv {
			dups[kv]++
		}
		seen := map[string]int{}
		for _, enabled := range []bool{true, false} {
			entries := s.Env
			if !enabled {
				entries = s.DisabledEnv
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, kv := range entries {
				k, v, _ := strings.Cut(kv, "=")
				keyColor := pal.text
				if !enabled {
					keyColor = pal.textMuted
				}
				occ := seen[kv] + 1
				seen[kv] = occ
				label := locales.SetEnvironment() + ": " + kv
				if dups[kv] > 1 {
					label += " (" + strconv.Itoa(occ) + ")"
				}
				ui.Row().Key("env"+strconv.FormatBool(enabled)+strconv.Itoa(i)).Style(style.Padding(8, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(keyColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(k).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(600), style.TextColor(keyColor))
					// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(v).Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(pal.textMuted), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					on := enabled
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					a.toggle(&on, pal).Label(label).OnChange(func() {
						if enabled {
							a.set.Env = slices.Delete(slices.Clone(a.set.Env), i, i+1)
							a.set.DisabledEnv = append(slices.Clone(a.set.DisabledEnv), kv)
						} else {
							a.set.DisabledEnv = slices.Delete(slices.Clone(a.set.DisabledEnv), i, i+1)
							a.set.Env = append(slices.Clone(a.set.Env), kv)
						}
					})
					iconButton("rm", closeIcon, locales.CommonRemove(), pal, func() {
						if enabled {
							a.set.Env = slices.Delete(slices.Clone(a.set.Env), i, i+1)
						} else {
							a.set.DisabledEnv = slices.Delete(slices.Clone(a.set.DisabledEnv), i, i+1)
						}
						a.bump()
					})
				})
			}
		}
		ui.Row().Style(style.Padding(8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
			addEnv := func() {
				if kv := strings.TrimSpace(a.ss.envDraft); strings.Contains(kv, "=") {
					a.set.Env = append(slices.Clone(a.set.Env), kv)
					a.ss.envDraft = ""
				}
				a.bump()
			}
			in := textField("env-new", &a.ss.envDraft, "NAME=value", 0, pal)
			in.Style(style.Font("monospace"))
			in.OnSubmit(addEnv)
			a.fieldButton("env-add", locales.CommonAdd(), false, pal, addEnv)
		})
	})
}

func (a *App) notificationsPage(pal *palette) {
	s := &a.set
	note := ""
	if !mygo.NotificationsSupported() {
		note = locales.SetNotifyUnpackaged()
	}
	settingsGroup(pal, locales.SetNotifyWhen(), note, func() {
		settingRow(pal, locales.SetNotifyWaiting(), locales.SetNotifyWaitingDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.NotifyWaiting, pal)
		})
		settingRow(pal, locales.SetNotifyDone(), locales.SetNotifyDoneDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.NotifyDone, pal)
		})
		settingRow(pal, locales.SetNotifyFailed(), locales.SetNotifyFailedDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.NotifyFailed, pal)
		})
	})
	settingsGroup(pal, locales.SetHow(), "", func() {
		settingRow(pal, locales.SetPlaySound(), "", func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.NotifySound, pal)
		})
		settingRow(pal, locales.SetDockBadge(), locales.SetDockBadgeDetail(), func() { a.popup("dock-badge", &s.DockBadge, settings.DockBadgeModes, dockBadgeName, 180, pal) })
		settingRow(pal, locales.SetDockBounce(), locales.SetDockBounceDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.BounceDock, pal)
		})
	})
	a.button("test-notif", locales.SetTestNotification(), "", false, pal, func() {
		n := mygo.NewNotification(mygo.NotificationOptions{Title: "Kero", Body: locales.SetTestNotificationBody(), Silent: !s.NotifySound})
		go func() {
			if err := n.Show(); err != nil {
				a.update(func() {
					a.ss.toast = locales.SetNotifyError(err.Error())
					if a.setWin != nil {
						a.bump()
					}
				})
			}
		}()
	})
}

func (a *App) agentsPage(pal *palette) {
	s := &a.set
	settingsGroup(pal, locales.SetRemoteControl(), "", func() {
		settingRow(pal, locales.SetRemoteControlRow(), locales.SetRemoteControlDetail(), func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			a.toggle(&s.RemoteControl, pal)
		})
	})
	codeBlock(pal, "kero do pane.split.down\nkero do session.attention\nkero actions        # what kero do runs")
	settingsGroup(pal, locales.SetCli(), locales.SetCliDetail(), func() {
		detail := locales.SetCliNotInstalled()
		if a.ss.cliPath != "" {
			detail = a.ss.cliPath
		}
		settingRow(pal, locales.SetCliRow(), detail, func() {
			label := locales.CommonInstall()
			if a.ss.cliPath != "" {
				label = locales.CommonReinstall()
			}
			a.button("cli", label, "", a.ss.cliPath == "", pal, func() { a.installCLI(true) })
		})
	})
	settingsGroup(pal, locales.SetSkills(), locales.SetSkillsDetail(), func() {
		for _, st := range cli.SkillStates() {
			name := map[string]string{"claude": "Claude Code", "codebuddy": "CodeBuddy Code", "agents": "Codex, OpenCode, Pi"}[st.Agent]
			detail := map[string]string{"current": locales.SetSkillInstalled(), "outdated": locales.SetSkillOutdated(), "missing": locales.SetSkillMissing(), "unreadable": locales.SetSkillUnreadable()}[st.State] + " · " + proto.ShortDir(st.Dir)
			settingRow(pal, name, detail, func() {
				agent := st.Agent
				if st.State != "missing" {
					a.button("rm-"+agent, locales.CommonRemove(), "", false, pal, func() {
						if err := cli.RemoveSkill(agent); err != nil {
							a.toastIn(err.Error())
						}
					})
				}
				if st.State != "current" {
					label := locales.CommonInstall()
					if st.State == "outdated" {
						label = locales.CommonUpdate()
					}
					a.button("in-"+agent, label, "", true, pal, func() {
						if err := cli.InstallSkill(agent); err != nil {
							a.toastIn(err.Error())
						}
					})
				}
			})
		}
	})
	settingsGroup(pal, locales.SetProgramStatus(), locales.SetProgramStatusDetail(), nil)
	codeBlock(pal, "kero report working \"Deploying\" --progress 40\nkero report blocked \"Approve the migration?\" --kind permission\nkero report done \"Deployed\"")
}

// docLink opens a page of Kero's documentation in the browser: the
// accent's words and an arrow, under the group it tells more of.
func docLink(pal *palette, key, label, url string) {
	b := ui.ButtonBase().Key(key).Style(style.AlignSelf(style.Start), style.Padding(2, 4), style.Gap(3), style.Radius(5), style.Align(style.Center), style.TextColor(pal.accent), style.Hover(style.TextColor(pal.accent.Mix(pal.text, 0.25)))).Label(label).Tooltip(url)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(500))
		ui.Icon(linkIcon).Style(style.Width(11), style.Height(11))
	})
	b.OnClick(func() {
		mygo.Shell.OpenExternal(url)
	})
}

func codeBlock(pal *palette, code string) {
	// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(code).Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.55), style.TextColor(pal.text), style.Padding(12, 16), style.Radius(10), style.Background(pal.chip)).Selectable()
}

func (a *App) advancedPage(pal *palette) {
	settingsGroup(pal, locales.SetConfiguration(), locales.SetConfigurationDetail(), func() {
		settingRow(pal, locales.SetConfigFile(), proto.ShortDir(settings.Path()), func() {
			a.button("reveal-config", locales.CommonShowIn(fileManager()), "", false, pal, func() {
				if err := a.ensureConfig(); err != nil {
					a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
				} else {
					revealPath(settings.Path())
				}
			})
			a.button("edit-config", locales.CommonOpen(), "", true, pal, a.openConfig)
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, p := range a.ss.problems {
			ui.Row().Key("problem"+strconv.Itoa(i)).Style(style.Padding(0, 0, 8, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.attention), style.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(p).Style(style.FontSize(12.5), style.TextColor(pal.attention), style.Grow(1), style.MinWidth(0))
			})
		}
	})
	settingsGroup(pal, locales.SetBackgroundService(), locales.SetBackgroundServiceDetail(), func() {
		settingRow(pal, "kerod", a.ss.service, func() {
			a.button("svc-restart", locales.CommonRestart(), "", false, pal, func() {
				a.ss.confirm = &confirmation{
					open: true, title: locales.ConfirmRestartServiceTitle(),
					detail: locales.RestartServiceDetail(),
					action: locales.CommonRestart(), destroy: true,
					run: func() { a.restartDaemon(); time.AfterFunc(2*time.Second, func() { a.update(a.refreshService) }) },
				}
			})
		})
		settingRow(pal, locales.SetLog(), proto.ShortDir(filepath.Join(proto.Dir(), "kerod.log")), func() {
			a.button("log", locales.CommonShow(), "", false, pal, func() { revealPath(filepath.Join(proto.Dir(), "kerod.log")) })
		})
	})
	settingsGroup(pal, locales.SetData(), locales.SetDataDetail(), func() {
		settingRow(pal, locales.SetFolder(), proto.ShortDir(proto.Dir()), func() {
			a.button("reveal", locales.CommonShowIn(fileManager()), "", false, pal, func() { openPath(proto.Dir()) })
		})
		settingRow(pal, locales.SetReset(), locales.SetResetDetail(), func() {
			a.button("reset", locales.SetResetButton(), "", false, pal, func() {
				a.ss.confirm = &confirmation{
					open: true, title: locales.SetResetTitle(), detail: locales.SetResetConfirmDetail(), action: locales.SetResetAction(), destroy: true,
					run: func() {
						if err := a.applySettings(settings.Default()); err != nil {
							a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
						}
					},
				}
			})
		})
	})
}

// chooseNewSessionDir asks, with the system's dialog, for the folder new
// sessions start in. Cancelled with none chosen yet, the choice goes back
// to what it was.
func (a *App) chooseNewSessionDir() {
	if a.ss.choosingDir {
		return
	}
	a.ss.choosingDir = true
	// The button lives in the Settings window: the dialog is its, not the
	// main window's, which may be closed or behind it.
	win := a.setWin
	if win == nil {
		win = a.win
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: locales.NewSessionFolderTitle(), Directory: true, ButtonLabel: locales.CommonChoose(),
			Message: locales.NewSessionFolderMessage(),
		})
		a.update(func() {
			a.ss.choosingDir = false
			switch {
			case err == nil && len(paths) > 0:
				a.set.NewSessionDir, a.set.NewSessionPath = "custom", proto.ShortDir(paths[0])
			case a.set.NewSessionPath == "":
				a.set.NewSessionDir = cmp.Or(a.ss.dirBefore, "current")
			}
		})
	}()
}

// ensureConfig writes the configuration file, with its header, when
// there is none yet, so that there is a file to open. It says when it
// could not: a configuration that was not written is not one to open,
// and the editor would open a file of its own making instead.
func (a *App) ensureConfig() error {
	if _, err := os.Stat(settings.Path()); err == nil {
		return nil
	}
	return settings.Save(a.set)
}

// openConfig opens the configuration in the user's text editor. It is
// the Settings window's own toast that says when it could not: the
// button that asks is there, and the main window's toast is not shown
// in it.
func (a *App) openConfig() {
	if err := a.ensureConfig(); err != nil {
		a.ss.toast = locales.ToastSaveSettingsFailed(err.Error())
		return
	}
	if err := openTextFile(settings.Path()); err != nil {
		a.ss.toast = locales.ToastOpenConfigFailed(err.Error())
	}
}

// toastIn shows a short message in the window c is of.
func (a *App) toastIn(msg string) { c := ui.Current(); c.Toast(msg) }

// --- keyboard ---

func (a *App) keyboardPage(pal *palette) {
	ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
		textField("kb-search", &a.ss.filter, locales.SetKeyboardSearch(), 0, pal)
		if len(a.set.Shortcuts) > 0 {
			a.button("kb-reset", locales.SetRestoreDefaults(), "", false, pal, func() {
				a.set.Shortcuts = nil
				a.ss.notice = ""
			})
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.ss.notice != "" {
		// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(a.ss.notice).Style(style.FontSize(12), style.TextColor(pal.attention), style.Padding(0, 4))
	}
	q := strings.ToLower(strings.TrimSpace(a.ss.filter))
	menus := []string{"Kero", "Session", "Edit", "Pane", "View"}
	for _, menu := range menus {
		var acts []actions.Action
		for _, act := range actions.All {
			keys := actions.Glyphs(actions.Keys(act, a.set.Shortcuts))
			found := q == "" || strings.Contains(strings.ToLower(actionTitle(act.ID)), q) || strings.Contains(strings.ToLower(act.Title), q) || strings.Contains(strings.ToLower(keys), q) || strings.Contains(act.ID, q)
			if searchHits != nil {
				found = found && searchHits[strings.TrimSuffix(actionTitle(act.ID), "…")]
			}
			if act.Menu == menu && found {
				acts = append(acts, act)
			}
		}
		if len(acts) == 0 {
			continue
		}
		title := map[string]func() string{"Kero": locales.MenuApp, "Session": locales.MenuSession, "Edit": locales.MenuEdit, "Pane": locales.MenuPane, "View": locales.MenuView}[menu]()
		settingsGroup(pal, title, "", func() {
			for _, act := range acts {
				a.shortcutRow(pal, act)
			}
		})
	}
	// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(locales.SetKeyboardHelp()).Style(style.FontSize(12), style.TextColor(pal.textFaint), style.Padding(0, 4))
}

func (a *App) shortcutRow(pal *palette, act actions.Action) {
	keys := actions.Keys(act, a.set.Shortcuts)
	_, custom := a.set.Shortcuts[act.ID]
	ui.Row().Key(act.ID).Style(style.Padding(7, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(strings.TrimSuffix(actionTitle(act.ID), "…")).Style(style.FontSize(13.5), style.TextColor(pal.text), style.SingleLine(true))
			if act.Global {
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SetShortcutGlobal()).Style(style.FontSize(11.5), style.TextColor(pal.textFaint), style.SingleLine(true))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if custom && keys != act.Keys {
			// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			b := ui.ButtonBase().Key("undo").Style(style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textFaint), style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text))).Label(locales.SetUseDefault(actions.Glyphs(act.Keys))).Tooltip(locales.SetDefaultKeys(actions.Glyphs(act.Keys)))
			b.Children(func() { ui.Icon(returnIcon).Style(style.Width(12), style.Height(12)) })
			b.OnClick(func() {
				delete(a.set.Shortcuts, act.ID)
				if len(a.set.Shortcuts) == 0 {
					a.set.Shortcuts = nil
				}
				a.bump()
			})
		}
		recording := a.ss.recording == act.ID
		chip := ui.ButtonBase().Key("keys").Style(style.Height(26), style.MinWidth(84), style.Padding(0, 10), style.Radius(7), style.Align(style.Center), style.Justify(style.Center)).Label(locales.SetShortcutFor(strings.TrimSuffix(actionTitle(act.ID), "…")))
		hover := ui.NewSignal(false)
		chip.OnHover(hover.Set)
		face(chip, pal, pal.control)
		chip.Style(style.Background(func() style.Color {
			switch {
			case recording:
				return pal.accent.Alpha(0.18)
			case hover.Get():
				return pal.controlHover
			}
			return pal.control
		}))
		chip.Ref(&a.ss.recordRef)
		chip.OnClick(func() {
			if !recording {
				a.setRecording(act.ID)
				a.ss.recordRef.Focus()
				a.bump()
			}
		})
		if recording {
			chip.OnKey(func(k ui.KeyEvent) bool {
				if a.recordKey(act, k.Mods, k.Key) {
					a.bump()
					return true
				}
				return false
			})
			chip.OnFocusLeave(func() {
				if a.ss.recording == act.ID {
					a.setRecording("")
					a.bump()
				}
			})
			chip.Focus()
		}
		chip.Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case recording:
				// TODO(mygo 1.0): .TextColor(pal.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SetTypeShortcut()).Style(style.FontSize(12.5), style.TextColor(pal.accent), style.SingleLine(true))
			case keys == "":
				// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.CommonNone()).Style(style.FontSize(12.5), style.TextColor(pal.textFaint), style.SingleLine(true))
			default:
				// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(actions.Glyphs(keys)).Style(style.FontSize(13), style.TextColor(pal.text), style.SingleLine(true), style.FontFeatures("tnum"))
			}
		})
	})
}

// setRecording starts or ends typing a shortcut. While one is typed, the
// menus give up their key equivalents, which macOS gives keys to first:
// else typing one bound already, as ⌘D, would split a pane, not record.
func (a *App) setRecording(id string) {
	if a.ss.recording == id {
		return
	}
	was := a.ss.recording != ""
	a.ss.recording = id
	if was != (id != "") && a.win != nil {
		mygo.App.SetMenu(a.menu())
		a.applyGlobalShortcuts()
	}
}

// shortcutNeeds tells what a shortcut needs, typed without it.
func shortcutNeeds() string {
	if runtime.GOOS == "darwin" {
		return locales.SetShortcutNeedsMac()
	}
	return locales.SetShortcutNeedsPc()
}

// recordKey takes a key typed for a shortcut, reporting whether it took it.
func (a *App) recordKey(act actions.Action, mods ui.Modifiers, key ui.Key) bool {
	switch {
	case key == ui.KeyEscape && mods == 0:
		a.setRecording("")
		return true
	case (key == ui.KeyBackspace || key == ui.KeyDelete) && mods == 0:
		a.setShortcut(act.ID, "")
		a.setRecording("")
		return true
	}
	name, ok := keyNames[key]
	if !ok {
		return false // a modifier alone, or a key menus can't take
	}
	// A shortcut needs a modifier, unless it is a function key: the
	// letter F is not one, and a shortcut of it would take the plain F
	// keypress everywhere, as a menu's accelerator does.
	if mods&(ui.Super|ui.Ctrl|ui.Alt) == 0 && (key < ui.KeyF1 || key > ui.KeyF12) {
		a.ss.notice = shortcutNeeds()
		return true
	}
	var parts []string
	if mods&ui.Super != 0 && runtime.GOOS == "darwin" {
		parts = append(parts, "CmdOrCtrl")
	} else if mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	accel := strings.Join(append(parts, name), "+")
	a.setShortcut(act.ID, accel)
	a.setRecording("")
	return true
}

// setShortcut binds an action, taking the keys from any other that had
// them.
func (a *App) setShortcut(id, accel string) {
	sc := map[string]string{}
	for k, v := range a.set.Shortcuts {
		sc[k] = v
	}
	a.ss.notice = ""
	taken := ""
	if accel != "" {
		for _, other := range actions.All {
			if other.ID != id && strings.EqualFold(actions.Keys(other, sc), accel) {
				// The other action loses the keys: its own binding goes,
				// and it falls back to its default — which is none of its
				// own when the keys it had by default are the ones taken.
				delete(sc, other.ID)
				taken = other.ID
			}
		}
	}
	act, _ := actions.Find(id)
	if accel == act.Keys {
		delete(sc, id)
	} else {
		sc[id] = accel
	}
	if len(sc) == 0 {
		sc = nil
	}
	a.set.Shortcuts = sc
	// The other action says it has none now, when it has none: the keys
	// it had by default are the ones taken.
	if taken != "" {
		other, _ := actions.Find(taken)
		if actions.Keys(other, a.set.Shortcuts) == "" {
			a.ss.notice = locales.SetShortcutTaken(actions.Glyphs(accel), strings.TrimSuffix(actionTitle(other.ID), "…"))
		}
	}
}

// keyNames are the keys a shortcut takes, by their accelerator names.
var keyNames = func() map[ui.Key]string {
	m := map[ui.Key]string{
		ui.KeyEnter: "Enter", ui.KeyTab: "Tab", ui.KeySpace: "Space", ui.KeyBackspace: "Backspace", ui.KeyDelete: "Delete",
		ui.KeyEscape: "Escape", ui.KeyHome: "Home", ui.KeyEnd: "End", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
		ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
		ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".", ui.KeySlash: "/", ui.KeySemicolon: ";",
		ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]", ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
	}
	fs := []ui.Key{ui.KeyF1, ui.KeyF2, ui.KeyF3, ui.KeyF4, ui.KeyF5, ui.KeyF6, ui.KeyF7, ui.KeyF8, ui.KeyF9, ui.KeyF10, ui.KeyF11, ui.KeyF12}
	for i, k := range fs {
		m[k] = "F" + strconv.Itoa(i+1)
	}
	digits := []ui.Key{ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
	for i, k := range digits {
		m[k] = strconv.Itoa(i)
	}
	letters := []ui.Key{
		ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG, ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM,
		ui.KeyN, ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU, ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ,
	}
	for i, k := range letters {
		m[k] = string(rune('A' + i))
	}
	return m
}()
