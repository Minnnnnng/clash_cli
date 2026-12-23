package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/mihomo"
	"clashctl/internal/obs"
)

type inspectSubView int

const (
	inspectConnections inspectSubView = iota
	inspectLogs
)

type connSortMode int

const (
	sortByRate connSortMode = iota
	sortByTotal
	sortByDuration
)

const maxLogBufferLines = 1000

type inspectState struct {
	subView inspectSubView

	// Connections state
	rawConns      []mihomo.Connection
	connRates     map[string][2]int64 // [upRate, downRate]
	connCursor    int
	connSort      connSortMode
	networkFilter string // "", "tcp", "udp"

	filtering   bool
	filterInput textInput

	// Logs state
	logLevel   string
	logLines   []mihomo.LogEvent
	logScroll  int
	autoScroll bool
	paused     bool
	logCh      <-chan mihomo.LogEvent
	logErrCh   <-chan error
	logHandle  *streamHandle
}

type logStreamStartedMsg struct {
	events <-chan mihomo.LogEvent
	errs   <-chan error
}

type logLineMsg struct {
	ev mihomo.LogEvent
}

type logStreamErrMsg struct {
	err error
}

func (s *inspectState) updateConnections(curr []mihomo.Connection, prev map[string]mihomo.Connection, prevAt, now time.Time) {
	s.rawConns = append([]mihomo.Connection(nil), curr...)
	rates := make(map[string][2]int64, len(curr))
	dt := now.Sub(prevAt).Seconds()
	hasDelta := !prevAt.IsZero() && dt > 0.05
	for _, c := range curr {
		var up, down int64
		if hasDelta {
			if p, ok := prev[c.ID]; ok {
				if du := c.Upload - p.Upload; du > 0 {
					up = int64(float64(du) / dt)
				}
				if dd := c.Download - p.Download; dd > 0 {
					down = int64(float64(dd) / dt)
				}
			}
		}
		rates[c.ID] = [2]int64{up, down}
	}
	s.connRates = rates
}

func (m Model) connRateForID(id string) (up, down int64) {
	if r, ok := m.inspect.connRates[id]; ok {
		return r[0], r[1]
	}
	return 0, 0
}

func (m Model) handleInspectFilterKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.inspect.filtering = false
		m.inspect.filterInput.Blur()
		m.inspect.filterInput.SetValue("")
		m.inspect.connCursor = 0
		return m, nil
	case tea.KeyEnter:
		m.inspect.filtering = false
		m.inspect.filterInput.Blur()
		return m, nil
	}
	if m.inspect.filterInput.HandleKey(msg) {
		m.inspect.connCursor = 0
	}
	return m, nil
}

func (m Model) handleInspectKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "/":
		m.inspect.filtering = true
		m.inspect.filterInput.Focus()
		return m, nil
	case "left", "right", "h", "l":
		if m.inspect.subView == inspectConnections {
			m.inspect.subView = inspectLogs
			if m.snap.CoreOnline {
				return m, m.startLogStreamCmd()
			}
			return m, nil
		}
		m.inspect.subView = inspectConnections
		m.stopLogStream()
		return m, m.collectFastCmd()
	case " ":
		if m.inspect.subView == inspectLogs {
			m.openInspectLogsActionMenu()
		} else {
			m.openInspectConnsActionMenu()
		}
		return m, nil
	}

	if m.inspect.subView == inspectLogs {
		return m.handleInspectLogsKey(msg)
	}
	return m.handleInspectConnsKey(msg)
}

func (m *Model) openInspectConnsActionMenu() {
	conns := m.filteredSortedConnections()
	hasConn := len(conns) > 0
	sortName := "Rate"
	switch m.inspect.connSort {
	case sortByTotal:
		sortName = "Total"
	case sortByDuration:
		sortName = "Duration"
	}
	m.openActionMenu(m.icons.Conns+" Connection Actions", "inspect_conns", "", []actionMenuItem{
		{ID: "details", Label: "View Connection Details", Key: "enter", Disabled: !hasConn},
		{ID: "kill", Label: "Close Selected Connection", Key: "x", Danger: true, Disabled: !hasConn},
		{ID: "filter", Label: "Filter Connections", Key: "/"},
		{ID: "sort", Label: "Cycle Sort Order (current: " + sortName + ")", Key: "s"},
		{ID: "kill_all", Label: "Close All Connections", Key: "X", Danger: true, Disabled: len(m.inspect.rawConns) == 0},
	})
}

