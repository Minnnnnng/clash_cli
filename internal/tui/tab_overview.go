package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/dashboard"
	"clashctl/internal/doctor"
	"clashctl/internal/obs"
)

type overviewState struct {
	inDoctor      bool
	doctorCursor  int
	doctorResults []doctor.CheckResult
	doctorRunning bool
	doctorLoading bool
	doctorManual  bool
	doctorRunID   int
	doctorLastRun time.Time
	probeManual   bool
}

func (m Model) handleOverviewKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.overview.inDoctor {
		switch msg.String() {
		case "h", "left", "esc":
			m.overview.inDoctor = false
			return m, nil
		case "j", "down":
			if m.overview.doctorCursor < len(m.overview.doctorResults)-1 {
				m.overview.doctorCursor++
			}
			return m, nil
		case "k", "up":
			if m.overview.doctorCursor > 0 {
				m.overview.doctorCursor--
			}
			return m, nil
		case "g":
			m.overview.doctorCursor = 0
			return m, nil
		case "G":
			if len(m.overview.doctorResults) > 0 {
				m.overview.doctorCursor = len(m.overview.doctorResults) - 1
			}
			return m, nil
		case "r":
			if m.overview.doctorLoading {
				if !m.overview.doctorManual {
					m.overview.doctorManual = true
					m.setToast("Running 12-point health check...", toastInfo)
				}
				return m, nil
			}
			m.overview.doctorRunID++
			m.overview.doctorRunning = true
			m.overview.doctorLoading = true
			m.overview.doctorManual = true
			m.setToast("Running 12-point health check...", toastInfo)
			return m, tea.Batch(m.runDoctorCmdWith(m.overview.doctorRunID, true), m.syncSpinner())
		case "f":
			if m.overview.doctorLoading {
				return m, nil
			}
			m.overview.doctorRunID++
			m.overview.doctorRunning = true
			m.overview.doctorLoading = true
			m.setToast("Applying safe deterministic fixes...", toastInfo)
			return m, tea.Batch(m.runDoctorFixCmd(m.overview.doctorRunID), m.syncSpinner())
		case "F":
			m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
			return m, m.flushDNSCmd()
		}
		return m, nil
	}

	switch msg.String() {
	case "d":
		return m.enterDoctor()
	case "p":
		return m, m.toggleSysProxyCmd()
	case "m":
		return m, m.cycleModeCmd()
	case "t":
		return m, m.toggleTunCmd()
	case "F":
		m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
		return m, m.flushDNSCmd()
	case "r":
		if !m.snap.Probing {
			m.snap.Probing = true
			m.overview.probeManual = true
			m.setToast("Probing 4 sites...", toastInfo)
			return m, tea.Batch(m.runProbesCmdWith(true), m.syncSpinner())
		}
		return m, nil
	case " ":
		m.openOverviewActionMenu()
		return m, nil
	case "S":
		if !m.snap.CoreOnline {
			m.setToast("Starting mihomo core...", toastInfo)
			return m, m.startCoreCmd()
		}
	}
	return m, nil
}

func (m *Model) openOverviewActionMenu() {
	if !m.snap.CoreOnline {
		m.openActionMenu(joinIcon(m.icons.Overview, "Overview Actions (Offline)"), "overview", "", []actionMenuItem{
			{ID: "start_core", Label: "Start mihomo Core", Key: "S"},
			{ID: "doctor", Label: "Open Doctor (12 Checks)", Key: "d"},
			{ID: "toggle_proxy", Label: "Toggle System Proxy", Key: "p"},
		})
		return
	}
	proxyLabel := "Toggle System Proxy"
	if m.snap.SysProxyKnown {
		if m.snap.SysProxyOn {
			proxyLabel = "Turn System Proxy Off"
		} else {
			proxyLabel = "Turn System Proxy On"
		}
	}
	tunLabel := "Enable TUN Mode"
	if m.snap.TunEnabled {
		tunLabel = "Disable TUN Mode"
	}
	m.openActionMenu(joinIcon(m.icons.Overview, "Overview Actions"), "overview", "", []actionMenuItem{
		{ID: "doctor", Label: "Open Doctor (12 Checks)", Key: "d"},
		{ID: "cycle_mode", Label: "Cycle Routing Mode", Key: "m"},
		{ID: "toggle_proxy", Label: proxyLabel, Key: "p"},
		{ID: "toggle_tun", Label: tunLabel, Key: "t"},
		{ID: "probe", Label: "Run Site Latency Probes", Key: "r", Disabled: m.snap.Probing},
		{ID: "flush_dns", Label: "Flush FakeIP & DNS Cache", Key: "F"},
	})
}

