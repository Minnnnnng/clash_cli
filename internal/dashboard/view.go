package dashboard

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"clashctl/internal/obs"
)

var (
	sparkBlocks = []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

	styleHeaderBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("62")).
			Padding(0, 1)

	styleCard = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1)

	styleTitle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	styleDim   = lipgloss.NewStyle().Foreground(lipgloss.Color("243"))
	styleGreen = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	styleYel   = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	styleRed   = lipgloss.NewStyle().Foreground(lipgloss.Color("196"))
	styleCyan  = lipgloss.NewStyle().Foreground(lipgloss.Color("45"))
	styleMag   = lipgloss.NewStyle().Foreground(lipgloss.Color("177"))
	styleBold  = lipgloss.NewStyle().Bold(true)
)

const (
	iconTraffic = "\uf437" // 
	iconConns   = "\uf469" // 
	iconTotals  = "\uf1c0" // 
	iconProc    = "\uf2db" // 
	iconLatency = "\uf0e7" // 
)

// View renders the complete Bubble Tea dashboard UI, adapting to narrow (<=80) vs wide terminals.
func (m Model) View() string {
	if m.quitting {
		return ""
	}

	w := m.width
	if w <= 0 {
		w = 96
	}
	narrow := w <= 80

	var b strings.Builder
	if narrow {
		outerW := max(w, 42)
		innerW := outerW - 2
		b.WriteString(m.renderHeader(outerW, true))
		b.WriteByte('\n')
		b.WriteString(m.renderTrafficCard(innerW, 0))
		b.WriteByte('\n')
		b.WriteString(m.renderConnsCard(innerW, 0))
		b.WriteByte('\n')
		b.WriteString(m.renderTotalsCard(innerW, 0))
		b.WriteByte('\n')
		b.WriteString(m.renderProcCard(innerW, 0))
		b.WriteByte('\n')
		b.WriteString(m.renderProbesCard(innerW, 0))
	} else {
		outerW := max(w, 78)
		b.WriteString(m.renderHeader(outerW, false))
		b.WriteByte('\n')

		const gap = 1
		topCardsW := outerW - gap
		leftOuter := topCardsW / 3
		rightOuter := topCardsW - leftOuter
		const topHeight = 12
		topRow := lipgloss.JoinHorizontal(
			lipgloss.Top,
			m.renderTrafficCard(leftOuter-2, topHeight),
			" ",
			m.renderConnsCard(rightOuter-2, topHeight),
		)
		b.WriteString(topRow)
		b.WriteByte('\n')

		botCardsW := outerW - 2*gap
		col1Outer := botCardsW / 3
		col2Outer := botCardsW / 3
		col3Outer := botCardsW - col1Outer - col2Outer
		const bottomHeight = 5
		botRow := lipgloss.JoinHorizontal(
			lipgloss.Top,
			m.renderTotalsCard(col1Outer-2, bottomHeight),
			" ",
			m.renderProcCard(col2Outer-2, bottomHeight),
			" ",
			m.renderProbesCard(col3Outer-2, bottomHeight),
		)
		b.WriteString(botRow)
	}

	b.WriteByte('\n')
	b.WriteString(styleDim.Render("  [r] 立即测速   [q / Esc] 退出"))
	return b.String()
}

