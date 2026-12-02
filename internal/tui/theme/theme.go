// Package theme defines color palettes and Lip Gloss v2 styles for the TUI.
package theme

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
)

// Palette holds semantic colors for a TUI theme.
// In Lip Gloss v2, lipgloss.Color is a constructor function returning color.Color.
type Palette struct {
	Name string

	Crust    color.Color
	Mantle   color.Color
	Base     color.Color
	Surface0 color.Color
	Surface1 color.Color
	Overlay  color.Color
	Subtext  color.Color
	Text     color.Color

	Blue   color.Color
	Green  color.Color
	Yellow color.Color
	Red    color.Color
	Mauve  color.Color
}

var palettes = []Palette{
	{
		Name:     "Catppuccin Mocha",
		Crust:    lipgloss.Color("#11111b"),
		Mantle:   lipgloss.Color("#181825"),
		Base:     lipgloss.Color("#1e1e2e"),
		Surface0: lipgloss.Color("#313244"),
		Surface1: lipgloss.Color("#45475a"),
		Overlay:  lipgloss.Color("#6c7086"),
		Subtext:  lipgloss.Color("#a6adc8"),
		Text:     lipgloss.Color("#cdd6f4"),
		Blue:     lipgloss.Color("#89b4fa"),
		Green:    lipgloss.Color("#a6e3a1"),
		Yellow:   lipgloss.Color("#f9e2af"),
		Red:      lipgloss.Color("#f38ba8"),
		Mauve:    lipgloss.Color("#cba6f7"),
	},
	{
		Name:     "Catppuccin Latte",
		Crust:    lipgloss.Color("#dce0e8"),
		Mantle:   lipgloss.Color("#e6e9ef"),
		Base:     lipgloss.Color("#eff1f5"),
		Surface0: lipgloss.Color("#ccd0da"),
		Surface1: lipgloss.Color("#bcc0cc"),
		Overlay:  lipgloss.Color("#9ca0b0"),
		Subtext:  lipgloss.Color("#6c6f85"),
		Text:     lipgloss.Color("#4c4f69"),
		Blue:     lipgloss.Color("#1e66f5"),
		Green:    lipgloss.Color("#40a02b"),
		Yellow:   lipgloss.Color("#df8e1d"),
		Red:      lipgloss.Color("#d20f39"),
		Mauve:    lipgloss.Color("#8839ef"),
	},
	{
		Name:     "Tokyo Night",
		Crust:    lipgloss.Color("#13141c"),
		Mantle:   lipgloss.Color("#16161e"),
		Base:     lipgloss.Color("#1a1b26"),
		Surface0: lipgloss.Color("#24283b"),
		Surface1: lipgloss.Color("#414868"),
		Overlay:  lipgloss.Color("#565f89"),
		Subtext:  lipgloss.Color("#9aa5ce"),
		Text:     lipgloss.Color("#c0caf5"),
		Blue:     lipgloss.Color("#7aa2f7"),
		Green:    lipgloss.Color("#9ece6a"),
		Yellow:   lipgloss.Color("#e0af68"),
		Red:      lipgloss.Color("#f7768e"),
		Mauve:    lipgloss.Color("#bb9af7"),
	},
	{
		Name:     "Nord",
		Crust:    lipgloss.Color("#242933"),
		Mantle:   lipgloss.Color("#292e39"),
		Base:     lipgloss.Color("#2e3440"),
		Surface0: lipgloss.Color("#3b4252"),
		Surface1: lipgloss.Color("#434c5e"),
		Overlay:  lipgloss.Color("#4c566a"),
		Subtext:  lipgloss.Color("#d8dee9"),
		Text:     lipgloss.Color("#eceff4"),
		Blue:     lipgloss.Color("#88c0d0"),
		Green:    lipgloss.Color("#a3be8c"),
		Yellow:   lipgloss.Color("#ebcb8b"),
		Red:      lipgloss.Color("#bf616a"),
		Mauve:    lipgloss.Color("#b48ead"),
	},
	{
		Name:     "Gruvbox",
		Crust:    lipgloss.Color("#1d2021"),
		Mantle:   lipgloss.Color("#282828"),
		Base:     lipgloss.Color("#32302f"),
		Surface0: lipgloss.Color("#3c3836"),
		Surface1: lipgloss.Color("#504945"),
		Overlay:  lipgloss.Color("#7c6f64"),
		Subtext:  lipgloss.Color("#bdae93"),
		Text:     lipgloss.Color("#ebdbb2"),
		Blue:     lipgloss.Color("#83a598"),
		Green:    lipgloss.Color("#b8bb26"),
		Yellow:   lipgloss.Color("#fabd2f"),
		Red:      lipgloss.Color("#fb4934"),
		Mauve:    lipgloss.Color("#d3869b"),
	},
	{
		Name:     "Terminal",
		Crust:    lipgloss.ANSIColor(0),
		Mantle:   lipgloss.ANSIColor(0),
		Base:     lipgloss.ANSIColor(0),
		Surface0: lipgloss.ANSIColor(8),
		Surface1: lipgloss.ANSIColor(8),
		Overlay:  lipgloss.ANSIColor(8),
		Subtext:  lipgloss.ANSIColor(7),
		Text:     lipgloss.ANSIColor(15),
		Blue:     lipgloss.ANSIColor(4),
		Green:    lipgloss.ANSIColor(2),
		Yellow:   lipgloss.ANSIColor(3),
		Red:      lipgloss.ANSIColor(1),
		Mauve:    lipgloss.ANSIColor(5),
	},
}

