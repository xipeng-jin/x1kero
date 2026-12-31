package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Surfaces stand out by their color and an edge, crisp, on whole pixels.
// In the light, the edge is a small soft shadow and no line, but for the
// panes', a hairline (paned); in the dark,
// where shadows hardly show, a hairline a little lighter than the
// surface, over a dark shadow, as a lit edge. These are kero's levels.

var darkSurfaceShadows = []s.BoxShadow{
	{X: 0, Y: 1, Blur: 1, Spread: 0, Color: s.RGBA(0, 0, 0, 0.2)},
	{X: 0, Y: 2, Blur: 2, Spread: -1, Color: s.RGBA(0, 0, 0, 0.2)},
	{X: 0, Y: 4, Blur: 6, Spread: -3, Color: s.RGBA(0, 0, 0, 0.24)},
}

func litEdgeAttr(pal *palette) s.Attr {
	return s.Of(
		s.BorderWidth(1),
		s.BorderColor(pal.text.Alpha(0.12)),
		ui.BorderGradient(ui.LinearGradient{
			Angle: 180, From: pal.text.Alpha(0.18), To: pal.text.Alpha(0.06),
		}),
	)
}

func raisedAttr(pal *palette) s.Attr {
	if pal.dark {
		return s.Of(litEdgeAttr(pal), s.Shadow(darkSurfaceShadows[0], darkSurfaceShadows[1:]...))
	}
	return s.Shadow(
		s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.cardShadow},
		s.BoxShadow{X: 0, Y: 1, Blur: 6, Spread: 0, Color: pal.cardShadow2},
	)
}

// raised lifts a surface off what is under it a little: the card, the
// selected row, buttons.
func raised(e ui.Element) ui.Element {
	return e.Style(palAttr(raisedAttr))
}

func panedAttr(pal *palette) s.Attr {
	if pal.dark {
		return raisedAttr(pal)
	}
	// Measured from Rex's at 2x: a darker outer pixel, a lighter inner.
	return s.Of(
		s.BorderWidth(0.5),
		s.BorderColor(s.RGBA(0, 0, 0, 0.106)),
		s.Shadow(s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.063), Inset: true}),
	)
}

// paned edges a pane's card, and the settings', flat on the wash: in the
// light a hairline and no shadow, as Rex's panes; in the dark, as raised.
func paned(e ui.Element) ui.Element {
	return e.Style(palAttr(panedAttr))
}

func chosenAttr(pal *palette) s.Attr {
	if pal.dark {
		return raisedAttr(pal)
	}
	return s.Shadow(
		s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)},
		s.BoxShadow{X: 0, Y: 0.5, Blur: 2, Spread: 0, Color: s.RGBA(0, 0, 0, 0.05)},
	)
}

// chosen lifts the chosen row of a list, the sidebars', a hair: an even
// ring a shade darker than what is under it, and a faint shadow close
// under it, as Rex's rows, lighter than a card's. In the dark, as raised.
func chosen(e ui.Element) ui.Element {
	return e.Style(palAttr(chosenAttr))
}

// menu lifts a menu as macOS 27 does, measured from its own: a fill a
// shade off white, lighter at the top; a dark hairline, a pixel of about
// 30% black, with a pixel of white inside it top and bottom; and a soft
// shadow, a little below, darkening what is under the menu's edge.
func menu(e ui.Element) ui.Element {
	return e.Style(palAttr(func(pal *palette) s.Attr {
		if pal.dark {
			return s.Of(
				s.Background(pal.popover),
				s.Shadow(
					s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 1, Color: s.RGBA(255, 255, 255, 0.12), Inset: true},
					s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: s.RGBA(0, 0, 0, 0.25)},
					s.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: 0, Color: s.RGBA(0, 0, 0, 0.4)},
				),
			)
		}
		return s.Of(
			ui.GradientFill(ui.LinearGradient{Angle: 180, From: s.Hex("#fbfbfb"), To: s.Hex("#f4f4f5")}),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: s.RGBA(255, 255, 255, 0.9), Inset: true},
				s.BoxShadow{X: 0, Y: -1, Blur: 0, Spread: 0, Color: s.RGBA(255, 255, 255, 0.9), Inset: true},
				s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.3), Inset: true},
				s.BoxShadow{X: 0, Y: 5, Blur: 10, Spread: 0, Color: s.RGBA(0, 0, 0, 0.22)},
			),
		)
	}))
}

// floating lifts a surface above the window: the palette, dialogs.
func floating(e ui.Element) ui.Element {
	return e.Style(palAttr(func(pal *palette) s.Attr {
		if pal.dark {
			sh := append(append([]s.BoxShadow(nil), darkSurfaceShadows...), s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: 0, Color: pal.floatShadow})
			return s.Of(litEdgeAttr(pal), s.Shadow(sh[0], sh[1:]...))
		}
		return s.Shadow(
			s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: pal.cardShadow},
			s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: 0, Color: pal.floatShadow},
		)
	}))
}

