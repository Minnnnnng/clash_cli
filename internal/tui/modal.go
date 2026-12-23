package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/mihomo"
	"clashctl/internal/obs"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalConfirm
	modalAddProfile
	modalConnDetail
	modalTextEdit
	modalListEditor
	modalActionMenu
	modalHelp
)

type confirmAction int

const (
	confirmNone confirmAction = iota
	confirmRestartCore
	confirmDeleteProfile
	confirmRestoreBackup
	confirmKillAllConns
	confirmQuitUnsaved
	confirmUpgradeMihomo
	confirmResetSettings
)

type actionMenuItem struct {
	ID       string
	Label    string
	Key      string
	Danger   bool
	Disabled bool
	Hint     string
}

type modalState struct {
	kind modalKind

	// modalConfirm
	title        string
	lines        []string
	action       confirmAction
	payload      string
	confirmBtn   string
	cancelBtn    string
	confirmFocus int // 0=confirm, 1=cancel

	// modalAddProfile
	nameInput   textInput
	sourceInput textInput
	setActive   bool
	addFocus    int // 0=name, 1=source, 2=setActive

	// modalConnDetail
	conn         mihomo.Connection
	connBtnFocus int // 0=close conn, 1=back

	// modalTextEdit
	editFieldID string
	editLabel   string
	editHint    string
	editInput   textInput
	editListIdx int // >=0 when editing a list entry from modalListEditor

	// modalListEditor
	listFieldID  string // "proxy.bypass" or "proxy.services"
	listTitle    string
	listItems    []string
	listSelected map[string]bool // used for proxy.services multi-select
	listCursor   int
	listAdding   bool // true while adding an entry inside list editor

	// modalActionMenu
	menuTitle  string
	menuItems  []actionMenuItem
	menuCursor int
	menuCtx    string
	menuTarget string

	// modalHelp
	helpScroll int
}

func (m *Model) openConfirmModal(title string, lines []string, action confirmAction, payload string) {
	m.modal = modalState{
		kind:         modalConfirm,
		title:        title,
		lines:        lines,
		action:       action,
		payload:      payload,
		confirmBtn:   "Confirm (y)",
		cancelBtn:    "Cancel (n)",
		confirmFocus: 1,
	}
}

func (m *Model) openAddProfileModal() {
	ni := newTextInput("e.g. work-sub")
	si := newTextInput("https://... or local YAML path")
	ni.Focus()
	m.modal = modalState{
		kind:        modalAddProfile,
		nameInput:   ni,
		sourceInput: si,
		setActive:   true,
		addFocus:    0,
	}
}

func (m *Model) openConnDetailModal(c mihomo.Connection) {
	m.modal = modalState{
		kind:         modalConnDetail,
		conn:         c,
		connBtnFocus: 1,
	}
}

func (m *Model) openActionMenu(title, menuCtx, target string, items []actionMenuItem) {
	cursor := 0
	for i, it := range items {
		if !it.Disabled {
			cursor = i
			break
		}
	}
	m.modal = modalState{
		kind:       modalActionMenu,
		menuTitle:  title,
		menuItems:  items,
		menuCursor: cursor,
		menuCtx:    menuCtx,
		menuTarget: target,
	}
}

func (m *Model) openTextEditModal(fieldID, label, hint, initial string) {
	in := newTextInput("")
	in.SetValue(initial)
	in.Focus()
	m.modal = modalState{
		kind:        modalTextEdit,
		editFieldID: fieldID,
		editLabel:   label,
		editHint:    hint,
		editInput:   in,
		editListIdx: -1,
	}
}

func (m *Model) openListEditorModal(fieldID, title string, items []string, availServices []string) {
	selected := make(map[string]bool)
	var list []string
	if fieldID == "proxy.services" {
		seen := make(map[string]bool)
		for _, svc := range availServices {
			if !seen[svc] {
				seen[svc] = true
				list = append(list, svc)
			}
		}
		for _, s := range items {
			selected[s] = true
			if !seen[s] {
				seen[s] = true
				list = append(list, s)
			}
		}
	} else {
		list = append(list, items...)
	}

	m.modal = modalState{
		kind:         modalListEditor,
		listFieldID:  fieldID,
		listTitle:    title,
		listItems:    list,
		listSelected: selected,
		listCursor:   0,
		editInput:    newTextInput("Enter new item..."),
	}
}