func (m Model) renderOverview(width, height int) string {
	if m.overview.inDoctor {
		return m.renderDoctorSubpage(width, height)
	}
	if !m.snap.CoreOnline {
		return m.renderOverviewOffline(width, height)
	}
	if width <= 80 {
		return m.renderOverviewNarrow(width, height)
	}
	return m.renderOverviewWide(width, height)
}

func (m Model) renderDoctorSubpage(width, height int) string {
	results := m.overview.doctorResults
	okCount, warnCount, failCount := 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case doctor.OK:
			okCount++
		case doctor.Warn:
			warnCount++
		case doctor.Fail:
			failCount++
		}
	}

	var title string
	if m.overview.doctorLoading {
		title = fmt.Sprintf("%s Overview > Doctor 12 Checks (%s Checking...)    [f]Fix [F]FlushDNS [r]Rerun [←/Esc]Back",
			m.icons.Doctor, m.spinner.Frame())
	} else {
		updatedHint := ""
		if !m.overview.doctorLastRun.IsZero() {
			updatedHint = "  Updated " + m.overview.doctorLastRun.Format("15:04:05")
		}
		title = fmt.Sprintf("%s Overview > Doctor 12 Checks (%d OK, %d Warn, %d Fail%s)    [f]Fix [F]FlushDNS [r]Rerun [←/Esc]Back",
			m.icons.Doctor, okCount, warnCount, failCount, updatedHint)
	}

	innerW := max(width-4, 20)
	listH := max(height-6, 4)
	var lines []string
	if len(results) == 0 {
		if m.overview.doctorLoading {
			lines = append(lines, "  "+m.spinner.ViewText("Collecting 12 health checks...", m.theme.Cyan))
		} else {
			lines = append(lines, m.theme.Dim.Render("  No diagnostic results yet; press r to run"))
		}
	} else {
		start, end := scrollWindow(m.overview.doctorCursor, len(results), listH)
		for i := start; i < end; i++ {
			r := results[i]
			mark := "  "
			if i == m.overview.doctorCursor {
				mark = "▸ "
			}
			var badge string
			if m.overview.doctorLoading {
				badge = m.spinner.ViewBadge(6, m.theme.Cyan)
			} else {
				switch r.Status {
				case doctor.OK:
					badge = m.theme.Green.Render("[OK]  ")
				case doctor.Warn:
					badge = m.theme.Yellow.Render("[WARN]")
				default:
					badge = m.theme.Red.Render("[FAIL]")
				}
			}
			row := fmt.Sprintf("%s%2d. %s %-18s %s", mark, i+1, badge, truncateVisual(r.Name, 18), r.Detail)
			lines = append(lines, row)
		}
		for len(lines) < listH {
			lines = append(lines, "")
		}
		cur := results[clamp(m.overview.doctorCursor, 0, len(results)-1)]
		lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
		if m.overview.doctorLoading {
			lines = append(lines, m.spinner.ViewText("Re-running health checks, please wait...", m.theme.Cyan))
		} else if cur.FixHint != "" {
			lines = append(lines, m.theme.Yellow.Render("Fix: "+cur.FixHint))
		} else {
			lines = append(lines, m.theme.Green.Render("OK: "+cur.Detail))
		}
	}

	return renderPane(title, lines, width, height, true, m.theme)
}

