package theme

import (
	"image/color"
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

var expectedThemeNames = []string{
	"Catppuccin Mocha",
	"Catppuccin Latte",
	"Tokyo Night",
	"Nord",
	"Gruvbox",
	"Terminal",
}

// ansiColorSeq matches SGR foreground/background color sequences (30-37, 38;..., 40-47, 48;..., 90-97, 100-107).
var ansiColorSeq = regexp.MustCompile(`\x1b\[[0-9;]*(?:3[0-8]|4[0-8]|9[0-7]|10[0-7])(?:;[0-9]+)*m`)

func TestAllPalettesPresentAndValid(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	names := Names()
	if len(names) != len(expectedThemeNames) {
		t.Fatalf("Names() len = %d, want %d", len(names), len(expectedThemeNames))
	}
	for i, want := range expectedThemeNames {
		if names[i] != want {
			t.Errorf("Names()[%d] = %q, want %q", i, names[i], want)
		}
	}

	if got := Default().Name; got != "Catppuccin Mocha" {
		t.Errorf("Default().Name = %q, want %q", got, "Catppuccin Mocha")
	}

	for _, name := range names {
		p := ByName(name)
		if p.Name != name {
			t.Errorf("ByName(%q).Name = %q", name, p.Name)
		}
		fields := map[string]color.Color{
			"Crust":    p.Crust,
			"Mantle":   p.Mantle,
			"Base":     p.Base,
			"Surface0": p.Surface0,
			"Surface1": p.Surface1,
			"Overlay":  p.Overlay,
			"Subtext":  p.Subtext,
			"Text":     p.Text,
			"Blue":     p.Blue,
			"Green":    p.Green,
			"Yellow":   p.Yellow,
			"Red":      p.Red,
			"Mauve":    p.Mauve,
		}
		for fieldName, c := range fields {
			if c == nil {
				t.Errorf("palette %q field %s is nil", name, fieldName)
			}
		}

		// Verify NewStyles builds cleanly and renders borders/text.
		s := NewStyles(p, false)
		if s.NoColor {
			t.Errorf("NewStyles(%q, false).NoColor = true, want false", name)
		}
		if s.Palette.Name != name {
			t.Errorf("NewStyles(%q, false).Palette.Name = %q", name, s.Palette.Name)
		}
		rendered := s.PaneFocused.Render("hello")
		if !strings.Contains(rendered, "╭") || !strings.Contains(rendered, "hello") {
			t.Errorf("PaneFocused.Render(%q) missing rounded border or text: %q", name, rendered)
		}
	}
}

func TestTerminalPaletteUsesANSI16(t *testing.T) {
	p := ByName("Terminal")
	colors := []color.Color{
		p.Crust, p.Mantle, p.Base, p.Surface0, p.Surface1,
		p.Overlay, p.Subtext, p.Text, p.Blue, p.Green,
		p.Yellow, p.Red, p.Mauve,
	}
	for i, c := range colors {
		ac, ok := c.(lipgloss.ANSIColor)
		if !ok {
			t.Errorf("Terminal color[%d] has type %T, want lipgloss.ANSIColor", i, c)
			continue
		}
		if ac > 15 {
			t.Errorf("Terminal color[%d] = %d, want 0..15", i, ac)
		}
	}
}

func TestByNameAndCycling(t *testing.T) {
	if got := ByName("tokyo night").Name; got != "Tokyo Night" {
		t.Errorf("ByName case-insensitive = %q, want %q", got, "Tokyo Night")
	}
	if got := ByName("nonexistent").Name; got != Default().Name {
		t.Errorf("ByName unknown = %q, want default %q", got, Default().Name)
	}

	cur := Default().Name
	for i := 1; i <= len(expectedThemeNames); i++ {
		next := Next(cur)
		want := expectedThemeNames[i%len(expectedThemeNames)]
		if next.Name != want {
			t.Fatalf("step %d: Next(%q) = %q, want %q", i, cur, next.Name, want)
		}
		cur = next.Name
	}

	if got := Next("unknown-theme").Name; got != Default().Name {
		t.Errorf("Next(unknown) = %q, want default %q", got, Default().Name)
	}
}

func TestNoColorFlagAndEnv(t *testing.T) {
	t.Run("unset NO_COLOR", func(t *testing.T) {
		t.Setenv("NO_COLOR", "")
		if IsNoColorEnv() {
			t.Fatal("IsNoColorEnv() = true when NO_COLOR is empty")
		}
		s := NewStyles(Default(), true)
		if !s.NoColor {
			t.Fatal("NewStyles(..., true).NoColor = false, want true")
		}
		assertNoColorStyles(t, s)
	})

	t.Run("set NO_COLOR env", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		if !IsNoColorEnv() {
			t.Fatal("IsNoColorEnv() = false when NO_COLOR=1")
		}
		s := NewStyles(Default(), false)
		if !s.NoColor {
			t.Fatal("NewStyles(..., false).NoColor = false when NO_COLOR=1")
		}
		assertNoColorStyles(t, s)
	})
}

