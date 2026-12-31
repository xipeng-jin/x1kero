package main

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// kero's form controls, as macOS 27 draws its own: a pop-up button, its
// choice beside the up and down chevrons in a soft disc, which the whole
// button takes on as the pointer comes, opening its menu over itself with
// the current item, checked, on it; a search menu, the same button with a
// search field atop its menu, for long lists; and a text field, rounded,
// with a faint stroke inside and the accent's glow around it while it has
// the focus.

var (
	updownIcon = glyph("lucide-chevrons-up-down")
	checkIcon  = glyph("lucide-check")
)

const (
	controlH = 24 // the height of macOS's regular controls
	popupH   = 28 // a pop-up button's, its disc 22
	// A menu's padding, its items' height, and where their labels start,
	// past the check.
	menuPad, menuItemH, menuTextX = 5, 24, 22
)

// popupFace draws a pop-up button on trig: its text, and the chevrons in
// a disc, which the button's own tint takes the place of as the pointer
// comes, deepening while its menu is open.
func popupFace(trig ui.Element, text func() string, open func() bool) {
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	trig.OnHover(func(in bool) { hovered.Set(in) })
	trig.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed.Set(true)
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})
	anim := ui.Animation{Duration: 120 * time.Millisecond}
	tintOf := func(pal *palette) s.Color {
		if pal.dark {
			return s.RGBA(255, 255, 255, 0.09)
		}
		return pal.text.Alpha(0.065)
	}
	bgColor := ui.AnimateColorTo(func() s.Color {
		pal := paletteFor()
		tint := tintOf(pal)
		if open() || pressed.Get() {
			return tint.Mix(pal.text, 0.06)
		}
		if hovered.Get() {
			return tint
		}
		return s.Transparent
	}, anim)
	discColor := ui.AnimateColorTo(func() s.Color {
		pal := paletteFor()
		if open() || pressed.Get() || hovered.Get() {
			return s.Transparent
		}
		return tintOf(pal)
	}, anim)

	trig.Style(
		s.Height(popupH),
		s.Padding(0, 3, 0, 10),
		s.Gap(6),
		s.Radius(popupH/2),
		s.Align(s.Center),
		s.Cursor(s.CursorDefault),
		s.Background(bgColor.Get),
	)
	trig.Children(func() {
		ui.Text(text).Style(s.FontSize(13), s.TextColor(cText), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
		ui.Box().Key("disc").Style(
			s.Width(22),
			s.Height(22),
			s.Radius(11),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
			s.Background(discColor.Get),
		).Children(func() {
			ui.Icon(updownIcon).Style(s.Width(16), s.Height(16), s.TextColor(palColor(func(p *palette) s.Color { return p.text.Alpha(0.85) })))
		})
	})
}