func (m Model) renderOverviewOffline(width, height int) string {
	sock := m.deps.Paths.SocketPath
	if m.deps.Config != nil && strings.TrimSpace(m.deps.Config.API.Socket) != "" {
		sock = m.deps.Config.API.Socket
	}
	lines := []string{
		"",
		fmt.Sprintf("  mihomo Unix Socket unreachable: %s", sock),
		"",
		m.theme.Bold.Render("  Available actions:"),
		"    [S] Start mihomo core now (core.Manager.Start)",
		fmt.Sprintf("    [d] %s Open Doctor for 12 health checks & fix hints", m.icons.Doctor),
		fmt.Sprintf("    [3] Switch to %s Profiles to check or restore backup", m.icons.Profiles),
		fmt.Sprintf("    [5] Switch to %s Settings to check binary / port / launchd", m.icons.Settings),
		"",
		m.theme.Dim.Render("  Polling core status every second; data refresh resumes automatically."),
	}
	return renderPane("! Core Offline", lines, width, max(height, 8), true, m.theme)
}

func (m Model) renderOverviewStatusCard(width int) string {
	innerW := max(width-4, 24)
	statusLines := m.renderStatusLines(innerW, width <= 80)
	return renderPane("", statusLines, width, len(statusLines)+2, false, m.theme)
}

func (m Model) renderTotalsCard(width, height int, leadingBlank bool) string {
	innerW := max(width-4, 20)
	const totalLabelW = 8 // "Upload" / "Download" (max 8 cols)
	const totalValW = 9   // right-aligned formatted bytes
	dotsW := max(innerW-totalLabelW-1-1-totalValW, 4)
	maxTotal := max(m.snap.UploadTotal, m.snap.DownloadTotal)
	upDots := renderTotalDotBar(m.snap.UploadTotal, maxTotal, dotsW, m.theme.Magenta, m.theme.Dim)
	dnDots := renderTotalDotBar(m.snap.DownloadTotal, maxTotal, dotsW, m.theme.Cyan, m.theme.Dim)
	upVal := m.theme.Magenta.Render(fmt.Sprintf("%*s", totalValW, obs.FormatBytes(m.snap.UploadTotal)))
	dnVal := m.theme.Cyan.Render(fmt.Sprintf("%*s", totalValW, obs.FormatBytes(m.snap.DownloadTotal)))
	var lines []string
	if leadingBlank {
		lines = append(lines, "")
	}
	lines = append(lines,
		fmt.Sprintf("%s %s %s", m.theme.Magenta.Render(padRightVisual("Upload", totalLabelW)), upDots, upVal),
		fmt.Sprintf("%s %s %s", m.theme.Cyan.Render(padRightVisual("Download", totalLabelW)), dnDots, dnVal),
	)
	return renderPane(m.icons.Totals+" Totals", lines, width, height, false, m.theme)
}

func (m Model) renderProbeTitle(innerW int) string {
	probeLeft := m.icons.Latency + " Site Latency (10s)"
	if !m.snap.LastProbeAt.IsZero() && !m.snap.Probing {
		age := int(time.Since(m.snap.LastProbeAt).Seconds())
		if age < 0 {
			age = 0
		}
		probeLeft = fmt.Sprintf("%s Site Latency (%ds ago)", m.icons.Latency, age)
	} else if m.snap.Probing {
		probeLeft = fmt.Sprintf("%s Site Latency (%s Probing)", m.icons.Latency, m.spinner.Frame())
	}
	probeHint := m.theme.Dim.Render("[r]")
	probeGap := innerW - lipgloss.Width(probeLeft) - lipgloss.Width(probeHint)
	if probeGap < 1 {
		probeLeft = truncateVisual(probeLeft, max(innerW-lipgloss.Width(probeHint)-1, 8))
		probeGap = max(innerW-lipgloss.Width(probeLeft)-lipgloss.Width(probeHint), 1)
	}
	return probeLeft + strings.Repeat(" ", probeGap) + probeHint
}

