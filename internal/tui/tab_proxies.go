package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/mihomo"
	"clashctl/internal/ui"
)

type proxyGroupItem struct {
	Name string
	Type string
	Now  string
	All  []string
}

type nodeDelayState struct {
	Tested bool
	Delay  int
	Failed bool
}

type proxiesState struct {
	focus       paneFocus
	groups      []proxyGroupItem
	groupIdx    int
	nodeCursor  int
	sortByDelay bool

	searching   bool
	searchInput textInput

	delays map[string]nodeDelayState

	testing    bool
	testGroup  string
	testDone   int
	testTotal  int
	testCh     <-chan proxyDelayResultMsg
	testHandle *streamHandle
	loadErr    string
}

type proxiesLoadedMsg struct {
	resp *mihomo.ProxiesResponse
	err  error
}

type proxyBatchStartedMsg struct {
	group string
	total int
	ch    <-chan proxyDelayResultMsg
}

type proxyDelayResultMsg struct {
	group  string
	node   string
	delay  int
	failed bool
}

type proxyBatchDoneMsg struct {
	group string
}

func (m Model) handleProxiesSearchKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.proxies.searching = false
		m.proxies.searchInput.Blur()
		m.proxies.searchInput.SetValue("")
		m.proxies.nodeCursor = 0
		return m, nil
	case tea.KeyEnter:
		m.proxies.searching = false
		m.proxies.searchInput.Blur()
		return m, nil
	}
	if m.proxies.searchInput.HandleKey(msg) {
		m.proxies.nodeCursor = 0
	}
	return m, nil
}

func (m Model) handleProxiesKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.String() == "S" && !m.snap.CoreOnline {
		m.setToast("Starting mihomo core...", toastInfo)
		return m, m.startCoreCmd()
	}
	if m.proxies.focus == paneLeft {
		switch msg.String() {
		case "j", "down":
			if m.proxies.groupIdx < len(m.proxies.groups)-1 {
				m.proxies.groupIdx++
				m.proxies.nodeCursor = 0
			}
		case "k", "up":
			if m.proxies.groupIdx > 0 {
				m.proxies.groupIdx--
				m.proxies.nodeCursor = 0
			}
		case "g":
			m.proxies.groupIdx = 0
			m.proxies.nodeCursor = 0
		case "G":
			if len(m.proxies.groups) > 0 {
				m.proxies.groupIdx = len(m.proxies.groups) - 1
				m.proxies.nodeCursor = 0
			}
		case "l", "right", "enter":
			if len(m.proxies.groups) > 0 {
				m.proxies.focus = paneRight
				m.proxies.nodeCursor = m.selectedNodeIndexInCurrentGroup()
			}
		case " ":
			m.openProxiesActionMenu(paneLeft)
			return m, nil
		case "T":
			return m.triggerGroupBatchTest()
		case "r":
			return m, m.loadProxiesCmd()
		}
		return m, nil
	}

	// paneRight (nodes list)
	nodes := m.filteredNodesInCurrentGroup()
	switch msg.String() {
	case "h", "left", "esc":
		if m.proxies.testing && msg.String() == "esc" {
			m.stopProxyTest()
			m.proxies.testing = false
			m.setToast("Group test cancelled", toastWarn)
			return m, nil
		}
		m.proxies.focus = paneLeft
		return m, nil
	case "/":
		m.proxies.searching = true
		m.proxies.searchInput.Focus()
		return m, nil
	case "j", "down":
		if m.proxies.nodeCursor < len(nodes)-1 {
			m.proxies.nodeCursor++
		}
	case "k", "up":
		if m.proxies.nodeCursor > 0 {
			m.proxies.nodeCursor--
		}
	case "g":
		m.proxies.nodeCursor = 0
	case "G":
		if len(nodes) > 0 {
			m.proxies.nodeCursor = len(nodes) - 1
		}
	case "ctrl+d":
		if len(nodes) > 0 {
			m.proxies.nodeCursor = clamp(m.proxies.nodeCursor+8, 0, len(nodes)-1)
		}
	case "ctrl+u":
		if len(nodes) > 0 {
			m.proxies.nodeCursor = clamp(m.proxies.nodeCursor-8, 0, len(nodes)-1)
		}
	case "s":
		return m.toggleProxiesSort()
	case " ":
		m.openProxiesActionMenu(paneRight)
		return m, nil
	case "enter":
		return m.switchSelectedProxyNode()
	case "t":
		return m.testSelectedProxyNode()
	case "T":
		return m.triggerGroupBatchTest()
	case "r":
		return m, m.loadProxiesCmd()
	}
	return m, nil
}

