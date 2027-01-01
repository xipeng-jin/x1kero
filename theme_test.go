package main

import (
	"math"
	"slices"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
)

func compositeOver(fg, bg s.Color) s.Color {
	a := float64(fg.A) / 255
	mix := func(f, b uint8) uint8 {
		return uint8(math.Round(float64(f)*a + float64(b)*(1-a)))
	}
	return s.RGB(mix(fg.R, bg.R), mix(fg.G, bg.G), mix(fg.B, bg.B))
}

func TestContrastTextMeetsWCAGAA(t *testing.T) {
	// Sweep grayscale and saturated hues across the full luminance range,
	// including the mid-luminance crossover around Y ≈ 0.18–0.21.
	samples := []s.Color{
		s.Hex("#000000"), s.Hex("#ffffff"),
		s.Hex("#3b6cf6"), s.Hex("#6b93ff"), s.Hex("#7daafd"),
		s.Hex("#008966"), s.Hex("#008492"), s.Hex("#fcfbcc"),
		s.Hex("#5e77c8"), s.Hex("#767676"), s.Hex("#777777"), s.Hex("#808080"),
	}
	for v := 0; v <= 255; v += 5 {
		samples = append(samples, s.RGB(uint8(v), uint8(v), uint8(v)))
	}
	for _, bg := range samples {
		fg := contrastText(bg)
		if cr := contrastRatio(fg, bg); cr < 4.5 {
			t.Errorf("contrastText(#%02x%02x%02x) = #%02x%02x%02x: contrast %.2f < 4.5",
				bg.R, bg.G, bg.B, fg.R, fg.G, fg.B, cr)
		}
	}
}

func TestKeroThemesAccentAndSegmentedContrast(t *testing.T) {
	ids := make([]string, 0, len(washTable))
	for id := range washTable {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		for _, id := range ids {
			l := keroLook(id, dark)
			pal := l.pal

			if cr := contrastRatio(pal.onAccent, pal.accent); cr < 4.5 {
				t.Errorf("%s (%s): onAccent #%02x%02x%02x on accent #%02x%02x%02x contrast %.2f < 4.5",
					id, mode, pal.onAccent.R, pal.onAccent.G, pal.onAccent.B,
					pal.accent.R, pal.accent.G, pal.accent.B, cr)
			}
			if th := borderless(l); th.AccentText != pal.onAccent {
				t.Errorf("%s (%s): borderless AccentText = %v, want %v", id, mode, th.AccentText, pal.onAccent)
			}

			// Segmented control: verify both Settings (card -> chip -> track)
			// and Right Sidebar (wash -> track) meet WCAG AA and keep the
			// selected segment higher contrast than unselected ones.
			var trackFill, unsLabel s.Color
			if pal.dark {
				trackFill = s.RGBA(0, 0, 0, 0.24)
				unsLabel = pal.textMuted
			} else {
				trackFill = s.RGBA(0, 0, 0, 0.06)
				unsLabel = pal.text
			}
			selCR := contrastRatio(pal.text, pal.control)
			if selCR < 4.5 {
				t.Errorf("%s (%s): selected segment contrast %.2f < 4.5", id, mode, selCR)
			}

			surfaces := []struct {
				name string
				bg   s.Color
			}{
				{"settings", compositeOver(pal.chip, pal.card)},
				{"sidebar", l.base.Stops[0].Color},
			}
			for _, sf := range surfaces {
				trackBg := compositeOver(trackFill, sf.bg)
				unsCR := contrastRatio(unsLabel, trackBg)
				if unsCR < 4.5 {
					t.Errorf("%s (%s, %s): unselected segment contrast %.2f < 4.5", id, mode, sf.name, unsCR)
				}
				if selCR <= unsCR {
					t.Errorf("%s (%s, %s): selected segment contrast %.2f <= unselected %.2f", id, mode, sf.name, selCR, unsCR)
				}
			}
		}
	}
}

func TestGhosttyThemesOnAccentContrast(t *testing.T) {
	for _, name := range terminal.GhosttyThemes() {
		th, err := terminal.GhosttyTheme(name)
		if err != nil {
			continue
		}
		pal := ghosttyLook(th).pal
		if cr := contrastRatio(pal.onAccent, pal.accent); cr < 4.5 {
			t.Errorf("Ghostty theme %q: onAccent #%02x%02x%02x on accent #%02x%02x%02x contrast %.2f < 4.5",
				name, pal.onAccent.R, pal.onAccent.G, pal.onAccent.B,
				pal.accent.R, pal.accent.G, pal.accent.B, cr)
		}
	}
}