func (m Model) renderProbeCard(width, height int, twoCol bool) string {
	innerW := max(width-4, 20)
	probeTitle := m.renderProbeTitle(innerW)
	var probeLines []string
	if twoCol && innerW >= 44 {
		halfW := (innerW - 2) / 2
		barW := max(halfW-15, 4)
		for i := 0; i < len(m.snap.Probes); i += 2 {
			bar1, label1 := renderLatencyBar(m.snap.Probes[i], barW, m.theme)
			cell1 := padRightVisual(fmt.Sprintf("%-7s %s %s", truncateVisual(m.snap.Probes[i].Name, 7), bar1, label1), halfW)
			cell2 := ""
			if i+1 < len(m.snap.Probes) {
				bar2, label2 := renderLatencyBar(m.snap.Probes[i+1], barW, m.theme)
				cell2 = fmt.Sprintf("%-7s %s %s", truncateVisual(m.snap.Probes[i+1].Name, 7), bar2, label2)
			}
			probeLines = append(probeLines, cell1+"  "+cell2)
		}
	} else {
		barW := max(width-20, 6)
		for _, p := range m.snap.Probes {
			bar, label := renderLatencyBar(p, barW, m.theme)
			probeLines = append(probeLines, fmt.Sprintf("%-7s %s %s", truncateVisual(p.Name, 7), bar, label))
		}
	}
	if height <= 0 {
		height = len(probeLines) + 4
	}
	return renderPane(probeTitle, probeLines, width, height, false, m.theme)
}