func (m *Model) openProxiesActionMenu(focus paneFocus) {
	if len(m.proxies.groups) == 0 {
		m.openActionMenu("Proxy Actions", "proxy", "", []actionMenuItem{
			{ID: "reload", Label: "Reload Proxy Groups", Key: "r"},
		})
		return
	}
	grp := m.proxies.groups[clamp(m.proxies.groupIdx, 0, len(m.proxies.groups)-1)]
	if focus == paneLeft {
		m.openActionMenu("Group: "+grp.Name, "proxy", grp.Name, []actionMenuItem{
			{ID: "open_nodes", Label: "Open Nodes List", Key: "enter"},
			{ID: "test_group", Label: "Test All Nodes in Group", Key: "T", Disabled: len(grp.All) == 0},
			{ID: "reload", Label: "Reload Proxy Groups", Key: "r"},
		})
		return
	}
	nodes := m.filteredNodesInCurrentGroup()
	hasNode := len(nodes) > 0
	sortLabel := "Sort by Delay (Asc)"
	if m.proxies.sortByDelay {
		sortLabel = "Sort by Config Order"
	}
	switchHint := ""
	switchDisabled := !hasNode
	if grp.Type != "Selector" {
		switchDisabled = true
		switchHint = grp.Type + " auto"
	}
	title := "Node Actions"
	if hasNode {
		title = "Node: " + truncateVisual(nodes[clamp(m.proxies.nodeCursor, 0, len(nodes)-1)], 28)
	}
	m.openActionMenu(title, "proxy", grp.Name, []actionMenuItem{
		{ID: "switch_node", Label: "Switch to Selected Node", Key: "enter", Disabled: switchDisabled, Hint: switchHint},
		{ID: "test_node", Label: "Test Selected Node Latency", Key: "t", Disabled: !hasNode},
		{ID: "test_group", Label: "Test All Nodes in Group", Key: "T", Disabled: len(grp.All) == 0},
		{ID: "toggle_sort", Label: sortLabel, Key: "s"},
		{ID: "search", Label: "Search / Filter Nodes", Key: "/"},
		{ID: "reload", Label: "Reload Proxy Groups", Key: "r"},
	})
}

func (m Model) toggleProxiesSort() (Model, tea.Cmd) {
	m.proxies.sortByDelay = !m.proxies.sortByDelay
	m.proxies.nodeCursor = 0
	if m.proxies.sortByDelay {
		m.setToast("Sort: delay asc", toastInfo)
	} else {
		m.setToast("Sort: config order", toastInfo)
	}
	return m, nil
}

func (m Model) switchSelectedProxyNode() (Model, tea.Cmd) {
	nodes := m.filteredNodesInCurrentGroup()
	if len(nodes) == 0 || m.proxies.groupIdx >= len(m.proxies.groups) {
		return m, nil
	}
	grp := m.proxies.groups[m.proxies.groupIdx]
	if grp.Type != "Selector" {
		m.setToast(fmt.Sprintf("%s is an automatic %s group", grp.Name, grp.Type), toastWarn)
		return m, nil
	}
	node := nodes[clamp(m.proxies.nodeCursor, 0, len(nodes)-1)]
	return m, m.selectProxyNodeCmd(grp.Name, node)
}

func (m Model) testSelectedProxyNode() (Model, tea.Cmd) {
	nodes := m.filteredNodesInCurrentGroup()
	if len(nodes) == 0 || m.proxies.groupIdx >= len(m.proxies.groups) {
		return m, nil
	}
	grp := m.proxies.groups[m.proxies.groupIdx]
	node := nodes[clamp(m.proxies.nodeCursor, 0, len(nodes)-1)]
	m.setToast(fmt.Sprintf("Testing %s...", node), toastInfo)
	return m, m.testSingleNodeCmd(grp.Name, node)
}

func (m Model) triggerGroupBatchTest() (Model, tea.Cmd) {
	if len(m.proxies.groups) == 0 {
		return m, nil
	}
	if m.proxies.testing {
		m.setToast("Test already running (Esc to cancel)", toastWarn)
		return m, nil
	}
	grp := m.proxies.groups[clamp(m.proxies.groupIdx, 0, len(m.proxies.groups)-1)]
	if len(grp.All) == 0 {
		return m, nil
	}
	return m, m.startGroupTestCmd(grp.Name, grp.All)
}

