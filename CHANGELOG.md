# Changelog

All notable changes to `clashctl` are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-12-13

### Added
- **Pure Go `clashctl` CLI**: Single-binary macOS controller for `mihomo` over `0700` Unix Domain Socket (`~/.local/state/clashctl/mihomo.sock`), eliminating runtime dependencies on `jq`, `curl`, `nc`, and Bash.
- **Core & Service Lifecycle**: `init`, `start`, `stop`, `restart`, `boot` (hidden `launchd` foreground wrapper), `service enable|disable|status|restart`, and 12-point `doctor` self-diagnostics.
- **System Proxy & Node Control**: Safe macOS `networksetup` management (`on`, `off`, `status` without affecting other proxy tools), `nodes`, `use`, concurrent `test`, `mode`, and `tun` (with root check & readback verification).
- **Profile & Enhancement Chain**: `profile list|add|remove|use|update|diff|backup|restore` with Clash Verge compatible YAML enhancements (`Merge.yaml` + `rules/proxies/groups`), JS script guard (`--ignore-script`), `mihomo -t` pre-validation, and automatic backup/rollback.
- **Read-Only Migration**: `migrate --from clash-verge` to import profiles, enhancements, and GeoData without modifying the original Clash Verge directory.
- **Observability & Providers**: `log [-f]`, `connections [--watch]`, `kill`, `traffic [--watch]`, and `providers list|update` (including `UpdateGeoData`).
- **5-Tab 5-Key Interactive TUI**: `dashboard` (`dash` / `ui`) powered by Bubble Tea with Overview, Proxies, Profiles, Inspect, and Settings tabs, unified `ActionMenu`, instant Settings persistence, and theme switching (`tokyo-night`, `catppuccin`, `one-dark`).
- **Configuration & Automation Parity**: `config list|get|set|path` (including `ui.theme`) and global `--json` output across `version`, `status`, `doctor`, `nodes`, `test`, `mode`, `tun`, `service status`, `connections`, `traffic`, `providers list`, `profile list|update|diff|backup`, and `config`.
- **Versioning & Local Build System**: `internal/version` with Git tag `-ldflags` injection (`runtime/debug.ReadBuildInfo` fallback), `clashctl version [--json]`, TUI `Settings -> Updates` version display, and `Makefile` (`build`, `install`, `test`, `version`, `clean`).
- **AI Agent Integration**: Non-interactive CLI playbooks documented in `.agent/skills/clashctl/SKILL.md`.
