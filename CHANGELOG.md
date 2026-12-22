# Changelog

All notable changes to `clashctl` are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **M3 (`v1.2`) Controlled TUN, LaunchDaemon & DNS Safety**:
  - Added dual-mode `launchd` support (`service.ModeUser` / `service.ModeSystem`, `clashctl service enable|disable --system`), dual-install detection in `service status` and `doctor`.
  - Added `proxy.auto_off_on_tun` config key for automatic system proxy coordination when toggling TUN.
  - Added macOS DNS backup/restore (`internal/sysproxy/dns.go`), automatic capture on `tun on`, restore on `tun off`, and manual `clashctl dns restore [--json]`.
  - Added field-level DNS override warnings in `enhance.BuildRuntimeConfig` when merge files modify sensitive profile `dns` fields.
- **M4 (`v1.3`) Routing Diagnostics, Declarative Rules & Smarter `test`**:
  - Extended `mihomo.Client` with `Rules` (`GET /rules`), `DNSQuery` (`GET /dns/query`), and `GroupDelay` (`GET /group/{name}/delay`).
  - Added `clashctl rules [--filter]`, `clashctl dns query <domain> [--type]`, `clashctl trace <domain>`, and `clashctl rule list|add|remove` backed by persistent `~/.config/clashctl/profiles/clashctl-rules.yaml`.
  - Added `--network tcp|udp` and `--filter` to `clashctl connections`, plus `[n]` TCP/UDP protocol filter cycling in TUI `Inspect -> Connections`.
  - Enhanced `clashctl test` with `--filter`, `--retry`, `--select`, and `--max-rate`.
- **M5 (`v1.4`) Composable Ecosystem Primitives**:
  - Added `clashctl run -- <command...>` for single-command proxy env injection (`http_proxy`, `https_proxy`, `all_proxy`, `no_proxy`).
  - Added `clashctl status --oneline` for SketchyBar / SwiftBar / tmux status bars.
  - Added `clashctl export [--redact-secrets] [-o path]` for dotfiles-friendly config export.

## [1.1.0] - 2026-12-22

### Added
- **In-Process `boot` Autonomy Scheduler (`internal/autonomy`)**: Reuses the existing `clashctl boot` supervisor loop with `os.Stat` (`ModTime + Size`) zero-allocation config hot-reloading, runtime state persistence in `~/.local/state/clashctl/autonomy.json`, and a 2 MiB rotating audit log (`~/.local/state/clashctl/logs/autonomy.log`).
- **Low-Memory Subprocess Isolation**: `boot` delegates due subscription updates to a short-lived `clashctl profile update <name> --if-changed --json` child process so TLS certificate pools and `yaml.v3` AST allocations are reclaimed by macOS upon exit (`subscription.geo_auto_update` defaults to `false`).
- **Intent-Aware System Proxy Guard**: Configurable via `proxy.guard` (default `true`) and `proxy.guard_interval_sec` (default `30`); respects `desired_proxy` set by `clashctl on/off` and TUI `[p]`, avoids redundant `networksetup` writes when aligned, and skips third-party active proxies without clobbering.
- **Subscription Auto-Update & No-Op Short-Circuit**: Supports `subscription.auto_update`, `subscription.update_interval_min`, `subscription.geo_auto_update`, `subscription.geo_update_interval_hours`, per-profile `clashctl profile interval <name> [minutes|default|off]`, `profile add --interval`, `profile update --if-changed` (skips backup/reload when unchanged), and `5m -> 15m -> 60m` exponential failure backoff.
- **Self-Healing Commands & Observability**: Added `clashctl dns flush [--json]` (mihomo `POST /cache/fakeip/flush` + user-space `dscacheutil -flushcache`), `clashctl doctor --fix [--json]` (fixes `0700` dir perms, stale socket/PID, and dead-port proxy drift while never starting an offline core or clobbering active third-party proxies), `clashctl log --autonomy [--json]`, and `status --json` `autonomy` telemetry.
- **TUI Autonomy Parity**: Added `[f]` Doctor Fix and `[F]` Flush FakeIP/DNS in `Overview > Doctor`, `[i]` Auto-Update Interval editor in `Profiles`, new Guard/Subscription autonomy settings in `Settings`, and `desired_proxy` sync on TUI proxy toggles.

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