func (m Model) loadProxiesCmd() tea.Cmd {
	client := m.deps.Client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return proxiesLoadedMsg{err: fmt.Errorf("mihomo client unavailable")}
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		resp, err := client.Proxies(callCtx)
		return proxiesLoadedMsg{resp: resp, err: err}
	}
}

func (m Model) handleProxiesLoaded(msg proxiesLoadedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		m.proxies.loadErr = msg.err.Error()
		return m, nil
	}
	m.proxies.loadErr = ""
	if msg.resp == nil {
		return m, nil
	}

	if m.proxies.delays == nil {
		m.proxies.delays = make(map[string]nodeDelayState)
	}

	// Preserve existing selected group by name when reloading.
	var prevGroupName string
	if m.proxies.groupIdx >= 0 && m.proxies.groupIdx < len(m.proxies.groups) {
		prevGroupName = m.proxies.groups[m.proxies.groupIdx].Name
	}

	m.proxies.groups = buildProxyGroups(msg.resp)
	for name, info := range msg.resp.Proxies {
		if len(info.History) > 0 {
			last := info.History[len(info.History)-1]
			if last.Delay > 0 {
				m.proxies.delays[name] = nodeDelayState{Tested: true, Delay: last.Delay}
			} else if _, seen := m.proxies.delays[name]; !seen {
				m.proxies.delays[name] = nodeDelayState{Tested: true, Failed: true}
			}
		}
	}

	if prevGroupName != "" {
		for i, g := range m.proxies.groups {
			if g.Name == prevGroupName {
				m.proxies.groupIdx = i
				break
			}
		}
	}
	m.proxies.groupIdx = clamp(m.proxies.groupIdx, 0, max(len(m.proxies.groups)-1, 0))
	nodes := m.filteredNodesInCurrentGroup()
	m.proxies.nodeCursor = clamp(m.proxies.nodeCursor, 0, max(len(nodes)-1, 0))
	return m, nil
}

func buildProxyGroups(resp *mihomo.ProxiesResponse) []proxyGroupItem {
	if resp == nil || len(resp.Proxies) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []proxyGroupItem

	for _, name := range mihomo.SelectorGroups(resp) {
		if info, ok := resp.Proxies[name]; ok {
			seen[name] = true
			out = append(out, proxyGroupItem{
				Name: name,
				Type: info.Type,
				Now:  info.Now,
				All:  info.All,
			})
		}
	}

	// Append automatic groups (URLTest / Fallback / LoadBalance) in GLOBAL.all order, then sorted fallback.
	if global, ok := resp.Proxies["GLOBAL"]; ok {
		for _, name := range global.All {
			if name == "GLOBAL" || seen[name] {
				continue
			}
			if info, exists := resp.Proxies[name]; exists && isAutoGroupType(info.Type) {
				seen[name] = true
				out = append(out, proxyGroupItem{
					Name: name,
					Type: info.Type,
					Now:  info.Now,
					All:  info.All,
				})
			}
		}
	}

	var rest []string
	for name, info := range resp.Proxies {
		if name != "GLOBAL" && !seen[name] && isAutoGroupType(info.Type) {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		info := resp.Proxies[name]
		out = append(out, proxyGroupItem{
			Name: name,
			Type: info.Type,
			Now:  info.Now,
			All:  info.All,
		})
	}
	return out
}

func isAutoGroupType(t string) bool {
	switch t {
	case "URLTest", "Fallback", "LoadBalance":
		return true
	}
	return false
}

func (m Model) selectProxyNodeCmd(group, node string) tea.Cmd {
	client := m.deps.Client
	ctx := m.ctx
	return func() tea.Msg {
		if client == nil {
			return actionResultMsg{toast: "mihomo client unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if err := client.PutProxy(callCtx, group, node); err != nil {
			return actionResultMsg{toast: fmt.Sprintf("Switch %s -> %s failed: %v", group, node, err), kind: toastErr}
		}
		resp, err := client.Proxies(callCtx)
		if err == nil && resp != nil {
			if grp, ok := resp.Proxies[group]; ok && grp.Now != "" && grp.Now != node {
				return actionResultMsg{
					toast:         fmt.Sprintf("Verify mismatch: %s is still %s", group, grp.Now),
					kind:          toastErr,
					reloadProxies: true,
				}
			}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Switched %s -> %s", group, node),
			kind:          toastSuccess,
			reloadProxies: true,
			refreshFast:   true,
		}
	}
}

func (m Model) testSingleNodeCmd(group, node string) tea.Cmd {
	client := m.deps.Client
	ctx := m.ctx
	testURL, timeoutMs, _ := m.testConfigParams()
	return func() tea.Msg {
		if client == nil {
			return proxyDelayResultMsg{group: group, node: node, failed: true}
		}
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond+2*time.Second)
		defer cancel()
		d, err := client.Delay(callCtx, node, testURL, timeoutMs)
		if err != nil || d <= 0 {
			return proxyDelayResultMsg{group: group, node: node, failed: true}
		}
		return proxyDelayResultMsg{group: group, node: node, delay: d}
	}
}

func (m Model) startGroupTestCmd(group string, nodes []string) tea.Cmd {
	client := m.deps.Client
	parentCtx := m.ctx
	handle := m.proxies.testHandle
	testURL, timeoutMs, concurrency := m.testConfigParams()
	targets := append([]string(nil), nodes...)

	return func() tea.Msg {
		if handle != nil && handle.cancel != nil {
			handle.cancel()
		}
		ctx, cancel := context.WithCancel(parentCtx)
		if handle != nil {
			handle.cancel = cancel
		}

		ch := make(chan proxyDelayResultMsg, len(targets))
		jobs := make(chan string)

		var wg sync.WaitGroup
		for w := 0; w < concurrency; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for node := range jobs {
					if ctx.Err() != nil {
						return
					}
					if client == nil {
						ch <- proxyDelayResultMsg{group: group, node: node, failed: true}
						continue
					}
					d, err := client.Delay(ctx, node, testURL, timeoutMs)
					if ctx.Err() != nil {
						return
					}
					msg := proxyDelayResultMsg{group: group, node: node, delay: d, failed: err != nil || d <= 0}
					select {
					case ch <- msg:
					case <-ctx.Done():
						return
					}
				}
			}()
		}

		go func() {
			defer close(jobs)
			for _, n := range targets {
				select {
				case <-ctx.Done():
					return
				case jobs <- n:
				}
			}
		}()

		go func() {
			wg.Wait()
			cancel()
			close(ch)
		}()

		return proxyBatchStartedMsg{
			group: group,
			total: len(targets),
			ch:    ch,
		}
	}
}