// popup chooses value among options, labeled by label, as a pop-up
// button no wider than width.
func popup[T comparable](key string, value *ui.Signal[T], options []T, label func(T) string, width float32) ui.Element {
	c := ui.Current()
	open := ui.NewSignal(false)
	sel := ui.SelectBaseOpen(value, open)
	trig := sel.Trigger.Key(key).Style(s.MaxWidth(width))
	popupFace(trig, func() string { return label(value.Get()) }, open.Get)
	size := c.Size()
	sel.Popup(func(panel ui.Element) {
		const edge = 8
		b := trig.Bounds()
		winH := size.Peek().Height
		maxH := max(winH-2*edge, menuItemH)
		menuH := min(float32(2*menuPad)+float32(len(options))*menuItemH, maxH)
		at := max(slices.Index(options, value.Peek()), 0)
		wantY := b.Y - (menuPad + float32(at)*menuItemH + (menuItemH-popupH)/2)
		if winH > 0 {
			wantY = max(edge, min(wantY, winH-edge-menuH))
		}
		below := winH - edge - (b.Y + b.H)
		above := b.Y - edge
		placedY := b.Y + b.H
		if winH > 0 && menuH > below && above > below {
			placedY = b.Y - min(menuH, above)
		}
		menuPanel(panel).Style(s.Y(wantY - placedY))
		ui.ScrollView().Key("items").Style(s.MaxHeight(func() s.Length {
			maxH := size.Get().Height - 2*edge - 2*menuPad
			if maxH < menuItemH {
				maxH = menuItemH
			}
			return s.Px(maxH)
		})).Children(func() {
			for _, o := range options {
				opt := o
				item := sel.Item(opt)
				item.Style(
					s.Height(menuItemH),
					s.Padding(0, 12, 0, 6),
					s.Gap(5),
					s.Radius(7),
					s.Align(s.Center),
					palAttr(func(pal *palette) s.Attr {
						return s.Of(
							s.TextColor(pal.text),
							s.Focused(s.Background(pal.accent), s.TextColor(s.Hex("#ffffff"))),
							s.Hover(s.Background(pal.accent), s.TextColor(s.Hex("#ffffff"))),
						)
					}),
				).Children(func() {
					ui.Icon(checkIcon).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.Dynamic(func() s.Attr {
						if value.Get() == opt {
							return s.Attr{}
						}
						return s.Opacity(0)
					}))
					ui.Text(label(opt)).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
				})
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, EdgeMargin: 8, SwallowOutside: true})
	return trig
}

// popupBound binds a *T field (synced via rev) to popup, invoking onChange
// when the user picks a new option.
func popupBound[T comparable](key string, ptr *T, rev *ui.Signal[uint64], options []T, label func(T) string, width float32, onChange func()) ui.Element {
	sig := ui.NewSignal(*ptr)
	if rev != nil {
		ui.Watch(func() T {
			rev.Get()
			return *ptr
		}, func(v, _ T) {
			sig.Set(v)
		})
	}
	return popup(key, sig, options, label, width).OnChange(func() {
		*ptr = sig.Peek()
		if onChange != nil {
			onChange()
		}
	})
}

// menuPanel styles a menu: rounded, lifted off the window.
func menuPanel(panel ui.Element) ui.Element {
	return menu(panel.Style(s.Padding(menuPad), s.Radius(13)))
}

func menuRow(item ui.Element, label string, current func() bool, highlighted func() bool) {
	item.Style(
		s.Height(menuItemH),
		s.Padding(0, 12, 0, 6),
		s.Gap(5),
		s.Radius(7),
		s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			pal := paletteFor()
			if highlighted() {
				return s.Of(s.Background(pal.accent), s.TextColor(s.Hex("#ffffff")))
			}
			return s.TextColor(pal.text)
		}),
	).Children(func() {
		ui.Icon(checkIcon).Style(s.Width(12), s.Height(12), s.NoShrink(true), s.Dynamic(func() s.Attr {
			if current() {
				return s.Attr{}
			}
			return s.Opacity(0)
		}))
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	})
}

// searchMenu is a search menu's state: open, what is typed, and the item
// the arrows or the pointer are on.
type searchMenu struct {
	open    ui.Signal[bool]
	query   ui.Signal[string]
	hi      ui.Signal[int]
	hovered string
	reveal  ui.Signal[uint64]
}

