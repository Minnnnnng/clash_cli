package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/autonomy"
)

func (m Model) renderSettings(width, height int) string {
	if width <= 80 {
		if m.settings.focus == paneLeft {
			return m.renderSettingsLeftPane(width, height, true)
		}
		return m.renderSettingsRightPane(width, height, true)
	}
	leftW := splitPaneLeftWidth(width)
	rightW := width - leftW
	left := m.renderSettingsLeftPane(leftW, height, m.settings.focus == paneLeft)
	right := m.renderSettingsRightPane(rightW, height, m.settings.focus == paneRight)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m Model) renderSettingsLeftPane(width, height int, focused bool) string {
	title := joinIcon(m.icons.Settings, "Settings")
	cats := []struct {
		section string
		icon    string
		name    string
	}{
		{"Network & Core", m.icons.Core, "Core (Binary & API)"},
		{"", m.icons.Proxy, "Proxy (System Proxy)"},
		{"Automation", m.icons.Sub, "Subscription"},
		{"", m.icons.Test, "Test (Latency)"},
		{"System", m.icons.Service, "Service (launchd)"},
		{"", m.icons.Files, "Files ($EDITOR)"},
		{"", m.icons.Inspect, "UI (Theme)"},
		{"Maintenance", m.icons.Sub, "Updates & Tools"},
	}
	lines := make([]string, 0, len(cats)+4)
	for i, c := range cats {
		if c.section != "" {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.theme.Dim.Render("  "+c.section))
		}
		mark := "  "
		if i == m.settings.catIdx {
			mark = "▸ "
		}
		row := mark + joinIcon(c.icon, c.name)
		if i == m.settings.catIdx {
			row = m.theme.Title.Render(row)
		}
		lines = append(lines, row)
	}
	lines = appendCardHints(lines, max(width-4, 16), height, "[j/k]Select  [->/Enter]Open", m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderSettingsRightPane(width, height int, focused bool) string {
	cfg := m.settings.working
	if cfg == nil {
		return renderPane(m.icons.Settings+" Settings", []string{"  Config not loaded"}, width, height, focused, m.theme)
	}

	innerW := max(width-4, 24)
	cat := settingsCategory(m.settings.catIdx)
	var title string
	var fixedHeader []string
	var itemRows []string
	var extraInfo []string
	var footerHint string

	rowLine := func(idx int, label, val, note string) string {
		const (
			labelWidth = 14
			noteWidth  = 24
		)
		mark := "  "
		if focused && idx == m.settings.itemIdx {
			mark = "▸ "
		}

		// Let values occupy all remaining card width. Notes are secondary, so
		// cap their column and keep roughly half of the remaining space
		// available for values on narrow cards.
		available := innerW - len(mark) - labelWidth - 1
		noteText := strings.TrimSpace(note)
		noteW := 0
		if noteText != "" && available >= 12 {
			noteW = min(lipgloss.Width(noteText), min(noteWidth, available/2))
		}
		valW := max(available-noteW, 0)
		if noteW > 0 && valW > 0 {
			valW--
		}
		val = padRightVisual(truncateVisual(val, valW), valW)
		row := fmt.Sprintf("%s%-*s %s", mark, labelWidth, label, val)
		if noteW > 0 {
			row += " " + m.theme.Dim.Render(truncateVisual(noteText, noteW))
		}
		if focused && idx == m.settings.itemIdx {
			row = m.theme.Bold.Render(row)
		}
		return row
	}

	actionRow := func(idx int, label, note string, warn bool) string {
		mark := "  "
		if focused && idx == m.settings.itemIdx {
			mark = "▸ "
		}
		txt := mark + label
		if note != "" {
			txt += "  " + m.theme.Dim.Render(note)
		}
		if focused && idx == m.settings.itemIdx {
			return m.theme.Title.Render(txt)
		}
		if warn {
			return m.theme.Yellow.Render(txt)
		}
		return m.theme.Cyan.Render(txt)
	}

	switch cat {
	case catCore:
		title = m.icons.Core + " Core & API (Auto-Saved · Restart Required)"
		binDisp := cfg.Core.Binary
		if binDisp == "" {
			binDisp = "(auto-detect)"
		}
		secretDisp := "(unset)"
		if cfg.API.Secret != "" {
			secretDisp = "******"
		}
		restartNote := ""
		if m.settings.savedNeedsRestart {
			restartNote = "(pending changes)"
		}
		itemRows = append(itemRows,
			rowLine(0, "mixed_port", fmt.Sprintf("[ %d ]", cfg.Core.MixedPort), "(1..65535)"),
			rowLine(1, "log_level", fmt.Sprintf("< %s >", cfg.Core.LogLevel), "(Space to cycle)"),
			rowLine(2, "binary", binDisp, ""),
			rowLine(3, "workdir", cfg.Core.Workdir, ""),
			rowLine(4, "config", cfg.Core.Config, ""),
			rowLine(5, "api.socket", cfg.API.Socket, "(<104 bytes)"),
			rowLine(6, "api.secret", secretDisp, ""),
			actionRow(7, "[ ↻ Rebuild & Restart Core ]", restartNote, m.settings.savedNeedsRestart),
			actionRow(8, "[ ↺ Reset Core to Defaults ]", "", false),
		)
		footerHint = "[Esc]Categories  [<-/->]Change  [Enter/Space]Edit or Run  [Ctrl+R]Restart"

	case catProxy:
		title = m.icons.Proxy + " System Proxy (Auto-Saved)"
		svcDisp := "[] (auto-detect active)"
		if len(cfg.Proxy.Services) > 0 {
			svcDisp = strings.Join(cfg.Proxy.Services, ", ")
		}
		bypassDisp := fmt.Sprintf("%d entries [Enter]Edit", len(cfg.Proxy.Bypass))
		itemRows = append(itemRows,
			rowLine(0, "enabled", boolCheck(cfg.Proxy.Enabled), "Enable macOS system proxy"),
			rowLine(1, "socks", boolCheck(cfg.Proxy.Socks), "Also configure SOCKS5 proxy"),
			rowLine(2, "services", svcDisp, "[Enter] Select"),
			rowLine(3, "bypass", bypassDisp, "[Enter] Edit list"),
			rowLine(4, "guard", boolCheck(cfg.Proxy.Guard), "Auto-heal proxy drift (anti-clobber)"),
			rowLine(5, "guard_sec", fmt.Sprintf("[ %d ]", cfg.Proxy.GuardIntervalSec), "Guard check interval (5..3600s)"),
			actionRow(6, "[ ↻ Re-apply System Proxy (Off -> On) ]", "", false),
			actionRow(7, "[ ↺ Reset Proxy to Defaults ]", "", false),
		)
		footerHint = "[Esc]Categories  [<-/->]Change  [Enter/Space]Edit or Run  [a]Re-apply"

	case catSubscription:
		title = m.icons.Sub + " Subscription (Auto-Saved)"
		itemRows = append(itemRows,
			rowLine(0, "proxy_mode", fmt.Sprintf("< %s >", cfg.Subscription.ProxyMode), "(auto/direct/force)"),
			rowLine(1, "timeout_sec", fmt.Sprintf("[ %d ]", cfg.Subscription.TimeoutSec), "(sec)"),
			rowLine(2, "user_agent", cfg.Subscription.UserAgent, ""),
			rowLine(3, "auto_update", boolCheck(cfg.Subscription.AutoUpdate), "Background subscription updates"),
			rowLine(4, "interval_min", fmt.Sprintf("[ %d ]", cfg.Subscription.UpdateIntervalMin), "(0=off or 15..43200m)"),
			rowLine(5, "geo_auto", boolCheck(cfg.Subscription.GeoAutoUpdate), "Low-freq GeoData refresh (off by default)"),
			rowLine(6, "geo_hours", fmt.Sprintf("[ %d ]", cfg.Subscription.GeoUpdateIntervalHours), "(1..720 hours)"),
			actionRow(7, "[ ↺ Reset Subscription to Defaults ]", "", false),
		)
		footerHint = "Note: auto tries direct first, then falls back to local proxy."

	case catTest:
		title = m.icons.Test + " Latency Test (Auto-Saved)"
		itemRows = append(itemRows,
			rowLine(0, "url", cfg.Test.URL, ""),
			rowLine(1, "timeout_ms", fmt.Sprintf("[ %d ]", cfg.Test.TimeoutMs), "(ms)"),
			rowLine(2, "concurrency", fmt.Sprintf("[ %d ]", cfg.Test.Concurrency), "(1..64)"),
			actionRow(3, "[ ↺ Reset Test to Defaults ]", "", false),
		)
		footerHint = "Note: applies to TUI Proxies tests and CLI test command."

	case catService:
		title = m.icons.Service + " Service (launchd)"
		stLine := "Status: checking..."
		plistLine := "Plist: -"
		if st := m.settings.svcStatus; st != nil {
			if st.Loaded && st.PID > 0 {
				stLine = m.theme.Green.Render(fmt.Sprintf("Status: ● Loaded & Running (PID %d)", st.PID))
			} else if st.Loaded {
				stLine = m.theme.Yellow.Render("Status: ● Loaded (no PID)")
			} else if st.PlistExists {
				stLine = m.theme.Yellow.Render("Status: ○ Plist installed, not loaded")
			} else {
				stLine = m.theme.Dim.Render("Status: ○ launchd service not installed")
			}
			plistLine = "Plist: " + truncateVisual(st.PlistPath, max(innerW-10, 14))
		}
		fixedHeader = []string{
			stLine,
			plistLine,
			m.theme.Dim.Render(strings.Repeat("─", innerW)),
		}
		itemRows = append(itemRows,
			rowLine(0, "label", cfg.Service.Label, ""),
			rowLine(1, "auto_start", boolCheck(cfg.Service.AutoStart), "Start on login"),
			actionRow(2, "[ ✓ Install & Enable Service ]", "(service enable)", false),
			actionRow(3, "[ ↻ Restart Service (Kickstart) ]", "", false),
			actionRow(4, "[ ✕ Disable & Remove Service ]", "(service disable)", false),
			actionRow(5, "[ ⟳ Refresh Service Status ]", "", false),
		)
		footerHint = "[Esc]Categories  [<-/->]Change  [Enter/Space]Edit or Run  [E/K/D/r]Quick keys"

	case catFiles:
		title = m.icons.Files + " Files ($EDITOR)"
		files := m.settingsFilesList()
		for i, f := range files {
			mark := "  "
			if focused && i == m.settings.itemIdx {
				mark = "▸ "
			}
			existsNote := ""
			if _, err := os.Stat(f.path); os.IsNotExist(err) {
				existsNote = " (missing)"
			}
			row := fmt.Sprintf("%s%d. %s %-20s %s", mark, i+1, f.icon, truncateVisual(f.label, 20), m.theme.Dim.Render(truncateVisual(f.path, max(innerW-32, 10))+existsNote))
			if focused && i == m.settings.itemIdx {
				row = m.theme.Bold.Render(row)
			}
			itemRows = append(itemRows, row)
		}
		footerHint = "[Esc]Categories  [Enter]Open in $EDITOR & validate  [c]New Merge.yaml"

	case catUI:
		title = joinIcon(m.icons.Inspect, "UI Theme & Icons (Auto-Saved · Live Preview)")
		curTheme := cfg.UI.Theme
		if curTheme == "" {
			curTheme = ThemeTokyoNight
		}
		curIcons := cfg.UI.Icons
		if curIcons == "" {
			curIcons = "auto"
		}
		swatches := strings.Join([]string{
			m.theme.Title.Render("■ Title"),
			m.theme.Green.Render("■ OK"),
			m.theme.Yellow.Render("■ Warn"),
			m.theme.Red.Render("■ Crit"),
			m.theme.Cyan.Render("■ Info"),
			m.theme.Magenta.Render("■ Up"),
		}, "  ")
		activeIconSet := "ascii"
		if m.icons.None {
			activeIconSet = "none"
		} else if !m.icons.ASCII {
			activeIconSet = "nerd"
		}
		formatPreview := func(key, label string, set IconSet) string {
			sample := strings.Join([]string{
				joinIcon(set.Overview, "Overview"),
				joinIcon(set.Proxies, "Proxies"),
				joinIcon(set.Traffic, "Traffic"),
				joinIcon(set.Latency, "Latency"),
				joinIcon(set.Doctor, "Doctor"),
			}, "  ")
			if key == activeIconSet {
				return m.theme.Title.Render(fmt.Sprintf("▸ %-6s ", label)) + sample + m.theme.Dim.Render("  (active)")
			}
			return m.theme.Dim.Render(fmt.Sprintf("  %-6s ", label) + sample)
		}
		itemRows = append(itemRows,
			rowLine(0, "theme", fmt.Sprintf("< %s >", curTheme), "(Space / Enter to cycle)"),
			rowLine(1, "icons", fmt.Sprintf("< %s >", curIcons), "(effective: "+activeIconSet+")"),
			actionRow(2, "[ ↺ Reset UI Settings to Default ]", "", false),
		)
		extraInfo = append(extraInfo,
			"",
			"  Themes:    tokyo-night (default) | catppuccin | one-dark",
			"  Swatches:  "+swatches,
			"",
			"  Icon Preview (auto|nerd|ascii|none):",
			"  "+formatPreview("nerd", "nerd", NerdIcons()),
			"  "+formatPreview("ascii", "ascii", ASCIIIcons()),
			"  "+formatPreview("none", "none", NoneIcons()),
		)
		footerHint = "[Esc]Categories  [<-/->]Change  [Enter/Space]Switch Theme / Icons or Reset"

	case catUpdates:
		title = m.icons.Sub + " Updates (Core, Geo & Providers)"
		curVer := strings.TrimSpace(m.snap.MihomoVersion)
		if curVer == "" {
			curVer = "(unknown)"
		}
		var mihomoVal, mihomoNote string
		if m.settings.upgradingMihomo {
			mihomoVal = m.spinner.View(m.theme.Cyan) + " Upgrading..."
			mihomoNote = "brew upgrade mihomo"
		} else if m.settings.checkingMihomo {
			mihomoVal = m.spinner.View(m.theme.Cyan) + " Checking..."
			mihomoNote = "brew -> github"
		} else if m.settings.mihomoCheckErr != "" {
			mihomoVal = curVer + " (check failed)"
			mihomoNote = truncateVisual(m.settings.mihomoCheckErr, 24)
		} else if m.settings.mihomoLatest != "" {
			mihomoNote = "via " + m.settings.mihomoSource
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				mihomoVal = fmt.Sprintf("%s -> %s", curVer, m.settings.mihomoLatest)
			} else {
				mihomoVal = fmt.Sprintf("%s (up to date)", m.settings.mihomoLatest)
			}
		} else {
			mihomoVal = fmt.Sprintf("%s (not checked)", curVer)
			mihomoNote = "[Enter/c] Check latest"
		}

		workdir := cfg.Core.Workdir
		if workdir == "" {
			workdir = m.deps.Paths.RuntimeDir
		}
		present, missing, latestMod := geoDataSummary(workdir)
		var geoVal, geoNote string
		if m.settings.updatingGeo {
			geoVal = m.spinner.View(m.theme.Cyan) + " Updating..."
			geoNote = "POST /configs/geo"
		} else if m.settings.geoUpdateErr != "" {
			geoVal = "Update failed"
			geoNote = truncateVisual(m.settings.geoUpdateErr, 24)
		} else {
			geoVal = fmt.Sprintf("%d/%d files present", len(present), len(present)+len(missing))
			if !m.settings.geoUpdatedAt.IsZero() {
				geoNote = "updated " + m.settings.geoUpdatedAt.Format("15:04:05")
			} else if !latestMod.IsZero() {
				geoNote = "mtime " + latestMod.Format("01-02 15:04")
			} else {
				geoNote = "[Enter/u] Update GeoData"
			}
		}

		var provVal, provNote string
		if m.settings.updatingProviders {
			provVal = m.spinner.View(m.theme.Cyan) + " Refreshing..."
			provNote = "proxy & rule providers"
		} else if m.settings.providersErr != "" && m.settings.providersSummary == "" {
			provVal = "Refresh failed"
			provNote = truncateVisual(m.settings.providersErr, 24)
		} else if m.settings.providersSummary != "" {
			provVal = m.settings.providersSummary
			provNote = "updated " + m.settings.providersAt.Format("15:04:05")
		} else {
			provVal = "Proxy & Rule providers"
			provNote = "[Enter/p] Refresh all"
		}

		var subVal, subNote string
		if m.settings.updatingSubs {
			subVal = m.spinner.View(m.theme.Cyan) + " Updating..."
			subNote = "remote profiles"
		} else if m.settings.subsErr != "" {
			subVal = "Update failed"
			subNote = truncateVisual(m.settings.subsErr, 24)
		} else if m.settings.subsSummary != "" {
			subVal = m.settings.subsSummary
			subNote = "updated " + m.settings.subsAt.Format("15:04:05")
		} else {
			subVal = "Remote profiles"
			subNote = "[Enter/s] Update all"
		}

		upgNote := "Homebrew only"
		upgWarn := false
		if m.settings.mihomoLatest != "" && curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 && m.isHomebrewMihomo() {
			upgNote = "Update available -> " + m.settings.mihomoLatest
			upgWarn = true
		}

		itemRows = append(itemRows,
			rowLine(0, "mihomo Core", mihomoVal, mihomoNote),
			actionRow(1, "[ ↑ Upgrade mihomo (Homebrew) ]", upgNote, upgWarn),
			rowLine(2, "GeoData", geoVal, geoNote),
			rowLine(3, "Providers", provVal, provNote),
			rowLine(4, "Subscriptions", subVal, subNote),
			actionRow(5, "[ ✦ Flush FakeIP & DNS Cache ]", "[F]", false),
		)

		clashctlVer := strings.TrimSpace(m.snap.ClashctlVersion)
		if clashctlVer == "" {
			clashctlVer = "dev"
		}
		var clashctlParts []string
		clashctlParts = append(clashctlParts, clashctlVer)
		if commit := strings.TrimSpace(m.opts.ClashctlCommit); commit != "" && commit != "unknown" && !strings.Contains(clashctlVer, commit) {
			clashctlParts = append(clashctlParts, commit)
		}
		if built := strings.TrimSpace(m.opts.ClashctlBuildDate); built != "" && built != "unknown" {
			clashctlParts = append(clashctlParts, "built "+built)
		}

		extraInfo = append(extraInfo,
			m.theme.Dim.Render(strings.Repeat("─", innerW)),
			fmt.Sprintf("  clashctl         : %s", strings.Join(clashctlParts, " · ")),
			fmt.Sprintf("  Installed mihomo : %s", curVer),
		)
		if m.settings.mihomoLatest != "" && m.settings.mihomoCheckErr == "" {
			statusTxt := m.theme.Green.Render("Up to date")
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				statusTxt = m.theme.Yellow.Render(fmt.Sprintf("Update available (%s -> %s)", curVer, m.settings.mihomoLatest))
			}
			extraInfo = append(extraInfo, fmt.Sprintf("  Latest (%s)  : %s", m.settings.mihomoSource, statusTxt))
			if curVer != "(unknown)" && compareSemver(curVer, m.settings.mihomoLatest) < 0 {
				if m.isHomebrewMihomo() {
					extraInfo = append(extraInfo, "  Upgrade action   : select Upgrade above or press [U]")
				} else {
					extraInfo = append(extraInfo, "  Release page     : github.com/MetaCubeX/mihomo/releases/latest")
				}
			}
		} else if m.settings.mihomoCheckErr != "" {
			extraInfo = append(extraInfo, "  Check error      : "+m.theme.Red.Render(truncateVisual(m.settings.mihomoCheckErr, max(innerW-22, 16))))
		}
		if len(missing) > 0 {
			extraInfo = append(extraInfo, "  GeoData missing  : "+m.theme.Yellow.Render(strings.Join(missing, ", ")))
		} else {
			extraInfo = append(extraInfo, "  GeoData files    : "+m.theme.Green.Render(strings.Join(present, ", ")))
		}
		if m.settings.geoUpdateErr != "" {
			extraInfo = append(extraInfo, "  GeoData error    : "+m.theme.Red.Render(truncateVisual(m.settings.geoUpdateErr, max(innerW-22, 16))))
		}
		if st, err := autonomy.LoadState(m.deps.Paths.AutonomyStateFile); err == nil && st != nil {
			sup := "inactive"
			if autonomy.IsSupervisorActive(st, nil) {
				sup = fmt.Sprintf("active (pid %d)", st.SupervisorPID)
			}
			desired := st.DesiredProxy
			if desired == "" {
				desired = "unset"
			}
			extraInfo = append(extraInfo, fmt.Sprintf("  Autonomy         : %s · desired=%s · guard=%v", sup, desired, cfg.Proxy.Guard))
		}
		footerHint = "[Esc]Categories  [Enter]Run  [c]Check  [U]Upgrade  [u]Geo  [p]Prov  [s]Subs  [F]FlushDNS"
	}

	if width <= 80 {
		title += " [←/Esc]Back"
	}

	availBody := max(height-6, 2)
	var lines []string
	lines = append(lines, fixedHeader...)

	remForItems := max(availBody-len(lines), 1)
	if len(itemRows) > remForItems {
		start, end := scrollWindow(m.settings.itemIdx, len(itemRows), remForItems)
		lines = append(lines, itemRows[start:end]...)
	} else {
		lines = append(lines, itemRows...)
		for _, ex := range extraInfo {
			if len(lines) >= availBody {
				break
			}
			lines = append(lines, ex)
		}
	}

	for len(lines) < availBody {
		lines = append(lines, "")
	}
	if len(lines) > availBody {
		lines = lines[:availBody]
	}
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	lines = append(lines, renderHintLine(footerHint, innerW, m.theme))
	return renderPane(title, lines, width, height, focused, m.theme)
}

func boolCheck(b bool) string {
	if b {
		return "[✓]"
	}
	return "[ ]"
}
