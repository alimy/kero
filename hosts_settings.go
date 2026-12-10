package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/remote"
	"kero/internal/settings"
	"kero/internal/tailscale"

	"kero/locales"
)

// hostDraft is the Hosts page's form, which adds a host, or a host's,
// which edits it.
type hostDraft struct {
	name, addr string
	err        string
	// editing is the name of the host edited, "" for none.
	editing string
}

// hostsPage is Settings › Hosts: the machines whose sessions the app
// shows beside this one's, which the configuration's host keys keep, as
// `kero hosts` does.
func (a *App) hostsPage(pal *palette) {
	settingsGroup(pal, locales.SetHosts(), locales.SetHostsDetail(), func() {
		if len(a.hosts) == 1 {
			settingRow(pal, locales.SetHostsNone(), locales.SetHostsNoneDetail(), func() {})
		}
		for _, h := range a.hosts[1:] {
			a.hostRow(pal, h)
		}
	})
	docLink(pal, "hosts-docs", locales.SetHostsDocs(), "https://kero.sh/docs/remote")
	settingsGroup(pal, locales.SetHostAdd(), locales.SetHostAddDetail(), func() {
		d := &a.ss.host
		ui.Row().Style(style.Padding(10, 0), style.Gap(8), style.Align(style.Center)).Children(func() {
			add := func() { a.addHost() }
			addr := textField("host-addr", &d.addr, locales.SetHostAddressPlaceholder(), 0, pal)
			addr.Style(style.Font("monospace"))
			addr.OnSubmit(add)
			textField("host-name", &d.name, locales.SetHostNamePlaceholder(defaultHostName(d.addr)), 130, pal).OnSubmit(add)
			a.fieldButton("host-add", locales.CommonAdd(), true, pal, add)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.err != "" {
			// TODO(mygo 1.0): .TextColor(pal.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(d.err).Style(style.FontSize(12), style.TextColor(pal.danger), style.Padding(0, 0, 10, 0))
		}
	})
	a.listenGroup(pal)
	settingsGroup(pal, locales.SetHostSettingsSplit(), locales.SetHostSettingsSplitDetail(), nil)
}

// tailnetLook is this machine on the tailnet, as tailscaled last told
// the Hosts page, and when.
type tailnetLook struct {
	self    tailscale.Self
	err     error
	at      time.Time
	looking bool
	copied  time.Time // when the address was copied, for a check mark
}

// listenGroup turns this machine into a host for Kero elsewhere: kerod's
// listener on the tailnet, the configuration's tailnet:// listen, which
// kerod follows as it changes.
func (a *App) listenGroup(pal *palette) {
	c := ui.Current()
	i := slices.IndexFunc(a.set.Listen, func(l string) bool {
		spec, err := remote.ParseListen(l)
		return err == nil && spec.Kind == "tailnet"
	})
	on := i >= 0
	detail, addr := locales.SetListenDetail(), ""
	if on {
		spec, _ := remote.ParseListen(a.set.Listen[i])
		detail, addr = a.listenAddress(spec.Port)
	}
	settingsGroup(pal, locales.SetListenTitle(), "", func() {
		settingRow(pal, locales.SetListen(), detail, func() {
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			toggle(&on, pal).OnClick(func() {
				s := a.set.Clone()
				s.Listen = slices.DeleteFunc(s.Listen, func(l string) bool {
					spec, err := remote.ParseListen(l)
					return err == nil && spec.Kind == "tailnet"
				})
				if on {
					s.Listen = append(s.Listen, "tailnet://:"+remote.ListenPort())
				}
				a.set = s
			})
		})
		// Only the desktop app updates itself so: a development build, or
		// a package manager's install, can't.
		if mygo.Updater.Enabled() {
			settingRow(pal, locales.SetRemoteUpdates(), locales.SetRemoteUpdatesDetail(), func() {
				// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
				toggle(&a.set.RemoteUpdates, pal)
			})
		}
		if addr == "" {
			return
		}
		// The address to add elsewhere, in a field of its own to copy.
		copied := time.Since(a.ss.tailnet.copied) < 1500*time.Millisecond
		// TODO(mygo 1.0): .Background(pal.control) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Margin(0, 0, 12, 0), style.Height(controlH+6), style.Padding(0, 3, 0, 10), style.Gap(8), style.Align(style.Center), style.Radius(7), style.Background(pal.control)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(addr).Style(style.Font("monospace"), style.FontSize(12.5), style.TextColor(pal.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).Selectable()
			icon, label := copyIcon, locales.HostCopyAddress()
			if copied {
				icon, label = checkIcon, locales.ToastCopied()
			}
			iconButton("copy-listen", icon, label, pal, func() {
				c.WriteClipboard(addr)
				a.ss.tailnet.copied = time.Now()
				go func() {
					time.Sleep(1500 * time.Millisecond)
					a.update(func() {}) // the check mark goes
				}()
			})
		})
	})
}

