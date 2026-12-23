package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"clashctl/internal/mihomo"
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
		if strings.HasPrefix(fieldID, "profile.rename:") {
			return m.applyProfileRenameEdit(strings.TrimPrefix(fieldID, "profile.rename:"), val)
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
	case "overview":
		switch item.ID {
		case "start_core":
			m.setToast("Starting mihomo core...", toastInfo)
			return m, m.startCoreCmd()
		case "doctor":
			return m.enterDoctor()
		case "cycle_mode":
			return m, m.cycleModeCmd()
		case "toggle_proxy":
			return m, m.toggleSysProxyCmd()
		case "toggle_tun":
			return m, m.toggleTunCmd()
		case "probe":
			if !m.snap.Probing {
				m.snap.Probing = true
				m.overview.probeManual = true
				m.setToast("Probing 4 sites...", toastInfo)
				return m, tea.Batch(m.runProbesCmdWith(true), m.syncSpinner())
			}
		case "flush_dns":
			m.setToast("Flushing FakeIP & DNS cache...", toastInfo)
			return m, m.flushDNSCmd()
		}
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
		case "rename":
			return m.openProfileRenameModalByName(target)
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