func (m Model) renderHeader(totalW int, narrow bool) string {
	s := m.snap
	verInfo := styleBold.Render(fmt.Sprintf("clashctl %s · mihomo %s", s.ClashctlVersion, emptyDash(s.MihomoVersion)))

	statusText := styleRed.Render("○ Offline (Reconnecting...)")
	if s.CoreOnline {
		statusText = styleGreen.Render(fmt.Sprintf("● Online (%s)", emptyDash(s.Mode)))
	}

	sysProxy := styleDim.Render("SysProxy: ?")
	if s.SysProxyKnown {
		if s.SysProxyOn {
			sysProxy = styleGreen.Render("SysProxy: ON")
		} else {
			sysProxy = styleYel.Render("SysProxy: OFF")
		}
	}

	tunText := styleDim.Render("TUN: OFF")
	if s.TunEnabled {
		tunText = styleGreen.Render("TUN: ON")
	}

	portText := fmt.Sprintf("mixed:%d", s.MixedPort)

	ts := "--:--:--"
	if !s.LastUpdated.IsZero() {
		ts = s.LastUpdated.Format("15:04:05")
	}
	tsText := styleDim.Render(ts)

	boxW := max(totalW-2, 38)
	contentW := max(boxW-2, 36)

	var content string
	if narrow {
		line1 := justifyRow([]string{verInfo, tsText}, contentW)
		line2 := justifyRow([]string{statusText, sysProxy, tunText, portText}, contentW)
		content = line1 + "\n" + line2
	} else {
		items := []string{verInfo, statusText, sysProxy, tunText, portText, tsText}
		content = justifyRow(items, contentW)
	}

	return styleHeaderBox.Width(boxW).Render(content)
}

func justifyRow(items []string, width int) string {
	if len(items) == 0 {
		return ""
	}
	if len(items) == 1 {
		return items[0]
	}
	totalItemW := 0
	for _, it := range items {
		totalItemW += lipgloss.Width(it)
	}
	gaps := len(items) - 1
	remaining := width - totalItemW
	if remaining <= gaps {
		return strings.Join(items, " ")
	}
	baseGap := remaining / gaps
	extra := remaining % gaps

	var b strings.Builder
	for i, it := range items {
		b.WriteString(it)
		if i < gaps {
			spaces := baseGap
			if i < extra {
				spaces++
			}
			b.WriteString(strings.Repeat(" ", spaces))
		}
	}
	return b.String()
}

func (m Model) renderTrafficCard(innerW, fixedH int) string {
	s := m.snap
	var b strings.Builder
	b.WriteString(styleTitle.Render(iconTraffic + " 实时流量 (1s)"))
	b.WriteByte('\n')
	b.WriteByte('\n')

	contentW := max(innerW-2, 20)
	upPeak := peakValue(s.UpHistory)
	downPeak := peakValue(s.DownHistory)

	// Top: upload rate & peak
	upLine := formatRatePeakLine(styleMag.Render("上传 ▲"), s.UpRate, upPeak, contentW)
	b.WriteString(upLine)
	b.WriteByte('\n')

	// Middle: shared-seam chart (top = 4-row upward upload, bottom = 4-row downward download)
	upRows := renderUpwardAxisRows(s.UpHistory, contentW, 4)
	downRows := RenderDownwardBarChart(s.DownHistory, contentW, 4)
	for _, r := range upRows {
		b.WriteString(r)
		b.WriteByte('\n')
	}
	for _, r := range downRows {
		b.WriteString(styleCyan.Render(r))
		b.WriteByte('\n')
	}

	// Bottom: download rate & peak
	dnLine := formatRatePeakLine(styleCyan.Render("下载 ▼"), s.DownRate, downPeak, contentW)
	b.WriteString(dnLine)

	card := styleCard.Width(innerW)
	if fixedH > 0 {
		card = card.Height(fixedH)
	}
	return card.Render(b.String())
}