// listenAddress says where Kero elsewhere finds this machine's listener,
// asking tailscaled for its name now and then, and the address, once it
// is known.
func (a *App) listenAddress(port string) (detail, addr string) {
	t := &a.ss.tailnet
	if !t.looking && time.Since(t.at) > 30*time.Second {
		t.looking = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			self, err := tailscale.Status(ctx)
			cancel()
			a.update(func() { t.self, t.err, t.at, t.looking = self, err, time.Now(), false })
		}()
	}
	switch name := strings.TrimSuffix(t.self.DNSName, "."); {
	case name != "":
		return locales.SetListenOn(), "http://" + net.JoinHostPort(name, port)
	case t.err != nil:
		return locales.SetListenNoTailscale(), ""
	}
	return locales.SetListenDetail(), ""
}

// hostRow is a host in Settings › Hosts: how the app stands with it, and
// what the user may do about it.
func (a *App) hostRow(pal *palette, h *host) {
	status := a.hostStatus(h)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if groupRows++; groupRows > 1 {
		// TODO(mygo 1.0): .Background(pal.text.Alpha(0.07)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(pal.text.Alpha(0.07)))
	}
	if d := &a.ss.hostEdit; d.editing == h.name {
		a.hostEditor(pal, h)
		return
	}
	ui.Column().Key("host-"+h.name).Style(style.Padding(11, 0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(hostIcon).Style(style.Width(16), style.Height(16), style.TextColor(pal.textMuted), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(h.name).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(pal.text), style.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(h.addr.String()).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(pal.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Selectable()
				})
				col := pal.textMuted
				if h.conn == connFailed {
					col = pal.danger
				}
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(status).Style(style.FontSize(12), style.TextColor(col), style.LineHeight(1.35)).Selectable()
			})
			iconButton("edit", editIcon, locales.HostEdit(), pal, func() {
				a.ss.hostEdit = hostDraft{name: h.name, addr: h.cfg.Addr, editing: h.name}
				a.bump()
			})
			iconButton("reconnect", reloadIcon, locales.HostReconnect(), pal, func() { a.reconnectHost(h) })
			iconButton("remove", closeIcon, locales.HostRemove(), pal, func() {
				a.ss.confirm = a.removeHostConfirmation(h)
				a.bump()
			})
		})
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(0, 0, 0, 26)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SetHostRemoteControl()).Style(style.FontSize(12.5), style.TextColor(pal.text))
				// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.SetHostRemoteControlDetail(h.name)).Style(style.FontSize(12), style.TextColor(pal.textMuted), style.LineHeight(1.35))
			})
			// The switch shows the host's setting, which a click writes back.
			on, name := h.cfg.RemoteControl, h.name
			// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
			toggle(&on, pal).OnClick(func() {
				s := a.set.Clone()
				if cfg := s.Host(name); cfg != nil {
					cfg.RemoteControl = on
				}
				a.set = s
			})
		})
		// What fixes it, a button of its own size, under the host.
		ui.Row().Style(style.Padding(0, 0, 0, 26)).Children(func() {
			switch {
			case h.busy != "":
			case errorsIsNotInstalled(h):
				a.button("install", locales.HostInstall(), "", true, pal, func() { a.installOnHost(h) })
			case h.conn == connVersion || h.behind():
				a.button("update", locales.HostUpdateAction(h.name), "", true, pal, func() { a.offerHostUpdate(h) })
			}
		})
	})
}

