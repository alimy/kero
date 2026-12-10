package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// worktreeAsk asks the name of the branch a new session checks out in a
// worktree of its own (plans/git.md, Phase 3), to start it on a host
// with p.
type worktreeAsk struct {
	open   bool
	create bool
	branch string
	host   *host
	p      proto.CreateParams
}

// newWorktreeSession asks a branch's name for a session in a worktree of
// its own, of the repository of the session the user is in, else of its
// host's first project.
func (a *App) newWorktreeSession() {
	h := a.selectedHost()
	if h.cl == nil {
		a.toast(locales.HostNotConnected(h.label()))
		return
	}
	var p proto.CreateParams
	if cur := a.session(a.selected); cur != nil && a.hostOf(cur.ID) == h {
		p.Project, p.After, p.Dir = cur.Project, cur.ID, cur.FocusPane().WorkDir()
		p.Cols, p.Rows = cur.Cols, cur.Rows
	}
	if a.set.WorktreeBase == "current" {
		p.Base = "HEAD"
	}
	a.wtAsk = &worktreeAsk{open: true, host: h, p: p}
}

func (a *App) worktreeView(pal *palette) {
	w := a.wtAsk
	if w == nil {
		return
	}
	a.dialog(&w.open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(pal.overlay))
		floating(panel.Style(style.Width(420), style.Padding(22), style.Gap(8), style.Radius(14), style.Background(pal.popover)), pal).Label(locales.WorktreeTitle())
		// TODO(mygo 1.0): .TextColor(pal.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(locales.WorktreeTitle()).Style(style.FontSize(15), style.FontWeight(650), style.TextColor(pal.text))
		detail := locales.WorktreeDetailDefault()
		if w.p.Base == "HEAD" {
			detail = locales.WorktreeDetailCurrent()
		}
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(detail).Style(style.FontSize(13), style.TextColor(pal.textMuted), style.LineHeight(1.4))
		ui.Row().Style(style.Margin(8, 0, 0, 0)).Children(func() {
			in := textField("branch", &w.branch, locales.WorktreeBranch(), 0, pal)
			in.AutoFocus()
			in.OnSubmit(func() {
				w.create = true
				a.bump()
			})
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.Margin(14, 0, 0, 0)).Children(func() {
			a.button("cancel", locales.CommonCancel(), "esc", false, pal, func() { w.open = false })
			a.button("ok", locales.WorktreeCreate(), "↩", true, pal, func() { w.create = true })
		})
	})

	if branch := strings.TrimSpace(w.branch); w.create && branch != "" {
		w.open = false
		w.create = false
		w.p.Worktree = branch
		a.create(w.host, w.p, w.p.Project)
	}
	if !w.open {
		a.wtAsk = nil
		a.focusTerminal()
	}
}

// askCloseWorktree closes a session in a worktree of its own once the
// user says whether its worktree goes with it, as what kerod finds the
// removal would lose decides: Remove at hand when nothing, Keep when
// changes. A worktree another session works in stays, unasked.
func (a *App) askCloseWorktree(id string) {
	s, h := a.session(id), a.hostOf(id)
	cl := h.cl
	if s == nil || cl == nil {
		return
	}
	name := s.DisplayName(a.set.SessionName)
	go func() {
		var wc proto.WorktreeCheck
		err := cl.Call("worktree.check", proto.IDParams{ID: id}, &wc)
		a.update(func() {
			if a.session(id) == nil {
				return
			}
			keep := func() { a.endSession(id, proto.CloseParams{ID: id}) }
			if err != nil || wc.Shared {
				keep()
				return
			}
			remove := func(force bool) func() {
				return func() { a.endSession(id, proto.CloseParams{ID: id, RemoveWorktree: true, Force: force}) }
			}
			path := h.shortDir(wc.Path)
			cf := &confirmation{
				open: true, title: locales.WorktreeRemoveTitle(name),
				action: locales.WorktreeRemove(), run: remove(false), alt: locales.WorktreeKeep(), altRun: keep,
			}
			switch {
			case wc.Files > 0:
				cf.detail = locales.WorktreeRemoveDirty(wc.Files, path, wc.Branch)
				cf.action, cf.run = locales.WorktreeKeep(), keep
				cf.alt, cf.altRun, cf.altDestroy = locales.WorktreeRemoveAnyway(), remove(true), true
			case wc.Merged:
				cf.detail = locales.WorktreeRemoveMerged(path, wc.Branch)
			default:
				cf.detail = locales.WorktreeRemoveUnmerged(path, wc.Branch)
			}
			a.confirm = cf
		})
	}()
}
