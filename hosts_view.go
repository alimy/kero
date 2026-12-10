package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"
	"kero/internal/remote"
	"kero/internal/shell"

	"kero/locales"
)

var (
	hostIcon = glyph("f7-desktopcomputer")
)

// The sidebar is flat: groups, a remote host's tagged with its name (see
// groupView). A host shows only by its groups, and has no row of its own
// unless something there wants the user: hostNeedsRow. One with no
// sessions shows nowhere; Open Project and Settings › Hosts reach it.

// hostNeedsRow reports whether a host has a row of its own in the
// sidebar, besides its groups: while it can't be reached, wants updating
// first, or is busy with what the user asked, as installing Kero.
func (a *App) hostNeedsRow(h *host) bool {
	return h.busy != "" || h.conn == connFailed || h.conn == connVersion
}

// hostLine is a host in the sidebar while it needs a row of its own: its
// header, which tells how the app stands with it, then what keeps its
// sessions from showing, and what to do about it.
func (a *App) hostLine(pal *palette, h *host, top float32) {
	a.hostHeader(pal, h, top)
	a.hostNote(pal, h)
}

// hostHeader is a remote host's name, with how the app stands with it: a
// dot while it connects or failed to, a chip when Kero there wants
// updating.
func (a *App) hostHeader(pal *palette, h *host, top float32) {
	hdr := ui.Row().Key("host-"+h.name).Style(style.Height(30), style.Margin(top, 0, 2, 0), style.Padding(0, 6, 0, 8), style.Gap(7), style.Align(style.Center), style.Radius(6))
	hovered := ui.NewSignal(false)
	tipHover := pointerTooltip(hdr, "tip-host-"+h.name, a.hostTip(h))
	hdr.OnHover(func(in bool) {
		hovered.Set(in)
		tipHover(in)
	})
	hdr.ContextMenu(func(m *ui.Menu) { a.hostMenu(m, h) })
	hdr.Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.hostColor(h)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(hostIcon).Style(style.Width(14), style.Height(14), style.TextColor(pal.hostColor(h)), style.NoShrink(true))
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(h.name).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		ui.Spacer()
		a.hostState(pal, h)
		ui.Show(func() bool { return hovered.Get() && h.conn == connReady }, func() {
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			b := ui.ButtonBase().Key("add").Style(style.Width(20), style.Height(20), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted)).
				Label(locales.NewSessionIn(h.name)).Tooltip(locales.ActionNewSession())
			b.Style(style.Hover(style.Background(pal.rowHover), style.TextColor(pal.text)))
			b.Children(func() { ui.Icon(plusIcon).Style(style.Width(13), style.Height(13)) })
			b.OnClick(func() {
				a.newSessionOn(h, "")
			})
		})
	})
}

// hostTag names a remote host in its color, after the name of one of its
// groups, faded while the app has lost it.
func (a *App) hostTag(pal *palette, h *host) {
	col := pal.hostColor(h)
	// TODO(mygo 1.0): .Background(col.Alpha(0.14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	tag := ui.Row().Key("host").Style(style.Height(18), style.Padding(0, 6), style.Radius(5), style.Align(style.Center), style.NoShrink(true), style.Background(col.Alpha(0.14))).Tooltip(a.hostTip(h))
	if h.conn != connReady {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		tag.Style(ui.LiveOpacity(0.55))
	}
	tag.Children(func() {
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(h.name).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
	})
}

// hostState says how the app stands with a host, at the end of its row,
// or of its first group's header: a dot while it connects or failed to,
// a chip when Kero there wants updating or kerod restarting.
func (a *App) hostState(pal *palette, h *host) {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case h.busy != "":
		ui.Spinner().Style(style.Width(12), style.Height(12))
	case h.conn == connConnecting && h.loaded:
		a.hostDot(pal, pal.attention, locales.HostReconnecting())
	case h.conn == connConnecting:
		a.hostDot(pal, pal.textFaint, locales.StatusConnecting())
	case h.conn == connFailed:
		a.hostDot(pal, pal.danger, a.hostProblem(h))
	case h.conn == connVersion || h.behind():
		b := ui.ButtonBase().Key("update").Style(style.Height(22), style.Padding(0, 7), style.Gap(5), style.Radius(11), style.Align(style.Center)).
			Label(locales.HostUpdateAction(h.name)).Tooltip(a.hostVersionDetail(h))
		b.Style(style.Hover(style.Background(pal.rowHover)))
		b.Children(func() {
			// TODO(mygo 1.0): .Background(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.attention))
			// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.CommonUpdate()).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(pal.attention), style.SingleLine(true))
		})
		b.OnClick(func() {
			a.offerHostUpdate(h)
		})
	case h.stale():
		b := ui.ButtonBase().Key("restart").Style(style.Height(22), style.Padding(0, 7), style.Gap(5), style.Radius(11), style.Align(style.Center)).
			Label(locales.HostRestartAction(h.name)).Tooltip(locales.HostStaleTip(h.name, h.daemonApp, h.info.Kero))
		b.Style(style.Hover(style.Background(pal.rowHover)))
		b.Children(func() {
			// TODO(mygo 1.0): .Background(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.attention))
			// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.CommonRestart()).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(pal.attention), style.SingleLine(true))
		})
		b.OnClick(func() {
			a.offerHostRestart(h)
		})
	}
}

