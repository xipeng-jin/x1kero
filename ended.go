package main

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/cli"
	"kero/internal/proto"
	"kero/locales"
)

// The sidebar's Ended and Archived (session-history): the coding agents'
// conversations that kerod remembers and no pane runs now, to resume in a
// session of their own, as the palette's Recent Conversations do.

// endedShown is how many of Ended show until Show All.
const endedShown = 5

type hostEnded struct {
	h *host
	c proto.Conversation
}

// askConversations asks the hosts whose conversations changed for them,
// as their states counted (State.Conversations).
func (a *App) askConversations() {
	for _, h := range a.hosts {
		cl := h.cl
		if cl == nil || h.convKnown || h.convAsked {
			continue
		}
		if time.Since(h.convAt) < time.Second {
			// A host that failed to answer is asked again in a moment,
			// not on every frame.
			continue
		}
		h.convAsked = true
		h.convAt = time.Now()
		gen, connection := h.convGen, h.gen
		go func() {
			var list []proto.Conversation
			err := cl.Call("conversations", nil, &list)
			a.update(func() { a.conversationsAnswered(h, list, gen, connection, err) })
		}()
	}
}

// conversationsAnswered is what a host's answer to the conversations call
// means: the list it knows, and whether it is asked again.
func (a *App) conversationsAnswered(h *host, list []proto.Conversation, gen uint64, connection int, err error) {
	if h.gen != connection {
		// The answer is of a connection that is gone: it tells nothing
		// of the kerod that is there now.
		return
	}
	h.convAsked = false
	if err != nil {
		if proto.IsUnknownMethod(err) {
			// An older kerod knows of none: ask it no more.
			h.convKnown = true
		}
		// Another failure is a link that broke: the list stays as it
		// was, and is asked for again.
		return
	}
	h.convs, h.convKnown = list, h.convGen == gen
	a.syncState()
}

func (a *App) endedSections() {
	ui.WatchFunc(func() struct{} {
		a.stateSt().Get()
		for _, h := range a.hostsSignal().Get() {
			h.statusSignal().Get()
		}
		return struct{}{}
	}, func(_, _ struct{}) {
		a.askConversations()
	}, nil)
	ui.Dynamic(func() {
		a.stateSt().Get()
		for _, h := range a.hostsSignal().Get() {
			h.statusSignal().Get()
		}
		a.endedAllSignal().Get()
		a.prefsSt().Get()
		a.setSt().Get()
		// Those a pane runs now show as their sessions.
		running := map[proto.AgentSession]bool{}
		for _, s := range a.st.Sessions {
			for _, p := range s.Panes {
				if p.AgentSession != nil {
					running[*p.AgentSession] = true
				}
			}
		}
		var ended, archived []hostEnded
		for _, h := range a.hosts {
			for _, cv := range h.convs {
				if running[proto.AgentSession{Agent: cv.Agent, ID: cv.ID}] {
					continue
				}
				if cv.Archived {
					archived = append(archived, hostEnded{h, cv})
				} else {
					ended = append(ended, hostEnded{h, cv})
				}
			}
		}
		newest := func(x, y hostEnded) int { return cmp.Compare(y.c.Updated, x.c.Updated) }
		slices.SortStableFunc(ended, newest)
		slices.SortStableFunc(archived, newest)
		if len(ended)+len(archived) == 0 {
			a.skillHint()
			return
		}
		a.endedSection("ended", locales.EndedTitle(), ended, &a.prefs.EndedOpen)
		a.endedSection("archived", locales.EndedArchived(), archived, &a.prefs.ArchivedOpen)
	})
}

