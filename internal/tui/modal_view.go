package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/obs"
)

func (m Model) renderInlineConfirmFooter(width int) string {
	detail := ""
	if len(m.modal.lines) > 0 {
		detail = " — " + m.modal.lines[0]
	}
	prompt := m.theme.Yellow.Render("! ") + m.theme.Bold.Render(m.modal.title) + m.theme.Dim.Render(detail)
	line1 := " " + truncateVisual(prompt, max(width-2, 12))

	confirmLbl := "[y]" + "Confirm"
	cancelLbl := "[n/Esc]" + "Cancel"
	var btns string
	if m.modal.confirmFocus == 0 {
		btns = m.theme.Red.Bold(true).Render("▸ "+confirmLbl) + "   " + m.theme.Dim.Render("  "+cancelLbl)
	} else {
		btns = m.theme.Dim.Render("  "+confirmLbl) + "   " + m.theme.Title.Render("▸ "+cancelLbl)
	}
	navHint := m.theme.Dim.Render("[←/→]Select  [Enter]Apply  [y/n]")
	gap := width - lipgloss.Width(" "+btns) - lipgloss.Width(navHint) - 1
	var line2 string
	if gap >= 2 {
		line2 = " " + btns + strings.Repeat(" ", gap) + navHint
	} else {
		line2 = " " + btns
	}
	return line1 + "\n" + line2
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
			"  Overview:  Space Menu | d Doctor (f Fix, F FlushDNS) | m Mode | p Proxy | t TUN | r Probe",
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
