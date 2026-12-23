package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"clashctl/internal/autonomy"
	"clashctl/internal/config"
	"clashctl/internal/mihomo"
	"clashctl/internal/obs"
	"clashctl/internal/profile"
)

type profilesState struct {
	focus       paneFocus
	items       []profile.ProfileSummary
	options     map[string]config.ProfileOption
	currentName string
	cursor      int

	backups      []profile.BackupInfo
	backupCursor int

	inDiff       bool
	diffFromLeft bool
	diffTarget   string
	diffLines    []string
	diffScroll   int

	updating bool
	loadErr  string
}

type profilesLoadedMsg struct {
	items       []profile.ProfileSummary
	options     map[string]config.ProfileOption
	currentName string
	backups     []profile.BackupInfo
	err         error
}

type profileDiffLoadedMsg struct {
	backupName string
	diff       *profile.DiffResult
	err        error
}

type editorFinishedMsg struct {
	path string
	err  error
	hint string
}

func (m Model) handleProfilesKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.profiles.inDiff {
		switch msg.String() {
		case "h", "left", "esc":
			m.profiles.inDiff = false
			if m.profiles.diffFromLeft {
				m.profiles.focus = paneLeft
				m.profiles.diffFromLeft = false
			}
			return m, nil
		case "j", "down":
			m.profiles.diffScroll++
		case "k", "up":
			if m.profiles.diffScroll > 0 {
				m.profiles.diffScroll--
			}
		case "g":
			m.profiles.diffScroll = 0
		case "G":
			m.profiles.diffScroll = max(len(m.profiles.diffLines)-1, 0)
		case "ctrl+d":
			m.profiles.diffScroll += 8
		case "ctrl+u":
			m.profiles.diffScroll = max(m.profiles.diffScroll-8, 0)
		case "B":
			if m.profiles.diffTarget != "" {
				m.openConfirmModal(
					"Restore Backup",
					[]string{fmt.Sprintf("Restore configuration from backup %q?", m.profiles.diffTarget), "Syntax will be validated and hot-reloaded if core is online."},
					confirmRestoreBackup,
					m.profiles.diffTarget,
				)
			}
		}
		return m, nil
	}

	if m.profiles.focus == paneLeft {
		totalLeft := m.profilesLeftItemCount()
		switch msg.String() {
		case "j", "down":
			if m.profiles.cursor < totalLeft-1 {
				m.profiles.cursor++
			}
		case "k", "up":
			if m.profiles.cursor > 0 {
				m.profiles.cursor--
			}
		case "g":
			m.profiles.cursor = 0
		case "G":
			if totalLeft > 0 {
				m.profiles.cursor = totalLeft - 1
			}
		case "l", "right":
			if len(m.profiles.items) > 0 {
				m.profiles.focus = paneRight
			}
		case "enter", " ":
			if m.profiles.cursor == len(m.profiles.items) {
				m.openAddProfileModal()
				return m, nil
			}
			if p, ok := m.cursorProfile(); ok {
				m.openProfileActionMenu(p)
			}
		case "u":
			if p, ok := m.selectedProfile(); ok {
				return m.updateProfileByName(p.Name)
			}
		case "U":
			m.profiles.updating = true
			m.setToast("Updating all remote subscriptions...", toastInfo)
			return m, tea.Batch(m.updateAllProfilesCmd(), m.syncSpinner())
		case "a":
			m.openAddProfileModal()
		case "x":
			if p, ok := m.selectedProfile(); ok {
				m.promptDeleteProfile(p.Name)
			}
		case "d":
			m.profiles.diffFromLeft = true
			return m, m.openProfileDiffCmd("")
		case "b":
			m.setToast("Creating config backup...", toastInfo)
			return m, m.createBackupCmd()
		case "B":
			if bName := m.selectedBackupName(); bName != "" {
				m.promptRestoreBackup(bName)
			} else {
				m.setToast("No backup snapshots available", toastWarn)
			}
		case "e":
			return m, m.openMergeEditorCmd()
		case "i":
			if p, ok := m.selectedProfile(); ok {
				return m.openProfileIntervalModal(p)
			}
		case "R":
			if p, ok := m.selectedProfile(); ok {
				return m.openProfileRenameModal(p)
			}
		case "r":
			return m, m.loadProfilesCmd()
		}
		return m, nil
	}

	// paneRight (backup list & details)
	switch msg.String() {
	case "h", "left", "esc":
		m.profiles.focus = paneLeft
	case "j", "down":
		if m.profiles.backupCursor < len(m.profiles.backups)-1 {
			m.profiles.backupCursor++
		}
	case "k", "up":
		if m.profiles.backupCursor > 0 {
			m.profiles.backupCursor--
		}
	case "l", "right", "enter", " ":
		if bName := m.selectedBackupName(); bName != "" {
			m.openBackupActionMenu(bName)
		} else {
			m.setToast("No backup snapshots available; press [b] to create", toastInfo)
		}
	case "d":
		m.profiles.diffFromLeft = false
		if bName := m.selectedBackupName(); bName != "" {
			return m, m.openProfileDiffCmd(bName)
		}
		return m, m.openProfileDiffCmd("")
	case "b":
		m.setToast("Creating config backup...", toastInfo)
		return m, m.createBackupCmd()
	case "B":
		if bName := m.selectedBackupName(); bName != "" {
			m.promptRestoreBackup(bName)
		}
	case "e":
		return m, m.openMergeEditorCmd()
	}
	return m, nil
}