func (a *App) endedSection(key, title string, list []hostEnded, open *bool) {
	c := ui.Current()
	if len(list) == 0 {
		return
	}
	openSig := ui.NewSignal(*open)
	ui.Watch(func() bool {
		a.prefsSt().Get()
		return *open
	}, func(v, _ bool) {
		openSig.Set(v)
	})
	turn := ui.AnimateTo(func() float32 { return 90 * b2f(openSig.Get()) }, ui.Snappy)

	hdr := ui.Row().Key("section-"+key).Style(
		style.Height(28),
		style.Margin(18, 0, 3, 0),
		style.Gap(6),
		style.Align(style.Center),
		style.Radius(6),
		palAttr(func(pal *palette) style.Attr {
			inset := float32(rowInset)
			if pal.dark {
				inset++
			}
			return style.Padding(0, 6, 0, inset)
		}),
	)
	hdr.OnClick(func() {
		*open = !*open
		openSig.Set(*open)
		a.savePrefs()
		a.syncPrefs()
	})
	hdr.ContextMenu(func(m *ui.Menu) { a.endedSectionMenu(m, key, list) })
	hdr.Children(func() {
		ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(cTextMuted), style.SingleLine(true))
		ui.Textf("%d", len(list)).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.FontFeatures("tnum"))
		ui.Icon(chevronIcon).Style(
			style.Width(11),
			style.Height(11),
			style.TextColor(cTextFaint),
			style.Rotate(turn.Get),
		)
	})
	ui.Show(openSig.Get, func() {
		shown := list
		if key == "ended" && !a.endedAll && len(list) > endedShown {
			shown = list[:endedShown]
		}
		now := c.Now()
		for _, he := range shown {
			a.endedRow(he.h, he.c, now)
		}
		if len(shown) < len(list) {
			more := ui.Row().Key("show-all").Style(
				style.Height(26),
				style.Align(style.Center),
				style.Radius(6),
				palAttr(func(pal *palette) style.Attr {
					inset := float32(rowInset)
					if pal.dark {
						inset++
					}
					return style.Of(
						style.Padding(0, 6, 0, inset),
						style.Hover(style.Background(pal.rowHover)),
					)
				}),
			)
			more.OnClick(func() {
				a.endedAll = true
				a.syncState()
			})
			more.Children(func() {
				ui.Text(locales.EndedShowAll(len(list))).Style(style.FontSize(12.5), style.TextColor(cTextFaint), style.SingleLine(true))
			})
		}
	})
}

func (a *App) endedRow(h *host, cv proto.Conversation, now time.Time) {
	key := "e-" + h.name + "-" + cv.Agent + "-" + cv.ID
	hovered := ui.NewSignal(false)
	row := ui.Row().Key(key).Style(
		style.Height(44),
		style.Padding(0, 6, 0, rowInset),
		style.Gap(10),
		style.Radius(8),
		style.Align(style.Center),
		palAttr(func(pal *palette) style.Attr { return style.Hover(style.Background(pal.rowHover)) }),
	)
	row.OnHover(func(in bool) { hovered.Set(in) })
	pointerTooltip(row, h.shortDir(cv.Dir))
	row.OnClick(func() {
		a.resumeConversation(h, cv)
	})
	row.ContextMenu(func(m *ui.Menu) { a.endedMenu(m, h, cv) })
	row.Children(func() {
		i := programIcons[cv.Agent]
		if i == nil {
			i = terminalIcon
		}
		ui.Icon(i).Style(style.Width(16), style.Height(16), style.TextColor(cTextMuted), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(cv.Label()).Style(style.FontSize(13), style.TextColor(cText), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				if h.remote() {
					a.hostTag(h)
				}
			})
			ui.Text(proto.DirName(cv.Dir)).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Show(func() bool { return hovered.Get() && !cv.Archived }, func() {
			iconButton("archive", archiveIcon, locales.EndedArchive(), func() {
				a.archiveConversation(h, cv, true)
			})
		}, func() {
			ui.Text(ago(cv.Updated, now)).Style(style.FontSize(12), style.TextColor(cTextFaint), style.SingleLine(true), style.NoShrink(true))
		})
	})
}

