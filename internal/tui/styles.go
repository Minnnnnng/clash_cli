package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const (
	ThemeTokyoNight = "tokyo-night"
	ThemeCatppuccin = "catppuccin"
	ThemeOneDark    = "one-dark"
)

// ThemeNames lists all supported TUI color themes in cycle order.
var ThemeNames = []string{ThemeTokyoNight, ThemeCatppuccin, ThemeOneDark}

// Theme defines all Lipgloss styles used across the interactive TUI.
type Theme struct {
	Name    string
	NoColor bool

	HeaderBox    lipgloss.Style
	PaneActive   lipgloss.Style
	PaneInactive lipgloss.Style
	TabActive    lipgloss.Style
	TabInactive  lipgloss.Style
	Title        lipgloss.Style
	Dim          lipgloss.Style
	Key          lipgloss.Style
	Normal       lipgloss.Style
	Bold         lipgloss.Style
	Green        lipgloss.Style
	Yellow       lipgloss.Style
	Red          lipgloss.Style
	Cyan         lipgloss.Style
	Magenta      lipgloss.Style
	SelectedRow  lipgloss.Style
	ModalBox     lipgloss.Style
	BannerWarn   lipgloss.Style
}

type themePalette struct {
	headerBorder   string
	activeBorder   string
	inactiveBorder string
	tabActiveFg    string
	tabActiveBg    string
	tabInactiveFg  string
	title          string
	dim            string
	normal         string
	green          string
	yellow         string
	red            string
	cyan           string
	magenta        string
	selectedFg     string
	selectedBg     string
}

func paletteForTheme(name string) (string, themePalette) {
	switch name {
	case ThemeCatppuccin:
		return ThemeCatppuccin, themePalette{
			headerBorder:   "#45475A",
			activeBorder:   "#89B4FA",
			inactiveBorder: "#45475A",
			tabActiveFg:    "#1E1E2E",
			tabActiveBg:    "#89B4FA",
			tabInactiveFg:  "#BAC2DE",
			title:          "#89B4FA",
			dim:            "#6C7086",
			normal:         "#CDD6F4",
			green:          "#A6E3A1",
			yellow:         "#F9E2AF",
			red:            "#F38BA8",
			cyan:           "#94E2D5",
			magenta:        "#CBA6F7",
			selectedFg:     "#CDD6F4",
			selectedBg:     "#313244",
		}
	case ThemeOneDark:
		return ThemeOneDark, themePalette{
			headerBorder:   "#3E4451",
			activeBorder:   "#61AFEF",
			inactiveBorder: "#3E4451",
			tabActiveFg:    "#282C34",
			tabActiveBg:    "#61AFEF",
			tabInactiveFg:  "#ABB2BF",
			title:          "#61AFEF",
			dim:            "#5C6370",
			normal:         "#ABB2BF",
			green:          "#98C379",
			yellow:         "#E5C07B",
			red:            "#E06C75",
			cyan:           "#56B6C2",
			magenta:        "#C678DD",
			selectedFg:     "#ABB2BF",
			selectedBg:     "#3E4451",
		}
	default: // ThemeTokyoNight
		return ThemeTokyoNight, themePalette{
			headerBorder:   "#3D59A1",
			activeBorder:   "#7AA2F7",
			inactiveBorder: "#3B4261",
			tabActiveFg:    "#C0CAF5",
			tabActiveBg:    "#3D59A1",
			tabInactiveFg:  "#A9B1D6",
			title:          "#7AA2F7",
			dim:            "#565F89",
			normal:         "#C0CAF5",
			green:          "#9ECE6A",
			yellow:         "#E0AF68",
			red:            "#F7768E",
			cyan:           "#7DCFFF",
			magenta:        "#BB9AF7",
			selectedFg:     "#C0CAF5",
			selectedBg:     "#292E42",
		}
	}
}

// NewTheme builds the default Theme (Tokyo Night), disabling color accents when noColor is true.
func NewTheme(noColor bool) Theme {
	return NewThemeWithName(ThemeTokyoNight, noColor)
}

