package main

import (
	"math"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// palette is kero's colors, for the light and the dark appearance.
type palette struct {
	dark bool

	sidebar      s.Color // under the sidebar where no material shows
	text         s.Color
	textMuted    s.Color // project headers, times
	textFaint    s.Color // counts, hints
	rowHover     s.Color
	rowSelected  s.Color
	rowSelBorder s.Color
	rowShadow    s.Color

	card        s.Color // the terminal's card
	cardBorder  s.Color
	cardShadow  s.Color
	cardShadow2 s.Color
	floatShadow s.Color
	cardDim     s.Color // a pane the user is not in
	// edge and edgeHigh are the hairlines around surfaces in the dark:
	// cards and rows, and what floats or takes a click.
	edge     s.Color
	edgeHigh s.Color
	// veil fades a pane the user is not in, its text too, as Ghostty's
	// unfocused-split-opacity.
	veil     s.Color
	buttonBg s.Color
	// Controls' faces: buttons, fields, selects, a segmented control's
	// choice. Light ones stand on a soft shadow; dark ones on their
	// lighter fill alone, with a hint of light along their top, as macOS
	// draws them.
	control       s.Color
	controlHover  s.Color
	controlShadow bool
	controlLight  s.Color
	divider       s.Color
	chip          s.Color

	attention s.Color // needs you
	attnSoft  s.Color
	done      s.Color // the filled check
	onDone    s.Color
	danger    s.Color
	onDanger  s.Color // text and glyphs on a danger fill
	accent    s.Color
	onAccent  s.Color // text and glyphs on an accent fill

	overlay   s.Color // behind dialogs
	popover   s.Color
	kbd       s.Color
	kbdBorder s.Color
}

var lightPalette = palette{
	sidebar:      s.Hex("#eceef4"),
	text:         s.Hex("#1d1d1f"),
	textMuted:    s.Hex("#6e6e78"),
	textFaint:    s.Hex("#a3a3ad"),
	rowHover:     s.RGBA(0, 0, 0, 0.04),
	rowSelected:  s.Hex("#ffffff"),
	rowSelBorder: s.RGBA(0, 0, 0, 0.05),
	rowShadow:    s.RGBA(20, 20, 50, 0.08),

	card:          s.Hex("#ffffff"),
	cardBorder:    s.RGBA(0, 0, 0, 0.07),
	cardShadow:    s.RGBA(0, 0, 0, 0.07),
	cardShadow2:   s.RGBA(0, 0, 0, 0.035),
	floatShadow:   s.RGBA(20, 20, 40, 0.14),
	cardDim:       s.RGBA(255, 255, 255, 0.58),
	veil:          s.RGBA(250, 248, 252, 0.28),
	buttonBg:      s.Hex("#ffffff"),
	control:       s.Hex("#ffffff"),
	controlHover:  s.Hex("#f7f7f9"),
	controlShadow: true,
	divider:       s.RGBA(0, 0, 0, 0.06),
	chip:          s.RGBA(0, 0, 0, 0.045),

	attention: s.Hex("#c27b0f"),
	attnSoft:  s.RGBA(232, 154, 40, 0.13),
	done:      s.Hex("#1d1d1f"),
	onDone:    s.Hex("#ffffff"),
	danger:    s.Hex("#d93a35"),
	onDanger:  s.Hex("#ffffff"),
	accent:    s.Hex("#3b6cf6"),
	onAccent:  s.Hex("#ffffff"),

	overlay:   s.RGBA(10, 10, 30, 0.12),
	popover:   s.Hex("#ffffff"),
	kbd:       s.RGBA(0, 0, 0, 0.04),
	kbdBorder: s.RGBA(0, 0, 0, 0.09),
}

var darkPalette = palette{
	dark:         true,
	sidebar:      s.Hex("#141418"),
	text:         s.Hex("#ececf0"),
	textMuted:    s.Hex("#a9a9b4"),
	textFaint:    s.Hex("#83838f"),
	rowHover:     s.RGBA(255, 255, 255, 0.05),
	rowSelected:  s.RGBA(255, 255, 255, 0.10),
	rowSelBorder: s.RGBA(255, 255, 255, 0.06),
	rowShadow:    s.RGBA(0, 0, 0, 0.25),

	card:         s.Hex("#232328"),
	cardBorder:   s.RGBA(255, 255, 255, 0.08),
	cardShadow:   s.RGBA(0, 0, 0, 0.35),
	cardShadow2:  s.RGBA(0, 0, 0, 0.2),
	floatShadow:  s.RGBA(0, 0, 0, 0.45),
	cardDim:      s.RGBA(35, 35, 40, 0.5),
	veil:         s.RGBA(14, 13, 18, 0.42),
	edge:         s.RGBA(255, 255, 255, 0.075),
	edgeHigh:     s.RGBA(255, 255, 255, 0.11),
	buttonBg:     s.Hex("#404047"),
	control:      s.Hex("#404047"),
	controlHover: s.Hex("#4a4a52"),
	controlLight: s.RGBA(255, 255, 255, 0.09),
	divider:      s.RGBA(255, 255, 255, 0.07),
	chip:         s.RGBA(255, 255, 255, 0.07),

	attention: s.Hex("#f0a33a"),
	attnSoft:  s.RGBA(240, 163, 58, 0.15),
	done:      s.Hex("#ececf0"),
	onDone:    s.Hex("#161618"),
	danger:    s.Hex("#ff6961"),
	onDanger:  s.Hex("#ffffff"),
	accent:    s.Hex("#6b93ff"),
	onAccent:  s.Hex("#161618"),

	overlay:   s.RGBA(0, 0, 0, 0.35),
	popover:   s.Hex("#232327"),
	kbd:       s.RGBA(255, 255, 255, 0.06),
	kbdBorder: s.RGBA(255, 255, 255, 0.1),
}

// paletteFor is the colors of the current window (ui.Current), from its
// theme. Reading it inside a binding or effect follows appearance and
// theme changes.
func paletteFor() *palette { return lookFor().pal }

// Reactive color getters for style attributes (follow light/dark and theme
// changes): cX is paletteFor().x, to pass where a style takes a func.
func cText() s.Color      { return paletteFor().text }
func cTextMuted() s.Color { return paletteFor().textMuted }
func cTextFaint() s.Color { return paletteFor().textFaint }
func cCard() s.Color      { return paletteFor().card }
func cAccent() s.Color    { return paletteFor().accent }
func cAttention() s.Color { return paletteFor().attention }
func cDanger() s.Color    { return paletteFor().danger }
func cPopover() s.Color   { return paletteFor().popover }
func cOverlay() s.Color   { return paletteFor().overlay }
func cChip() s.Color      { return paletteFor().chip }
func cKbd() s.Color       { return paletteFor().kbd }
func cControl() s.Color   { return paletteFor().control }

func palColor(fn func(*palette) s.Color) func() s.Color {
	return func() s.Color { return fn(paletteFor()) }
}

func palAttr(fn func(*palette) s.Attr) s.Attr {
	return s.Dynamic(func() s.Attr { return fn(paletteFor()) })
}

// Terminal themes on the card's color, with palettes tuned to read on it:
// Apple's system colors, a little deeper in the light.
var lightTermTheme = &terminal.Theme{
	Foreground:    s.Hex("#1d1d1f"),
	Background:    lightPalette.card,
	Cursor:        s.Hex("#1d1d1f"),
	CursorText:    s.Hex("#ffffff"),
	Selection:     s.Hex("#cfdcfb"),
	SelectionText: s.Hex("#1d1d1f"),
	Palette: [16]s.Color{
		s.Hex("#1d1d1f"), s.Hex("#d3302f"), s.Hex("#22863a"), s.Hex("#b08800"),
		s.Hex("#2f5bd8"), s.Hex("#a033c4"), s.Hex("#0f8199"), s.Hex("#8e8e93"),
		s.Hex("#5f5f66"), s.Hex("#ef4444"), s.Hex("#2fa84f"), s.Hex("#d4a017"),
		s.Hex("#3b82f6"), s.Hex("#c04ee0"), s.Hex("#14a3bf"), s.Hex("#b4b4bb"),
	},
}

var darkTermTheme = &terminal.Theme{
	Foreground:    s.Hex("#e6e6ea"),
	Background:    darkPalette.card,
	Cursor:        s.Hex("#e6e6ea"),
	CursorText:    s.Hex("#161618"),
	Selection:     s.Hex("#2f4170"),
	SelectionText: s.Hex("#ffffff"),
	Palette: [16]s.Color{
		s.Hex("#3a3a40"), s.Hex("#ff6b64"), s.Hex("#4fd17a"), s.Hex("#f2c14e"),
		s.Hex("#6b9bff"), s.Hex("#d07cf0"), s.Hex("#4cc9e0"), s.Hex("#c9c9cf"),
		s.Hex("#6c6c78"), s.Hex("#ff8a84"), s.Hex("#74e397"), s.Hex("#ffd479"),
		s.Hex("#8fb3ff"), s.Hex("#e09cf7"), s.Hex("#7fdcec"), s.Hex("#f5f5f7"),
	},
}

// backdrop paints the window's wash of color, under the sidebar and
// between the cards: the base on the root, a glow from the top right on
// row, which holds everything else. It lies over the window's material,
// which shows through a little; the plain one is the material alone.
func backdrop(row ui.Element) {
	c := ui.Current()
	vibrancy := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		l := lookFor()
		vib := vibrancy.Get()
		if l.plain {
			bg := l.pal.sidebar
			if vib {
				bg = bg.Alpha(0.82)
			}
			return s.Background(bg)
		}
		base := l.base
		if vib {
			stops := make([]ui.GradientStop, len(base.Stops))
			for i, st := range base.Stops {
				stops[i] = ui.GradientStop{Color: st.Color.Alpha(0.95), At: st.At}
			}
			base.Stops = stops
		}
		return ui.GradientFill(base)
	}))
	row.Style(s.Dynamic(func() s.Attr {
		l := lookFor()
		if l.plain {
			return s.Attr{}
		}
		return ui.GradientFill(l.glow)
	}))
}