// Default returns the default palette (Catppuccin Mocha).
func Default() Palette {
	return palettes[0]
}

// Names returns all available palette names in cycle order.
func Names() []string {
	out := make([]string, len(palettes))
	for i, p := range palettes {
		out[i] = p.Name
	}
	return out
}

// ByName looks up a palette by name (case-insensitive), falling back to Default.
func ByName(name string) Palette {
	for _, p := range palettes {
		if strings.EqualFold(p.Name, name) {
			return p
		}
	}
	return Default()
}

// Next returns the palette following name in cycle order, wrapping around to Default.
// If name is not recognized, it returns Default.
func Next(name string) Palette {
	for i, p := range palettes {
		if strings.EqualFold(p.Name, name) {
			return palettes[(i+1)%len(palettes)]
		}
	}
	return Default()
}

// IsNoColorEnv reports whether the NO_COLOR environment variable is set and non-empty.
func IsNoColorEnv() bool {
	return os.Getenv("NO_COLOR") != ""
}

// Styles holds precomputed Lip Gloss v2 styles derived from a Palette.
// Build once via NewStyles and rebuild when the theme changes.
type Styles struct {
	Palette Palette
	NoColor bool

	Pane        lipgloss.Style
	PaneFocused lipgloss.Style

	Title        lipgloss.Style
	TitleFocused lipgloss.Style

	Selected   lipgloss.Style
	Partial    lipgloss.Style
	Unselected lipgloss.Style
	Cursor     lipgloss.Style

	Muted   lipgloss.Style
	Accent  lipgloss.Style
	Success lipgloss.Style
	Warning lipgloss.Style
	Error   lipgloss.Style

	ModePill   lipgloss.Style
	StatusBar  lipgloss.Style
	KeyHint    lipgloss.Style
	Badge      lipgloss.Style
	CommandBox lipgloss.Style

	DotBrowsing lipgloss.Style
	DotFetching lipgloss.Style
	DotDone     lipgloss.Style
	DotIdle     lipgloss.Style

	// Layered GUI surface & control styles.
	HeaderBar            lipgloss.Style
	HeaderBrand          lipgloss.Style
	BranchPill           lipgloss.Style
	SelectionBadge       lipgloss.Style
	ActionButton         lipgloss.Style
	ActionButtonHover    lipgloss.Style
	ActionButtonDisabled lipgloss.Style
	RowHover             lipgloss.Style
	ModalCard            lipgloss.Style
	SegmentActive        lipgloss.Style
	SegmentInactive      lipgloss.Style
	ScrollbarTrack       lipgloss.Style
	ScrollbarThumb       lipgloss.Style
	TreeGuide            lipgloss.Style
	Toast                lipgloss.Style
}

