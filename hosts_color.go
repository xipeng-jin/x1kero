package main

import (
	"hash/fnv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"kero/internal/settings"

	"kero/locales"
)

// hostColors are the colors of settings.HostColors, light and dark, which
// mark a host's groups in the sidebar and its panes' headers.
var hostColors = map[string][2]style.Color{
	"red":    {style.Hex("#d9453b"), style.Hex("#ff7a70")},
	"orange": {style.Hex("#dc6a1f"), style.Hex("#ff9d5c")},
	"amber":  {style.Hex("#b8860b"), style.Hex("#f2c14e")},
	"green":  {style.Hex("#3a8f47"), style.Hex("#6fd27c")},
	"teal":   {style.Hex("#13897b"), style.Hex("#4fd1c0")},
	"blue":   {style.Hex("#3b6cf6"), style.Hex("#7b9fff")},
	"purple": {style.Hex("#8257e6"), style.Hex("#b493ff")},
	"pink":   {style.Hex("#cf4c7c"), style.Hex("#f58fb5")},
}

// hostColorName is a host's color: its own, else the one its name picks,
// which stays the same from run to run.
func hostColorName(h *host) string {
	if h.cfg.Color != "" {
		return h.cfg.Color
	}
	f := fnv.New32a()
	f.Write([]byte(strings.ToLower(h.name)))
	return settings.HostColors[f.Sum32()%uint32(len(settings.HostColors))]
}

// hostColor is the color that marks a host's sessions: the text's for
// this machine, which no other's is.
func (pal *palette) hostColor(h *host) style.Color {
	if !h.remote() {
		return pal.textMuted
	}
	c := hostColors[hostColorName(h)]
	if pal.dark {
		return c[1]
	}
	return c[0]
}

// colorMenu sets a host's color, in its settings.
func (a *App) colorMenu(m *ui.Menu, h *host) {
	m.Submenu(locales.HostColor(), func(m *ui.Menu) {
		m.Item(locales.HostColorAuto()).Checked(h.cfg.Color == "").OnClick(func() {
			a.setHostColor(h, "")
		})
		m.Separator()
		for _, name := range settings.HostColors {
			m.Item(colorLabel(name)).Checked(h.cfg.Color == name).OnClick(func() {
				a.setHostColor(h, name)
			})
		}
	})
}

// setHostColor sets a host's color, in its settings, and saves them: the
// color is picked where the host is, in the sidebar, and the settings are
// saved where they are changed, which is the Settings window.
func (a *App) setHostColor(h *host, color string) {
	s := a.set.Clone()
	cfg := s.Host(h.name)
	if cfg == nil || cfg.Color == color {
		return
	}
	cfg.Color = color
	h.cfg.Color = color
	a.applySettings(s)
}

func colorLabel(name string) string {
	switch name {
	case "red":
		return locales.ColorRed()
	case "orange":
		return locales.ColorOrange()
	case "amber":
		return locales.ColorAmber()
	case "green":
		return locales.ColorGreen()
	case "teal":
		return locales.ColorTeal()
	case "blue":
		return locales.ColorBlue()
	case "purple":
		return locales.ColorPurple()
	}
	return locales.ColorPink()
}