// A look is a theme in one appearance, which colors the whole window: a
// terminal theme, whose background the panes' cards take and whose
// foreground their text, with an accent and the wash under the cards.
// kero's themes are one per wash (washTable); a Ghostty theme washes the
// window in its own background.
type look struct {
	term       *terminal.Theme
	pal        *palette
	base, glow ui.LinearGradient
	plain      bool // the window's material, under the sidebar's color
}

// looks are the window's in the light and in the dark, as the settings
// key names them.
type looks struct {
	key         string
	light, dark *look
}

// lookKey attaches a window's resolved *look directly onto its *ui.Theme
// so lookFor / paletteFor read from ui.Current().Theme() with no
// package-level theme globals shared across windows or test instances.
var lookKey = ui.NewThemeKey[*look]()

// looks returns the window's looks, as the settings choose them: the
// theme of each appearance, kero's (the background's) or a Ghostty one.
func (a *App) looks() *looks {
	l, _ := a.loadLooks()
	return l
}

// loadLooks is looks, telling too whether it made them anew, as the
// themes the settings choose changed.
func (a *App) loadLooks() (*looks, bool) {
	key := a.set.LightTheme + "\x00" + a.set.DarkTheme
	if l := a.looksCache; l != nil && l.key == key {
		return l, false
	}
	l := &looks{key: key, light: lookNamed(a.set.LightTheme, false), dark: lookNamed(a.set.DarkTheme, true)}
	a.looksCache = l
	return l, true
}