func waitProxyBatchCmd(group string, ch <-chan proxyDelayResultMsg) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return proxyBatchDoneMsg{group: group}
		}
		return ev
	}
}

func (m Model) handleProxyBatchStarted(msg proxyBatchStartedMsg) (Model, tea.Cmd) {
	m.proxies.testing = true
	m.proxies.testGroup = msg.group
	m.proxies.testDone = 0
	m.proxies.testTotal = msg.total
	m.proxies.testCh = msg.ch
	m.setToast(fmt.Sprintf("Testing group %s (0/%d)...", msg.group, msg.total), toastInfo)
	return m, tea.Batch(waitProxyBatchCmd(msg.group, msg.ch), m.syncSpinner())
}

func (m Model) handleProxyDelayResult(msg proxyDelayResultMsg) (Model, tea.Cmd) {
	if m.proxies.delays == nil {
		m.proxies.delays = make(map[string]nodeDelayState)
	}
	m.proxies.delays[msg.node] = nodeDelayState{
		Tested: true,
		Delay:  msg.delay,
		Failed: msg.failed,
	}

	if m.proxies.testing && m.proxies.testCh != nil && msg.group == m.proxies.testGroup {
		m.proxies.testDone++
		m.setToast(fmt.Sprintf("Testing group %s (%d/%d)...", msg.group, m.proxies.testDone, m.proxies.testTotal), toastInfo)
		return m, waitProxyBatchCmd(m.proxies.testGroup, m.proxies.testCh)
	}

	if msg.failed {
		return m, m.setToastCmd(fmt.Sprintf("%s: Timeout", msg.node), toastWarn)
	}
	return m, m.setToastCmd(fmt.Sprintf("%s: %dms", msg.node, msg.delay), toastSuccess)
}

func (m Model) handleProxyBatchDone(msg proxyBatchDoneMsg) (Model, tea.Cmd) {
	m.proxies.testing = false
	m.proxies.testCh = nil
	if m.proxies.testHandle != nil && m.proxies.testHandle.cancel != nil {
		m.proxies.testHandle.cancel()
		m.proxies.testHandle.cancel = nil
	}
	m.proxies.sortByDelay = true
	m.proxies.nodeCursor = m.selectedNodeIndexInCurrentGroup()
	m.syncSpinner()
	return m, m.setToastCmd(fmt.Sprintf("Tested %s (%d/%d) · sorted by delay", msg.group, m.proxies.testDone, m.proxies.testTotal), toastSuccess)
}

