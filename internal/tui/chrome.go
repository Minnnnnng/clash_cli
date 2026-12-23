package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type tabSpan struct {
	tab    Tab
	startX int
	endX   int
}

func (m Model) renderHeader(width int) string {
	innerW := max(width-4, 38)
	narrow := width <= 80

	tabLine := m.renderTabBar(innerW, narrow)
	statusLines := m.renderStatusLines(innerW, narrow)
	bannerLine := m.renderHeaderBannerLine(innerW)

	lines := make([]string, 0, 2+len(statusLines))
	lines = append(lines, padRightVisual(truncateVisual(tabLine, innerW), innerW))
	for _, sl := range statusLines {
		lines = append(lines, padRightVisual(truncateVisual(sl, innerW), innerW))
	}
	if bannerLine != "" {
		lines = append(lines, padRightVisual(truncateVisual(bannerLine, innerW), innerW))
	}
	return m.theme.HeaderBox.Width(width - 2).Render(strings.Join(lines, "\n"))
}

func (m Model) renderStatusBar(innerW int, narrow bool) string {
	return strings.Join(m.renderStatusLines(innerW, narrow), "\n")
}

func (m Model) renderStatusLines(innerW int, narrow bool) []string {
	var statusBadge string
	if m.snap.CoreOnline {
		mode := m.snap.Mode
		if mode == "" {
			mode = "rule"
		}
		statusBadge = m.theme.Green.Render(fmt.Sprintf("● Mode: %s", mode))
	} else {
		statusBadge = m.theme.Red.Render("! Offline")
	}

	sysStr := "SysProxy: ?"
	if m.snap.SysProxyKnown {
		if m.snap.SysProxyOn {
			sysStr = m.theme.Green.Render("SysProxy: ON")
		} else {
			sysStr = m.theme.Yellow.Render("SysProxy: OFF")
		}
	} else {
		sysStr = m.theme.Dim.Render(sysStr)
	}

	tunStr := m.theme.Dim.Render("TUN: OFF")
	if m.snap.TunEnabled {
		tunStr = m.theme.Cyan.Render("TUN: ON")
	}

	if narrow {
		healthMaxW := max(innerW, 16)
		items := []string{
			m.renderHealthSummary(healthMaxW),
			statusBadge,
			sysStr,
			tunStr,
		}
		const sep = " · "
		sepW := lipgloss.Width(sep)
		var lines []string
		cur := ""
		for _, item := range items {
			if cur == "" {
				cur = item
				continue
			}
			if lipgloss.Width(cur)+sepW+lipgloss.Width(item) <= innerW {
				cur += sep + item
			} else {
				lines = append(lines, cur)
				cur = item
			}
		}
		if cur != "" {
			lines = append(lines, cur)
		}
		return lines
	}

	const colCount = 4
	baseW := innerW / colCount
	rem := innerW % colCount
	colWidth := func(idx int) int {
		if idx < rem {
			return baseW + 1
		}
		return baseW
	}

	w0 := colWidth(0)
	healthCol := m.renderHealthSummary(max(w0-1, 8))

	cols := [colCount]string{healthCol, statusBadge, sysStr, tunStr}
	var b strings.Builder
	for i, col := range cols {
		w := colWidth(i)
		maxCell := w
		if i < colCount-1 {
			maxCell = max(w-1, 1)
		}
		cell := truncateVisual(col, maxCell)
		b.WriteString(padRightVisual(cell, w))
	}
	return []string{b.String()}
}

func (m Model) renderHealthSummary(maxW int) string {
	doc := m.snap.Doctor
	if doc.Total == 0 {
		msg := "Health: checking..."
		if m.spinner.Active() {
			msg = "Health: " + m.spinner.Frame() + " checking..."
		}
		return m.theme.Dim.Render(truncateVisual(msg, maxW))
	}
	if doc.Fail == 0 && doc.Warn == 0 {
		return m.theme.Green.Render(truncateVisual(fmt.Sprintf("Health: %d/%d OK", doc.OK, doc.Total), maxW))
	}

	summary := fmt.Sprintf("Health: %d/%d OK", doc.OK, doc.Total)
	if doc.Fail > 0 {
		summary += fmt.Sprintf(" · %d Fail", doc.Fail)
	}
	if doc.Warn > 0 {
		summary += fmt.Sprintf(" · %d Warn", doc.Warn)
	}
	if doc.TopIssue != "" {
		summary += ": " + doc.TopIssue
	}
	if doc.Fail > 0 {
		return m.theme.Red.Render(truncateVisual("! "+summary, maxW))
	}
	return m.theme.Yellow.Render(truncateVisual("! "+summary, maxW))
}

func (m Model) renderHeaderBannerLine(innerW int) string {
	if m.settings.savedNeedsRestart {
		return m.theme.BannerWarn.Render(truncateVisual("! Core config saved — restart core to apply (Settings > Core or Ctrl+R)", innerW))
	}
	if m.settings.dirty {
		return m.theme.BannerWarn.Render(truncateVisual("! Settings auto-save failed — press Ctrl+S to retry", innerW))
	}
	return ""
}

func (m Model) renderTabBar(innerW int, narrow bool) string {
	line, _ := m.tabBarLayout(innerW, narrow)
	return line
}