// syncLooks updates a's cached looks and notifies theme readers when the
// configured themes changed. Call from init, handlers, or Watch apply.
func (a *App) syncLooks() {
	l, changed := a.loadLooks()
	if a.looksSig == nil {
		a.looksSig = ui.NewSignal(l)
		return
	}
	if changed {
		a.looksSig.Set(l)
	}
}

// watchWindowThemes keeps c's light and dark themes synced with a's look.
func (a *App) watchWindowThemes() {
	c := ui.Current()
	ui.Watch(func() [2]string {
		s := a.setSt().Get().Settings
		if a.looksSig != nil {
			a.looksSig.Get()
		}
		return [2]string{s.LightTheme, s.DarkTheme}
	}, func(_, _ [2]string) {
		if l := a.looks(); l != nil {
			c.SetThemes(borderless(l.light), borderless(l.dark))
		}
	})
}

// lookFor is the look of the current window (ui.Current), by its
// appearance. Reading it inside a binding or effect follows appearance
// and theme changes.
func lookFor() *look {
	t := ui.Current().Theme()
	if l, ok := lookKey.Lookup(t); ok && l != nil {
		return l
	}
	return keroLook("paper", t.Dark)
}

// lookNamed is the look of a theme: one of kero's by its name, else a
// Ghostty one by its name, else kero's default.
func lookNamed(name string, dark bool) *look {
	if id := keroID(name); id != "" {
		return keroLook(id, dark)
	}
	if th, err := terminal.GhosttyTheme(name); err == nil {
		return ghosttyLook(th)
	}
	return keroLook("paper", dark)
}

