---
name: clashctl
description: Operate, debug, and configure the macOS local proxy controller `clashctl` (mihomo + launchd + system proxy) via non-interactive CLI commands. Use this skill whenever the user asks to check proxy status, switch Clash/mihomo nodes, test latency, inspect connections or logs, fix network/proxy issues on macOS, update or restore subscriptions, toggle TUN or routing mode, or change clashctl settings—even if they don't mention `clashctl` by name.
---

# `clashctl` Agent Operating Guide

Use `clashctl` non-interactive subcommands to inspect state, diagnose network issues, and modify configuration safely. Run `clashctl --help` or `clashctl <cmd> --help` whenever you need exact flags.

## Guardrails for AI Agents

1. **Never invoke blocking or interactive commands** — they will hang your shell session:
   - Do **not** run `clashctl dashboard` (`dash` / `ui`), which launches a full-screen TUI.
   - Do **not** pass `-f` / `--follow` to `log`, or `-w` / `--watch` to `connections` / `traffic`; omit those flags to get a finite snapshot.
   - Do **not** run `clashctl boot` (hidden `launchd` internal entrypoint); use `start`, `stop`, `restart`, or `service`.
2. **Prefer `--json` for read/query commands** — `version`, `status`, `doctor [--fix]`, `dns flush`, `log --autonomy`, `nodes`, `test`, `mode`, `tun`, `service status`, `connections`, `traffic` (snapshot only, not `--watch`), `providers list`, `profile list|update|interval|diff|backup`, and `config list|get|set|path` all support `--json`. Structured output avoids table-alignment parsing mistakes.
3. **Use `clashctl config set` instead of editing YAML by hand** — `config set` validates ranges, enums, and socket path limits before writing `config.yaml` atomically.
4. **Understand side effects before mutating**:
   - `clashctl stop` also disables `clashctl`-managed macOS system proxy entries.
   - `clashctl profile remove <name>` requires `--force` if removing the currently active profile.
   - `clashctl tun on` requires `mihomo` to run as `root`; if it fails or rolls back, run `clashctl doctor --json` to inspect permissions.

---

## Multi-Scenario Playbooks

### Scenario 1: Health Check & Self-Healing ("代理连不上 / 核心挂了")
1. Inspect current state:
   ```bash
   clashctl status --json
   ```
2. Run 12-point diagnostics (note: exits non-zero if any check has `FAIL`, while still printing JSON):
   ```bash
   clashctl doctor --json
   ```
3. Check recent core or autonomy audit logs without streaming:
   ```bash
   clashctl log -n 50 --level error
   clashctl log --autonomy -n 50 --json
   ```
4. Recover based on findings:
   - Deterministic permissions / stale socket / dead-port proxy drift (never starts an offline core or overwrites active third-party proxies): `clashctl doctor --fix --json`.
   - Stale FakeIP / DNS cache after switching networks: `clashctl dns flush --json`.
   - Core offline: `clashctl start` (or `clashctl restart` to rebuild/validate runtime config and restore system proxy).
   - System proxy off: `clashctl on` (also restores `desired_proxy=on` for Proxy Guard).
   - `launchd` service issue: `clashctl service status` / `clashctl service restart`.

### Scenario 2: Node Selection, Latency Test & Mode/TUN Switching ("节点慢 / 切香港节点 / 开全局")
1. List nodes in the default (or specified) Selector group:
   ```bash
   clashctl nodes --json
   # or filter by keyword:
   clashctl nodes Proxy --filter HK --json
   ```
2. Benchmark latency to find the fastest nodes:
   ```bash
   clashctl test Proxy --top 5
   ```
3. Switch node by 1-based ID, exact name, or unique substring:
   ```bash
   clashctl use Proxy HK-01
   ```
4. Switch routing mode (`rule|r`, `global|g`, `direct|d`) or TUN:
   ```bash
   clashctl mode global
   clashctl tun on
   ```

### Scenario 3: Debug Misrouted or Stuck Traffic ("某网站没走代理 / 连接卡死")
1. Snapshot active connections (do **not** pass `-w`):
   ```bash
   clashctl connections --json
   ```
   Inspect `chains`, `rule`, and `metadata.host` to see whether traffic matched `DIRECT` or a proxy node.
2. Check rule/proxy providers if a rule set looks stale:
   ```bash
   clashctl providers list --json
   clashctl providers update
   ```
3. Close stuck or misrouted connections by domain or ID without killing everything:
   ```bash
   clashctl kill --domain example.com
   ```

### Scenario 4: Modify `clashctl` Settings ("改端口 / 开 Debug 日志 / 加绕过域名")
1. Inspect available keys and current values:
   ```bash
   clashctl config list --json
   ```
2. Update validated keys (e.g. `core.log_level`, `core.mixed_port`, `proxy.bypass`, `proxy.guard`, `proxy.guard_interval_sec`, `subscription.auto_update`, `subscription.update_interval_min`, `subscription.geo_auto_update`, `subscription.geo_update_interval_hours`, `subscription.proxy_mode`, `test.concurrency`, `ui.theme`):
   ```bash
   clashctl config set core.log_level debug --json
   clashctl config set proxy.bypass "127.0.0.1,localhost,*.local,*.corp"
   ```
3. Apply changes:
   - `core.*` / `api.*` changes require `clashctl restart`.
   - `proxy.*` changes take effect on the next `clashctl on` (or `clashctl restart` if already on).

### Scenario 5: Safe Subscription Update & Rollback ("更新订阅 / 改坏了回滚")
1. Check profiles and take a snapshot backup before risky changes:
   ```bash
   clashctl profile list --json
   clashctl profile backup
   ```
2. Update one or all remote subscriptions (optionally override proxy mode `auto|direct|force`, or `--if-changed` to skip reload when unchanged) or configure per-profile auto-update interval:
   ```bash
   clashctl profile update --all --if-changed --json
   clashctl profile interval main 720 --json
   ```
3. Verify what changed compared to the last backup:
   ```bash
   clashctl profile diff
   ```
4. If the update broke routing or nodes, list backups and restore:
   ```bash
   clashctl profile backup --list
   clashctl profile restore <backup-name>
   ```

### Scenario 6: First-Time Setup or Migration from Clash Verge
- Fresh setup:
  ```bash
  clashctl init
  clashctl profile add main "<subscription-url>" --use
  clashctl start
  ```
- Read-only migration from Clash Verge Rev:
  ```bash
  clashctl migrate --from clash-verge
  clashctl doctor --json
  ```