// searchPopup chooses value among options as a pop-up button, whose menu
// opens below it with a search field atop, for lists too long to scroll
// through: typing filters them, the arrows move, Return chooses and
// Escape closes. With custom set, a query no option is offers itself, as
// custom labels it: "Use “%s”". choose gets the choice.
func (a *App) searchPopup(key string, value func() string, options func() []string, width float32, custom func(string) string, choose func(string)) {
	c := ui.Current()
	if a.ss.menus == nil {
		a.ss.menus = map[string]*searchMenu{}
	}
	m := a.ss.menus[key]
	if m == nil {
		m = &searchMenu{}
		a.ss.menus[key] = m
	}
	trig := ui.ButtonBase().Key(key).Style(s.MaxWidth(width)).Label(value)
	trig.OnClick(func() {
		opening := !m.open.Peek()
		m.open.Set(opening)
		if opening {
			m.query.Set("")
			m.hovered = ""
			opts := options()
			m.hi.Set(max(slices.Index(opts, value()), 0))
			m.reveal.Set(m.reveal.Peek() + 1)
		}
	})
	ui.Show(m.open.Get, func() {
		// As a menu of macOS's, the menu holds the window while it is
		// open: a backdrop under it takes the wheel, so the page does not
		// scroll, and a press, which closes the menu and goes no further.
		ui.Overlay(func() {
			ui.Box().Key(key+"-back").
				Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)).
				Label(locales.CloseTheMenu()).
				OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress {
						m.open.Set(false)
					}
				}).
				OnScroll(func(ev ui.ScrollEvent) bool { return true })
		})
	})
	popupFace(trig, value, m.open.Get)

	const edge, gap, inset = 8, 4, 3
	size := c.Size()
	ui.PopoverBase(trig, &m.open, func(panel ui.Element) {
		panel.Key(key + "-menu")
		menuPanel(panel).Style(s.Margin(gap, 0, 0, 0), s.Width(max(width, 260)))

		filtered := func() (shown, labels []string) {
			raw := m.query.Get()
			q := strings.ToLower(strings.TrimSpace(raw))
			opts := options()
			exact := false
			for _, o := range opts {
				if q == "" || strings.Contains(strings.ToLower(o), q) {
					shown = append(shown, o)
				}
				exact = exact || strings.ToLower(o) == q
			}
			labels = slices.Clone(shown)
			if custom != nil && q != "" && !exact {
				trimmed := strings.TrimSpace(raw)
				shown = append(shown, trimmed)
				labels = append(labels, custom(trimmed))
			}
			return shown, labels
		}
		pick := func(i int) {
			shown, _ := filtered()
			if i >= 0 && i < len(shown) {
				m.open.Set(false)
				if shown[i] != value() {
					choose(shown[i])
				}
			}
		}

		var in *ui.TextInputElement
		frame := ui.Row().Key("search").Style(s.Margin(inset, inset, menuPad+inset, inset), s.Cursor(s.CursorText))
		frame.Children(func() {
			ui.Icon(searchIcon).Style(s.Width(12), s.Height(12), s.TextColor(cTextFaint), s.NoShrink(true))
			in = ui.TextInputBase(&m.query).
				Placeholder(locales.CommonSearch())
			in.OnChange(func() {
				m.hi.Set(0)
				m.reveal.Set(m.reveal.Peek() + 1)
			})
			in.OnSubmit(func() { pick(m.hi.Peek()) })
			in.Key("q").AutoFocus().
				Style(s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.FontSize(13)).
				Label(locales.CommonSearch())
		})
		field(frame, in.Focused)
		in.OnShortcut(0, ui.KeyDown, func() {
			shown, _ := filtered()
			m.hi.Set(min(m.hi.Peek()+1, max(len(shown)-1, 0)))
			m.reveal.Set(m.reveal.Peek() + 1)
		})
		in.OnShortcut(0, ui.KeyUp, func() {
			m.hi.Set(max(m.hi.Peek()-1, 0))
			m.reveal.Set(m.reveal.Peek() + 1)
		})

		ui.Dynamic(func() {
			shown, labels := filtered()
			if len(shown) == 0 {
				ui.Text(locales.CommonNoResults()).Style(s.FontSize(13), s.TextColor(cTextFaint), s.Padding(6, 12))
				return
			}
			ui.ScrollView().Key("items").Style(s.MaxHeight(func() s.Length {
				b := trig.Bounds()
				h := size.Get().Height
				room := max(h-(b.Y+b.H)-gap-edge, b.Y-gap-edge)
				listH := min(300, room-(2*menuPad+2*inset+controlH+2+menuPad))
				return s.Px(max(listH, menuItemH))
			})).Children(func() {
				for i, o := range shown {
					idx, opt, lbl := i, o, labels[i]
					row := ui.Row().Key(opt)
					row.OnHover(func(in bool) {
						if in && m.hovered != opt {
							m.hovered = opt
							m.hi.Set(idx)
						}
					})
					row.OnClick(func() { pick(idx) })
					menuRow(row, lbl, func() bool { return opt == value() }, func() bool {
						hi := min(max(m.hi.Get(), 0), len(shown)-1)
						return idx == hi
					})
					ui.Watch(func() uint64 {
						rev := m.reveal.Get()
						hi := min(max(m.hi.Get(), 0), len(shown)-1)
						if idx == hi {
							return rev + 1
						}
						return 0
					}, func(v, _ uint64) {
						if v > 0 {
							row.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
				}
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: gap, EdgeMargin: edge, SwallowOutside: true})
}

// field styles a text field's frame, around its input.
func field(frame ui.Element, focused func() bool) ui.Element {
	glow := ui.AnimateTo(func() float32 {
		return b2f(focused())
	}, ui.Animation{Duration: 120 * time.Millisecond})

	frame.Style(
		s.Height(controlH+2),
		s.Padding(0, 8),
		s.Gap(6),
		s.Radius(7),
		s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			pal := paletteFor()
			stroke := s.RGBA(0, 0, 0, 0.13)
			bg := s.Hex("#ffffff")
			if pal.dark {
				stroke, bg = s.RGBA(255, 255, 255, 0.13), s.RGBA(255, 255, 255, 0.06)
			}
			g := glow.Get()
			if g > 0 {
				return s.Of(
					s.Background(bg),
					s.Shadow(
						s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: stroke, Inset: true},
						s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 3.5 * g, Color: pal.accent.Alpha(0.32 * g)},
						s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: pal.accent.Alpha(0.75 * g), Inset: true},
					),
				)
			}
			return s.Of(
				s.Background(bg),
				s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: stroke, Inset: true}),
			)
		}),
	)
	return frame
}