// NewThemeWithName builds a named Theme, disabling color accents when noColor is true.
func NewThemeWithName(name string, noColor bool) Theme {
	resolved, p := paletteForTheme(name)
	if noColor {
		plain := lipgloss.NewStyle()
		box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
		return Theme{
			Name:         resolved,
			NoColor:      true,
			HeaderBox:    box,
			PaneActive:   box,
			PaneInactive: box,
			TabActive:    plain.Bold(true).Underline(true),
			TabInactive:  plain,
			Title:        plain.Bold(true),
			Dim:          plain,
			Key:          plain,
			Normal:       plain,
			Bold:         plain.Bold(true),
			Green:        plain,
			Yellow:       plain,
			Red:          plain,
			Cyan:         plain,
			Magenta:      plain,
			SelectedRow:  plain.Bold(true),
			ModalBox:     box,
			BannerWarn:   plain.Bold(true),
		}
	}

	return Theme{
		Name: resolved,
		HeaderBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(p.headerBorder)).
			Padding(0, 1),
		PaneActive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(p.activeBorder)).
			Padding(0, 1),
		PaneInactive: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(p.inactiveBorder)).
			Padding(0, 1),
		TabActive: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color(p.tabActiveFg)).
			Background(lipgloss.Color(p.tabActiveBg)).
			Padding(0, 1),
		TabInactive: lipgloss.NewStyle().
			Foreground(lipgloss.Color(p.tabInactiveFg)).
			Padding(0, 1),
		Title:       lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.title)),
		Dim:         lipgloss.NewStyle().Foreground(lipgloss.Color(p.dim)),
		Key:         lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")),
		Normal:      lipgloss.NewStyle().Foreground(lipgloss.Color(p.normal)),
		Bold:        lipgloss.NewStyle().Bold(true),
		Green:       lipgloss.NewStyle().Foreground(lipgloss.Color(p.green)),
		Yellow:      lipgloss.NewStyle().Foreground(lipgloss.Color(p.yellow)),
		Red:         lipgloss.NewStyle().Foreground(lipgloss.Color(p.red)),
		Cyan:        lipgloss.NewStyle().Foreground(lipgloss.Color(p.cyan)),
		Magenta:     lipgloss.NewStyle().Foreground(lipgloss.Color(p.magenta)),
		SelectedRow: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.selectedFg)).Background(lipgloss.Color(p.selectedBg)),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(p.activeBorder)).
			Padding(1, 2),
		BannerWarn: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(p.yellow)),
	}
}

func truncateVisual(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return runewidth.Truncate(s, maxW, "")
	}
	return runewidth.Truncate(s, maxW, "…")
}

func padRightVisual(s string, targetW int) string {
	w := lipgloss.Width(s)
	if w >= targetW {
		return s
	}
	return s + strings.Repeat(" ", targetW-w)
}

// renderPane renders a rounded box pane with an embedded title line and fixed outer dimensions.
func renderPane(title string, bodyLines []string, outerW, outerH int, focused bool, theme Theme) string {
	if outerW < 6 {
		outerW = 6
	}
	innerW := outerW - 4 // border (2) + horizontal padding (2)
	if innerW < 2 {
		innerW = 2
	}

	var lines []string
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		titleRender := theme.Title.Render(truncateVisual(trimmed, innerW))
		if !focused {
			titleRender = theme.Dim.Bold(true).Render(truncateVisual(trimmed, innerW))
		}
		lines = append(lines, padRightVisual(titleRender, innerW))
		lines = append(lines, theme.Dim.Render(strings.Repeat("─", innerW)))
	}

	maxBody := len(bodyLines)
	if outerH > 0 {
		avail := outerH - 2 - len(lines)
		if avail < 0 {
			avail = 0
		}
		if maxBody > avail {
			maxBody = avail
		}
	}
	for i := 0; i < maxBody; i++ {
		lines = append(lines, padRightVisual(truncateVisual(bodyLines[i], innerW), innerW))
	}
	if outerH > 0 {
		targetLines := outerH - 2
		for len(lines) < targetLines {
			lines = append(lines, strings.Repeat(" ", innerW))
		}
	}

	box := theme.PaneInactive
	if focused {
		box = theme.PaneActive
	}
	content := strings.Join(lines, "\n")
	return box.Width(outerW - 2).Render(content)
}