func (m Model) renderOverviewWide(width, height int) string {
	const row1H = 8
	const trafficChartH = 3
	const row2H = 4 + 1 + trafficChartH // 4 chrome lines + 1 header line + 3 chart rows = 8
	row3H := max(height-row1H-row2H, 6)

	// Row 1: 3 summary cards (Totals | Process Stats | Site Probes), each 1/3 width.
	c1W := width / 3
	c2W := width / 3
	c3W := width - c1W - c2W

	card1 := m.renderTotalsCard(c1W, row1H, true)

	c2InnerW := max(c2W-4, 20)
	procLines := []string{
		formatProcTitle("mihomo", m.snap.MihomoProc),
		formatProcMetrics(m.snap.MihomoProc, c2InnerW, m.theme),
		formatProcTitle("clashctl", m.snap.ClashctlProc),
		formatProcMetrics(m.snap.ClashctlProc, c2InnerW, m.theme),
	}
	card2 := renderPane(m.icons.Proc+" Processes", procLines, c2W, row1H, false, m.theme)

	card3 := m.renderProbeCard(c3W, row1H, false)

	row1 := lipgloss.JoinHorizontal(lipgloss.Top, card1, card2, card3)

	// Row 2: Real-time traffic rates with 3-row upload/download bar charts.
	innerW := max(width-4, 40)
	chartW := max((innerW-4)/2, 16)
	upPeak := peakSlice(m.snap.UpHistory)
	downPeak := peakSlice(m.snap.DownHistory)

	upHdr := fmt.Sprintf("%s  (Peak %s)",
		m.theme.Magenta.Render("▲ Up "+obs.FormatRate(m.snap.UpRate)),
		obs.FormatRate(upPeak))
	downHdr := fmt.Sprintf("%s  (Peak %s)",
		m.theme.Cyan.Render("▼ Down "+obs.FormatRate(m.snap.DownRate)),
		obs.FormatRate(downPeak))

	upRows := dashboard.RenderBarChart(m.snap.UpHistory, chartW, trafficChartH)
	downRows := dashboard.RenderBarChart(m.snap.DownHistory, chartW, trafficChartH)

	trafficLines := make([]string, 0, 1+trafficChartH)
	trafficLines = append(trafficLines, padRightVisual(upHdr, chartW+2)+"  "+downHdr)
	for r := 0; r < trafficChartH; r++ {
		trafficLines = append(trafficLines,
			padRightVisual(m.theme.Magenta.Render(upRows[r]), chartW+2)+"  "+m.theme.Cyan.Render(downRows[r]))
	}
	row2 := renderPane(m.icons.Traffic+" Traffic Rate (1s)", trafficLines, width, row2H, false, m.theme)

	// Row 3: Active connections filling remaining height, 3 equal 1/3-width columns (Endpoint | Node | Rate).
	maxConnRows := max(row3H-5, 1) // 4 pane chrome lines + 1 column header line
	usableW := max(innerW-4, 30)  // two 2-space column separators
	col1W := usableW / 3
	col2W := usableW / 3
	col3W := usableW - col1W - col2W
	rateUpW := max((col3W-2)/2, 8)
	rateDnW := max(col3W-rateUpW-2, 8)

	connHdr := padRightVisual(m.theme.Bold.Render("Endpoint"), col1W) + "  " +
		padRightVisual(m.theme.Bold.Render("Node"), col2W) + "  " +
		padRightVisual(m.theme.Magenta.Render(truncateVisual("▲ Up Rate", rateUpW)), rateUpW) + "  " +
		m.theme.Cyan.Render(truncateVisual("▼ Down Rate", rateDnW))

	connLines := make([]string, 0, 1+maxConnRows)
	connLines = append(connLines, connHdr)
	if len(m.snap.TopConns) == 0 {
		connLines = append(connLines, m.theme.Dim.Render("  (No active connections)"))
	} else {
		for i := 0; i < len(m.snap.TopConns) && i < maxConnRows; i++ {
			c := m.snap.TopConns[i]
			idxPrefix := fmt.Sprintf("%2d. ", i+1)
			destCol := padRightVisual(truncateVisual(idxPrefix+c.Dest, col1W), col1W)
			nodeCol := padRightVisual(m.theme.Dim.Render(truncateVisual("["+c.Chain+"]", col2W)), col2W)
			upVal := padRightVisual(m.theme.Magenta.Render("▲ "+truncateVisual(obs.FormatRate(c.UpRate), max(rateUpW-2, 4))), rateUpW)
			dnVal := padRightVisual(m.theme.Cyan.Render("▼ "+truncateVisual(obs.FormatRate(c.DownRate), max(rateDnW-2, 4))), rateDnW)
			connLines = append(connLines, destCol+"  "+nodeCol+"  "+upVal+"  "+dnVal)
		}
	}

	connTitle := fmt.Sprintf("%s Connections (%d · by rate)", m.icons.Conns, m.snap.ActiveConns)
	if len(m.snap.TopConns) > maxConnRows {
		connTitle = fmt.Sprintf("%s Connections (%d/%d · by rate)", m.icons.Conns, maxConnRows, m.snap.ActiveConns)
	}
	row3 := renderPane(connTitle, connLines, width, row3H, false, m.theme)

	return row1 + "\n" + row2 + "\n" + row3
}