// textField edits value in a field, returning its input, for OnSubmit,
// OnChange, and Focused.
func textField(key string, value *ui.Signal[string], placeholder string, width float32) *ui.TextInputElement {
	var in *ui.TextInputElement
	frame := ui.Row().Key(key).Style(s.Cursor(s.CursorText))
	if width > 0 {
		frame.Style(s.Width(width))
	} else {
		frame.Style(s.Grow(1))
	}
	frame.Children(func() {
		// The input fills the field, its padding its own, so that a click
		// anywhere in the field lands in it.
		in = ui.TextInputBase(value).Placeholder(placeholder)
		in.Key("in").Style(s.Grow(1), s.MinWidth(0), s.AlignSelf(s.Stretch), s.Padding(0, 8), s.FontSize(13)).Label(placeholder)
	})
	field(frame, in.Focused).Style(s.Padding(0))
	return in
}

// textFieldBound binds a *string field (synced via rev) to textField.
func textFieldBound(key string, ptr *string, rev *ui.Signal[uint64], placeholder string, width float32, onChange func()) *ui.TextInputElement {
	sig := ui.NewSignal(*ptr)
	if rev != nil {
		ui.Watch(func() string {
			rev.Get()
			return *ptr
		}, func(v, _ string) {
			sig.Set(v)
		})
	}
	in := textField(key, sig, placeholder, width)
	in.OnChange(func() {
		*ptr = sig.Peek()
		if onChange != nil {
			onChange()
		}
	})
	return in
}