func (a *App) endedMenu(m *ui.Menu, h *host, cv proto.Conversation) {
	m.Item(locales.EndedResume()).OnClick(func() {
		a.resumeConversation(h, cv)
	})
	if cv.Archived {
		m.Item(locales.EndedRestore()).OnClick(func() {
			a.archiveConversation(h, cv, false)
		})
	} else {
		m.Item(locales.EndedArchive()).OnClick(func() {
			a.archiveConversation(h, cv, true)
		})
	}
	m.Separator()
	m.Item(locales.SessionCopyId()).OnClick(func() {
		a.copyToClipboard(cv.ID)
	})
	m.Item(locales.SessionCopyDirectory()).Disabled(cv.Dir == "").OnClick(func() {
		a.copyToClipboard(cv.Dir)
	})
	m.Item(locales.SessionRevealIn(fileManager())).Disabled(cv.Dir == "" || h.remote()).OnClick(func() {
		openPath(cv.Dir)
	})
	m.Separator()
	m.Item(locales.EndedDelete()).OnClick(func() {
		a.forgetConversation(h, cv)
	})
}

func (a *App) endedSectionMenu(m *ui.Menu, key string, list []hostEnded) {
	if key == "ended" {
		m.Item(locales.EndedArchiveAll()).OnClick(func() {
			for _, he := range list {
				a.archiveConversation(he.h, he.c, true)
			}
		})
		return
	}
	m.Item(locales.EndedDeleteAll()).OnClick(func() {
		a.setConfirm(&confirmation{
			open:    true,
			title:   locales.EndedDeleteAllTitle(len(list)),
			detail:  locales.EndedDeleteAllDetail(),
			action:  locales.EndedDelete(),
			destroy: true,
			run: func() {
				for _, he := range list {
					a.forgetConversation(he.h, he.c)
				}
			},
		})
	})
}

// archiveConversation moves a conversation to Archived, or back, at once,
// as its kerod will.
func (a *App) archiveConversation(h *host, cv proto.Conversation, archived bool) {
	if i := slices.IndexFunc(h.convs, func(o proto.Conversation) bool { return o.Agent == cv.Agent && o.ID == cv.ID }); i >= 0 {
		h.convs[i].Archived = archived
	}
	a.callOn(h, "conversation.archive", proto.ConversationParams{Agent: cv.Agent, ID: cv.ID, Archived: archived}, nil)
	a.syncState()
}

// forgetConversation has a conversation's kerod forget it; the agent
// keeps its own history of it.
func (a *App) forgetConversation(h *host, cv proto.Conversation) {
	h.convs = slices.DeleteFunc(h.convs, func(o proto.Conversation) bool { return o.Agent == cv.Agent && o.ID == cv.ID })
	a.callOn(h, "conversation.forget", proto.ConversationParams{Agent: cv.Agent, ID: cv.ID}, nil)
	a.syncState()
}

// skillHint tells, while there's no conversation to list, that listing
// them needs Kero's skill, which tells kerod each conversation's id: when
// no kind of agent has it.
func (a *App) skillHint() {
	c := ui.Current()
	ui.WatchFunc(func() struct{} {
		a.stateSt().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		a.refreshSkills(c.Now(), false)
	}, nil)
	ui.Show(func() bool {
		states := a.skillsSignal().Get()
		return len(states) > 0 && !slices.ContainsFunc(states, func(st cli.SkillState) bool { return st.State != "missing" })
	}, func() {
		hint := ui.Row().Key("ended-hint").Style(
			style.Margin(18, 0, 3, 0),
			style.Padding(6, 6, 6, rowInset),
			style.Radius(6),
			palAttr(func(pal *palette) style.Attr { return style.Hover(style.Background(pal.rowHover)) }),
		)
		hint.OnClick(func() {
			a.openSettings("agents")
		})
		hint.Children(func() {
			ui.Text(locales.EndedSetUpSkill()).Style(style.FontSize(12), style.TextColor(cTextFaint), style.Grow(1), style.MinWidth(0))
		})
	})
}