func assertNoColorStyles(t *testing.T, s Styles) {
	t.Helper()

	named := map[string]lipgloss.Style{
		"Pane":                 s.Pane,
		"PaneFocused":          s.PaneFocused,
		"Title":                s.Title,
		"TitleFocused":         s.TitleFocused,
		"Selected":             s.Selected,
		"Partial":              s.Partial,
		"Unselected":           s.Unselected,
		"Cursor":               s.Cursor,
		"Muted":                s.Muted,
		"Accent":               s.Accent,
		"Success":              s.Success,
		"Warning":              s.Warning,
		"Error":                s.Error,
		"ModePill":             s.ModePill,
		"StatusBar":            s.StatusBar,
		"KeyHint":              s.KeyHint,
		"Badge":                s.Badge,
		"CommandBox":           s.CommandBox,
		"DotBrowsing":          s.DotBrowsing,
		"DotFetching":          s.DotFetching,
		"DotDone":              s.DotDone,
		"DotIdle":              s.DotIdle,
		"HeaderBar":            s.HeaderBar,
		"HeaderBrand":          s.HeaderBrand,
		"BranchPill":           s.BranchPill,
		"SelectionBadge":       s.SelectionBadge,
		"ActionButton":         s.ActionButton,
		"ActionButtonHover":    s.ActionButtonHover,
		"ActionButtonDisabled": s.ActionButtonDisabled,
		"RowHover":             s.RowHover,
		"ModalCard":            s.ModalCard,
		"SegmentActive":        s.SegmentActive,
		"SegmentInactive":      s.SegmentInactive,
		"ScrollbarTrack":       s.ScrollbarTrack,
		"ScrollbarThumb":       s.ScrollbarThumb,
		"TreeGuide":            s.TreeGuide,
		"Toast":                s.Toast,
	}

	for name, st := range named {
		out := st.Render("sample")
		if ansiColorSeq.MatchString(out) {
			t.Errorf("style %s emitted ANSI color sequence in no-color mode: %q", name, out)
		}
	}

	// Verify borders and structure are preserved.
	paneOut := s.Pane.Render("body")
	for _, ch := range []string{"╭", "╮", "╰", "╯", "body"} {
		if !strings.Contains(paneOut, ch) {
			t.Errorf("Pane.Render in no-color mode missing %q: %q", ch, paneOut)
		}
	}
	cmdOut := s.CommandBox.Render("seegit get")
	if !strings.Contains(cmdOut, "╭") || !strings.Contains(cmdOut, "seegit get") {
		t.Errorf("CommandBox.Render in no-color mode missing border or text: %q", cmdOut)
	}
	modalOut := s.ModalCard.Render("modal")
	if !strings.Contains(modalOut, "╭") || !strings.Contains(modalOut, "modal") {
		t.Errorf("ModalCard.Render in no-color mode missing border or text: %q", modalOut)
	}
}