func (m *Model) openHelpModal() {
	m.modal = modalState{
		kind:       modalHelp,
		helpScroll: 0,
	}
}

func (m *Model) closeModal() {
	m.modal = modalState{kind: modalNone}
}

func (m Model) handleModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch m.modal.kind {
	case modalConfirm:
		return m.handleConfirmModalKey(msg)
	case modalAddProfile:
		return m.handleAddProfileModalKey(msg)
	case modalConnDetail:
		return m.handleConnDetailModalKey(msg)
	case modalTextEdit:
		return m.handleTextEditModalKey(msg)
	case modalListEditor:
		return m.handleListEditorModalKey(msg)
	case modalActionMenu:
		return m.handleActionMenuKey(msg)
	case modalHelp:
		return m.handleHelpModalKey(msg)
	default:
		m.closeModal()
		return m, nil
	}
}

func (m Model) executeConfirmAction(action confirmAction, payload string) (Model, tea.Cmd) {
	switch action {
	case confirmRestartCore:
		return m, m.restartCoreCmd()
	case confirmDeleteProfile:
		return m, m.deleteProfileCmd(payload)
	case confirmRestoreBackup:
		return m, m.restoreBackupCmd(payload)
	case confirmKillAllConns:
		return m, m.killAllConnsCmd()
	case confirmQuitUnsaved:
		m.quitting = true
		m.stopAllStreams()
		return m, tea.Quit
	case confirmUpgradeMihomo:
		return m.startMihomoUpgrade()
	case confirmResetSettings:
		return m.resetSettingsCategoryAndSave()
	}
	return m, nil
}

func (m Model) handleConfirmModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "left", "h":
		m.modal.confirmFocus = 0
		return m, nil
	case "right", "l":
		m.modal.confirmFocus = 1
		return m, nil
	case "tab", "shift+tab":
		m.modal.confirmFocus = 1 - m.modal.confirmFocus
		return m, nil
	case "enter":
		action := m.modal.action
		payload := m.modal.payload
		focus := m.modal.confirmFocus
		m.closeModal()
		if focus == 0 {
			return m.executeConfirmAction(action, payload)
		}
		return m, nil
	case "y", "Y":
		action := m.modal.action
		payload := m.modal.payload
		m.closeModal()
		return m.executeConfirmAction(action, payload)
	case "n", "N", "esc", "ctrl+c":
		m.closeModal()
		return m, nil
	}
	return m, nil
}

func (m Model) handleAddProfileModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return m, nil
	case tea.KeyTab, tea.KeyDown:
		m.modal.addFocus = (m.modal.addFocus + 1) % 3
		m.syncAddProfileFocus()
		return m, nil
	case tea.KeyShiftTab, tea.KeyUp:
		m.modal.addFocus = (m.modal.addFocus + 2) % 3
		m.syncAddProfileFocus()
		return m, nil
	case tea.KeyEnter:
		name := strings.TrimSpace(m.modal.nameInput.Value)
		src := strings.TrimSpace(m.modal.sourceInput.Value)
		if m.modal.addFocus == 0 && name != "" && src == "" {
			m.modal.addFocus = 1
			m.syncAddProfileFocus()
			return m, nil
		}
		if m.modal.addFocus < 2 && (name == "" || src == "") {
			m.modal.addFocus++
			m.syncAddProfileFocus()
			return m, nil
		}
		setActive := m.modal.setActive
		if name == "" || src == "" {
			m.setToast("Name and Source must not be empty", toastErr)
			return m, nil
		}
		m.closeModal()
		m.setToast(fmt.Sprintf("Adding profile %q...", name), toastInfo)
		return m, m.addProfileCmd(name, src, setActive)
	}

	if m.modal.addFocus == 2 {
		switch msg.String() {
		case " ", "enter":
			m.modal.setActive = !m.modal.setActive
			return m, nil
		case "j":
			m.modal.addFocus = 0
			m.syncAddProfileFocus()
			return m, nil
		case "k":
			m.modal.addFocus = 1
			m.syncAddProfileFocus()
			return m, nil
		}
		return m, nil
	}

	if m.modal.addFocus == 0 {
		m.modal.nameInput.HandleKey(msg)
	} else {
		m.modal.sourceInput.HandleKey(msg)
	}
	return m, nil
}