func (m Model) renderOverviewNarrow(width, height int) string {
	innerW := max(width-4, 24)

	// Card 1: Totals.
	totalsCard := m.renderTotalsCard(width, 6, false)

	// Card 2: Processes (compact 1-line-per-process when wide enough).
	var procLines []string
	if innerW >= 48 {
		const procTitleW = 21
		metricsW := max(innerW-procTitleW-1, 18)
		procLines = []string{
			padRightVisual(truncateVisual(formatProcTitle("mihomo", m.snap.MihomoProc), procTitleW), procTitleW) + " " +
				formatProcMetrics(m.snap.MihomoProc, metricsW, m.theme),
			padRightVisual(truncateVisual(formatProcTitle("clashctl", m.snap.ClashctlProc), procTitleW), procTitleW) + " " +
				formatProcMetrics(m.snap.ClashctlProc, metricsW, m.theme),
		}
	} else {
		procLines = []string{
			formatProcTitle("mihomo", m.snap.MihomoProc),
			formatProcMetrics(m.snap.MihomoProc, innerW, m.theme),
			formatProcTitle("clashctl", m.snap.ClashctlProc),
			formatProcMetrics(m.snap.ClashctlProc, innerW, m.theme),
		}
	}
	procCard := renderPane(m.icons.Proc+" Processes", procLines, width, len(procLines)+4, false, m.theme)

	// Card 3: Site Latency.
	probeCard := m.renderProbeCard(width, 0, true)

	// Card 4: Traffic Rate (1s) with explicit Up/Down labels.
	const rateLabelW = 19 // "▲ Up   1023.4 KB/s"
	sparkW := max(innerW-rateLabelW-1, 8)
	chartH := 1
	if height >= 42 {
		chartH = 2
	}
	upRows := dashboard.RenderBarChart(m.snap.UpHistory, sparkW, chartH)
	downRows := dashboard.RenderBarChart(m.snap.DownHistory, sparkW, chartH)
	var trafficLines []string
	for r := 0; r < chartH; r++ {
		prefix := strings.Repeat(" ", rateLabelW)
		if r == 0 {
			prefix = m.theme.Magenta.Render(padRightVisual("▲ Up   "+obs.FormatRate(m.snap.UpRate), rateLabelW))
		}
		trafficLines = append(trafficLines, prefix+" "+m.theme.Magenta.Render(upRows[r]))
	}
	for r := 0; r < chartH; r++ {
		prefix := strings.Repeat(" ", rateLabelW)
		if r == 0 {
			prefix = m.theme.Cyan.Render(padRightVisual("▼ Down "+obs.FormatRate(m.snap.DownRate), rateLabelW))
		}
		trafficLines = append(trafficLines, prefix+" "+m.theme.Cyan.Render(downRows[r]))
	}
	trafficCard := renderPane(m.icons.Traffic+" Traffic Rate (1s)", trafficLines, width, len(trafficLines)+4, false, m.theme)

	// Card 5: Connections (2 lines per item: Line 1 Endpoint + Up rate, Line 2 Node + Down rate).
	usedH := lipgloss.Height(totalsCard) +
		lipgloss.Height(procCard) + lipgloss.Height(probeCard) + lipgloss.Height(trafficCard)
	connH := max(height-usedH, 6)
	maxConnItems := max((connH-4)/2, 1)

	var connLines []string
	if len(m.snap.TopConns) == 0 {
		connLines = append(connLines, m.theme.Dim.Render("  (No active connections)"))
	} else {
		for i := 0; i < len(m.snap.TopConns) && i < maxConnItems; i++ {
			c := m.snap.TopConns[i]
			l1, l2 := renderNarrowConnLines(fmt.Sprintf("%2d. ", i+1), c.Dest, c.Chain, c.UpRate, c.DownRate, innerW, m.theme)
			connLines = append(connLines, l1, l2)
		}
	}
	connTitle := fmt.Sprintf("%s Connections (%d)", m.icons.Conns, m.snap.ActiveConns)
	if len(m.snap.TopConns) > maxConnItems && maxConnItems > 0 {
		connTitle = fmt.Sprintf("%s Connections (%d/%d)", m.icons.Conns, maxConnItems, m.snap.ActiveConns)
	}
	connCard := renderPane(connTitle, connLines, width, connH, false, m.theme)

	return totalsCard + "\n" + procCard + "\n" + probeCard + "\n" + trafficCard + "\n" + connCard
}

