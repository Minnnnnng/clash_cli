package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

func (m Model) renderHeader(width int) string {
	innerW := max(width-4, 38)
	narrow := width <= 80

	tabLine := m.renderTabBar(innerW, narrow)
	bannerLine := m.renderHeaderBannerLine(innerW)

	var content string
	if narrow || bannerLine == "" {
		content = padRightVisual(truncateVisual(tabLine, innerW), innerW)
	} else {
		content = padRightVisual(truncateVisual(tabLine, innerW), innerW) + "\n" +
			padRightVisual(truncateVisual(bannerLine, innerW), innerW)
	}
	return m.theme.HeaderBox.Width(width - 2).Render(content)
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

	dimTag := func(s string) string {
		return m.theme.Dim.Render(s)
	}

	if narrow {
		healthTag := " " + dimTag("[d]")
		healthMaxW := max(innerW-lipgloss.Width(healthTag), 16)
		items := []string{
			m.renderHealthSummary(healthMaxW) + healthTag,
			statusBadge + " " + dimTag("[m]"),
			sysStr + " " + dimTag("[p]"),
			tunStr + " " + dimTag("[t]"),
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
	healthTag := " " + dimTag("[d]")
	healthCol := m.renderHealthSummary(max(w0-lipgloss.Width(healthTag)-1, 8)) + healthTag

	statusCol := statusBadge + " " + dimTag("[m]")
	sysCol := sysStr + " " + dimTag("[p]")
	tunCol := tunStr + " " + dimTag("[t]")

	cols := [colCount]string{healthCol, statusCol, sysCol, tunCol}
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
	for i, it := range items {
		var label string
		if fullMode {
			label = fmt.Sprintf("%d %s %s", i+1, it.icon, it.name)
		} else {
			label = it.icon
			if i >= fullStart && i < fullEnd {
				label = it.icon + " " + it.name
			}
		}
		if it.tab == m.activeTab {
			if m.theme.NoColor {
				parts = append(parts, "["+label+"]")
			} else {
				parts = append(parts, m.theme.TabActive.Render(label))
			}
		} else {
			if m.theme.NoColor {
				parts = append(parts, " "+label+" ")
			} else {
				parts = append(parts, m.theme.TabInactive.Render(label))
			}
		}
	}

	return strings.Join(parts, " ")
}

func (m Model) renderFooter(width int) string {
	toastLine := " "
	if m.toast.text != "" {
		switch m.toast.kind {
		case toastSuccess:
			toastLine = " " + m.theme.Green.Render("✓ "+m.toast.text)
		case toastErr:
			toastLine = " " + m.theme.Red.Render("✗ "+m.toast.text)
		case toastWarn:
			toastLine = " " + m.theme.Yellow.Render("! "+m.toast.text)
		default:
			prefix := "⟳ "
			if m.spinner.Active() {
				prefix = m.spinner.Frame() + " "
			}
			toastLine = " " + m.theme.Cyan.Render(prefix+m.toast.text)
		}
	}

	hints := "[1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit"
	helpTag := "[?]Help"
	hintPrefix := " " + hints
	gap := width - lipgloss.Width(hintPrefix) - lipgloss.Width(helpTag) - 1
	var hintLine string
	if gap >= 2 {
		hintLine = m.theme.Dim.Render(hintPrefix + strings.Repeat(" ", gap) + helpTag)
	} else {
		hintLine = m.theme.Dim.Render(truncateVisual(hintPrefix+"  "+helpTag, width))
	}
	return truncateVisual(toastLine, width) + "\n" + hintLine
}
