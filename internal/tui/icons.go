package tui

import "os"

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

// DefaultIcons returns ASCII icons when asciiFlag is true or CLASHCTL_ASCII_ICONS=1,
// otherwise Nerd Font icons.
func DefaultIcons(asciiFlag bool) IconSet {
	if asciiFlag || os.Getenv("CLASHCTL_ASCII_ICONS") == "1" {
		return ASCIIIcons()
	}
	return NerdIcons()
}