func (m *Model) stopProxyTest() {
	if m.proxies.testHandle != nil && m.proxies.testHandle.cancel != nil {
		m.proxies.testHandle.cancel()
		m.proxies.testHandle.cancel = nil
	}
	m.proxies.testing = false
	m.proxies.testCh = nil
}

func (m Model) testConfigParams() (testURL string, timeoutMs, concurrency int) {
	cfg := m.settings.working
	if cfg == nil {
		cfg = m.deps.Config
	}
	if cfg != nil {
		testURL = cfg.Test.URL
		timeoutMs = cfg.Test.TimeoutMs
		concurrency = cfg.Test.Concurrency
	}
	if strings.TrimSpace(testURL) == "" {
		testURL = "http://www.gstatic.com/generate_204"
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	if concurrency <= 0 {
		concurrency = 8
	}
	return testURL, timeoutMs, concurrency
}

func (m Model) selectedNodeIndexInCurrentGroup() int {
	nodes := m.filteredNodesInCurrentGroup()
	if m.proxies.groupIdx < 0 || m.proxies.groupIdx >= len(m.proxies.groups) {
		return 0
	}
	now := m.proxies.groups[m.proxies.groupIdx].Now
	for i, n := range nodes {
		if n == now {
			return i
		}
	}
	return 0
}

func (m Model) filteredNodesInCurrentGroup() []string {
	if m.proxies.groupIdx < 0 || m.proxies.groupIdx >= len(m.proxies.groups) {
		return nil
	}
	grp := m.proxies.groups[m.proxies.groupIdx]
	q := strings.ToLower(strings.TrimSpace(m.proxies.searchInput.Value))
	out := make([]string, 0, len(grp.All))
	for _, n := range grp.All {
		if q == "" || strings.Contains(strings.ToLower(n), q) {
			out = append(out, n)
		}
	}
	if m.proxies.sortByDelay {
		slices.SortStableFunc(out, func(a, b string) int {
			da := m.delayRank(a)
			db := m.delayRank(b)
			if c := cmp.Compare(da, db); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
	}
	return out
}

func (m Model) delayRank(node string) int {
	st, ok := m.proxies.delays[node]
	if !ok || !st.Tested {
		return 1_000_000
	}
	if st.Failed || st.Delay <= 0 {
		return 2_000_000
	}
	return st.Delay
}

func (m Model) renderProxies(width, height int) string {
	if !m.snap.CoreOnline && len(m.proxies.groups) == 0 {
		lines := []string{
			"",
			"  Core offline; cannot load proxy groups.",
			"  Press [S] to start core, or [1] for Overview.",
		}
		return renderPane(m.icons.Proxies+" Proxies (Offline)", lines, width, height, true, m.theme)
	}
	if m.proxies.loadErr != "" && len(m.proxies.groups) == 0 {
		lines := []string{"", "  Load proxies failed: " + m.proxies.loadErr, "  Press [r] to retry."}
		return renderPane(m.icons.Proxies+" Proxies", lines, width, height, true, m.theme)
	}

	if width <= 80 {
		if m.proxies.focus == paneLeft {
			return m.renderProxiesLeftPane(width, height, true)
		}
		return m.renderProxiesRightPane(width, height, true)
	}

	leftW := splitPaneLeftWidth(width)
	rightW := width - leftW
	left := m.renderProxiesLeftPane(leftW, height, m.proxies.focus == paneLeft)
	right := m.renderProxiesRightPane(rightW, height, m.proxies.focus == paneRight)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m Model) renderProxiesLeftPane(width, height int, focused bool) string {
	title := fmt.Sprintf("%s Groups (%d)", m.icons.Group, len(m.proxies.groups))
	innerW := max(width-4, 14)
	var lines []string
	if len(m.proxies.groups) == 0 {
		lines = append(lines, m.theme.Dim.Render("  No proxy groups"))
	} else {
		// Each group occupies 2 lines.
		visGroups := max((height-5)/2, 1)
		start, end := scrollWindow(m.proxies.groupIdx, len(m.proxies.groups), visGroups)
		for i := start; i < end; i++ {
			g := m.proxies.groups[i]
			mark := "  "
			if i == m.proxies.groupIdx {
				mark = "▸ "
			}
			icon := m.icons.Group
			if isAutoGroupType(g.Type) {
				icon = m.icons.Latency
			}
			typeTag := "[" + truncateVisual(g.Type, 8) + "]"
			nameW := max(innerW-len(typeTag)-6, 6)
			l1 := fmt.Sprintf("%s%s %s %s", mark, icon, padRightVisual(truncateVisual(g.Name, nameW), nameW), m.theme.Dim.Render(typeTag))
			if i == m.proxies.groupIdx {
				l1 = m.theme.Title.Render(l1)
			}

			delayStr := "-"
			if st, ok := m.proxies.delays[g.Now]; ok && st.Tested {
				if st.Failed || st.Delay <= 0 {
					delayStr = m.theme.Red.Render("Timeout")
				} else {
					delayStr = fmt.Sprintf("%dms", st.Delay)
				}
			}
			nowW := max(innerW-13, 6)
			l2 := fmt.Sprintf("    %s %s", padRightVisual(truncateVisual(g.Now, nowW), nowW), m.theme.Dim.Render(delayStr))
			lines = append(lines, l1, l2)
		}
	}
	lines = appendCardHints(lines, innerW, height, "[j/k]Select  [->/Enter]Nodes  [Space]Actions", m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderProxiesRightPane(width, height int, focused bool) string {
	if len(m.proxies.groups) == 0 || m.proxies.groupIdx >= len(m.proxies.groups) {
		return renderPane("", []string{"  No nodes"}, width, height, focused, m.theme)
	}
	grp := m.proxies.groups[m.proxies.groupIdx]
	nodes := m.filteredNodesInCurrentGroup()

	innerW := max(width-4, 20)
	searchLine := fmt.Sprintf("%s Search: / %s", m.icons.Search, m.proxies.searchInput.View(max(innerW-20, 10), m.theme))
	if m.proxies.searching {
		searchLine += "  [Esc clear]"
	}

	var lines []string
	lines = append(lines, searchLine)
	lines = append(lines, m.theme.Dim.Render(strings.Repeat("─", innerW)))

	reservedFooter := 1
	if m.proxies.testing {
		reservedFooter = 2
	}
	bodyH := max(height-2, 2)
	listH := max(bodyH-2-reservedFooter, 2)

	if len(nodes) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (No matching nodes)"))
	} else {
		start, end := scrollWindow(m.proxies.nodeCursor, len(nodes), listH)
		barW := 8
		if width <= 80 {
			barW = 6
		}
		nameW := max(innerW-barW-24, 10)
		for i := start; i < end; i++ {
			fullName := nodes[i]
			disp, rate := ui.SplitRate(fullName)
			curMark := "  "
			if i == m.proxies.nodeCursor && focused {
				curMark = "▸ "
			}
			activeMark := " "
			nameText := padRightVisual(truncateVisual(disp, nameW), nameW)
			if fullName == grp.Now {
				activeMark = m.theme.Green.Render(">")
				nameText = m.theme.Green.Render(nameText)
			}

			rateStr := "     "
			if rate != "" {
				rateStr = padRightVisual(m.theme.Cyan.Render(rate+"x"), 5)
			}

			st := m.proxies.delays[fullName]
			bar, dLabel := renderNodeDelayBar(st.Delay, st.Tested, st.Failed, barW, m.theme)
			row := fmt.Sprintf("%s%3d %s %s %s %s %s",
				curMark, i+1, activeMark,
				nameText,
				rateStr, bar, dLabel)
			if i == m.proxies.nodeCursor && focused {
				row = m.theme.Bold.Render(row)
			}
			lines = append(lines, row)
		}
	}

	cardHint := "[<-/Esc]Groups  [Enter]Switch  [/]Search  [Space]Actions"
	if m.proxies.searching {
		cardHint = "[Type]Filter [Enter]Apply [Esc]Clear"
	}
	if m.proxies.testing {
		for len(lines) < bodyH-2 {
			lines = append(lines, "")
		}
		if len(lines) > max(bodyH-2, 1) {
			lines = lines[:max(bodyH-2, 1)]
		}
		_, _, conc := m.testConfigParams()
		prog := m.theme.Cyan.Render(fmt.Sprintf("Testing %s %d/%d (conc %d)... [Esc]Cancel",
			m.icons.Latency, m.proxies.testDone, m.proxies.testTotal, conc))
		lines = append(lines, prog)
	}
	lines = appendCardHintsForBody(lines, innerW, bodyH, cardHint, m.theme)

	return renderPane("", lines, width, height, focused, m.theme)
}