// keroID is the wash of one of kero's themes by its name in the
// configuration, where Rex's is "petal"; "" for a name of none of
// kero's. Only the lowercase names are kero's, as Ghostty's Aurora is
// "Aurora".
func keroID(name string) string {
	if name == "petal" {
		return "rex"
	}
	if _, ok := washTable[name]; ok && name != "rex" {
		return name
	}
	return ""
}

// keroName is a kero theme's name in the configuration (keroID).
func keroName(id string) string {
	if id == "rex" {
		return "petal"
	}
	return id
}

// keroLook is kero's theme of a wash.
func keroLook(id string, dark bool) *look {
	l, ok := keroLooks[id]
	if !ok {
		l = keroLooks["paper"]
	}
	if dark {
		return l[1]
	}
	return l[0]
}

var keroLooks = func() map[string][2]*look {
	m := map[string][2]*look{}
	for id, w := range washTable {
		var both [2]*look
		for i, dark := range []bool{false, true} {
			hexes, glow := w.light, w.lightGlow
			if dark {
				hexes, glow = w.dark, w.darkGlow
			}
			stops := make([]ui.GradientStop, len(hexes))
			for j, h := range hexes {
				stops[j] = ui.GradientStop{Color: s.Hex(h), At: float32(j) / float32(len(hexes)-1)}
			}
			l := &look{base: ui.LinearGradient{Angle: 180, Oklab: true, Stops: stops}, glow: glowOf(glow), plain: id == "plain"}
			if l.plain {
				// kero's colors as they were, on the card's white or gray.
				l.term, l.pal = lightTermTheme, &lightPalette
				if dark {
					l.term, l.pal = darkTermTheme, &darkPalette
				}
			} else {
				var accent s.Color
				l.term, accent = toneTheme(w.tone, dark)
				l.pal = tinted(l.term, accent)
			}
			both[i] = l
		}
		m[id] = both
	}
	return m
}()

func glowOf(c s.Color) ui.LinearGradient {
	return ui.LinearGradient{Angle: 225, Oklab: true, Stops: []ui.GradientStop{{Color: c, At: 0}, {Color: c.Alpha(0), At: 0.5}}}
}

// ghosttyLook washes the window in a Ghostty theme's background, a shade
// under its cards, lit by its cursor's color: its accent, unless that is
// a gray, as many themes' cursors are, when blue is.
func ghosttyLook(th *terminal.Theme) *look {
	bl, bc, bh := oklch(th.Background)
	accent := th.Cursor
	if !accent.IsSet() {
		accent = th.Foreground
	}
	if _, c, _ := oklch(accent); c < 0.05 {
		accent = th.Palette[4]
	}
	l := &look{term: th, pal: tinted(th, accent)}
	shade, glow := float32(0.03), float32(0.16)
	if l.pal.dark {
		shade, glow = 0.04, 0.2
	}
	l.base = ui.LinearGradient{Angle: 180, Oklab: true, Stops: []ui.GradientStop{
		{Color: s.Oklch(max(bl-shade, 0), bc, bh), At: 0}, {Color: s.Oklch(max(bl-shade/2, 0), bc, bh), At: 1}}}
	l.glow = glowOf(accent.Alpha(glow))
	return l
}

// tinted is kero's palette for the light or the dark, as a terminal
// theme's background is, on the theme's colors: the cards its background,
// the text its foreground, with the accent.
func tinted(th *terminal.Theme, accent s.Color) *palette {
	p := lightPalette
	if l, _, _ := oklch(th.Background); l < 0.5 {
		p = darkPalette
	}
	bg, fg, white := th.Background, th.Foreground, s.Hex("#ffffff")
	p.card = bg
	p.cardDim = bg.Alpha(float32(p.cardDim.A) / 255)
	p.text, p.textMuted, p.textFaint = fg, fg.Mix(bg, 0.38), fg.Mix(bg, 0.56)
	p.done, p.onDone = fg, bg
	p.accent = accent
	p.onAccent = contrastText(accent)
	if p.dark {
		p.popover = bg.Mix(white, 0.04)
	} else {
		p.rowSelected = bg.Mix(white, 0.5)
		p.popover = bg.Mix(white, 0.6)
	}
	return &p
}

// tone is the hue of a kero theme, how much of it its cards and text
// take, how vivid the programs' colors are, which lean to its hue, and
// the hue of its accent: the cursor, selection and controls.
type tone struct{ hue, tint, vivid, accent float32 }