func (m Model) profilesLeftItemCount() int {
	return len(m.profiles.items) + 1 // + Add Profile (use [U] to update all)
}

func (m Model) cursorProfile() (profile.ProfileSummary, bool) {
	if len(m.profiles.items) == 0 || m.profiles.cursor < 0 || m.profiles.cursor >= len(m.profiles.items) {
		return profile.ProfileSummary{}, false
	}
	return m.profiles.items[m.profiles.cursor], true
}

func (m Model) selectedProfile() (profile.ProfileSummary, bool) {
	if p, ok := m.cursorProfile(); ok {
		return p, true
	}
	if len(m.profiles.items) == 0 {
		return profile.ProfileSummary{}, false
	}
	for _, it := range m.profiles.items {
		if it.IsCurrent {
			return it, true
		}
	}
	return m.profiles.items[0], true
}

func (m *Model) openProfileActionMenu(p profile.ProfileSummary) {
	statusTag := p.Type
	if p.IsCurrent {
		statusTag += " · Active"
	}
	updateDisabled := p.Type != "remote"
	updateHint := ""
	if updateDisabled {
		updateHint = "local"
	}
	m.openActionMenu(
		fmt.Sprintf("%s %s (%s)", m.icons.Profiles, truncateVisual(p.Name, 22), statusTag),
		"profile",
		p.Name,
		[]actionMenuItem{
			{ID: "activate", Label: "Activate & Reload Profile", Key: "enter"},
			{ID: "update", Label: "Update Subscription", Key: "u", Disabled: updateDisabled, Hint: updateHint},
			{ID: "rename", Label: "Rename Profile", Key: "R"},
			{ID: "interval", Label: "Set Auto-Update Interval", Key: "i", Disabled: updateDisabled, Hint: updateHint},
			{ID: "diff", Label: "Diff vs Latest Backup", Key: "d"},
			{ID: "backup", Label: "Create Config Backup", Key: "b"},
			{ID: "merge", Label: "Edit Merge.yaml ($EDITOR)", Key: "e"},
			{ID: "delete", Label: "Delete Profile", Key: "x", Danger: true},
		},
	)
}

func (m *Model) openBackupActionMenu(bName string) {
	m.openActionMenu(
		fmt.Sprintf("%s Backup: %s", m.icons.Backup, truncateVisual(bName, 24)),
		"backup",
		bName,
		[]actionMenuItem{
			{ID: "diff", Label: "View Diff vs Current", Key: "d"},
			{ID: "restore", Label: "Restore This Backup", Key: "B", Danger: true},
			{ID: "backup", Label: "Create New Backup", Key: "b"},
		},
	)
}

func (m Model) activateProfileByName(name string) (Model, tea.Cmd) {
	if name == "" {
		return m, nil
	}
	m.setToast(fmt.Sprintf("Activating %q and reloading...", name), toastInfo)
	return m, m.useProfileCmd(name)
}

func (m Model) updateProfileByName(name string) (Model, tea.Cmd) {
	if name == "" {
		return m, nil
	}
	m.profiles.updating = true
	m.setToast(fmt.Sprintf("Updating %q...", name), toastInfo)
	return m, tea.Batch(m.updateProfileCmd(name), m.syncSpinner())
}

type profileIntervalSetter interface {
	SetInterval(name string, intervalMin int) (*config.Profile, error)
}

type profileRenamer interface {
	Rename(oldName, newName string) (*config.Profile, error)
}

func (m Model) openProfileRenameModal(p profile.ProfileSummary) (Model, tea.Cmd) {
	m.openTextEditModal(
		"profile.rename:"+p.Name,
		"Rename Profile ("+p.Name+")",
		"Enter new name (keeps YAML, options & quota)",
		p.Name,
	)
	return m, nil
}

func (m Model) openProfileRenameModalByName(name string) (Model, tea.Cmd) {
	for _, it := range m.profiles.items {
		if it.Name == name {
			return m.openProfileRenameModal(it)
		}
	}
	return m, nil
}