// faceAttr styles a control's face: see palette.control.
func faceAttr(pal *palette) s.Attr {
	if pal.controlShadow {
		return s.Shadow(
			s.BoxShadow{X: 0, Y: 0.5, Blur: 1.5, Spread: 0, Color: s.RGBA(0, 0, 0, 0.13)},
			s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.05)},
		)
	}
	return s.Of(litEdgeAttr(pal), s.Shadow(darkSurfaceShadows[0], darkSurfaceShadows[1:]...))
}

// button is kero's button: a raised surface, or the accent's for the
// primary one, with a label and, optionally, its keys.
func button(key, label, keys string, primary bool, onClick func()) ui.Element {
	return sizedButtonAt(key, label, keys, primary, 30, 8, false, onClick)
}

// defaultButton is button, focused when its dialog first appears, so that
// Return presses it.
func defaultButton(key, label, keys string, primary bool, onClick func()) ui.Element {
	return sizedButtonAt(key, label, keys, primary, 30, 8, true, onClick)
}

// fieldButton is a button beside a text field, of the field's height and
// corners, as a form's Add.
func fieldButton(key, label string, primary bool, onClick func()) ui.Element {
	return sizedButtonAt(key, label, "", primary, controlH+2, 7, false, onClick)
}

func sizedButtonAt(key, label, keys string, primary bool, height, radius float32, focus bool, onClick func()) ui.Element {
	b := ui.ButtonBase().Key(key).Style(
		s.Height(height),
		s.Padding(0, 14),
		s.Gap(8),
		s.Radius(radius),
		s.Align(s.Center),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 90 * time.Millisecond}, Colors: true}),
		palAttr(func(pal *palette) s.Attr {
			bg, fg := pal.control, pal.text
			hoverBg := pal.controlHover
			if primary {
				bg, fg = pal.accent, s.Hex("#ffffff")
				hoverBg = bg.Mix(s.Hex("#ffffff"), 0.08)
			}
			pressBg := bg.Mix(s.Hex("#000000"), 0.08)
			return s.Of(
				faceAttr(pal),
				s.Background(bg),
				s.TextColor(fg),
				s.Hover(s.Background(hoverBg)),
				s.Pressed(s.Background(pressBg)),
			)
		}),
	).Label(label)
	if focus {
		b.AutoFocus()
	}
	b.Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(500), s.SingleLine(true))
		if keys != "" {
			ui.Text(keys).Style(s.FontSize(12), s.TextColor(palColor(func(pal *palette) s.Color {
				fg := pal.text
				if primary {
					fg = s.Hex("#ffffff")
				}
				return fg.Alpha(0.55)
			})), s.SingleLine(true))
		}
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b
}

// borderless returns the theme with kero's look: its accent, and no lines
// around controls, which stand out by their fill: white fields and
// buttons on soft panels.
func borderless(pal *palette) *ui.Theme {
	base := ui.LightTheme()
	if pal.dark {
		base = ui.DarkTheme()
	}
	t := *base
	t.Accent = pal.accent
	t.Selection = pal.accent.Alpha(0.25)
	t.Border = s.Transparent
	t.Surface = pal.control
	t.SurfaceHover = pal.controlHover
	t.SurfacePressed = pal.controlHover.Mix(pal.text, 0.06)
	return &t
}

// toggle is kero's switch: a track that shows on and off alike, the
// accent's when on, with a knob that springs across. It returns the
// switch, for OnChange.
func toggle(on *ui.Signal[bool]) ui.Element {
	track := ui.AnimateColorTo(func() s.Color {
		pal := paletteFor()
		if on.Get() {
			return pal.accent
		}
		if pal.dark {
			return s.RGBA(255, 255, 255, 0.2)
		}
		return pal.text.Alpha(0.14)
	}, ui.Animation{Duration: 150 * time.Millisecond})
	knobX := ui.AnimateTo(func() float32 {
		return b2f(on.Get()) * 16
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.15}})

	sw := ui.SwitchBase(on).Style(
		s.Width(38),
		s.Height(22),
		s.Radius(11),
		s.Padding(2),
		s.NoShrink(true),
		s.Background(track.Get),
	)
	sw.Children(func() {
		ui.Box().Style(
			s.Width(18),
			s.Height(18),
			s.Radius(9),
			s.Background(s.Hex("#ffffff")),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: s.RGBA(0, 0, 0, 0.22)},
				s.BoxShadow{X: 0, Y: 0, Blur: 0, Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)},
			),
			s.Dynamic(func() s.Attr { return s.X(knobX.Get()) }),
		)
	})
	return sw
}

// toggleBound binds a *bool field (synced via rev) to toggle, invoking onChange
// when the user flips it.
func toggleBound(ptr *bool, rev *ui.Signal[uint64], onChange func()) ui.Element {
	sig := ui.NewSignal(*ptr)
	if rev != nil {
		ui.Watch(func() bool {
			rev.Get()
			return *ptr
		}, func(v, _ bool) {
			sig.Set(v)
		})
	}
	return toggle(sig).OnChange(func() {
		*ptr = sig.Peek()
		if onChange != nil {
			onChange()
		}
	})
}