// toneTheme is a kero theme's terminal colors, and its accent: its cards
// and text tinted with its hue, and the programs' colors muted to sit
// with them, the cursor and selection in its hue.
func toneTheme(t tone, dark bool) (*terminal.Theme, s.Color) {
	tint := func(l, c float32) s.Color { return s.Oklch(l, c*t.tint, t.hue) }
	// Red, green, yellow, blue, magenta and cyan.
	hues := [6]float32{28, 145, 85, 255, 325, 195}
	ls := [6]float32{0.56, 0.56, 0.62, 0.54, 0.54, 0.56}
	cs := [6]float32{0.15, 0.13, 0.12, 0.13, 0.14, 0.09}
	bright := float32(0.05)
	th := &terminal.Theme{}
	var accent s.Color
	if dark {
		ls = [6]float32{0.70, 0.74, 0.80, 0.70, 0.72, 0.76}
		cs = [6]float32{0.14, 0.13, 0.12, 0.12, 0.13, 0.10}
		bright = 0.06
		th.Background, th.Foreground = tint(0.255, 0.02), tint(0.92, 0.015)
		th.Palette[0], th.Palette[7], th.Palette[8], th.Palette[15] = tint(0.36, 0.02), tint(0.82, 0.012), tint(0.5, 0.02), tint(0.96, 0.01)
		th.Selection = s.Oklch(0.38, 0.06, t.accent)
		accent = s.Oklch(0.74, 0.13, t.accent)
	} else {
		// The less tinted, the whiter the paper: an untinted theme's
		// cards are white.
		paper := 0.978 + 0.022*max(0, 1-t.tint/0.5)
		th.Background, th.Foreground = tint(paper, 0.012), tint(0.28, 0.03)
		th.Palette[0], th.Palette[7], th.Palette[8], th.Palette[15] = th.Foreground, tint(0.7, 0.02), tint(0.52, 0.02), tint(0.8, 0.015)
		th.Selection = s.Oklch(0.9, 0.045, t.accent)
		accent = s.Oklch(0.54, 0.13, t.accent)
	}
	for i := range 6 {
		// Toward the theme's hue, the less the farther it is, as a far
		// color turned is a muddy one, and more vivid the nearer to it: a
		// theme's own color stands out of its palette.
		d := float32(math.Remainder(float64(t.hue-hues[i]), 360))
		h := hues[i] + d*0.35*(1-abs(d)/180)
		c := cs[i] * t.vivid * (1 + 0.45*max(0, 1-abs(d)/60))
		th.Palette[1+i] = s.Oklch(ls[i], c, h)
		th.Palette[9+i] = s.Oklch(ls[i]+bright, c+0.01, h)
	}
	th.Cursor, th.CursorText, th.SelectionText = accent, th.Background, th.Foreground
	return th, accent
}