func (m Model) renderConnsCard(innerW, fixedH int) string {
	s := m.snap
	var b strings.Builder
	contentW := max(innerW-2, 36)

	titleLeft := styleTitle.Render(iconConns + " 活跃连接 Top 10")
	titleRight := styleDim.Render("活动连接: ") + styleBold.Render(fmt.Sprintf("%d", s.ActiveConns))
	titleGap := max(contentW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight), 1)
	b.WriteString(titleLeft + strings.Repeat(" ", titleGap) + titleRight)
	b.WriteByte('\n')

	// Always reserve 10 lines for Top 10 connections so card height stays constant.
	const rateW = 23 // "▲ " (2) + 9 + " " (1) + "▼ " (2) + 9
	headerLeft := styleDim.Render("目标 / 节点")
	headerRight := styleDim.Render(fmt.Sprintf("%-11s %-11s", "▲ 上传速率", "▼ 下载速率"))
	headerGap := max(contentW-lipgloss.Width(headerLeft)-lipgloss.Width(headerRight), 1)
	b.WriteString(headerLeft + strings.Repeat(" ", headerGap) + headerRight)
	b.WriteByte('\n')

	availDestAndChain := max(contentW-rateW-1-3-1, 14)
	destColW := max(availDestAndChain*55/100, 12)
	if destColW > availDestAndChain-8 && availDestAndChain > 14 {
		destColW = availDestAndChain - 8
	}
	chainMaxW := max(availDestAndChain-destColW, 6)

	const maxConnRows = 10
	for i := 0; i < maxConnRows; i++ {
		if i < len(s.TopConns) {
			c := s.TopConns[i]
			idxCol := fmt.Sprintf("%2d. ", i+1)
			destCol := padRightVisual(truncateVisual(c.Dest, destColW), destColW)
			chainCol := truncateVisual("["+c.Chain+"]", chainMaxW)
			leftPart := idxCol + destCol + " " + chainCol

			upStr := styleMag.Render(fmt.Sprintf("▲ %-9s", obs.FormatRate(c.UpRate)))
			dnStr := styleCyan.Render(fmt.Sprintf("▼ %-9s", obs.FormatRate(c.DownRate)))
			rateBlock := upStr + " " + dnStr

			gap := max(contentW-lipgloss.Width(leftPart)-lipgloss.Width(rateBlock), 1)
			b.WriteString(leftPart + strings.Repeat(" ", gap) + rateBlock)
		} else if i == 0 && len(s.TopConns) == 0 {
			if s.CoreOnline {
				b.WriteString(styleDim.Render("当前无活跃连接"))
			} else {
				b.WriteString(styleDim.Render("核心离线，等待重连..."))
			}
		}
		if i < maxConnRows-1 {
			b.WriteByte('\n')
		}
	}

	card := styleCard.Width(innerW)
	if fixedH > 0 {
		card = card.Height(fixedH)
	}
	return card.Render(b.String())
}

func (m Model) renderTotalsCard(innerW, fixedH int) string {
	s := m.snap
	contentW := max(innerW-2, 22)
	var b strings.Builder
	b.WriteString(styleTitle.Render(iconTotals + " 流量总计"))
	b.WriteByte('\n')
	b.WriteByte('\n')

	const labelW = 4 // "上传" / "下载"
	const valW = 9   // right-aligned formatted bytes
	dotsW := max(contentW-labelW-1-1-valW, 6)
	maxTotal := max(s.UploadTotal, s.DownloadTotal)

	upDots := RenderTotalDotBar(s.UploadTotal, maxTotal, dotsW, styleMag)
	dnDots := RenderTotalDotBar(s.DownloadTotal, maxTotal, dotsW, styleCyan)

	upVal := styleMag.Render(fmt.Sprintf("%*s", valW, obs.FormatBytes(s.UploadTotal)))
	dnVal := styleCyan.Render(fmt.Sprintf("%*s", valW, obs.FormatBytes(s.DownloadTotal)))

	b.WriteString(fmt.Sprintf("%s %s %s\n", styleMag.Render("上传"), upDots, upVal))
	b.WriteString(fmt.Sprintf("%s %s %s", styleCyan.Render("下载"), dnDots, dnVal))

	card := styleCard.Width(innerW)
	if fixedH > 0 {
		card = card.Height(fixedH)
	}
	return card.Render(b.String())
}

// RenderTotalDotBar renders a fixed-width dot bar using '●' for value and '○' for remaining padding.
func RenderTotalDotBar(val, maxVal int64, width int, color lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if maxVal <= 0 || val <= 0 {
		return styleDim.Render(strings.Repeat("○", width))
	}
	filled := int(float64(val) / float64(maxVal) * float64(width))
	if filled < 1 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	empty := width - filled
	return color.Render(strings.Repeat("●", filled)) + styleDim.Render(strings.Repeat("○", empty))
}

