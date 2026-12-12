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
)

type modalState struct {
	kind modalKind

	// modalConfirm
	title      string
	lines      []string
	action     confirmAction
	payload    string
	confirmBtn string
	cancelBtn  string

	// modalAddProfile
	nameInput   textInput
	sourceInput textInput
	setActive   bool
	addFocus    int // 0=name, 1=source, 2=setActive

	// modalConnDetail
	conn mihomo.Connection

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

	// modalHelp
	helpScroll int
}

func (m *Model) openConfirmModal(title string, lines []string, action confirmAction, payload string) {
	m.modal = modalState{
		kind:       modalConfirm,
		title:      title,
		lines:      lines,
		action:     action,
		payload:    payload,
		confirmBtn: "y / Enter Confirm",
		cancelBtn:  "n / Esc Cancel",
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
		kind: modalConnDetail,
		conn: c,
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
	case modalHelp:
		return m.handleHelpModalKey(msg)
	default:
		m.closeModal()
		return m, nil
	}
}

func (m Model) handleConfirmModalKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y", "enter":
		action := m.modal.action
		payload := m.modal.payload
		m.closeModal()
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
		}
		return m, nil
	case "n", "N", "h", "left", "esc", "ctrl+c":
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
		if m.modal.addFocus < 2 && strings.TrimSpace(m.modal.sourceInput.Value) == "" {
			m.modal.addFocus++
			m.syncAddProfileFocus()
			return m, nil
		}
		name := strings.TrimSpace(m.modal.nameInput.Value)
		src := strings.TrimSpace(m.modal.sourceInput.Value)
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
		case "h":
			m.closeModal()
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
	case "h", "left", "esc", "q":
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
				m.syncListModalToSettings()
			}
			return m, nil
		}
		m.modal.editInput.HandleKey(msg)
		return m, nil
	}

	switch msg.String() {
	case "h", "left", "esc":
		m.syncListModalToSettings()
		m.closeModal()
		return m, nil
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
			m.syncListModalToSettings()
			return m, nil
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
			m.syncListModalToSettings()
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) syncListModalToSettings() {
	if m.settings.working == nil {
		return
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
		body = append(body, m.theme.Bold.Render(fmt.Sprintf("  [ %s ]    [ %s ]", m.modal.confirmBtn, m.modal.cancelBtn)))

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
			fmt.Sprintf("%sName:            %s", p0, m.modal.nameInput.View(innerW-20, m.theme)),
			fmt.Sprintf("%sSource (URL/Path):%s", p1, m.modal.sourceInput.View(innerW-20, m.theme)),
			fmt.Sprintf("%sActivate now:    %s Set as current profile & reload", p2, chk),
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
		body = append(body,
			fmt.Sprintf("Host:     %s", truncateVisual(host, innerW-12)),
			fmt.Sprintf("Dest IP:  %s (%s · %s)", destIP, c.Metadata.Network, c.Metadata.Type),
			fmt.Sprintf("Source:   %s", src),
			fmt.Sprintf("Rule:     %s", truncateVisual(rule, innerW-12)),
			fmt.Sprintf("Chain:    %s", truncateVisual(chain, innerW-12)),
			fmt.Sprintf("Rate:     ▲ %s   ▼ %s", obs.FormatRate(upRate), obs.FormatRate(downRate)),
			fmt.Sprintf("Traffic:  ▲ %s   ▼ %s  (uptime %s)", obs.FormatBytes(c.Upload), obs.FormatBytes(c.Download), dur),
			"",
			m.theme.Dim.Render("          [x] Close connection      [h / Esc] Back"),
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

	case modalHelp:
		title = m.theme.Title.Render(m.icons.Inspect + " clashctl TUI Help   [h/Esc/?] Close")
		helpLines := []string{
			m.theme.Bold.Render("[Tab Navigation]"),
			"  1..5       Jump to Overview/Proxies/Profiles/Inspect/Settings",
			"  ←/→/Tab    Cycle tabs (Shift+Tab reverses)",
			m.theme.Bold.Render("[Vim Hierarchy (All Tabs)]"),
			"  j / k      Move down / up (with viewport scroll)",
			"  l / Enter  Open submenu / right pane / details / edit",
			"  h / Esc    Back to parent / left pane / close modal",
			"  g / G      Jump to top / bottom (Ctrl+d/u half-page)",
			m.theme.Bold.Render("[Global Controls]"),
			"  Ctrl+T     Toggle TUN mode (verifies root & reads back)",
			"  Ctrl+R     Rebuild runtime config & restart core (S: start)",
			"  ? / q      Toggle help / Quit TUI",
			m.theme.Bold.Render("[Tab Shortcuts]"),
			"  Overview:  d Doctor | m Mode | p SysProxy | t TUN | r Probe",
			"  Proxies:   / Search | Enter Use | t Test | T Group | s Sort",
			"  Profiles:  Enter Activate | u/U Update | a Add | x Del | d Diff | b/B Backup | e Merge",
			"  Inspect:   / Filter | s Sort | x/X Close | v Level | Space Pause | C Clear",
			"  Settings:  Space Toggle | Ctrl+S Save | a Re-apply | E/D/K Service",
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