func srgbLinear(v uint8) float64 {
	x := float64(v) / 255
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

// relLum returns the WCAG 2.1 relative luminance of c in [0, 1].
func relLum(c s.Color) float64 {
	return 0.2126*srgbLinear(c.R) + 0.7152*srgbLinear(c.G) + 0.0722*srgbLinear(c.B)
}

// contrastRatio returns the WCAG 2.1 contrast ratio between a and b in [1, 21].
func contrastRatio(a, b s.Color) float64 {
	l1, l2 := relLum(a), relLum(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// contrastText returns an ink color with at least 4.5:1 WCAG contrast on bg:
// white or near-black (#161618), whichever contrasts more, falling back to
// pure black in the narrow mid-luminance band where neither reaches 4.5:1.
func contrastText(bg s.Color) s.Color {
	white := s.Hex("#ffffff")
	dark := s.Hex("#161618")
	cw, cd := contrastRatio(white, bg), contrastRatio(dark, bg)
	if cw >= cd {
		if cw >= 4.5 {
			return white
		}
		return s.Hex("#000000")
	}
	if cd >= 4.5 {
		return dark
	}
	return s.Hex("#000000")
}

// oklch returns a color's lightness, chroma and hue, as CSS's oklch().
func oklch(c s.Color) (l, ch, h float32) {
	r, g, b := srgbLinear(c.R), srgbLinear(c.G), srgbLinear(c.B)
	lc := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	mc := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	sc := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	L := 0.2104542553*lc + 0.7936177850*mc - 0.0040720468*sc
	A := 1.9779984951*lc - 2.4285922050*mc + 0.4505937099*sc
	B := 0.0259040371*lc + 0.7827717662*mc - 0.8086757660*sc
	hue := math.Mod(math.Atan2(B, A)*180/math.Pi+360, 360)
	return float32(L), float32(math.Hypot(A, B)), float32(hue)
}

type wash struct {
	light, dark         []string
	lightGlow, darkGlow s.Color
	tone                tone
}

var washTable = map[string]wash{
	// Rex's: pink lavender above, rose at the top right, butter cream below.
	"rex": {
		light: []string{"#ebe0f3", "#f3e7f1", "#f7eee4", "#f6efcf"}, lightGlow: s.RGBA(247, 220, 241, 0.75),
		dark: []string{"#240f1d", "#26111a", "#271610"}, darkGlow: s.RGBA(142, 58, 110, 0.3),
		tone: tone{350, 1, 0.95, 350},
	},
	"mist": {
		light: []string{"#e3e9f4", "#ebeff6", "#f1f2f3", "#f2f1ec"}, lightGlow: s.RGBA(210, 225, 248, 0.75),
		dark: []string{"#0c1628", "#0d1827", "#111b23"}, darkGlow: s.RGBA(46, 91, 166, 0.3),
		tone: tone{255, 1, 0.8, 255},
	},
	"meadow": {
		light: []string{"#e2eee5", "#ebf2e7", "#f3f2e2", "#f5f0d6"}, lightGlow: s.RGBA(214, 240, 222, 0.75),
		dark: []string{"#081c0d", "#101d0c", "#1b1c0b"}, darkGlow: s.RGBA(6, 113, 50, 0.3),
		tone: tone{140, 1, 0.9, 140},
	},
	"dusk": {
		light: []string{"#e4dbf3", "#efdeee", "#f6e3dc", "#f7e6cf"}, lightGlow: s.RGBA(246, 206, 222, 0.8),
		dark: []string{"#190f2e", "#260f24", "#2d140b"}, darkGlow: s.RGBA(125, 65, 138, 0.3),
		tone: tone{315, 1, 1.1, 315},
	},
	// Sea glass: aqua above, a pale tide line below.
	"tide": {
		light: []string{"#dbebef", "#e3eff1", "#ecf3f0", "#f2f2e8"}, lightGlow: s.RGBA(194, 232, 238, 0.75),
		dark: []string{"#001b22", "#001e1f", "#0b1e1b"}, darkGlow: s.RGBA(0, 112, 128, 0.3),
		tone: tone{205, 1, 0.85, 205},
	},
	"apricot": {
		light: []string{"#f5e1d6", "#f8e7dc", "#f8eedf", "#f6f0da"}, lightGlow: s.RGBA(252, 212, 194, 0.78),
		dark: []string{"#2a1207", "#291507", "#25190a"}, darkGlow: s.RGBA(151, 62, 22, 0.3),
		tone: tone{50, 1, 1.05, 50},
	},
	// Mint at the top, fading through blue to violet.
	"aurora": {
		light: []string{"#dbefe8", "#e1ebf2", "#e8e4f4", "#f0e6f1"}, lightGlow: s.RGBA(198, 238, 224, 0.75),
		dark: []string{"#001f13", "#06192b", "#1e122a"}, darkGlow: s.RGBA(0, 115, 75, 0.3),
		tone: tone{170, 1, 1.15, 170},
	},
	"dune": {
		light: []string{"#ede4d8", "#f1e9de", "#f4eee4", "#f3efe8"}, lightGlow: s.RGBA(242, 222, 194, 0.7),
		dark: []string{"#22190b", "#211a0e", "#201b12"}, darkGlow: s.RGBA(135, 79, 0, 0.3),
		tone: tone{80, 0.7, 0.55, 80},
	},
	// White paper on a desk of light gray, in ink, flat and quiet.
	"paper": {
		light: []string{"#f6f6f7", "#f7f7f8", "#f8f8f8"}, lightGlow: s.RGBA(255, 255, 255, 0),
		dark: []string{"#141416", "#151517", "#161618"}, darkGlow: s.RGBA(90, 120, 200, 0.1),
		tone: tone{260, 0, 0.9, 262},
	},
	"plain": {
		light: []string{"#eceef4", "#eceef4"}, lightGlow: s.RGBA(0, 0, 0, 0),
		dark: []string{"#141418", "#141418"}, darkGlow: s.RGBA(0, 0, 0, 0),
	},
}