// renderNarrowConnLines formats a single connection into 2 lines for narrow screens:
// Line 1: Endpoint + ▲ Up rate (Magenta)
// Line 2: [Node] (Dim) + ▼ Down rate (Cyan)
func renderNarrowConnLines(prefix, dest, chain string, upRate, downRate int64, innerW int, theme Theme) (string, string) {
	upStr := "▲ " + obs.FormatRate(upRate)
	dnStr := "▼ " + obs.FormatRate(downRate)
	rateW := max(lipgloss.Width(upStr), lipgloss.Width(dnStr))
	if rateW < 10 {
		rateW = 10
	}
	leftW := max(innerW-rateW-2, 12)

	indent := strings.Repeat(" ", lipgloss.Width(prefix))
	nodeText := "[" + chain + "]"
	nodeMaxW := max(leftW-lipgloss.Width(indent), 6)

	left1 := padRightVisual(truncateVisual(prefix+dest, leftW), leftW)
	right1 := padRightVisual(theme.Magenta.Render(truncateVisual(upStr, rateW)), rateW)

	left2 := padRightVisual(indent+theme.Dim.Render(truncateVisual(nodeText, nodeMaxW)), leftW)
	right2 := padRightVisual(theme.Cyan.Render(truncateVisual(dnStr, rateW)), rateW)

	return left1 + "  " + right1, left2 + "  " + right2
}

func (m Model) enterDoctor() (Model, tea.Cmd) {
	m.overview.inDoctor = true
	m.overview.doctorCursor = 0
	if !m.overview.doctorLoading {
		m.overview.doctorRunID++
		m.overview.doctorRunning = true
		m.overview.doctorLoading = true
		m.overview.doctorManual = false
		return m, tea.Batch(m.runDoctorCmdWith(m.overview.doctorRunID, false), m.syncSpinner())
	}
	return m, nil
}

func formatProcTitle(name string, p dashboard.ProcStats) string {
	if !p.Running || p.PID <= 0 {
		return fmt.Sprintf("%s (offline)", name)
	}
	return fmt.Sprintf("%s (PID %d)", name, p.PID)
}

func formatProcMetrics(p dashboard.ProcStats, width int, theme Theme) string {
	halfW := max(width/2, 10)
	rightW := max(width-halfW, 10)
	cpuLabel := theme.Cyan.Render("CPU")
	memLabel := theme.Magenta.Render("MEM")

	if !p.Running || p.PID <= 0 {
		left := padRightVisual("  "+cpuLabel+" "+theme.Dim.Render("-"), halfW)
		right := padRightVisual(memLabel+" "+theme.Dim.Render("-"), rightW)
		return left + right
	}

	cpuStyle := theme.Normal
	switch {
	case p.CPUPercent >= 60.0:
		cpuStyle = theme.Red
	case p.CPUPercent >= 20.0:
		cpuStyle = theme.Yellow
	}

	const mib = 1024 * 1024
	memStyle := theme.Normal
	switch {
	case p.MemoryBytes >= 400*mib:
		memStyle = theme.Red
	case p.MemoryBytes >= 150*mib:
		memStyle = theme.Yellow
	}

	cpuVal := cpuStyle.Render(fmt.Sprintf("%.1f%%", p.CPUPercent))
	memVal := memStyle.Render(obs.FormatBytes(p.MemoryBytes))
	left := padRightVisual("  "+cpuLabel+" "+cpuVal, halfW)
	right := padRightVisual(memLabel+" "+memVal, rightW)
	return left + right
}

func peakSlice(samples []int64) int64 {
	var peak int64
	for _, v := range samples {
		if v > peak {
			peak = v
		}
	}
	return peak
}

func renderTotalDotBar(val, maxVal int64, width int, color, dim lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	if maxVal <= 0 || val <= 0 {
		return dim.Render(strings.Repeat("○", width))
	}
	filled := int(float64(val) / float64(maxVal) * float64(width))
	if filled < 1 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	empty := width - filled
	return color.Render(strings.Repeat("●", filled)) + dim.Render(strings.Repeat("○", empty))
}