func (m Model) renderProcCard(innerW, fixedH int) string {
	s := m.snap
	var b strings.Builder
	b.WriteString(styleTitle.Render(iconProc + " 进程资源占用"))
	b.WriteByte('\n')
	b.WriteString(formatProcLine(s.MihomoProc))
	b.WriteByte('\n')
	b.WriteString(formatProcLine(s.ClashctlProc))
	card := styleCard.Width(innerW)
	if fixedH > 0 {
		card = card.Height(fixedH)
	}
	return card.Render(b.String())
}

func formatRatePeakLine(label string, rate, peak int64, contentW int) string {
	left := fmt.Sprintf("%s %s", label, obs.FormatRate(rate))
	right := styleDim.Render("峰值 " + obs.FormatRate(peak))
	gap := contentW - lipgloss.Width(left) - lipgloss.Width(right)
	if gap >= 1 {
		return left + strings.Repeat(" ", gap) + right
	}
	rightCompact := styleDim.Render("峰 " + obs.FormatRate(peak))
	gap = contentW - lipgloss.Width(left) - lipgloss.Width(rightCompact)
	if gap >= 1 {
		return left + strings.Repeat(" ", gap) + rightCompact
	}
	return left + " " + rightCompact
}

func formatProcLine(p ProcStats) string {
	if !p.Running {
		return fmt.Sprintf("%s\n  %s", styleBold.Render(p.Name), styleDim.Render("未运行"))
	}
	return fmt.Sprintf("%s %s\n  CPU %5.1f%%  MEM %s",
		styleBold.Render(p.Name),
		styleDim.Render(fmt.Sprintf("(PID %d)", p.PID)),
		p.CPUPercent,
		obs.FormatBytes(p.MemoryBytes),
	)
}

func (m Model) renderProbesCard(innerW, fixedH int) string {
	s := m.snap
	var b strings.Builder

	ageText := "测速中..."
	if !s.LastProbeAt.IsZero() && !s.Probing {
		ageText = fmt.Sprintf("%ds前", int(time.Since(s.LastProbeAt).Seconds()))
	} else if s.Probing && !s.LastProbeAt.IsZero() {
		ageText = "刷新中..."
	}
	b.WriteString(styleTitle.Render(fmt.Sprintf("%s 站点延迟 (%s)", iconLatency, ageText)))
	b.WriteByte('\n')

	contentW := max(innerW-2, 20)
	barW := max(contentW-15, 8)
	for i, p := range s.Probes {
		bar, label := RenderLatencyBar(p, barW)
		b.WriteString(fmt.Sprintf("%-7s %s %s", p.Name, bar, label))
		if i < len(s.Probes)-1 {
			b.WriteByte('\n')
		}
	}
	card := styleCard.Width(innerW)
	if fixedH > 0 {
		card = card.Height(fixedH)
	}
	return card.Render(b.String())
}

// RenderBarChart renders a multi-row vertical block-character bar chart (top row first).
func RenderBarChart(samples []int64, width, height int) []string {
	if height <= 0 {
		height = 1
	}
	if width <= 0 {
		return make([]string, height)
	}

	vals := make([]int64, width)
	if len(samples) > 0 {
		start := 0
		if len(samples) > width {
			start = len(samples) - width
		}
		view := samples[start:]
		offset := width - len(view)
		copy(vals[offset:], view)
	}

	peak := peakValue(vals)
	rows := make([]string, height)
	levels := len(sparkBlocks)

	for r := 0; r < height; r++ {
		band := height - 1 - r
		var line strings.Builder
		for _, v := range vals {
			if peak <= 0 || v <= 0 {
				if band == 0 {
					line.WriteRune(sparkBlocks[0])
				} else {
					line.WriteByte(' ')
				}
				continue
			}
			scaled := float64(v) / float64(peak) * float64(height)
			cell := scaled - float64(band)
			switch {
			case cell >= 1.0:
				line.WriteRune(sparkBlocks[levels-1])
			case cell <= 0:
				if band == 0 {
					line.WriteRune(sparkBlocks[0])
				} else {
					line.WriteByte(' ')
				}
			default:
				idx := int(cell * float64(levels-1))
				if idx < 0 {
					idx = 0
				} else if idx >= levels {
					idx = levels - 1
				}
				line.WriteRune(sparkBlocks[idx])
			}
		}
		rows[r] = line.String()
	}
	return rows
}