func (m Model) applyProfileRenameEdit(oldName, rawVal string) (Model, tea.Cmd) {
	newName := strings.TrimSpace(rawVal)
	if newName == "" {
		m.setToast("Profile name must not be empty", toastErr)
		return m, nil
	}
	if newName == oldName {
		return m, nil
	}
	profMgr := m.deps.Profile
	profilesFile := m.deps.Paths.ProfilesFile
	autonomyFile := m.deps.Paths.AutonomyStateFile
	return m, func() tea.Msg {
		if renamer, ok := profMgr.(profileRenamer); ok && profMgr != nil {
			if _, err := renamer.Rename(oldName, newName); err != nil {
				return actionResultMsg{toast: "Rename failed: " + err.Error(), kind: toastErr}
			}
		} else {
			pf, err := config.LoadProfiles(profilesFile)
			if err != nil {
				return actionResultMsg{toast: "Load profiles failed: " + err.Error(), kind: toastErr}
			}
			p, idx := pf.Find(oldName)
			if idx < 0 {
				return actionResultMsg{toast: fmt.Sprintf("Profile %q not found", oldName), kind: toastErr}
			}
			if _, dupIdx := pf.Find(newName); dupIdx >= 0 {
				return actionResultMsg{toast: fmt.Sprintf("Profile %q already exists", newName), kind: toastErr}
			}
			wasCurrent := pf.Current == p.Name
			p.Name = newName
			if wasCurrent {
				pf.Current = newName
			}
			if err := config.SaveProfiles(profilesFile, pf); err != nil {
				return actionResultMsg{toast: "Save profiles failed: " + err.Error(), kind: toastErr}
			}
			if autonomyFile != "" {
				_ = autonomy.UpdateState(autonomyFile, func(st *autonomy.State) {
					if st.Subscriptions == nil {
						return
					}
					if sub, ok := st.Subscriptions[oldName]; ok {
						st.Subscriptions[newName] = sub
						delete(st.Subscriptions, oldName)
					}
				})
			}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Renamed %q -> %q", oldName, newName),
			kind:          toastSuccess,
			reloadProfile: true,
		}
	}
}

func (m Model) openProfileIntervalModal(p profile.ProfileSummary) (Model, tea.Cmd) {
	if p.Type != "remote" {
		m.setToast("Auto-update interval applies only to remote profiles", toastWarn)
		return m, nil
	}
	cur := "default"
	if p.OptionIntervalMin < 0 {
		cur = "off"
	} else if p.OptionIntervalMin > 0 {
		cur = strconv.Itoa(p.OptionIntervalMin)
	}
	m.openTextEditModal(
		"profile.interval:"+p.Name,
		"Auto-Update Interval ("+p.Name+")",
		"Minutes (15..43200), 'default' (global), or 'off'",
		cur,
	)
	return m, nil
}

func (m Model) openProfileIntervalModalByName(name string) (Model, tea.Cmd) {
	for _, it := range m.profiles.items {
		if it.Name == name {
			return m.openProfileIntervalModal(it)
		}
	}
	return m, nil
}

func (m Model) applyProfileIntervalEdit(name, rawVal string) (Model, tea.Cmd) {
	s := strings.ToLower(strings.TrimSpace(rawVal))
	var intervalMin int
	switch s {
	case "", "default", "global":
		intervalMin = 0
	case "off", "disable", "disabled":
		intervalMin = -1
	default:
		v, err := strconv.Atoi(s)
		if err != nil {
			m.setToast("Interval must be minutes (15..43200), 'default', or 'off'", toastErr)
			return m, nil
		}
		if err := config.ValidateProfileIntervalMin(v); err != nil {
			m.setToast(err.Error(), toastErr)
			return m, nil
		}
		intervalMin = v
	}

	profMgr := m.deps.Profile
	profilesFile := m.deps.Paths.ProfilesFile
	return m, func() tea.Msg {
		if setter, ok := profMgr.(profileIntervalSetter); ok && profMgr != nil {
			if _, err := setter.SetInterval(name, intervalMin); err != nil {
				return actionResultMsg{toast: "Set interval failed: " + err.Error(), kind: toastErr}
			}
		} else {
			pf, err := config.LoadProfiles(profilesFile)
			if err != nil {
				return actionResultMsg{toast: "Load profiles failed: " + err.Error(), kind: toastErr}
			}
			p, idx := pf.Find(name)
			if idx < 0 {
				return actionResultMsg{toast: fmt.Sprintf("Profile %q not found", name), kind: toastErr}
			}
			p.Option.UpdateInterval = intervalMin
			if err := config.SaveProfiles(profilesFile, pf); err != nil {
				return actionResultMsg{toast: "Save profiles failed: " + err.Error(), kind: toastErr}
			}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Updated auto-update interval for %q", name),
			kind:          toastSuccess,
			reloadProfile: true,
		}
	}
}

func (m *Model) promptDeleteProfile(name string) {
	for _, it := range m.profiles.items {
		if it.Name == name {
			m.openConfirmModal(
				"Delete Profile",
				[]string{
					fmt.Sprintf("Delete profile %q?", it.Name),
					fmt.Sprintf("(File %s will be permanently removed)", it.File),
				},
				confirmDeleteProfile,
				it.Name,
			)
			return
		}
	}
}

func (m *Model) promptRestoreBackup(bName string) {
	if bName == "" {
		return
	}
	m.openConfirmModal(
		"Restore Backup",
		[]string{fmt.Sprintf("Restore configuration from backup %q?", bName)},
		confirmRestoreBackup,
		bName,
	)
}

