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
func (a *App) gitChip(card ui.Element, pid string) {
	cardSize := card.Size()
	getGit := func() *proto.GitInfo {
		a.stateRev.Get()
		p := a.paneOf(pid)
		if p == nil {
			return nil
		}
		return p.Git
	}
	ui.Show(func() bool {
		g := getGit()
		if g == nil {
			return false
		}
		room := cardSize.Get().Width
		return room == 0 || room >= 320
	}, func() {
		summary := func() string {
			g := getGit()
			if g == nil {
				return ""
			}
			return gitSummary(g)
		}
		// It gives up its room before the title does: its branch shrinks
		// first, down to its counts.
		b := ui.ButtonBase().Key("git").Style(
			style.Height(24),
			style.Padding(0, 8),
			style.Gap(5),
			style.Radius(7),
			style.Align(style.Center),
			style.Shrink(8),
			style.Dynamic(func() style.Attr {
				a.prefsRev.Get()
				pal := paletteFor()
				if a.prefs.Side == sideChanges {
					return style.Background(pal.rowHover)
				}
				return style.Hover(style.Background(pal.rowHover))
			}),
		).Label(summary).Tooltip(func() string {
			a.prefsRev.Get()
			return summary() + "\n" + a.tip(locales.GitShowChanges(), "changes.toggle")
		})
		b.Children(func() {
			ui.Icon(branchIcon).Style(style.Width(12), style.Height(12), style.TextColor(cTextFaint), style.NoShrink(true))
			ui.Show(func() bool {
				g := getGit()
				room := cardSize.Get().Width
				return g != nil && room > 0 && room < 460 && g.Files > 0
			}, func() {
				a.lineCountsFunc(func() (int, int) {
					if g := getGit(); g != nil {
						return g.Added, g.Removed
					}
					return 0, 0
				}, 12)
			}, func() {
				ui.Text(func() string {
					if g := getGit(); g != nil {
						return branchName(g)
					}
					return ""
				}).Style(style.FontSize(12.5), style.TextColor(cTextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.MaxWidth(180))
				ui.Show(func() bool {
					g := getGit()
					return g != nil && gitState(g.State) != ""
				}, func() {
					ui.Text(func() string {
						if g := getGit(); g != nil {
							return gitState(g.State)
						}
						return ""
					}).Style(style.FontSize(12), style.TextColor(cAttention), style.SingleLine(true), style.NoShrink(true))
				})
				a.lineCountsFunc(func() (int, int) {
					if g := getGit(); g != nil {
						return g.Added, g.Removed
					}
					return 0, 0
				}, 12)
			})
		})
		b.OnClick(func() {
			a.toggleSide(sideChanges)
		})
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