func (m *Model) syncAddProfileFocus() {
	m.modal.nameInput.Blur()
	m.modal.sourceInput.Blur()
	if m.modal.addFocus == 0 {
		m.modal.nameInput.Focus()
	} else if m.modal.addFocus == 1 {
		m.modal.sourceInput.Focus()
	}
}

func (m Model) handleConnDetailModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "left", "h":
		m.modal.connBtnFocus = 0
		return m, nil
	case "right", "l":
		m.modal.connBtnFocus = 1
		return m, nil
	case "tab", "shift+tab":
		m.modal.connBtnFocus = 1 - m.modal.connBtnFocus
		return m, nil
	case "enter":
		id := m.modal.conn.ID
		focus := m.modal.connBtnFocus
		m.closeModal()
		if focus == 0 && id != "" {
			return m, m.killConnCmd(id)
		}
		return m, nil
	case "esc", "q":
		m.closeModal()
		return m, nil
	case "x":
		id := m.modal.conn.ID
		m.closeModal()
		if id != "" {
			return m, m.killConnCmd(id)
		}
		return m, nil
	}
	return m, nil
}

func (m Model) handleTextEditModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeModal()
		return m, nil
	case tea.KeyEnter:
		val := strings.TrimSpace(m.modal.editInput.Value)
		fieldID := m.modal.editFieldID
		listIdx := m.modal.editListIdx
		m.closeModal()
		if strings.HasPrefix(fieldID, "profile.interval:") {
			return m.applyProfileIntervalEdit(strings.TrimPrefix(fieldID, "profile.interval:"), val)
		}
		return m.applySettingsEdit(fieldID, val, listIdx)
	}
	m.modal.editInput.HandleKey(msg)
	return m, nil
}