func (m Model) selectedBackupName() string {
	if len(m.profiles.backups) == 0 {
		return ""
	}
	idx := clamp(m.profiles.backupCursor, 0, len(m.profiles.backups)-1)
	return m.profiles.backups[idx].Name
}

func (m Model) loadProfilesCmd() tea.Cmd {
	profMgr := m.deps.Profile
	paths := m.deps.Paths
	return func() tea.Msg {
		if profMgr == nil {
			return profilesLoadedMsg{err: fmt.Errorf("profile manager unavailable")}
		}
		items, err := profMgr.List()
		if err != nil {
			return profilesLoadedMsg{err: err}
		}
		opts := make(map[string]config.ProfileOption, len(items))
		var curName string
		if pf, err := config.LoadProfiles(paths.ProfilesFile); err == nil && pf != nil {
			curName = pf.Current
			for _, p := range pf.Profiles {
				opts[p.Name] = p.Option
			}
		}
		if curName == "" {
			for _, it := range items {
				if it.IsCurrent {
					curName = it.Name
					break
				}
			}
		}
		backups, _ := profile.ListBackups(paths.BackupsDir)
		return profilesLoadedMsg{
			items:       items,
			options:     opts,
			currentName: curName,
			backups:     backups,
		}
	}
}

func (m Model) handleProfilesLoaded(msg profilesLoadedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		m.profiles.loadErr = msg.err.Error()
		return m, nil
	}
	m.profiles.loadErr = ""
	m.profiles.items = msg.items
	m.profiles.options = msg.options
	m.profiles.currentName = msg.currentName
	m.profiles.backups = msg.backups
	m.profiles.cursor = clamp(m.profiles.cursor, 0, max(m.profilesLeftItemCount()-1, 0))
	m.profiles.backupCursor = clamp(m.profiles.backupCursor, 0, max(len(msg.backups)-1, 0))
	return m, nil
}