// renderUpwardAxisRows renders upward upload bars where zero-value baseline cells
// are drawn as a dim bottom-aligned axis ('▁') so the downward chart below touches it seamlessly.
func renderUpwardAxisRows(samples []int64, width, height int) []string {
	plain := RenderBarChart(samples, width, height)
	rows := make([]string, len(plain))
	for r, line := range plain {
		isBaselineRow := r == len(plain)-1
		if !isBaselineRow {
			rows[r] = styleMag.Render(line)
			continue
		}
		var b strings.Builder
		for _, ch := range line {
			if ch == sparkBlocks[0] {
				b.WriteString(styleDim.Render(string(ch)))
			} else {
				b.WriteString(styleMag.Render(string(ch)))
			}
		}
		rows[r] = b.String()
	}
	return rows
}

// RenderDownwardBarChart renders a multi-row bar chart growing downward from a top axis.
func RenderDownwardBarChart(samples []int64, width, height int) []string {
	if height <= 0 {
		height = 1
	}
	if width <= 0 {
		return make([]string, height)
	}

	vals := make([]int64, width)
	if len(samples) > 0 {
		start := 0
		if len(samples) > width {
			start = len(samples) - width
		}
		view := samples[start:]
		offset := width - len(view)
		copy(vals[offset:], view)
	}

	peak := peakValue(vals)
	rows := make([]string, height)

	for band := 0; band < height; band++ {
		var line strings.Builder
		for _, v := range vals {
			if peak <= 0 || v <= 0 {
				line.WriteByte(' ')
				continue
			}
			scaled := float64(v) / float64(peak) * float64(height)
			cell := scaled - float64(band)
			switch {
			case cell >= 0.75:
				line.WriteRune('█')
			case cell >= 0.25:
				line.WriteRune('▀')
			case cell > 0:
				line.WriteRune('▔')
			default:
				line.WriteByte(' ')
			}
		}
		rows[band] = line.String()
	}
	return rows
}

// RenderSparkline renders a single-row vertical block-character trend chart for recent samples.
func RenderSparkline(samples []int64, width int) string {
	rows := RenderBarChart(samples, width, 1)
	if len(rows) == 0 {
		return ""
	}
	return rows[0]
}

// RenderLatencyBar renders a horizontal bar and colored latency text for one probe result.
func RenderLatencyBar(p ProbeResult, barWidth int) (bar string, label string) {
	if barWidth <= 0 {
		barWidth = 10
	}
	if p.LatencyMs == 0 && !p.OK && p.Err == "" {
		return styleDim.Render(strings.Repeat("░", barWidth)), styleDim.Render("  ...")
	}
	if !p.OK {
		return styleRed.Render(strings.Repeat("░", barWidth)), styleRed.Render(" FAIL")
	}

	const maxLatencyMs = 400
	filled := int(float64(p.LatencyMs) / float64(maxLatencyMs) * float64(barWidth))
	if filled < 1 {
		filled = 1
	}
	if filled > barWidth {
		filled = barWidth
	}
	rawBar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)
	text := fmt.Sprintf("%4dms", p.LatencyMs)

	switch {
	case p.LatencyMs < 100:
		return styleGreen.Render(rawBar), styleGreen.Render(text)
	case p.LatencyMs <= 250:
		return styleYel.Render(rawBar), styleYel.Render(text)
	default:
		return styleRed.Render(rawBar), styleRed.Render(text)
	}
}

func peakValue(vals []int64) int64 {
	var peak int64
	for _, v := range vals {
		if v > peak {
			peak = v
		}
	}
	return peak
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func truncateVisual(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxW {
		return s
	}
	if maxW <= 1 {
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