func (m Model) tabBarLayout(innerW int, narrow bool) (string, []tabSpan) {
	type tabMeta struct {
		tab  Tab
		icon string
		name string
	}
	items := []tabMeta{
		{TabOverview, m.icons.Overview, "Overview"},
		{TabProxies, m.icons.Proxies, "Proxies"},
		{TabProfiles, m.icons.Profiles, "Profiles"},
		{TabInspect, m.icons.Inspect, "Inspect"},
		{TabSettings, m.icons.Settings, "Settings"},
	}

	fullMode := !narrow && innerW >= 64
	fullStart, fullEnd := scrollWindow(int(m.activeTab), len(items), 3)

	parts := make([]string, 0, len(items))
	spans := make([]tabSpan, 0, len(items))
	x := 0
	for i, it := range items {
		var label string
		if fullMode {
			label = fmt.Sprintf("%d %s", i+1, joinIcon(it.icon, it.name))
		} else {
			if i >= fullStart && i < fullEnd {
				label = joinIcon(it.icon, it.name)
			} else if it.icon != "" {
				label = it.icon
			} else {
				label = fmt.Sprintf("%d", i+1)
			}
		}
		var rendered string
		if it.tab == m.activeTab {
			if m.theme.NoColor {
				rendered = "[" + label + "]"
			} else {
				rendered = m.theme.TabActive.Render(label)
			}
		} else {
			if m.theme.NoColor {
				rendered = " " + label + " "
			} else {
				rendered = m.theme.TabInactive.Render(label)
			}
		}
		w := lipgloss.Width(rendered)
		if i > 0 {
			x++ // single space separator
		}
		spans = append(spans, tabSpan{tab: it.tab, startX: x, endX: x + w})
		x += w
		parts = append(parts, rendered)
	}

	return strings.Join(parts, " "), spans
}

func (m Model) footerHints() string {
	switch m.activeTab {
	case TabOverview:
		if m.overview.inDoctor {
			return "[j/k]Move  [f]Fix  [F]FlushDNS  [r]Rerun  [Esc]Back  [q]Quit"
		}
		if !m.snap.CoreOnline {
			return "[S]Start  [d]Doctor  [Space]Actions  [q]Quit"
		}
		return "[d]Doctor  [m]Mode  [p]Proxy  [t]TUN  [Space]Actions  [q]Quit"
	case TabProxies:
		if m.proxies.focus == paneRight {
			return "[h/Esc]Groups  [Enter]Use  [t]Test  [s]Sort  [/]Filter  [Space]Actions  [q]Quit"
		}
		return "[j/k]Group  [l/Enter]Nodes  [T]TestAll  [Space]Actions  [q]Quit"
	case TabProfiles:
		if m.profiles.inDiff {
			return "[j/k]Scroll  [B]Restore  [Esc]Back  [q]Quit"
		}
		if m.profiles.focus == paneRight {
			return "[h/Esc]Profiles  [Enter/Space]Actions  [d]Diff  [b]Backup  [q]Quit"
		}
		return "[j/k]Select  [l]Backups  [Enter/Space]Actions  [a]Add  [u/U]Update  [q]Quit"
	case TabInspect:
		if m.inspect.subView == inspectLogs {
			return "[←/→]Conns  [j/k]Scroll  [/]Filter  [p]Pause  [Space]Actions  [q]Quit"
		}
		return "[←/→]Logs  [x]Close  [/]Filter  [s]Sort  [Space]Actions  [q]Quit"
	case TabSettings:
		if m.settings.focus == paneRight {
			return "[Esc]Categories  [←/→]Adjust  [Enter/Space]Edit/Run  [q]Quit"
		}
		return "[j/k]Category  [l/Enter]Open  [q]Quit"
	default:
		return "[1-5/Tab]Tabs  [Space]Actions  [q]Quit"
	}
}

func (m Model) renderFooter(width int) string {
	toastLine := " "
	maxToast := max(width-4, 8)
	if m.toast.text != "" {
		switch m.toast.kind {
		case toastSuccess:
			toastLine = " " + m.theme.Green.Render("✓ "+truncateVisual(m.toast.text, maxToast))
		case toastErr:
			clearHint := "  " + renderKeyHint("[Esc]", "Clear", m.theme)
			maxMsg := max(width-lipgloss.Width(clearHint)-4, 8)
			toastLine = " " + m.theme.Red.Render("✗ "+truncateVisual(m.toast.text, maxMsg)) + clearHint
		case toastWarn:
			toastLine = " " + m.theme.Yellow.Render("! "+truncateVisual(m.toast.text, maxToast))
		default:
			if m.isLoadingToast() || m.spinner.Active() {
				toastLine = " " + m.theme.Cyan.Render(m.spinner.Frame()+" "+truncateVisual(m.toast.text, maxToast))
			} else {
				toastLine = " " + m.theme.Cyan.Render("· "+truncateVisual(m.toast.text, maxToast))
			}
		}
	}

	rawHints := m.footerHints()
	rawHelp := "[?]Help"
	rawPrefix := " " + rawHints
	gap := width - lipgloss.Width(rawPrefix) - lipgloss.Width(rawHelp) - 1
	var hintLine string
	if gap >= 2 {
		hintLine = renderHintLine(rawPrefix, width, m.theme) + strings.Repeat(" ", gap) + renderHintLine(rawHelp, width, m.theme)
	} else {
		hintLine = renderHintLine(rawPrefix+"  "+rawHelp, width, m.theme)
	}
	return toastLine + "\n" + hintLine
}