// NewStyles constructs a Styles set from p.
// When noColor is true or NO_COLOR is set and non-empty, all foreground and background
// colors are omitted while borders, bold, padding, and layout structure are preserved.
func NewStyles(p Palette, noColor bool) Styles {
	effectiveNoColor := noColor || IsNoColorEnv()

	s := Styles{
		Palette: p,
		NoColor: effectiveNoColor,

		Pane:        lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),
		PaneFocused: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()),

		Title:        lipgloss.NewStyle().Bold(true),
		TitleFocused: lipgloss.NewStyle().Bold(true),

		Selected:   lipgloss.NewStyle().Bold(true),
		Partial:    lipgloss.NewStyle().Bold(true),
		Unselected: lipgloss.NewStyle(),
		Cursor:     lipgloss.NewStyle().Bold(true),

		Muted:   lipgloss.NewStyle(),
		Accent:  lipgloss.NewStyle().Bold(true),
		Success: lipgloss.NewStyle().Bold(true),
		Warning: lipgloss.NewStyle().Bold(true),
		Error:   lipgloss.NewStyle().Bold(true),

		ModePill:   lipgloss.NewStyle().Bold(true).Padding(0, 1),
		StatusBar:  lipgloss.NewStyle(),
		KeyHint:    lipgloss.NewStyle(),
		Badge:      lipgloss.NewStyle().Padding(0, 1),
		CommandBox: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1),

		DotBrowsing: lipgloss.NewStyle(),
		DotFetching: lipgloss.NewStyle(),
		DotDone:     lipgloss.NewStyle(),
		DotIdle:     lipgloss.NewStyle(),

		HeaderBar:            lipgloss.NewStyle(),
		HeaderBrand:          lipgloss.NewStyle().Bold(true),
		BranchPill:           lipgloss.NewStyle().Padding(0, 1),
		SelectionBadge:       lipgloss.NewStyle().Bold(true).Padding(0, 1),
		ActionButton:         lipgloss.NewStyle().Bold(true).Padding(0, 1),
		ActionButtonHover:    lipgloss.NewStyle().Bold(true).Padding(0, 1),
		ActionButtonDisabled: lipgloss.NewStyle().Padding(0, 1),
		RowHover:             lipgloss.NewStyle(),
		ModalCard:            lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2),
		SegmentActive:        lipgloss.NewStyle().Bold(true).Padding(0, 1),
		SegmentInactive:      lipgloss.NewStyle().Padding(0, 1),
		ScrollbarTrack:       lipgloss.NewStyle(),
		ScrollbarThumb:       lipgloss.NewStyle(),
		TreeGuide:            lipgloss.NewStyle(),
		Toast:                lipgloss.NewStyle().Bold(true).Padding(0, 1),
	}

	if effectiveNoColor {
		s.Cursor = s.Cursor.Reverse(true)
		s.ModePill = s.ModePill.Reverse(true)
		s.ActionButton = s.ActionButton.Reverse(true)
		s.ActionButtonHover = s.ActionButtonHover.Reverse(true).Underline(true)
		s.RowHover = s.RowHover.Underline(true)
		s.SegmentActive = s.SegmentActive.Reverse(true)
		s.Toast = s.Toast.Reverse(true)
		return s
	}

	s.Pane = s.Pane.Background(p.Base).BorderForeground(p.Surface0)
	s.PaneFocused = s.PaneFocused.Background(p.Base).BorderForeground(p.Blue)

	s.Title = s.Title.Foreground(p.Subtext)
	s.TitleFocused = s.TitleFocused.Foreground(p.Blue)

	s.Selected = s.Selected.Foreground(p.Green)
	s.Partial = s.Partial.Foreground(p.Yellow)
	s.Unselected = s.Unselected.Foreground(p.Overlay)
	s.Cursor = s.Cursor.Foreground(p.Text).Background(p.Surface1)

	s.Muted = s.Muted.Foreground(p.Overlay)
	s.Accent = s.Accent.Foreground(p.Mauve)
	s.Success = s.Success.Foreground(p.Green)
	s.Warning = s.Warning.Foreground(p.Yellow)
	s.Error = s.Error.Foreground(p.Red)

	s.ModePill = s.ModePill.Foreground(p.Crust).Background(p.Blue)
	s.StatusBar = s.StatusBar.Foreground(p.Subtext).Background(p.Mantle)
	s.KeyHint = s.KeyHint.Foreground(p.Overlay)
	s.Badge = s.Badge.Foreground(p.Text).Background(p.Surface0)
	s.CommandBox = s.CommandBox.Foreground(p.Text).BorderForeground(p.Surface1)

	s.DotBrowsing = s.DotBrowsing.Foreground(p.Blue)
	s.DotFetching = s.DotFetching.Foreground(p.Yellow)
	s.DotDone = s.DotDone.Foreground(p.Green)
	s.DotIdle = s.DotIdle.Foreground(p.Overlay)

	s.HeaderBar = s.HeaderBar.Foreground(p.Text).Background(p.Mantle)
	s.HeaderBrand = s.HeaderBrand.Foreground(p.Mauve).Background(p.Mantle)
	s.BranchPill = s.BranchPill.Foreground(p.Blue).Background(p.Surface0)
	s.SelectionBadge = s.SelectionBadge.Foreground(p.Green).Background(p.Surface0)
	s.ActionButton = s.ActionButton.Foreground(p.Crust).Background(p.Blue)
	s.ActionButtonHover = s.ActionButtonHover.Foreground(p.Crust).Background(p.Mauve)
	s.ActionButtonDisabled = s.ActionButtonDisabled.Foreground(p.Overlay).Background(p.Surface0)
	s.RowHover = s.RowHover.Foreground(p.Text).Background(p.Surface0)
	s.ModalCard = s.ModalCard.Background(p.Mantle).BorderForeground(p.Blue)
	s.SegmentActive = s.SegmentActive.Foreground(p.Crust).Background(p.Blue)
	s.SegmentInactive = s.SegmentInactive.Foreground(p.Subtext).Background(p.Surface0)
	s.ScrollbarTrack = s.ScrollbarTrack.Foreground(p.Surface1)
	s.ScrollbarThumb = s.ScrollbarThumb.Foreground(p.Blue)
	s.TreeGuide = s.TreeGuide.Foreground(p.Surface1)
	s.Toast = s.Toast.Foreground(p.Crust).Background(p.Green)

	return s
}