func (m Model) handleListEditorModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.modal.listAdding {
		switch msg.Type {
		case tea.KeyEsc:
			m.modal.listAdding = false
			m.modal.editInput.Blur()
			return m, nil
		case tea.KeyEnter:
			val := strings.TrimSpace(m.modal.editInput.Value)
			m.modal.listAdding = false
			m.modal.editInput.Blur()
			if val != "" {
				if m.modal.listFieldID == "proxy.services" {
					exists := false
					for _, it := range m.modal.listItems {
						if it == val {
							exists = true
							break
						}
					}
					if !exists {
						m.modal.listItems = append(m.modal.listItems, val)
					}
					m.modal.listSelected[val] = true
				} else {
					m.modal.listItems = append(m.modal.listItems, val)
				}
				m.modal.listCursor = len(m.modal.listItems) - 1
				return m, m.syncListModalToSettings()
			}
			return m, nil
		}
		m.modal.editInput.HandleKey(msg)
		return m, nil
	}

	switch msg.String() {
	case "h", "left", "esc":
		cmd := m.syncListModalToSettings()
		m.closeModal()
		return m, cmd
	case "j", "down":
		if m.modal.listCursor < len(m.modal.listItems)-1 {
			m.modal.listCursor++
		}
		return m, nil
	case "k", "up":
		if m.modal.listCursor > 0 {
			m.modal.listCursor--
		}
		return m, nil
	case "a":
		m.modal.listAdding = true
		m.modal.editInput.SetValue("")
		m.modal.editInput.Focus()
		return m, nil
	case " ", "enter", "l", "right":
		if len(m.modal.listItems) == 0 {
			return m, nil
		}
		cur := m.modal.listItems[m.modal.listCursor]
		if m.modal.listFieldID == "proxy.services" {
			m.modal.listSelected[cur] = !m.modal.listSelected[cur]
			return m, m.syncListModalToSettings()
		}
		if msg.String() != " " {
			// Edit selected bypass entry via text modal, reopening or applying directly.
			idx := m.modal.listCursor
			m.openTextEditModal("proxy.bypass.item", "Edit Bypass Rule", "Domain, IP, or CIDR (e.g. *.local)", cur)
			m.modal.editListIdx = idx
			return m, nil
		}
	case "x", "backspace":
		if m.modal.listFieldID == "proxy.bypass" && len(m.modal.listItems) > 0 {
			idx := m.modal.listCursor
			m.modal.listItems = append(m.modal.listItems[:idx], m.modal.listItems[idx+1:]...)
			if m.modal.listCursor >= len(m.modal.listItems) && m.modal.listCursor > 0 {
				m.modal.listCursor--
			}
			return m, m.syncListModalToSettings()
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) syncListModalToSettings() tea.Cmd {
	if m.settings.working == nil {
		return nil
	}
	if m.modal.listFieldID == "proxy.services" {
		var chosen []string
		for _, svc := range m.modal.listItems {
			if m.modal.listSelected[svc] {
				chosen = append(chosen, svc)
			}
		}
		m.settings.working.Proxy.Services = chosen
	} else {
		cp := make([]string, len(m.modal.listItems))
		copy(cp, m.modal.listItems)
		m.settings.working.Proxy.Bypass = cp
	}
	m.settings.markDirty("proxy")
	return m.autoSaveSettingsCmd("proxy")
}

func (m Model) handleActionMenuKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	items := m.modal.menuItems
	switch msg.String() {
	case "esc", "h", "left", "q":
		m.closeModal()
		return m, nil
	case "j", "down":
		if len(items) > 0 {
			next := m.modal.menuCursor
			for step := 0; step < len(items); step++ {
				next = (next + 1) % len(items)
				if !items[next].Disabled {
					m.modal.menuCursor = next
					break
				}
			}
		}
		return m, nil
	case "k", "up":
		if len(items) > 0 {
			prev := m.modal.menuCursor
			for step := 0; step < len(items); step++ {
				prev = (prev + len(items) - 1) % len(items)
				if !items[prev].Disabled {
					m.modal.menuCursor = prev
					break
				}
			}
		}
		return m, nil
	case "g":
		for i, it := range items {
			if !it.Disabled {
				m.modal.menuCursor = i
				break
			}
		}
		return m, nil
	case "G":
		for i := len(items) - 1; i >= 0; i-- {
			if !items[i].Disabled {
				m.modal.menuCursor = i
				break
			}
		}
		return m, nil
	case "enter", "l", "right", " ":
		if len(items) == 0 {
			m.closeModal()
			return m, nil
		}
		idx := clamp(m.modal.menuCursor, 0, len(items)-1)
		it := items[idx]
		if it.Disabled {
			return m, nil
		}
		menuCtx := m.modal.menuCtx
		target := m.modal.menuTarget
		m.closeModal()
		return m.executeActionMenuItem(it, menuCtx, target)
	}

	keyStr := msg.String()
	for _, it := range items {
		if !it.Disabled && it.Key != "" && it.Key == keyStr {
			menuCtx := m.modal.menuCtx
			target := m.modal.menuTarget
			m.closeModal()
			return m.executeActionMenuItem(it, menuCtx, target)
		}
	}
	return m, nil
}

func (m Model) executeActionMenuItem(item actionMenuItem, menuCtx, target string) (Model, tea.Cmd) {
	switch menuCtx {
	case "proxy":
		switch item.ID {
		case "open_nodes":
			if len(m.proxies.groups) > 0 {
				m.proxies.focus = paneRight
				m.proxies.nodeCursor = m.selectedNodeIndexInCurrentGroup()
			}
		case "switch_node":
			return m.switchSelectedProxyNode()
		case "test_node":
			return m.testSelectedProxyNode()
		case "test_group":
			return m.triggerGroupBatchTest()
		case "toggle_sort":
			return m.toggleProxiesSort()
		case "search":
			m.proxies.focus = paneRight
			m.proxies.searching = true
			m.proxies.searchInput.Focus()
		case "reload":
			return m, m.loadProxiesCmd()
		}
	case "profile":
		switch item.ID {
		case "activate":
			return m.activateProfileByName(target)
		case "update":
			return m.updateProfileByName(target)
		case "interval":
			return m.openProfileIntervalModalByName(target)
		case "diff":
			m.profiles.diffFromLeft = true
			return m, m.openProfileDiffForNameCmd(target, "")
		case "backup":
			m.setToast("Creating config backup...", toastInfo)
			return m, m.createBackupCmd()
		case "merge":
			return m, m.openMergeEditorCmd()
		case "delete":
			m.promptDeleteProfile(target)
		}
	case "backup":
		switch item.ID {
		case "diff":
			m.profiles.diffFromLeft = false
			return m, m.openProfileDiffCmd(target)
		case "restore":
			m.promptRestoreBackup(target)
		case "backup":
			m.setToast("Creating config backup...", toastInfo)
			return m, m.createBackupCmd()
		}
	case "inspect_conns":
		switch item.ID {
		case "details":
			m.openSelectedConnDetail()
		case "kill":
			return m.killSelectedConn()
		case "filter":
			m.inspect.filtering = true
			m.inspect.filterInput.Focus()
		case "sort":
			m.cycleInspectConnSort()
		case "kill_all":
			m.promptKillAllConns()
		}
	case "inspect_logs":
		switch item.ID {
		case "pause":
			m.toggleInspectLogPause()
		case "level":
			return m.cycleInspectLogLevel()
		case "filter":
			m.inspect.filtering = true
			m.inspect.filterInput.Focus()
		case "clear":
			m.clearInspectLogs()
		}
	}
	return m, nil
}