// hostEditor is a host's row as the user edits its address and name.
func (a *App) hostEditor(pal *palette, h *host) {
	d := &a.ss.hostEdit
	ui.Column().Key("edit-"+h.name).Style(style.Padding(10, 0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			save := func() { a.saveHost(h) }
			addr := textField("edit-addr", &d.addr, locales.SetHostAddressPlaceholder(), 0, pal)
			addr.Style(style.Font("monospace"))
			addr.OnSubmit(save)
			textField("edit-name", &d.name, locales.SetHostNamePlaceholder(defaultHostName(d.addr)), 130, pal).OnSubmit(save)
			a.fieldButton("edit-cancel", locales.CommonCancel(), false, pal, func() {
				*d = hostDraft{}
				a.bump()
			})
			a.fieldButton("edit-save", locales.CommonSave(), true, pal, save)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.err != "" {
			// TODO(mygo 1.0): .TextColor(pal.danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(d.err).Style(style.FontSize(12), style.TextColor(pal.danger))
		}
	})
}

// saveHost gives a host the address and name the user edited. A host
// renamed keeps its connection; one of another address connects again.
func (a *App) saveHost(h *host) {
	defer a.bump()
	d := &a.ss.hostEdit
	addr := strings.TrimSpace(d.addr)
	name := strings.TrimSpace(d.name)
	if addr == "" {
		d.err = locales.SetHostNeedsAddress()
		return
	}
	if name == "" {
		name = defaultHostName(addr)
	}
	parsed, err := settings.ParseHost(name + "=" + addr)
	if err != nil {
		d.err = err.Error()
		return
	}
	if o := a.set.Host(parsed.Name); o != nil && !strings.EqualFold(o.Name, h.name) {
		d.err = locales.SetHostNameTaken(parsed.Name)
		return
	}
	s := a.set.Clone()
	cfg := s.Host(h.name)
	if cfg == nil { // removed meanwhile
		*d = hostDraft{}
		return
	}
	cfg.Name, cfg.Addr = parsed.Name, parsed.Addr
	// syncHosts finds the host by its new name, and keeps it while its
	// address stays.
	h.name = parsed.Name
	a.set = s
	*d = hostDraft{}
}

func errorsIsNotInstalled(h *host) bool { return errors.Is(h.errKind, remote.ErrNotInstalled) }

// hostStatus says how the app stands with a host.
func (a *App) hostStatus(h *host) string {
	switch {
	case h.busy == "install":
		return locales.HostInstalling(h.name)
	case h.busy == "update":
		return locales.HostUpdating(h.name)
	case h.busy == "restart":
		return locales.HostRestarting(h.name)
	case h.conn == connConnecting && h.loaded:
		return locales.HostReconnecting()
	case h.conn == connConnecting:
		return locales.StatusConnecting()
	case h.conn == connFailed && errors.Is(h.errKind, remote.ErrNotInstalled):
		return a.hostProblem(h)
	case h.conn == connFailed:
		return a.hostProblem(h) + ": " + h.err
	case h.conn == connVersion:
		return a.hostVersionDetail(h)
	}
	i := h.info
	s := locales.HostConnected(i.Kero, i.OS+"/"+i.Arch, i.Hostname, i.User)
	if n := len(a.sessionsOf(h)); n > 0 {
		s += " · " + locales.HostSessions(n)
	}
	return s
}

// defaultHostName is the name a host of an address takes when the user
// gives none.
func defaultHostName(addr string) string {
	a, err := remote.ParseAddr(addr)
	if err != nil {
		return "devbox"
	}
	return a.Label()
}

// addHost adds the host of the Hosts page's form.
func (a *App) addHost() {
	d := &a.ss.host
	addr := strings.TrimSpace(d.addr)
	name := strings.TrimSpace(d.name)
	if addr == "" {
		d.err = locales.SetHostNeedsAddress()
		return
	}
	if name == "" {
		name = defaultHostName(addr)
	}
	h, err := settings.ParseHost(name + "=" + addr)
	if err != nil {
		d.err = err.Error()
		return
	}
	if a.set.Host(h.Name) != nil {
		d.err = locales.SetHostNameTaken(h.Name)
		return
	}
	s := a.set.Clone()
	s.Hosts = append(s.Hosts, h)
	a.set = s
	*d = hostDraft{}
}