func (m *Model) openInspectLogsActionMenu() {
	pauseLabel := "Pause Log Stream"
	if m.inspect.paused {
		pauseLabel = "Resume Log Stream"
	}
	m.openActionMenu(m.icons.Logs+" Log Stream Actions", "inspect_logs", "", []actionMenuItem{
		{ID: "pause", Label: pauseLabel, Key: "p"},
		{ID: "level", Label: "Cycle Log Level (<" + m.inspect.logLevel + ">)", Key: "v"},
		{ID: "filter", Label: "Filter Logs", Key: "/"},
		{ID: "clear", Label: "Clear Log Buffer", Key: "C", Danger: true, Disabled: len(m.inspect.logLines) == 0},
	})
}

func (m *Model) openSelectedConnDetail() {
	conns := m.filteredSortedConnections()
	if len(conns) > 0 {
		c := conns[clamp(m.inspect.connCursor, 0, len(conns)-1)]
		m.openConnDetailModal(c)
	}
}

func (m Model) killSelectedConn() (Model, tea.Cmd) {
	conns := m.filteredSortedConnections()
	if len(conns) > 0 {
		c := conns[clamp(m.inspect.connCursor, 0, len(conns)-1)]
		return m, m.killConnCmd(c.ID)
	}
	return m, nil
}

func (m *Model) cycleInspectConnSort() {
	m.inspect.connSort = (m.inspect.connSort + 1) % 3
	m.inspect.connCursor = 0
}

func (m *Model) promptKillAllConns() {
	m.openConfirmModal(
		"Close All Connections",
		[]string{fmt.Sprintf("Close all %d active connections?", len(m.inspect.rawConns))},
		confirmKillAllConns,
		"",
	)
}

func (m *Model) toggleInspectLogPause() {
	m.inspect.paused = !m.inspect.paused
	if !m.inspect.paused {
		m.inspect.autoScroll = true
	}
}

func (m Model) cycleInspectLogLevel() (Model, tea.Cmd) {
	levels := []string{"debug", "info", "warning", "error"}
	next := "info"
	for i, lv := range levels {
		if lv == m.inspect.logLevel {
			next = levels[(i+1)%len(levels)]
			break
		}
	}
	m.inspect.logLevel = next
	m.setToast("Log level -> "+next, toastInfo)
	if m.snap.CoreOnline {
		return m, m.startLogStreamCmd()
	}
	return m, nil
}

func (m *Model) clearInspectLogs() {
	m.inspect.logLines = nil
	m.inspect.logScroll = 0
}

func (m Model) handleInspectConnsKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	conns := m.filteredSortedConnections()
	switch msg.String() {
	case "j", "down":
		if m.inspect.connCursor < len(conns)-1 {
			m.inspect.connCursor++
		}
	case "k", "up":
		if m.inspect.connCursor > 0 {
			m.inspect.connCursor--
		}
	case "g":
		m.inspect.connCursor = 0
	case "G":
		if len(conns) > 0 {
			m.inspect.connCursor = len(conns) - 1
		}
	case "ctrl+d":
		if len(conns) > 0 {
			m.inspect.connCursor = clamp(m.inspect.connCursor+8, 0, len(conns)-1)
		}
	case "ctrl+u":
		if len(conns) > 0 {
			m.inspect.connCursor = clamp(m.inspect.connCursor-8, 0, len(conns)-1)
		}
	case "enter":
		m.openSelectedConnDetail()
	case "s":
		m.cycleInspectConnSort()
	case "n":
		switch m.inspect.networkFilter {
		case "":
			m.inspect.networkFilter = "tcp"
		case "tcp":
			m.inspect.networkFilter = "udp"
		default:
			m.inspect.networkFilter = ""
		}
		m.inspect.connCursor = 0
		label := "ALL"
		if m.inspect.networkFilter != "" {
			label = strings.ToUpper(m.inspect.networkFilter)
		}
		m.setToast("Protocol filter -> "+label, toastInfo)
	case "x":
		return m.killSelectedConn()
	case "X":
		m.promptKillAllConns()
	}
	return m, nil
}