// hostDot says how the app stands with a host: a dot, and its words as
// the tooltip.
func (a *App) hostDot(pal *palette, col style.Color, label string) {
	ui.Box().Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(col), style.NoShrink(true), style.Margin(0, 4, 0, 0)).Label(label).Tooltip(label)
}

// hostTip tells what a host is: its address, and Kero there.
func (a *App) hostTip(h *host) string {
	tip := h.addr.String()
	if i := h.info; i.OS != "" {
		tip += "\n" + locales.HostAbout(i.Kero, i.OS+"/"+i.Arch, i.Hostname, i.User)
	}
	if h.conn == connFailed {
		tip += "\n" + h.err
	}
	return tip
}

// hostProblem words why the app can't reach a host.
func (a *App) hostProblem(h *host) string {
	switch {
	case errors.Is(h.errKind, remote.ErrNotInstalled):
		return locales.HostNotInstalled(h.name)
	case errors.Is(h.errKind, remote.ErrAuth):
		return locales.HostRefused(h.name)
	}
	return locales.HostCantConnect(h.name)
}

// hostNote says, under a host's header, what keeps its sessions from
// showing, and what to do about it.
func (a *App) hostNote(pal *palette, h *host) {
	// TODO(mygo 1.0): .Background(pal.chip) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("note-"+h.name).Style(style.Margin(0, 0, 6, 0), style.Padding(8, 10), style.Gap(6), style.Radius(8), style.Background(pal.chip)).Children(func() {
		var title, detail string
		switch {
		case h.busy == "install":
			title = locales.HostInstalling(h.name)
		case h.busy == "update":
			title = locales.HostUpdating(h.name)
		case h.busy == "restart":
			title = locales.HostRestarting(h.name)
		case h.conn == connVersion:
			title, detail = locales.HostVersionTitle(h.name), a.hostVersionDetail(h)
		case errors.Is(h.errKind, remote.ErrNotInstalled):
			// What the host said says it again.
			title = a.hostProblem(h)
		default:
			title, detail = a.hostProblem(h), h.err
			if errors.Is(h.errKind, remote.ErrAuth) && h.addr.Scheme == "ssh" {
				detail += "\n" + locales.HostAuthHint(h.addr.String())
			}
		}
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.text))
		if detail != "" {
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(style.FontSize(12), style.TextColor(pal.textMuted), style.LineHeight(1.35)).Selectable()
		}
		if h.busy != "" {
			return
		}
		ui.Row().Style(style.Gap(6), style.Margin(2, 0, 0, 0)).Children(func() {
			switch {
			case h.conn == connVersion:
				smallButton("update", locales.CommonUpdate(), true, pal, func() {
					a.offerHostUpdate(h)
				})
			case errors.Is(h.errKind, remote.ErrNotInstalled):
				smallButton("install", locales.HostInstall(), true, pal, func() {
					a.installOnHost(h)
				})
			}
			if h.conn == connFailed {
				smallButton("retry", locales.CommonTryAgain(), !errors.Is(h.errKind, remote.ErrNotInstalled), pal, func() {
					a.reconnectHost(h)
				})
			}
		})
	})
}

// smallButton is a button for a sidebar's note.
func smallButton(key, label string, primary bool, pal *palette, onClick func()) ui.Element {
	b := ui.ButtonBase().Key(key).Style(style.Height(24), style.Padding(0, 10), style.Radius(6), style.Align(style.Center)).Label(label)
	bg, fg := pal.control, pal.text
	if primary {
		bg, fg = pal.accent, style.Hex("#ffffff")
	}
	hover := bg.Mix(pal.text, 0.06)
	b.Style(style.Background(bg), style.TextColor(fg), style.Hover(style.Background(hover))).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(500), style.SingleLine(true))
	})
	b.OnClick(onClick)
	return b
}

