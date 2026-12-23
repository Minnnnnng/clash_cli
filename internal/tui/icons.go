package tui

import (
	"os"
	"strings"
)

// IconSet holds the glyphs rendered in TUI tabs, menus, cards, and status lines.
type IconSet struct {
	Overview string
	Proxies  string
	Profiles string
	Inspect  string
	Settings string

	Traffic string
	Conns   string
	Totals  string
	Proc    string
	Latency string
	Doctor  string

	Group   string
	Remote  string
	Local   string
	Enhance string
	Backup  string
	Diff    string
	Logs    string

	Core    string
	Proxy   string
	Sub     string
	Test    string
	Service string
	Files   string
	Search  string

	ASCII bool
	None  bool
}

// NerdIcons returns BMP private-use-area Nerd Font glyphs matching internal/dashboard.
func NerdIcons() IconSet {
	return IconSet{
		Overview: "\uf0e4", // 
		Proxies:  "\uf0ac", // 
		Profiles: "\uf15c", // 
		Inspect:  "\uf002", // 
		Settings: "\uf013", // 

		Traffic: "\uf437", // 
		Conns:   "\uf469", // 
		Totals:  "\uf1c0", // 
		Proc:    "\uf2db", // 
		Latency: "\uf0e7", // 
		Doctor:  "\uf0f1", // 

		Group:   "\uf0e8", // 
		Remote:  "\uf0c2", // 
		Local:   "\uf15b", // 
		Enhance: "\uf12e", // 
		Backup:  "\uf1da", // 
		Diff:    "\uf440", // 
		Logs:    "\uf120", // 

		Core:    "\uf2db", // 
		Proxy:   "\uf0ac", // 
		Sub:     "\uf0ed", // 
		Test:    "\uf0e7", // 
		Service: "\uf085", // 
		Files:   "\uf044", // 
		Search:  "\uf002", // 

		ASCII: false,
	}
}

// ASCIIIcons returns plain ASCII markers for terminals without Nerd Fonts.
func ASCIIIcons() IconSet {
	return IconSet{
		Overview: "[*]",
		Proxies:  "[P]",
		Profiles: "[F]",
		Inspect:  "[I]",
		Settings: "[S]",

		Traffic: "~",
		Conns:   "[C]",
		Totals:  "#",
		Proc:    "CPU",
		Latency: "ms",
		Doctor:  "[+]",

		Group:   "[G]",
		Remote:  "[R]",
		Local:   "[L]",
		Enhance: "[+]",
		Backup:  "[B]",
		Diff:    "[D]",
		Logs:    "[L]",

		Core:    "[C]",
		Proxy:   "[P]",
		Sub:     "[U]",
		Test:    "[T]",
		Service: "[S]",
		Files:   "[E]",
		Search:  "/",

		ASCII: true,
	}
}

// NoneIcons returns an empty IconSet that hides all icons cleanly.
func NoneIcons() IconSet {
	return IconSet{
		None: true,
	}
}

// joinIcon prefixes label with icon and a single space when icon is non-empty.
func joinIcon(icon, label string) string {
	if icon == "" {
		return label
	}
	return icon + " " + label
}

// DefaultIcons selects ASCII or Nerd Font icons based on explicit flags/env vars
// and terminal capability probing. Unknown terminals (including Apple_Terminal)
// safely fall back to ASCII to avoid rendering missing-glyph tofu boxes.
func DefaultIcons(asciiFlag bool) IconSet {
	return ResolveIcons("auto", asciiFlag)
}

// ResolveIcons selects the active IconSet using precedence:
// --ascii-icons / CLASHCTL_ASCII_ICONS=1 -> CLASHCTL_NERD_ICONS=1 -> config ui.icons -> terminal auto-detect.
func ResolveIcons(mode string, asciiFlag bool) IconSet {
	if asciiFlag || os.Getenv("CLASHCTL_ASCII_ICONS") == "1" {
		return ASCIIIcons()
	}
	if os.Getenv("CLASHCTL_NERD_ICONS") == "1" {
		return NerdIcons()
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "nerd":
		return NerdIcons()
	case "ascii":
		return ASCIIIcons()
	case "none":
		return NoneIcons()
	default: // "auto" or ""
		if terminalLikelySupportsNerdFonts() {
			return NerdIcons()
		}
		return ASCIIIcons()
	}
}

func terminalLikelySupportsNerdFonts() bool {
	termProg := strings.ToLower(strings.TrimSpace(os.Getenv("TERM_PROGRAM")))
	switch termProg {
	case "ghostty", "iterm.app", "wezterm", "alacritty", "warpterminal", "warp", "tabby", "rio", "hyper", "rex":
		return true
	}
	term := strings.ToLower(strings.TrimSpace(os.Getenv("TERM")))
	if strings.Contains(term, "kitty") || strings.Contains(term, "ghostty") || strings.Contains(term, "wezterm") || strings.Contains(term, "alacritty") {
		return true
	}
	if os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("WEZTERM_EXECUTABLE") != "" || os.Getenv("GHOSTTY_RESOURCES_DIR") != "" {
		return true
	}
	return false
}