// slider sets value between lo and hi, as macOS's slider: a thin track,
// the accent's up to a white knob, which the pointer and the arrows move.
// Held, the knob grows into a lens of glass that the track shows through,
// as AppKit's does, and as MyGo's own slider draws it. The knob's half
// width pads the track, so that the value spans the knob's travel.
func slider(key string, value *ui.Signal[float64], lo, hi float64, width float32) ui.Element {
	const knobW, knobH, trackH = 20, 16, 4
	pressed := ui.NewSignal(false)
	held := ui.AnimateTo(func() float32 {
		return b2f(pressed.Get())
	}, ui.Animation{Duration: 150 * time.Millisecond})

	sl := ui.SliderBase(value, lo, hi).Key(key).Style(s.Width(width), s.Height(controlH), s.Padding(0, knobW/2)).FocusRing(false)
	sl.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed.Set(true)
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})

	var drawPal *palette
	var drawFocus bool
	ui.Effect(func() {
		value.Get()
		held.Get()
		drawPal = paletteFor()
		drawFocus = sl.FocusVisible()
		sl.Repaint()
	})

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		pal := drawPal
		if pal == nil {
			pal = &lightPalette
		}
		track := pal.text.Alpha(0.14)
		if pal.dark {
			track = s.RGBA(255, 255, 255, 0.18)
		}
		f := float32(0)
		if hi > lo {
			f = float32((value.Peek() - lo) / (hi - lo))
		}
		f = min(max(f, 0), 1)
		h := held.Peek()
		accent, dark, focus := pal.accent, pal.dark, drawFocus

		x0, x1 := r.X+knobW/2, r.X+r.W-knobW/2
		cy := r.Y + r.H/2
		x := x0 + (x1-x0)*f
		g := 1 + 0.35*h
		knob := ui.Rect{X: x - knobW*g/2, Y: cy - knobH*g/2, W: knobW * g, H: knobH * g}
		rad := knob.H / 2
		if h > 0 {
			// The lens lightens what is behind it, under the track.
			p.Fill(knob, s.RGBA(255, 255, 255, 0.1*h), rad)
		}
		p.Fill(ui.Rect{X: x0 - trackH/2, Y: cy - trackH/2, W: x1 - x0 + trackH, H: trackH}, track, trackH/2)
		p.Fill(ui.Rect{X: x0 - trackH/2, Y: cy - trackH/2, W: x - x0 + trackH, H: trackH}, accent, trackH/2)
		face, rim, drop := s.Hex("#ffffff"), s.RGBA(0, 0, 0, 0.22), s.RGBA(0, 0, 0, 0.14)
		if dark {
			face, rim, drop = s.Hex("#e0e1e1"), s.RGBA(0, 0, 0, 0.7), s.RGBA(0, 0, 0, 0.3)
		}
		if h > 0 {
			p.Shadow(knob, rad, 0, 8, 14, -3, drop.Alpha(h))
		}
		if h < 1 {
			// A tight shadow edges the knob, a soft one lifts it.
			p.Shadow(knob, rad, 0, 0.5, 1, 0, s.RGBA(0, 0, 0, 0.08*(1-h)))
			p.Shadow(knob, rad, 0, 1.5, 7, 0, s.RGBA(0, 0, 0, 0.1*(1-h)))
			p.Fill(knob, face.Alpha(1-h), rad)
		}
		if h > 0 {
			// The lens's rim, lit on the inside.
			p.Border(knob, rim.Alpha(h), 1, rad)
			p.Border(ui.Rect{X: knob.X + 1, Y: knob.Y + 1, W: knob.W - 2, H: knob.H - 2}, s.RGBA(255, 255, 255, 0.25*h), 1, rad-1)
		}
		if focus {
			p.FocusRing(knob, rad)
		}
	})
	return sl
}

// sliderBound binds a *float64 field (synced via rev) to slider.
func sliderBound(key string, ptr *float64, rev *ui.Signal[uint64], lo, hi float64, width float32, onChange func()) ui.Element {
	sig := ui.NewSignal(*ptr)
	if rev != nil {
		ui.Watch(func() float64 {
			rev.Get()
			return *ptr
		}, func(v, _ float64) {
			sig.Set(v)
		})
	}
	return slider(key, sig, lo, hi, width).OnChange(func() {
		*ptr = sig.Peek()
		if onChange != nil {
			onChange()
		}
	})
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