// hostMenu is a host header's context menu.
func (a *App) hostMenu(m *ui.Menu, h *host) {
	ready := h.conn == connReady
	m.Item(locales.ActionNewSession()).Disabled(!ready).OnClick(func() {
		a.newSessionOn(h, "")
	})
	m.Item(locales.ActionOpenProject()).Disabled(!ready).OnClick(func() {
		a.openProjectOn(h)
	})
	m.Separator()
	m.Item(locales.HostReconnect()).OnClick(func() {
		a.reconnectHost(h)
	})
	m.Item(locales.HostRestartAction(h.name)).Disabled(h.rc == nil || h.busy != "").OnClick(func() {
		a.offerHostRestart(h)
	})
	if h.info.Server || h.conn == connVersion {
		m.Item(locales.HostUpdateAction(h.name)).Disabled(h.rc == nil || h.busy != "" || !released(mygo.App.Version())).OnClick(func() {
			a.offerHostUpdate(h)
		})
	}
	if errors.Is(h.errKind, remote.ErrNotInstalled) {
		m.Item(locales.HostInstall()).Disabled(h.busy != "").OnClick(func() {
			a.installOnHost(h)
		})
	}
	a.colorMenu(m, h)
	m.Separator()
	// TODO(mygo 1.0): this handler changes a.copyText, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	m.Item(locales.HostCopyAddress()).OnClick(func() {
		a.copy(h.addr.String())
	})
	m.Item(locales.HostSettings()).OnClick(func() {
		a.openSettings("hosts")
	})
	// TODO(mygo 1.0): this handler changes a.confirm, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	m.Item(locales.HostRemove()).OnClick(func() {
		a.confirm = a.removeHostConfirmation(h)
	})
}

// reconnectHost connects to a host again, now, with a new connection.
func (a *App) reconnectHost(h *host) {
	a.dropTerms(h)
	if h.cl != nil {
		go h.cl.Close()
		h.cl = nil
	}
	if h.rc != nil {
		go h.rc.Close() // ssh takes a moment to end: never on the main thread
		h.rc = nil
	}
	h.retries, h.err, h.errKind = 0, "", nil
	h.conn = connConnecting
	a.connectHost(h)
}

// removeHostConfirmation asks to remove a host from Settings › Hosts,
// which leaves its sessions running there.
func (a *App) removeHostConfirmation(h *host) *confirmation {
	name := h.name
	return &confirmation{
		open:    true,
		title:   locales.HostRemoveTitle(name),
		detail:  locales.HostRemoveDetail(name),
		action:  locales.CommonRemove(),
		destroy: true,
		run:     func() { a.removeHost(name) },
	}
}

func (a *App) removeHost(name string) {
	s := a.set.Clone()
	var keep = s.Hosts[:0]
	for _, h := range s.Hosts {
		if !strings.EqualFold(h.Name, name) {
			keep = append(keep, h)
		}
	}
	s.Hosts = keep
	a.applySettings(s)
}

// installOnHost asks, then installs Kero on a host the app reaches over
// SSH or WSL, as Kero's install script does, and connects.
func (a *App) installOnHost(h *host) {
	a.confirm = &confirmation{
		open:   true,
		title:  locales.HostInstallTitle(h.name),
		detail: locales.HostInstallDetail(h.name),
		action: locales.CommonInstall(),
		run:    func() { a.install(h) },
	}
	if a.win != nil {
		a.win.Focus()
	}
}

func (a *App) install(h *host) {
	version := mygo.App.Version()
	if !released(version) {
		version = ""
	}
	cmd, err := remote.InstallCommand(h.addr, version, true)
	if err != nil {
		a.toast(err.Error())
		return
	}
	h.busy = "install"
	go func() {
		out, err := cmd.CombinedOutput()
		a.update(func() {
			h.busy = ""
			if !slices.Contains(a.hosts, h) {
				return
			}
			if err != nil {
				msg := strings.TrimSpace(string(out))
				if i := strings.LastIndex(msg, "\n"); i >= 0 {
					msg = msg[i+1:]
				}
				if msg == "" {
					msg = err.Error()
				}
				a.toast(locales.HostInstallFailed(h.name, msg))
				return
			}
			a.toast(locales.HostInstalled(h.name))
			a.reconnectHost(h)
		})
	}()
}

// hostVersionDetail says how Kero on a host differs from this app, and
// what updates which.
func (a *App) hostVersionDetail(h *host) string {
	v, app := h.kero(), mygo.App.Version()
	switch {
	case h.ahead():
		return locales.HostNewerDetail(h.name, v, app)
	case !h.info.Server && !h.info.Updates:
		return locales.HostDesktopDetail(h.name, v, app)
	case !h.info.Updates:
		return locales.HostManualDetail(h.name, v, app)
	}
	return locales.HostVersionDetail(h.name, v, app)
}

