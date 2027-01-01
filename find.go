package main

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"kero/internal/proto"

	"kero/locales"
)

// findState is the find bar's: a search of a pane's output, its scrollback
// included, as Ghostty's find.
type findState struct {
	pane     string // the pane searched; "" while the bar is closed
	query    string
	paneSig  *ui.Signal[string]
	querySig *ui.Signal[string]
	focusSig *ui.Signal[uint64]
	stepSig  *ui.Signal[uint64]
	// focus has the field take the keyboard, its text selected, as the
	// bar opens.
	focus bool
	input *ui.TextInputElement
}

func (f *findState) paneSignal() *ui.Signal[string] {
	if f.paneSig == nil {
		f.paneSig = ui.NewSignal(f.pane)
	}
	return f.paneSig
}

func (f *findState) querySignal() *ui.Signal[string] {
	if f.querySig == nil {
		f.querySig = ui.NewSignal(f.query)
	}
	return f.querySig
}

func (f *findState) focusSignal() *ui.Signal[uint64] {
	if f.focusSig == nil {
		f.focusSig = ui.NewSignal[uint64](0)
	}
	return f.focusSig
}

func (f *findState) stepSignal() *ui.Signal[uint64] {
	if f.stepSig == nil {
		f.stepSig = ui.NewSignal[uint64](0)
	}
	return f.stepSig
}

func (f *findState) sync() {
	f.querySignal().Set(f.query)
	f.paneSignal().Set(f.pane)
	if f.focus {
		f.focusSignal().Set(f.focusSignal().Peek() + 1)
	}
}

// openFind opens the find bar over the pane the user is in, or gives the
// keyboard back to it, with the last query to type over.
func (a *App) openFind() {
	s := a.session(a.selected)
	if s == nil {
		return
	}
	id := a.focusOf(s)
	if p := a.paneOf(id); p == nil || p.Editor() {
		return
	}
	if a.find.pane != id {
		if t := a.findTerm(); t != nil {
			t.EndSearch()
		}
	}
	a.find.pane, a.find.focus = id, true
	a.find.sync()
}

// findStep goes to the next match, toward older output, or the previous
// one; with the bar closed it opens, the last query searched again.
func (a *App) findStep(back bool) {
	// In an Editor Pane, its editor's find bar steps, on its last query.
	if ep := a.focusedEditor(a.session(a.selected)); ep != nil && !a.side.focused {
		if ep.file.st != nil {
			cmd := editor.FindNext
			if back {
				cmd = editor.FindPrevious
			}
			ep.file.st.Run(cmd)
		}
		return
	}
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
	a.find.stepSignal().Set(a.find.stepSignal().Peek() + 1)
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
		e.foundSignal().Set(e.found)
		e.findSeq++
		go e.view.Page().StopFindInPage()
	}
	a.find.pane = ""
	a.find.sync()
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
func (a *App) findBar(p *proto.Pane, t *terminal.Terminal) {
	c := ui.Current()
	f := &a.find
	searchRev := ui.NewSignal(uint64(0))
	bumpSearch := func() { searchRev.Set(searchRev.Peek() + 1) }

	var cancelPoll func()
	var pollSearch func()
	pollSearch = func() {
		if cancelPoll != nil {
			cancelPoll()
			cancelPoll = nil
		}
		if t.SearchStatus().Searching {
			cancelPoll = c.After(30*time.Millisecond, func() {
				cancelPoll = nil
				bumpSearch()
				pollSearch()
			})
		}
	}
	ui.OnCleanup(func() {
		if cancelPoll != nil {
			cancelPoll()
		}
	})

	// A terminal attached anew, as settings change, searches again.
	qSig := f.querySignal()
	ui.Watch(qSig.Get, func(q, _ string) {
		if q != "" && t.SearchStatus().Text != q {
			t.Search(q)
			pollSearch()
		}
	})

	bar := ui.Row().Key("find").Style(
		style.Position(style.Absolute),
		style.Top(8),
		style.Right(12),
		style.Height(36),
		style.Padding(0, 4, 0, 12),
		style.Gap(4),
		style.Align(style.Center),
		style.Radius(10),
		style.Background(cPopover),
	).Label(locales.FindLabel())
	floating(bar).Children(func() {
		ui.Icon(searchIcon).Style(style.Width(13), style.Height(13), style.TextColor(cTextMuted), style.NoShrink(true))
		in := ui.TextInputBase(qSig).Placeholder(locales.FindPlaceholder())
		in.OnChange(func() {
			f.query = qSig.Peek()
			t.Search(f.query)
			bumpSearch()
			pollSearch()
		})
		in.OnSubmit(func() {
			if c.Modifiers()&ui.Shift != 0 {
				t.SearchPrevious()
			} else {
				t.SearchNext()
			}
			bumpSearch()
		})
		in.Key("q").AutoFocus().Style(style.Width(180), style.FontSize(13)).Label(locales.FindLabel())
		f.input = in
		ui.OnCleanup(func() {
			if f.input == in {
				f.input = nil
			}
		})
		ui.Watch(f.focusSignal().Get, func(_, _ uint64) {
			if f.focus {
				f.focus = false
				in.Focus()
				in.SetTextSelection(0, utf8.RuneCountInString(f.query))
			}
		})
		ui.Watch(f.stepSignal().Get, func(_, _ uint64) {
			bumpSearch()
		})

		ui.Text(func() string {
			searchRev.Get()
			q := qSig.Get()
			if q == "" {
				return ""
			}
			st := t.SearchStatus()
			switch {
			case st.Total == 0 && !st.Searching:
				return locales.FindNoMatches()
			case st.Total > 0:
				return locales.FindCount(itoa(st.Selected), itoa(st.Total))
			}
			return ""
		}).Style(
			style.FontSize(12),
			style.FontFeatures("tnum"),
			style.TextColor(cTextFaint),
			style.SingleLine(true),
			style.MinWidth(56),
			style.TextAlign(style.End),
			style.Margin(0, 4, 0, 0),
		)
		// Up goes back through the output, as Enter does, as in Ghostty.
		iconButton("next", chevronUpIcon, a.tip(locales.ActionFindNext(), "find.next"), func() { t.SearchNext(); bumpSearch() })
		iconButton("previous", chevronDownIcon, a.tip(locales.ActionFindPrevious(), "find.previous"), func() { t.SearchPrevious(); bumpSearch() })
		iconButton("close", closeIcon, locales.FindClose(), func() { a.closeFind() })
	})
	// Escape closes it from its field and its buttons alike.
	bar.OnShortcut(0, ui.KeyEscape, func() {
		a.closeFind()
	})
}