func (m Model) handleInspectLogsKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	logs := m.filteredLogs()
	switch msg.String() {
	case "j", "down":
		m.inspect.autoScroll = false
		m.inspect.logScroll++
	case "k", "up":
		m.inspect.autoScroll = false
		if m.inspect.logScroll > 0 {
			m.inspect.logScroll--
		}
	case "g":
		m.inspect.autoScroll = false
		m.inspect.logScroll = 0
	case "G":
		m.inspect.autoScroll = true
		m.inspect.logScroll = max(len(logs)-1, 0)
	case "ctrl+d":
		m.inspect.autoScroll = false
		m.inspect.logScroll += 8
	case "ctrl+u":
		m.inspect.autoScroll = false
		m.inspect.logScroll = max(m.inspect.logScroll-8, 0)
	case "p":
		m.toggleInspectLogPause()
	case "C":
		m.clearInspectLogs()
	case "v":
		return m.cycleInspectLogLevel()
	}
	return m, nil
}

func (m Model) killConnCmd(id string) tea.Cmd {
	client := m.deps.Client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if err := client.DeleteConnection(callCtx, id); err != nil {
			return actionResultMsg{toast: "Close connection failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{toast: "Closed connection " + truncateVisual(id, 10), kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) killAllConnsCmd() tea.Cmd {
	client := m.deps.Client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := client.DeleteAllConnections(callCtx); err != nil {
			return actionResultMsg{toast: "Close all connections failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{toast: "Closed all active connections", kind: toastSuccess, refreshFast: true}
	}
}

func (m Model) startLogStreamCmd() tea.Cmd {
	client := m.deps.Client
	parentCtx := m.ctx
	level := m.inspect.logLevel
	handle := m.inspect.logHandle
	return func() tea.Msg {
		if handle != nil && handle.cancel != nil {
			handle.cancel()
		}
		if client == nil {
			return logStreamErrMsg{err: fmt.Errorf("mihomo client unavailable")}
		}
		if handle == nil {
			return logStreamErrMsg{err: fmt.Errorf("log stream handle unavailable")}
		}
		ctx, cancel := context.WithCancel(parentCtx)
		handle.cancel = cancel
		events, errs := client.Logs(ctx, level)
		return logStreamStartedMsg{events: events, errs: errs}
	}
}

func waitLogEventCmd(events <-chan mihomo.LogEvent, errs <-chan error) tea.Cmd {
	return func() tea.Msg {
		select {
		case ev, ok := <-events:
			if ok {
				return logLineMsg{ev: ev}
			}
			select {
			case err, okErr := <-errs:
				if okErr && err != nil {
					return logStreamErrMsg{err: err}
				}
			default:
			}
			return logStreamErrMsg{err: nil}
		case err, ok := <-errs:
			if ok && err != nil {
				return logStreamErrMsg{err: err}
			}
			return logStreamErrMsg{err: nil}
		}
	}
}

func (m Model) handleLogStreamStarted(msg logStreamStartedMsg) (Model, tea.Cmd) {
	m.inspect.logCh = msg.events
	m.inspect.logErrCh = msg.errs
	return m, waitLogEventCmd(msg.events, msg.errs)
}

func (m Model) handleLogLine(msg logLineMsg) (Model, tea.Cmd) {
	if !m.inspect.paused {
		m.inspect.logLines = append(m.inspect.logLines, msg.ev)
		if len(m.inspect.logLines) > maxLogBufferLines {
			m.inspect.logLines = m.inspect.logLines[len(m.inspect.logLines)-maxLogBufferLines:]
		}
	}
	if m.activeTab == TabInspect && m.inspect.subView == inspectLogs && m.inspect.logCh != nil {
		return m, waitLogEventCmd(m.inspect.logCh, m.inspect.logErrCh)
	}
	return m, nil
}

func (m Model) handleLogStreamErr(msg logStreamErrMsg) (Model, tea.Cmd) {
	m.inspect.logCh = nil
	m.inspect.logErrCh = nil
	if msg.err != nil && m.activeTab == TabInspect && m.inspect.subView == inspectLogs {
		m.setToast("Log stream disconnected: "+msg.err.Error(), toastWarn)
	}
	return m, nil
}

func (m *Model) stopLogStream() {
	if m.inspect.logHandle != nil && m.inspect.logHandle.cancel != nil {
		m.inspect.logHandle.cancel()
		m.inspect.logHandle.cancel = nil
	}
	m.inspect.logCh = nil
	m.inspect.logErrCh = nil
}

func (m Model) filteredSortedConnections() []mihomo.Connection {
	q := strings.ToLower(strings.TrimSpace(m.inspect.filterInput.Value))
	out := obs.FilterConnections(m.inspect.rawConns, m.inspect.networkFilter, q)
	out = slices.Clone(out)

	slices.SortStableFunc(out, func(a, b mihomo.Connection) int {
		switch m.inspect.connSort {
		case sortByTotal:
			at := a.Upload + a.Download
			bt := b.Upload + b.Download
			if c := cmp.Compare(bt, at); c != 0 {
				return c
			}
		case sortByDuration:
			if c := cmp.Compare(a.Start, b.Start); c != 0 {
				return c
			}
		default: // sortByRate
			au, ad := m.connRateForID(a.ID)
			bu, bd := m.connRateForID(b.ID)
			if c := cmp.Compare(bu+bd, au+ad); c != 0 {
				return c
			}
			if c := cmp.Compare(b.Upload+b.Download, a.Upload+a.Download); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func (m Model) filteredLogs() []mihomo.LogEvent {
	q := strings.ToLower(strings.TrimSpace(m.inspect.filterInput.Value))
	if q == "" {
		return m.inspect.logLines
	}
	out := make([]mihomo.LogEvent, 0, len(m.inspect.logLines))
	for _, ev := range m.inspect.logLines {
		if strings.Contains(strings.ToLower(ev.Payload), q) || strings.Contains(strings.ToLower(ev.Type), q) {
			out = append(out, ev)
		}
	}
	return out
}

func (m Model) renderInspect(width, height int) string {
	if m.inspect.subView == inspectLogs {
		return m.renderInspectLogsPane(width, height, true)
	}
	return m.renderInspectConnsPane(width, height, true)
}

func (m Model) renderInspectSubViewHeader(extra string) string {
	logStatus := "IDLE"
	if m.inspect.paused {
		logStatus = "PAUSED"
	} else if !m.snap.CoreOnline {
		logStatus = "OFFLINE"
	} else if m.inspect.logCh != nil {
		logStatus = "LIVE"
	}
	connLabel := fmt.Sprintf("%s Connections (%d)", m.icons.Conns, len(m.inspect.rawConns))
	logLabel := fmt.Sprintf("%s Logs (%s)", m.icons.Logs, logStatus)
	if m.inspect.subView == inspectConnections {
		connLabel = "[ ● " + connLabel + " ]"
	} else {
		logLabel = "[ ● " + logLabel + " ]"
	}
	title := connLabel + "   " + logLabel
	if extra != "" {
		title += "   · " + extra
	}
	return title
}

func (m Model) renderInspectConnsPane(width, height int, focused bool) string {
	sortName := "Rate"
	switch m.inspect.connSort {
	case sortByTotal:
		sortName = "Total"
	case sortByDuration:
		sortName = "Duration"
	}
	extra := "Sort:" + sortName
	if m.inspect.networkFilter != "" {
		extra += " · Net:" + strings.ToUpper(m.inspect.networkFilter)
	}
	title := m.renderInspectSubViewHeader(extra)

	innerW := max(width-4, 24)
	searchLine := fmt.Sprintf("%s Search: / %s", m.icons.Search, m.inspect.filterInput.View(max(innerW-20, 10), m.theme))
	if m.inspect.filtering {
		searchLine += "  [Esc clear]"
	}
	conns := m.filteredSortedConnections()

	var lines []string
	lines = append(lines, searchLine)
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))

	if !m.snap.CoreOnline && len(conns) == 0 {
		lines = append(lines, "", m.theme.Dim.Render("  Core offline; no active connections."))
		hint := "[<-/->]Logs  [/]Filter  [Space]Actions"
		lines = appendCardHints(lines, innerW, height, hint, m.theme)
		return renderPane(title, lines, width, height, focused, m.theme)
	}

	narrow := width <= 80
	usableW := max(innerW-4, 30)
	col1W := usableW / 3
	col2W := usableW / 3
	col3W := usableW - col1W - col2W
	rateUpW := max((col3W-2)/2, 8)
	rateDnW := max(col3W-rateUpW-2, 8)

	if narrow {
		hdrRight := m.theme.Magenta.Render("▲ Up") + " / " + m.theme.Cyan.Render("▼ Down")
		hdrLeftW := max(innerW-lipgloss.Width(hdrRight)-2, 12)
		hdr := padRightVisual(m.theme.Bold.Render("Endpoint / Node"), hdrLeftW) + "  " + hdrRight
		lines = append(lines, hdr)
	} else {
		hdr := padRightVisual(m.theme.Bold.Render("Endpoint"), col1W) + "  " +
			padRightVisual(m.theme.Bold.Render("Node"), col2W) + "  " +
			padRightVisual(m.theme.Magenta.Render(truncateVisual("▲ Up Rate", rateUpW)), rateUpW) + "  " +
			m.theme.Cyan.Render(truncateVisual("▼ Down Rate", rateDnW))
		lines = append(lines, hdr)
	}

	listH := max(height-12, 2)
	maxItems := listH
	if narrow {
		maxItems = max(listH/2, 1)
	}
	if len(conns) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (No matching connections)"))
	} else {
		m.inspect.connCursor = clamp(m.inspect.connCursor, 0, len(conns)-1)
		start, end := scrollWindow(m.inspect.connCursor, len(conns), maxItems)
		for i := start; i < end; i++ {
			c := conns[i]
			mark := "  "
			if i == m.inspect.connCursor && focused {
				mark = "▸ "
			}
			up, down := m.connRateForID(c.ID)
			chain := "-"
			if len(c.Chains) > 0 {
				chain = c.Chains[0]
			}
			idxPrefix := fmt.Sprintf("%s%2d. ", mark, i+1)
			if narrow {
				l1, l2 := renderNarrowConnLines(idxPrefix, connHostPort(c), chain, up, down, innerW, m.theme)
				if i == m.inspect.connCursor && focused {
					l1 = m.theme.Bold.Render(l1)
				}
				lines = append(lines, l1, l2)
			} else {
				destCol := padRightVisual(truncateVisual(idxPrefix+connHostPort(c), col1W), col1W)
				nodeCol := padRightVisual(m.theme.Dim.Render(truncateVisual("["+chain+"]", col2W)), col2W)
				upVal := padRightVisual(m.theme.Magenta.Render("▲ "+truncateVisual(obs.FormatRate(up), max(rateUpW-2, 4))), rateUpW)
				dnVal := padRightVisual(m.theme.Cyan.Render("▼ "+truncateVisual(obs.FormatRate(down), max(rateDnW-2, 4))), rateDnW)
				row := destCol + "  " + nodeCol + "  " + upVal + "  " + dnVal
				if i == m.inspect.connCursor && focused {
					row = m.theme.Bold.Render(row)
				}
				lines = append(lines, row)
			}
		}
		for len(lines) < listH+3 {
			lines = append(lines, "")
		}
		sel := conns[m.inspect.connCursor]
		chainFull := "-"
		if len(sel.Chains) > 0 {
			chainFull = strings.Join(sel.Chains, " → ")
		}
		lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))
		lines = append(lines, fmt.Sprintf("ID: %s · %s · %s:%s → %s:%s  (▲ %s / ▼ %s)",
			sel.ID, sel.Metadata.Network, sel.Metadata.SourceIP, sel.Metadata.SourcePort,
			sel.Metadata.DestinationIP, sel.Metadata.DestinationPort,
			obs.FormatBytes(sel.Upload), obs.FormatBytes(sel.Download)))
		lines = append(lines, fmt.Sprintf("Rule: %s (%s)",
			emptyOrDash(sel.Rule), emptyOrDash(sel.RulePayload)))
		lines = append(lines, m.theme.Dim.Render("Chain: ")+truncateVisual(chainFull, max(innerW-7, 12)))
	}

	hint := "[←/→]Logs  [x]Close  [/]Filter  [s]Sort  [Space]Actions"
	if m.inspect.filtering {
		hint = "[Type]Filter [Enter]Apply [Esc]Clear"
	}
	lines = appendCardHints(lines, innerW, height, hint, m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderInspectLogsPane(width, height int, focused bool) string {
	title := m.renderInspectSubViewHeader(fmt.Sprintf("Level:<%s>", m.inspect.logLevel))

	innerW := max(width-4, 24)
	filterLine := fmt.Sprintf("%s Search: / %s", m.icons.Search, m.inspect.filterInput.View(max(innerW-16, 10), m.theme))
	logs := m.filteredLogs()

	lines := []string{filterLine, m.theme.Dim.Render(strings.Repeat("─", innerW))}
	listH := max(height-9, 2)
	if len(logs) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (Waiting for live logs...)"))
	} else {
		maxScroll := max(len(logs)-listH, 0)
		start := clamp(m.inspect.logScroll, 0, maxScroll)
		if m.inspect.autoScroll {
			start = maxScroll
		}
		end := min(start+listH, len(logs))
		for i := start; i < end; i++ {
			ev := logs[i]
			tag := fmt.Sprintf("[%-4s]", strings.ToUpper(truncateVisual(ev.Type, 4)))
			switch strings.ToLower(ev.Type) {
			case "error", "err":
				tag = m.theme.Red.Render(tag)
			case "warning", "warn":
				tag = m.theme.Yellow.Render(tag)
			default:
				tag = m.theme.Cyan.Render(tag)
			}
			lines = append(lines, fmt.Sprintf("%s %s", tag, ev.Payload))
		}
	}

	for len(lines) < height-5 {
		lines = append(lines, "")
	}
	if len(lines) > max(height-5, 2) {
		lines = lines[:max(height-5, 2)]
	}
	scrollTag := "OFF"
	if m.inspect.autoScroll {
		scrollTag = "ON"
	}
	lines[len(lines)-2] = m.theme.Dim.Render(strings.Repeat("─", innerW))
	lines[len(lines)-1] = m.theme.Dim.Render(fmt.Sprintf("Buffer: %d/%d lines · Auto-scroll %s", len(m.inspect.logLines), maxLogBufferLines, scrollTag))
	hint := "[<-/->]Connections  [j/k]Scroll  [/]Filter  [Space]Actions"
	if m.inspect.filtering {
		hint = "[Type]Filter [Enter]Apply [Esc]Clear"
	}
	lines = append(lines, renderHintLine(hint, innerW, m.theme))
	return renderPane(title, lines, width, height, focused, m.theme)
}

func connHostPort(c mihomo.Connection) string {
	host := c.Metadata.Host
	if host == "" {
		host = c.Metadata.DestinationIP
	}
	if host == "" {
		return "-"
	}
	if c.Metadata.DestinationPort != "" {
		return host + ":" + c.Metadata.DestinationPort
	}
	return host
}
