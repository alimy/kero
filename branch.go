package main

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/proto"

	"kero/locales"
)

// gitChip is a pane's branch and its changes since HEAD, after its title:
// a click shows the Changes tab and the diffs. In a narrow pane, whose header the
// title and its controls fill, it shows its counts alone, or nothing.
func (a *App) gitChip(pal *palette, s *proto.Session, p *proto.Pane) {
	g := p.Git
	room := a.paneRef("card-" + p.ID).Bounds().W
	if room > 0 && room < 320 {
		return
	}
	compact := room > 0 && room < 460
	summary := gitSummary(g)
	// It gives up its room before the title does: its branch shrinks
	// first, down to its counts.
	b := ui.ButtonBase().Key("git").Style(style.Height(24), style.Padding(0, 8), style.Gap(5), style.Radius(7), style.Align(style.Center), style.Shrink(8)).
		Label(summary).Tooltip(summary + "\n" + a.tip(locales.GitShowChanges(), "changes.toggle"))
	b.Style(style.Hover(style.Background(pal.rowHover)))
	if a.prefs.Side == sideChanges {
		b.Style(style.Background(pal.rowHover))
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(pal.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(branchIcon).Style(style.Width(12), style.Height(12), style.TextColor(pal.textFaint), style.NoShrink(true))
		if compact && g.Files > 0 {
			a.lineCounts(pal, g.Added, g.Removed, 12)
			return
		}
		// TODO(mygo 1.0): .TextColor(pal.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(branchName(g)).Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(180))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st := gitState(g.State); st != "" {
			// TODO(mygo 1.0): .TextColor(pal.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(st).Style(style.FontSize(12), style.TextColor(pal.attention), style.SingleLine(true), style.NoShrink(true))
		}
		a.lineCounts(pal, g.Added, g.Removed, 12)
	})
	b.OnClick(func() {
		a.defer_(func() { a.toggleSide(sideChanges) })
	})
}

// branchName is a worktree's branch, or its commit while detached.
func branchName(g *proto.GitInfo) string {
	if g.Branch != "" {
		return g.Branch
	}
	if len(g.Head) >= 7 {
		return g.Head[:7]
	}
	return g.Head
}

// gitState names an operation in progress.
func gitState(st string) string {
	if say, ok := map[string]func() string{
		"merge": locales.GitMerging, "rebase": locales.GitRebasing, "cherry-pick": locales.GitCherryPicking, "revert": locales.GitReverting,
	}[st]; ok {
		return say()
	}
	return ""
}

// gitSummary says a worktree's status in a line: its branch, how far it
// is from its upstream, and what changed, as "fix-login ↑2 · 3 files +40 −2".
func gitSummary(g *proto.GitInfo) string {
	var b strings.Builder
	b.WriteString(branchName(g))
	if g.Ahead > 0 {
		b.WriteString(" ↑" + itoa(g.Ahead))
	}
	if g.Behind > 0 {
		b.WriteString(" ↓" + itoa(g.Behind))
	}
	if st := gitState(g.State); st != "" {
		b.WriteString(" · " + st)
	}
	if g.Files > 0 {
		b.WriteString(" · " + locales.ChangesFiles(g.Files))
		if g.Added > 0 {
			b.WriteString(" +" + itoa(g.Added))
		}
		if g.Removed > 0 {
			b.WriteString(" −" + itoa(g.Removed))
		}
	}
	return b.String()
}

// sessionGit is the worktree a session's row tells of: its lead pane's,
// else the one of the pane the user was in last, else any of its panes'.
func sessionGit(s *proto.Session) *proto.GitInfo {
	if s.Git != nil {
		return s.Git
	}
	if p := s.FocusPane(); p != nil && p.Git != nil {
		return p.Git
	}
	for i := range s.Panes {
		if s.Panes[i].Git != nil {
			return s.Panes[i].Git
		}
	}
	return nil
}

// offBranch is the branch to show by a session's name in the sidebar: one
// other than its repository's default, as an agent's in a worktree of its
// own; "" for the default, which every other session is on.
func offBranch(g *proto.GitInfo) string {
	if g == nil || g.Default == "" || g.Branch == g.Default {
		return ""
	}
	return branchName(g)
}