func (m Model) useProfileCmd(name string) tea.Cmd {
	profMgr := m.deps.Profile
	ctx := m.ctx
	return func() tea.Msg {
		if profMgr == nil {
			return actionResultMsg{toast: "profile manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := profMgr.Use(callCtx, name, false); err != nil {
			return actionResultMsg{toast: fmt.Sprintf("Switch profile %q failed: %v", name, err), kind: toastErr}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Activated profile -> %s", name),
			kind:          toastSuccess,
			reloadProfile: true,
			reloadProxies: true,
			refreshFast:   true,
		}
	}
}

func (m Model) profileUpdateTimeout(count int) time.Duration {
	perSub := 60 * time.Second
	cfg := m.settings.working
	if cfg == nil {
		cfg = m.deps.Config
	}
	if cfg != nil && cfg.Subscription.TimeoutSec > 0 {
		perSub = time.Duration(cfg.Subscription.TimeoutSec) * time.Second
	}
	if count < 1 {
		count = 1
	}
	// Allow time for direct probe (capped at 10s in auto mode) + full proxy fallback + reload.
	budget := time.Duration(count)*(perSub+15*time.Second) + 15*time.Second
	if budget < 90*time.Second {
		budget = 90 * time.Second
	}
	if budget > 5*time.Minute {
		budget = 5 * time.Minute
	}
	return budget
}

func (m Model) updateProfileCmd(name string) tea.Cmd {
	profMgr := m.deps.Profile
	ctx := m.ctx
	timeout := m.profileUpdateTimeout(1)
	return func() tea.Msg {
		if profMgr == nil {
			return actionResultMsg{toast: "profile manager unavailable", kind: toastErr, clearProfileUpdating: true}
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err := profMgr.Update(callCtx, name, profile.UpdateOptions{})
		if err != nil {
			return actionResultMsg{toast: fmt.Sprintf("Update %q failed: %v", name, err), kind: toastErr, clearProfileUpdating: true}
		}
		return actionResultMsg{
			toast:                fmt.Sprintf("Updated %s (%d -> %d nodes)", res.Name, res.OldNodes, res.NewNodes),
			kind:                 toastSuccess,
			reloadProfile:        true,
			reloadProxies:        res.Reloaded,
			clearProfileUpdating: true,
		}
	}
}

func (m Model) updateAllProfilesCmd() tea.Cmd {
	profMgr := m.deps.Profile
	ctx := m.ctx
	remoteCount := 0
	for _, it := range m.profiles.items {
		if it.Type == "remote" {
			remoteCount++
		}
	}
	timeout := m.profileUpdateTimeout(remoteCount)
	return func() tea.Msg {
		if profMgr == nil {
			return actionResultMsg{toast: "profile manager unavailable", kind: toastErr, clearProfileUpdating: true}
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		results, err := profMgr.UpdateAll(callCtx, profile.UpdateOptions{})
		if err != nil {
			return actionResultMsg{toast: "Update all failed: " + err.Error(), kind: toastErr, reloadProfile: true, clearProfileUpdating: true}
		}
		return actionResultMsg{
			toast:                fmt.Sprintf("Updated %d remote profiles", len(results)),
			kind:                 toastSuccess,
			reloadProfile:        true,
			reloadProxies:        true,
			clearProfileUpdating: true,
		}
	}
}

func (m Model) addProfileCmd(name, source string, setActive bool) tea.Cmd {
	profMgr := m.deps.Profile
	ctx := m.ctx
	return func() tea.Msg {
		if profMgr == nil {
			return actionResultMsg{toast: "profile manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		p, err := profMgr.Add(callCtx, name, source, setActive, profile.DownloadOptions{})
		if err != nil {
			return actionResultMsg{toast: "Add profile failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Added profile %q (%s)", p.Name, p.Type),
			kind:          toastSuccess,
			reloadProfile: true,
			reloadProxies: setActive,
		}
	}
}

func (m Model) deleteProfileCmd(name string) tea.Cmd {
	profMgr := m.deps.Profile
	ctx := m.ctx
	return func() tea.Msg {
		if profMgr == nil {
			return actionResultMsg{toast: "profile manager unavailable", kind: toastErr}
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := profMgr.Remove(callCtx, name, true); err != nil {
			return actionResultMsg{toast: fmt.Sprintf("Delete %q failed: %v", name, err), kind: toastErr}
		}
		return actionResultMsg{
			toast:         fmt.Sprintf("Deleted profile %q", name),
			kind:          toastSuccess,
			reloadProfile: true,
		}
	}
}

func (m Model) createBackupCmd() tea.Cmd {
	paths := m.deps.Paths
	items := append([]profile.ProfileSummary(nil), m.profiles.items...)
	return func() tea.Msg {
		var activeFile string
		for _, it := range items {
			if it.IsCurrent {
				activeFile = it.File
				break
			}
		}
		info, err := profile.CreateBackup(paths, activeFile)
		if err != nil {
			return actionResultMsg{toast: "Backup failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{
			toast:         "Backup created: " + info.Name,
			kind:          toastSuccess,
			reloadProfile: true,
		}
	}
}

type profileReloaderAdapter struct {
	client mihomo.Client
}

func (p profileReloaderAdapter) PutConfigs(ctx context.Context, path string, force bool) error {
	return p.client.PutConfigs(ctx, path, force)
}

func (p profileReloaderAdapter) IsRunning(ctx context.Context) bool {
	_, err := p.client.Version(ctx)
	return err == nil
}

func (m Model) restoreBackupCmd(backupName string) tea.Cmd {
	paths := m.deps.Paths
	client := m.deps.Client
	validate := m.deps.ValidateConfig
	ctx := m.ctx
	return func() tea.Msg {
		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var reloader profile.Reloader
		if client != nil {
			reloader = profileReloaderAdapter{client: client}
		}
		var valFn func(tmpPath string) error
		if validate != nil {
			valFn = func(tmpPath string) error {
				return validate(callCtx, tmpPath)
			}
		}
		if err := profile.RestoreBackup(callCtx, paths, backupName, valFn, reloader); err != nil {
			return actionResultMsg{toast: "Restore backup failed: " + err.Error(), kind: toastErr}
		}
		return actionResultMsg{
			toast:         "Restored backup: " + backupName,
			kind:          toastSuccess,
			reloadProfile: true,
			reloadProxies: true,
			refreshFast:   true,
		}
	}
}

func (m Model) openProfileDiffCmd(backupName string) tea.Cmd {
	var profName string
	if p, ok := m.selectedProfile(); ok {
		profName = p.Name
	}
	return m.openProfileDiffForNameCmd(profName, backupName)
}

func (m Model) openProfileDiffForNameCmd(profName, backupName string) tea.Cmd {
	paths := m.deps.Paths
	return func() tea.Msg {
		res, err := profile.DiffProfile(paths, profName, backupName)
		return profileDiffLoadedMsg{backupName: backupName, diff: res, err: err}
	}
}

func (m Model) handleProfileDiffLoaded(msg profileDiffLoadedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		return m, m.setToastCmd("Diff failed: "+msg.err.Error(), toastWarn)
	}
	if msg.diff == nil {
		return m, nil
	}
	d := msg.diff
	lines := []string{
		fmt.Sprintf("Summary: Nodes %d -> %d (+%d / -%d)   Groups %d -> %d (+%d / -%d)   Rules %d -> %d",
			d.OldNodes, d.NewNodes, len(d.AddedNodes), len(d.RemovedNodes),
			d.OldGroups, d.NewGroups, len(d.AddedGroups), len(d.RemovedGroups),
			d.OldRules, d.NewRules),
		"",
		m.theme.Bold.Render("[Proxies Changes]"),
	}
	if len(d.AddedNodes) == 0 && len(d.RemovedNodes) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (No proxy changes)"))
	} else {
		for _, n := range d.AddedNodes {
			lines = append(lines, m.theme.Green.Render("  + "+n))
		}
		for _, n := range d.RemovedNodes {
			lines = append(lines, m.theme.Red.Render("  - "+n))
		}
	}
	lines = append(lines, "", m.theme.Bold.Render("[Proxy Groups Changes]"))
	if len(d.AddedGroups) == 0 && len(d.RemovedGroups) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (No group changes)"))
	} else {
		for _, g := range d.AddedGroups {
			lines = append(lines, m.theme.Green.Render("  + "+g))
		}
		for _, g := range d.RemovedGroups {
			lines = append(lines, m.theme.Red.Render("  - "+g))
		}
	}

	m.profiles.inDiff = true
	m.profiles.focus = paneRight
	m.profiles.diffTarget = d.BackupName
	m.profiles.diffLines = lines
	m.profiles.diffScroll = 0
	return m, nil
}

func (m Model) openMergeEditorCmd() tea.Cmd {
	mergePath := filepath.Join(m.deps.Paths.ProfilesDir, "Merge.yaml")
	if _, err := os.Stat(mergePath); os.IsNotExist(err) {
		_ = os.MkdirAll(m.deps.Paths.ProfilesDir, 0o755)
		_ = os.WriteFile(mergePath, []byte("# clashctl global Merge.yaml\n# prepend-rules:\n#   - DOMAIN-SUFFIX,example.com,DIRECT\n"), 0o600)
	}
	return m.launchEditorCmd(mergePath, "Merge.yaml saved; press Ctrl+R to rebuild & restart core")
}

func (m Model) launchEditorCmd(path, successHint string) tea.Cmd {
	cmd := m.deps.EditorCmd(path)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editorFinishedMsg{path: path, err: err, hint: successHint}
	})
}

func (m Model) handleEditorFinished(msg editorFinishedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		return m, m.setToastCmd("Editor exited with error: "+msg.err.Error(), toastErr)
	}
	if filepath.Base(msg.path) == "config.yaml" && m.deps.Paths.ConfigFile == msg.path {
		if cfg, err := config.LoadConfigWithPaths(msg.path, m.deps.Paths); err != nil {
			return m, m.setToastCmd("config.yaml validation failed: "+err.Error(), toastErr)
		} else {
			m.deps.Config = cfg
			m.settings.working = cloneConfig(cfg)
			m.settings.dirty = false
			m.settings.savedNeedsRestart = true
		}
	} else if m.deps.ValidateConfig != nil {
		// Validate generated runtime config when editing Merge.yaml or profile YAML.
		return m, tea.Batch(m.loadProfilesCmd(), m.validateActiveRuntimeCmd(msg.hint))
	}
	return m, tea.Batch(m.loadProfilesCmd(), m.setToastCmd(msg.hint, toastSuccess))
}

func (m Model) validateActiveRuntimeCmd(successHint string) tea.Cmd {
	validate := m.deps.ValidateConfig
	runtimeCfg := m.deps.Paths.RuntimeConfig
	if m.deps.Config != nil && strings.TrimSpace(m.deps.Config.Core.Config) != "" {
		runtimeCfg = m.deps.Config.Core.Config
	}
	ctx := m.ctx
	return func() tea.Msg {
		if validate == nil || runtimeCfg == "" {
			return actionResultMsg{toast: successHint, kind: toastSuccess}
		}
		if _, err := os.Stat(runtimeCfg); err != nil {
			return actionResultMsg{toast: successHint, kind: toastSuccess}
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := validate(callCtx, runtimeCfg); err != nil {
			return actionResultMsg{toast: "mihomo -t warning: " + err.Error(), kind: toastWarn}
		}
		return actionResultMsg{toast: successHint, kind: toastSuccess}
	}
}

func (m Model) renderProfiles(width, height int) string {
	if m.profiles.loadErr != "" && len(m.profiles.items) == 0 {
		return renderPane(m.icons.Profiles+" Profiles", []string{"", "  Load profiles failed: " + m.profiles.loadErr}, width, height, true, m.theme)
	}
	if width <= 80 {
		if m.profiles.inDiff {
			return m.renderProfilesDiffPane(width, height, true)
		}
		if m.profiles.focus == paneLeft {
			return m.renderProfilesLeftPane(width, height, true)
		}
		return m.renderProfilesRightPane(width, height, true)
	}

	leftW := profilesLeftWidth(width)
	rightW := width - leftW
	left := m.renderProfilesLeftPane(leftW, height, m.profiles.focus == paneLeft && !m.profiles.inDiff)
	var right string
	if m.profiles.inDiff {
		right = m.renderProfilesDiffPane(rightW, height, true)
	} else {
		right = m.renderProfilesRightPane(rightW, height, m.profiles.focus == paneRight)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m Model) renderProfilesLeftPane(width, height int, focused bool) string {
	title := fmt.Sprintf("%s Profiles (%d)", m.icons.Profiles, len(m.profiles.items))
	innerW := max(width-4, 16)
	var lines []string
	bodyAvail := max(height-5, 3)

	// Build each logical entry (profiles take 3 lines; bottom 2 action rows take 1 line each).
	type entryBlock struct {
		rows []string
	}
	blocks := make([]entryBlock, 0, m.profilesLeftItemCount())
	for i, it := range m.profiles.items {
		cur := "  "
		if i == m.profiles.cursor {
			cur = "▸ "
		}
		activeDot := m.theme.Dim.Render("○")
		if it.IsCurrent {
			activeDot = m.theme.Green.Render("●")
		}
		typeIcon := m.icons.Local
		if it.Type == "remote" {
			typeIcon = m.icons.Remote
		}
		typeTag := "[" + it.Type + "]"
		nameW := max(innerW-len(typeTag)-9, 6)
		l1 := fmt.Sprintf("%s%s %s %s %s", cur, activeDot, typeIcon, padRightVisual(truncateVisual(it.Name, nameW), nameW), m.theme.Dim.Render(typeTag))
		if i == m.profiles.cursor {
			l1 = m.theme.Title.Render(l1)
		}
		age := relativeTime(it.Updated)
		l2 := m.theme.Dim.Render(fmt.Sprintf("      %d nodes · %s", it.Nodes, age))
		l3 := ""
		if it.Extra.Total > 0 {
			used := it.Extra.Upload + it.Extra.Download
			pct := float64(used) / float64(it.Extra.Total) * 100
			if pct > 100 {
				pct = 100
			}
			barW := clamp(innerW-15, 6, 12)
			bar := renderQuotaBar(used, it.Extra.Total, barW, m.theme)
			l3 = fmt.Sprintf("      %s %5.1f%%", bar, pct)
		}
		blocks = append(blocks, entryBlock{rows: []string{l1, l2, l3}})
	}

	addIdx := len(m.profiles.items)
	addMark := "  "
	if m.profiles.cursor == addIdx {
		addMark = "▸ "
	}
	addRow := addMark + "+ Add Subscription / Local Profile"
	if m.profiles.cursor == addIdx {
		addRow = m.theme.Title.Render(addRow)
	} else {
		addRow = m.theme.Cyan.Render(addRow)
	}
	blocks = append(blocks, entryBlock{rows: []string{addRow}})

	// Compute visible window of blocks centered around cursor while keeping row count <= bodyAvail.
	if len(blocks) > 0 {
		cur := clamp(m.profiles.cursor, 0, len(blocks)-1)
		start, end := cur, cur+1
		usedRows := len(blocks[cur].rows)
		for {
			expanded := false
			if start > 0 && usedRows+len(blocks[start-1].rows) <= bodyAvail {
				start--
				usedRows += len(blocks[start].rows)
				expanded = true
			}
			if end < len(blocks) && usedRows+len(blocks[end].rows) <= bodyAvail {
				usedRows += len(blocks[end].rows)
				end++
				expanded = true
			}
			if !expanded {
				break
			}
		}
		for i := start; i < end; i++ {
			lines = append(lines, blocks[i].rows...)
		}
	}

	lines = appendCardHints(lines, innerW, height, "[j/k]Select  [Enter]Actions  [->]Backups", m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderProfilesRightPane(width, height int, focused bool) string {
	p, ok := m.selectedProfile()
	if !ok {
		return renderPane(m.icons.Profiles+" Profile Details", []string{"  Select '+ Add Subscription' or press [a] to add a profile"}, width, height, focused, m.theme)
	}
	activeTag := ""
	if p.IsCurrent {
		activeTag = " (Active)"
	}
	title := fmt.Sprintf("%s Profile Details: %s%s", m.icons.Profiles, truncateVisual(p.Name, 18), activeTag)
	if width <= 80 {
		title += " [←/Esc]Back"
	}

	innerW := max(width-4, 24)
	typeIcon := m.icons.Local
	srcLabel := p.File
	if p.Type == "remote" {
		typeIcon = m.icons.Remote
		if p.URL != "" {
			srcLabel = p.URL
		}
	}
	updatedStr := "-"
	if p.Updated > 0 {
		updatedStr = time.Unix(p.Updated, 0).Format("2006-01-02 15:04:05")
	}
	expireStr := "-"
	if p.Extra.Expire > 0 {
		expireStr = time.Unix(p.Extra.Expire, 0).Format("2006-01-02")
	}

	opt := m.profiles.options[p.Name]
	mergeGlobal := "✗"
	if _, err := os.Stat(filepath.Join(m.deps.Paths.ProfilesDir, "Merge.yaml")); err == nil {
		mergeGlobal = "✓"
	}
	enhLine := fmt.Sprintf("%s Enhance: Merge %s | Rules %s | Script %s",
		m.icons.Enhance,
		mergeGlobal,
		emptyOrDash(opt.Rules),
		emptyOrDash(opt.Script))

	lines := []string{
		fmt.Sprintf("Type:    %s %s (%d nodes)", typeIcon, p.Type, p.Nodes),
		fmt.Sprintf("Source:  %s", truncateVisual(srcLabel, max(innerW-10, 12))),
		fmt.Sprintf("File:    %s", truncateVisual(filepath.Join(m.deps.Paths.ProfilesDir, p.File), max(innerW-10, 12))),
		fmt.Sprintf("Updated: %s   Expire: %s", updatedStr, expireStr),
	}
	if p.Extra.Total > 0 {
		used := p.Extra.Upload + p.Extra.Download
		pct := float64(used) / float64(p.Extra.Total) * 100
		if pct > 100 {
			pct = 100
		}
		lines = append(lines, fmt.Sprintf("Traffic: %s / %s (%.1f%%)", obs.FormatBytes(used), obs.FormatBytes(p.Extra.Total), pct))
	}
	if p.Type == "remote" {
		subCfg := config.SubscriptionConfig{AutoUpdate: true, UpdateIntervalMin: 1440}
		if m.settings.working != nil {
			subCfg = m.settings.working.Subscription
		}
		effMin := p.EffectiveIntervalMin
		effSrc := p.IntervalSource
		if effSrc == "" {
			prof := config.Profile{Name: p.Name, Type: p.Type, URL: p.URL, Option: opt}
			effMin, effSrc, _ = prof.EffectiveUpdateIntervalMin(subCfg)
		}
		policy := formatTUIIntervalPolicy(effMin, effSrc)
		if st, err := autonomy.LoadState(m.deps.Paths.AutonomyStateFile); err == nil && st != nil {
			if subSt, ok := st.Subscriptions[p.Name]; ok && subSt.LastOutcome != "" {
				if subSt.LastOutcome == "failed" && subSt.LastError != "" {
					policy += " · last: failed (" + truncateVisual(subSt.LastError, 20) + ")"
				} else {
					policy += " · last: " + subSt.LastOutcome
				}
			}
		}
		lines = append(lines, truncateVisual("AutoUpd: "+policy, innerW))
	}
	lines = append(lines,
		truncateVisual(enhLine, innerW),
		m.theme.Dim.Render(strings.Repeat("─", innerW)),
		m.theme.Bold.Render(fmt.Sprintf("%s Backups (Enter for actions):", m.icons.Backup)),
	)

	if len(m.profiles.backups) == 0 {
		lines = append(lines, m.theme.Dim.Render("  (No backups yet; press [b] to create)"))
	} else {
		maxB := max(height-len(lines)-6, 2)
		start, end := scrollWindow(m.profiles.backupCursor, len(m.profiles.backups), maxB)
		for i := start; i < end; i++ {
			b := m.profiles.backups[i]
			mark := "  "
			if i == m.profiles.backupCursor && focused {
				mark = "▸ "
			}
			row := fmt.Sprintf("%s%d. %s  (%s)", mark, i+1, b.Name, b.CreatedAt.Format("2006-01-02 15:04"))
			if i == m.profiles.backupCursor && focused {
				row = m.theme.Bold.Render(row)
			}
			lines = append(lines, row)
		}
	}

	lines = appendCardHints(lines, max(width-4, 20), height, "[<-/Esc]Profiles  [j/k]Backup  [Enter]Actions", m.theme)
	return renderPane(title, lines, width, height, focused, m.theme)
}

func (m Model) renderProfilesDiffPane(width, height int, focused bool) string {
	pName := "current"
	if p, ok := m.selectedProfile(); ok {
		pName = p.Name
	}
	innerW := max(width-4, 20)
	title := fmt.Sprintf("%s Diff: %s vs %s   [h]Back", m.icons.Diff, truncateVisual(pName, 16), truncateVisual(m.profiles.diffTarget, 20))
	vis := max(height-5, 4)
	maxScroll := max(len(m.profiles.diffLines)-vis, 0)
	scroll := clamp(m.profiles.diffScroll, 0, maxScroll)
	end := min(scroll+vis, len(m.profiles.diffLines))

	lines := make([]string, 0, vis+1)
	for _, line := range m.profiles.diffLines[scroll:end] {
		lines = append(lines, truncateVisual(line, innerW))
	}
	for len(lines) < vis {
		lines = append(lines, "")
	}
	lines = append(lines, renderHintLine(fmt.Sprintf("(%d-%d/%d) [j/k]Scroll [B]Restore [h/Esc]Back", scroll+1, end, len(m.profiles.diffLines)), innerW, m.theme))
	return renderPane(title, lines, width, height, focused, m.theme)
}

func profilesLeftWidth(totalWidth int) int {
	leftW := clamp(totalWidth*2/5, 36, 52)
	if totalWidth-leftW < 44 {
		leftW = max(totalWidth-44, 28)
	}
	return leftW
}

func relativeTime(ts int64) string {
	if ts <= 0 {
		return "unknown"
	}
	d := time.Since(time.Unix(ts, 0))
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func emptyOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func formatTUIIntervalPolicy(effMin int, source string) string {
	switch source {
	case "global-off":
		return "off (global disabled)"
	case "off":
		return "off"
	case "default":
		return fmt.Sprintf("%dm (default)", effMin)
	default:
		return fmt.Sprintf("%dm", effMin)
	}
}