func (m Model) handleHelpModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "?", "h", "left", "esc", "q":
		m.closeModal()
	case "j", "down":
		m.modal.helpScroll++
	case "k", "up":
		if m.modal.helpScroll > 0 {
			m.modal.helpScroll--
		}
	case "g":
		m.modal.helpScroll = 0
	case "G":
		m.modal.helpScroll = 100
	}
	return m, nil
}

func (m Model) renderModal(maxW, maxH int) string {
	boxW := min(max(maxW-8, 46), 66)
	innerW := boxW - 6

	var title string
	var body []string

	switch m.modal.kind {
	case modalConfirm:
		title = m.theme.Yellow.Render("! " + m.modal.title)
		body = append(body, m.modal.lines...)
		body = append(body, "")
		cMark, xMark := "  ", "  "
		if m.modal.confirmFocus == 0 {
			cMark = "▸ "
		} else {
			xMark = "▸ "
		}
		cBtn := "[ " + cMark + m.modal.confirmBtn + " ]"
		xBtn := "[ " + xMark + m.modal.cancelBtn + " ]"
		if m.modal.confirmFocus == 0 {
			cBtn = m.theme.Title.Render(cBtn)
			xBtn = m.theme.Dim.Render(xBtn)
		} else {
			cBtn = m.theme.Dim.Render(cBtn)
			xBtn = m.theme.Title.Render(xBtn)
		}
		body = append(body, "  "+cBtn+"    "+xBtn)
		body = append(body, "", m.theme.Dim.Render("  [←/→]Switch  [Enter/y]Confirm  [Esc/n]Cancel"))

	case modalAddProfile:
		title = m.theme.Title.Render(m.icons.Profiles + " Add Subscription / Local Profile")
		p0, p1, p2 := "  ", "  ", "  "
		if m.modal.addFocus == 0 {
			p0 = "▸ "
		} else if m.modal.addFocus == 1 {
			p1 = "▸ "
		} else {
			p2 = "▸ "
		}
		chk := "[ ]"
		if m.modal.setActive {
			chk = "[✓]"
		}
		body = append(body,
			fmt.Sprintf("%sName:               %s", p0, m.modal.nameInput.View(innerW-22, m.theme)),
			fmt.Sprintf("%sSource (URL/Path):  %s", p1, m.modal.sourceInput.View(innerW-22, m.theme)),
			fmt.Sprintf("%sActivate now:       %s Set as current profile & reload", p2, chk),
			"",
			m.theme.Dim.Render("  [Tab/↑↓]Switch  [Space]Toggle  [Enter]Confirm  [Esc]Cancel"),
		)

	case modalConnDetail:
		c := m.modal.conn
		title = m.theme.Title.Render(fmt.Sprintf("%s Connection Details: %s", m.icons.Conns, truncateVisual(c.ID, 24)))
		host := c.Metadata.Host
		if host == "" {
			host = c.Metadata.DestinationIP
		}
		if c.Metadata.DestinationPort != "" {
			host += ":" + c.Metadata.DestinationPort
		}
		destIP := c.Metadata.DestinationIP
		if c.Metadata.DestinationPort != "" {
			destIP += ":" + c.Metadata.DestinationPort
		}
		src := c.Metadata.SourceIP
		if c.Metadata.SourcePort != "" {
			src += ":" + c.Metadata.SourcePort
		}
		rule := c.Rule
		if c.RulePayload != "" {
			rule += " (" + c.RulePayload + ")"
		}
		chain := strings.Join(c.Chains, " -> ")
		if chain == "" {
			chain = "-"
		}
		upRate, downRate := m.connRateForID(c.ID)
		dur := obs.FormatDuration(c.Start, time.Now())
		closeMark, backMark := "  ", "  "
		if m.modal.connBtnFocus == 0 {
			closeMark = "▸ "
		} else {
			backMark = "▸ "
		}
		closeBtn := "[ " + closeMark + "Close Connection (x) ]"
		backBtn := "[ " + backMark + "Back (Esc) ]"
		if m.modal.connBtnFocus == 0 {
			closeBtn = m.theme.Red.Render(closeBtn)
			backBtn = m.theme.Dim.Render(backBtn)
		} else {
			closeBtn = m.theme.Dim.Render(closeBtn)
			backBtn = m.theme.Title.Render(backBtn)
		}
		body = append(body,
			fmt.Sprintf("Host:     %s", truncateVisual(host, innerW-12)),
			fmt.Sprintf("Dest IP:  %s (%s · %s)", destIP, c.Metadata.Network, c.Metadata.Type),
			fmt.Sprintf("Source:   %s", src),
			fmt.Sprintf("Rule:     %s", truncateVisual(rule, innerW-12)),
			fmt.Sprintf("Chain:    %s", truncateVisual(chain, innerW-12)),
			fmt.Sprintf("Rate:     ▲ %s   ▼ %s", obs.FormatRate(upRate), obs.FormatRate(downRate)),
			fmt.Sprintf("Traffic:  ▲ %s   ▼ %s  (uptime %s)", obs.FormatBytes(c.Upload), obs.FormatBytes(c.Download), dur),
			"",
			"  "+closeBtn+"    "+backBtn,
			"",
			m.theme.Dim.Render("  [←/→]Switch  [Enter]Select  [x]Close  [Esc]Back"),
		)

	case modalTextEdit:
		title = m.theme.Title.Render(m.icons.Files + " Edit: " + m.modal.editLabel)
		body = append(body,
			m.theme.Dim.Render(m.modal.editHint),
			"",
			"> "+m.modal.editInput.View(innerW-4, m.theme),
			"",
			m.theme.Dim.Render("  [Enter] Confirm     [Esc] Cancel"),
		)

	case modalListEditor:
		title = m.theme.Title.Render(m.icons.Proxy + " " + m.modal.listTitle)
		if len(m.modal.listItems) == 0 {
			body = append(body, m.theme.Dim.Render("  (List empty; press [a] to add)"))
		} else {
			maxRows := min(10, max(maxH-14, 4))
			start, end := scrollWindow(m.modal.listCursor, len(m.modal.listItems), maxRows)
			for i := start; i < end; i++ {
				item := m.modal.listItems[i]
				mark := "  "
				if i == m.modal.listCursor {
					mark = "▸ "
				}
				if m.modal.listFieldID == "proxy.services" {
					chk := "[ ]"
					if m.modal.listSelected[item] {
						chk = "[✓]"
					}
					body = append(body, fmt.Sprintf("%s%s %s", mark, chk, item))
				} else {
					body = append(body, fmt.Sprintf("%s%d. %s", mark, i+1, item))
				}
			}
		}
		if m.modal.listAdding {
			body = append(body, "", "Add: "+m.modal.editInput.View(innerW-8, m.theme), m.theme.Dim.Render("  [Enter] Add  [Esc] Cancel"))
		} else if m.modal.listFieldID == "proxy.services" {
			body = append(body, "", m.theme.Dim.Render("  [j/k]Move [Space/l]Toggle [a]Add [h/Esc]Back"))
		} else {
			body = append(body, "", m.theme.Dim.Render("  [j/k]Move [a]Add [l/Enter]Edit [x]Delete [h/Esc]Back"))
		}

	case modalActionMenu:
		title = m.theme.Title.Render(m.modal.menuTitle)
		if len(m.modal.menuItems) == 0 {
			body = append(body, m.theme.Dim.Render("  (No actions available)"))
		} else {
			for i, it := range m.modal.menuItems {
				mark := "  "
				if i == m.modal.menuCursor && !it.Disabled {
					mark = "▸ "
				}
				rightMeta := ""
				if it.Hint != "" {
					rightMeta = "(" + it.Hint + ")"
				}
				if it.Key != "" {
					keyDisp := it.Key
					if keyDisp == "enter" {
						keyDisp = "Enter"
					}
					if rightMeta != "" {
						rightMeta += " "
					}
					rightMeta += "[" + keyDisp + "]"
				}
				rightW := lipgloss.Width(rightMeta)
				labelW := max(innerW-len(mark)-rightW-2, 10)
				labelTxt := padRightVisual(truncateVisual(it.Label, labelW), labelW)
				switch {
				case it.Disabled:
					labelTxt = m.theme.Dim.Render(labelTxt)
				case it.Danger:
					labelTxt = m.theme.Red.Render(labelTxt)
				case i == m.modal.menuCursor:
					labelTxt = m.theme.Title.Render(labelTxt)
				}
				row := mark + labelTxt
				if rightMeta != "" {
					row += "  " + m.theme.Dim.Render(rightMeta)
				}
				body = append(body, row)
			}
		}
		body = append(body, "", m.theme.Dim.Render("  [↑/↓]Select  [Enter]Run  [Esc]Cancel"))

	case modalHelp:
		title = m.theme.Title.Render(m.icons.Inspect + " clashctl TUI Help   [Esc/?] Close")
		helpLines := []string{
			m.theme.Bold.Render("[Core Navigation (All Tabs)]"),
			"  1..5 / Tab Jump or cycle tabs (Shift+Tab reverses)",
			"  ↑ / ↓ (j/k)Move cursor or scroll (g/G top/bottom, Ctrl+d/u page)",
			"  ← / → (h/l)Switch pane, sub-view, or modal button",
			"  Enter      Confirm, switch node, or open Action Menu",
			"  Space      Open contextual Action Menu anywhere",
			"  Esc        Back / cancel / close menu / clear error toast",
			m.theme.Bold.Render("[Global Controls]"),
			"  Ctrl+T     Toggle TUN mode (verifies root & reads back)",
			"  Ctrl+R     Rebuild runtime config & restart core (S: start offline)",
			"  ? / q      Toggle help / Quit TUI",
			m.theme.Bold.Render("[Tab Shortcuts (see Space menu for full actions)]"),
			"  Overview:  d Doctor (f Fix, F FlushDNS) | m Mode | p SysProxy | t TUN | r Probe",
			"  Proxies:   / Search | Enter Use | t Test | T Group | s Sort | S Start(offline)",
			"  Profiles:  Enter Actions | u/U Update | i Interval | a Add | d Diff | b/B Backup | e Merge | x Del",
			"  Inspect:   ←/→ Conns/Logs | / Filter | s Sort | n Proto | x/X Close | p Pause | v Level | C Clear",
			"  Settings:  Changes auto-save; Enter/Space edits or runs action rows",
			m.theme.Bold.Render("[Process Resource Thresholds]"),
			"  CPU:       < 20% White (OK) | 20%~60% Yellow (High) | >= 60% Red (Crit)",
			"  MEM:       < 150 MiB White (OK) | 150~400 MiB Yellow (High) | >= 400 MiB Red (Crit)",
		}
		vis := min(len(helpLines), max(maxH-10, 6))
		maxScroll := max(len(helpLines)-vis, 0)
		if m.modal.helpScroll > maxScroll {
			m.modal.helpScroll = maxScroll
		}
		start := clamp(m.modal.helpScroll, 0, maxScroll)
		end := min(start+vis, len(helpLines))
		body = append(body, helpLines[start:end]...)
	}

	var out []string
	out = append(out, padRightVisual(truncateVisual(title, innerW), innerW))
	out = append(out, m.theme.Dim.Render(strings.Repeat("─", innerW)))
	for _, line := range body {
		out = append(out, padRightVisual(truncateVisual(line, innerW), innerW))
	}

	box := m.theme.ModalBox.Width(boxW - 2).Render(strings.Join(out, "\n"))
	return lipgloss.Place(maxW, maxH, lipgloss.Center, lipgloss.Center, box)
}