// offerHostUpdate updates the server build of Kero on a host to this
// app's version, and restarts kerod there into it, asking first, as the
// restart ends the programs in its sessions. A host newer than the app,
// or one that updates otherwise, gets told what to do instead.
func (a *App) offerHostUpdate(h *host) {
	switch {
	case h.ahead():
		updater.CheckForUpdates()
		a.toast(a.hostVersionDetail(h))
		return
	case !h.info.Updates:
		a.toast(a.hostVersionDetail(h))
		return
	case !released(mygo.App.Version()):
		a.toast(locales.HostUpdateDev())
		return
	}
	detail := locales.HostUpdateDetail(h.name)
	if !h.info.Server {
		detail = locales.HostUpdateAppDetail(h.name)
	}
	a.confirm = &confirmation{
		open:    true,
		title:   locales.HostUpdateTitle(h.name, mygo.App.Version()),
		detail:  withRunning(detail, a.busyCount(h)),
		action:  locales.CommonUpdate(),
		destroy: true,
		run:     func() { a.hostRequest(h, "update") },
	}
	if a.win != nil {
		a.win.Focus()
	}
}

// offerHostRestart restarts kerod on a host, asking first while programs
// run in its sessions.
func (a *App) offerHostRestart(h *host) {
	a.confirm = &confirmation{
		open:    true,
		title:   locales.HostRestartTitle(h.name),
		detail:  withRunning(locales.HostRestartDetail(h.name), a.busyCount(h)),
		action:  locales.CommonRestart(),
		destroy: true,
		run:     func() { a.hostRequest(h, "restart") },
	}
	if a.win != nil {
		a.win.Focus()
	}
}

// hostRequest asks a host to update Kero, then restart kerod into it, or
// only to restart it; the app connects again as kerod comes back, its
// sessions with it, or, should it fail, as it stands.
func (a *App) hostRequest(h *host, what string) {
	rc := h.rc
	if rc == nil {
		a.toast(locales.HostNotConnected(h.name))
		return
	}
	h.busy = what
	version := mygo.App.Version()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var err error
		if what == "update" {
			err = rc.Host(ctx, proto.HostRequest{Kind: proto.KindUpdate, App: version})
		}
		if err == nil {
			err = rc.Host(ctx, proto.HostRequest{Kind: proto.KindRestart})
		}
		a.update(func() {
			h.busy = ""
			if !slices.Contains(a.hosts, h) {
				return
			}
			if err != nil {
				a.toast(fmt.Sprintf("%s: %v", h.name, err))
				// kerod may have stopped all the same: the connection
				// that disconnected waited for this.
				a.reconnect(h)
				return
			}
			if what == "update" {
				a.toast(locales.HostUpdated(h.name, version))
			}
			// Through the bridge, which stays, or through a new
			// connection to the listener of the kerod that follows.
			time.AfterFunc(time.Second, func() { a.update(func() { a.reconnectHost(h) }) })
		})
	}()
}

// openRemotePath opens what a path printed in a remote pane names, which
// the host tells: a folder in a new session there, a file in the editor
// of the host, in a pane beside, as nothing of this machine is the host's.
func (a *App) openRemotePath(h *host, id, link string) {
	path := lineSuffix.ReplaceAllString(link, "")
	cl := h.cl
	if cl == nil {
		return
	}
	base := a.workDir(id)
	go func() {
		var st proto.FSStat
		err := cl.Call("fs.stat", proto.FSStatParams{Path: path, Base: base}, &st)
		a.update(func() {
			switch {
			case err != nil:
				a.toast(err.Error())
			case !st.Exists:
				a.toast(locales.HostNoSuchFile(h.name, path))
			case st.Dir:
				a.newSessionIn(h, st.Path)
			default:
				s := a.session(id)
				if s == nil {
					for i := range a.st.Sessions {
						if a.st.Sessions[i].PaneByID(id) != nil {
							s = &a.st.Sessions[i]
						}
					}
				}
				if s == nil {
					return
				}
				// The host's editor, as its shell would run it.
				p := proto.CreateParams{Split: id, Direction: "down", Command: editorCommand(h, st.Path)}
				a.split(s, p)
			}
		})
	}()
}

// withRunning adds to what a restart does how many sessions run programs
// it ends, when any do.
func withRunning(detail string, n int) string {
	if n == 0 {
		return detail
	}
	return detail + " " + locales.RestartRunning(n) + "."
}

// editorCommand edits a file of a host in a pane, with the editor its
// shell names, $VISUAL or $EDITOR, else vi, or on Windows edit.
func editorCommand(h *host, file string) []string {
	if !h.windows() {
		return []string{"sh", "-c", `exec ${VISUAL:-${EDITOR:-vi}} "$1"`, "sh", file}
	}
	return []string{"powershell.exe", "-NoProfile", "-Command",
		`$e = if ($env:VISUAL) { $env:VISUAL } elseif ($env:EDITOR) { $env:EDITOR } else { 'edit' }; Invoke-Expression ($e + ' ' + ` + shell.PSQuote(shell.PSQuote(file)) + `)`}
}
