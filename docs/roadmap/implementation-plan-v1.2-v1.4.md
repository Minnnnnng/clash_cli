# `clashctl` 演进实施计划（v1.1 收口 ～ v1.2 / v1.3 / v1.4）

基于对新一代代理客户端（Clash Verge Rev、Mihomo Party、FlClash、Karing）演进方向的对照评估，本文档固化本轮四个优先项的架构设计、模块变更范围与验收标准。

## 阶段 1：`v1.1.0` 收口与基线同步

- 同步 `docs/roadmap/README.md` 与 `docs/roadmap/m2-v1.1-autonomy.md` 状态为 `Done`。
- 将已通过单元测试验证的 `feat/v1.1-autonomy` 合并至 `main`（`--no-ff`），创建 Annotated Git Tag `v1.1.0`。
- 从 `main` 切出 `feat/v1.2-v1.4-evolution` 进行后续迭代。

## 阶段 2：M3 (`v1.2`) — 受控 TUN、`LaunchDaemon` 与 DNS 治理

### 设计要点
1. **双模式 `launchd` 服务 (`internal/service`)**：
   - `ModeUser`（默认）：`~/Library/LaunchAgents/<label>.plist`，`gui/<uid>` 域。
   - `ModeSystem`（TUN 可选）：`/Library/LaunchDaemons/<label>.plist`，`system` 域。
   - 提供 `DetectDualInstall()` 检查双侧 plist 是否并存。
   - `service enable --system` / `disable --system` 在非 root 时返回明确 `sudo` 命令提示，不在进程内隐式调用 `sudo`。
2. **系统代理与 TUN 联动 (`internal/config`, `internal/cli/nodes.go`)**：
   - 新增配置键 `proxy.auto_off_on_tun`（`bool`，默认 `false`），接入 `config.Schema` 与 TUI `Settings`。
   - 开启 TUN 时按配置自动关闭系统代理并记录临时状态；关闭 TUN 时恢复。
3. **macOS DNS 备份与恢复 (`internal/sysproxy/dns.go`, `internal/cli/dns.go`)**：
   - 开启 TUN 前通过 `networksetup -getdnsservers` 记录活跃网络服务原有 DNS（持久化 `~/.local/state/clashctl/dns-backup.json`）。
   - 关闭 TUN 或执行 `clashctl dns restore [--json]` 时自动还原（`Empty` / `empty` 映射回 `networksetup -setdnsservers <svc> Empty`）。
4. **DNS 覆写保护告警 (`internal/enhance/runtime.go`)**：
   - `Merge.yaml` / Profile Merge 修改订阅原有 `dns.nameserver`、`dns.nameserver-policy`、`dns.fake-ip-filter`、`dns.enhanced-mode` 时输出非阻断警告，保留递归字段级合并。
5. **`doctor` 增强 (`internal/doctor/doctor.go`)**：
   - `checkLaunchdService` 识别 User Agent / System Daemon 模式并告警双安装冲突。

## 阶段 3：M4 (`v1.3`) — 路由排障、声明式规则工作流与测速增强

### 设计要点
1. **`mihomo` 诊断 API (`internal/mihomo`)**：
   - `Rules(ctx)` → `GET /rules`
   - `DNSQuery(ctx, name, qtype)` → `GET /dns/query?name=...&type=...`
   - `GroupDelay(ctx, group, testURL, timeoutMs)` → `GET /group/{name}/delay`
2. **独立声明式规则补丁 (`internal/enhance/runtime.go`, `internal/cli/routing.go`)**：
   - 托管文件：`~/.config/clashctl/profiles/clashctl-rules.yaml`（`prepend` / `append`）。
   - 自动接入 `BuildRuntimeConfig`（在 `Merge.yaml` 之后应用，确保个人规则优先级最高且订阅更新永不覆盖）。
   - CLI 命令（全量支持 `--json`）：
     - `clashctl rules [--filter kw]`
     - `clashctl dns query <domain> [--type A|AAAA]`
     - `clashctl trace <domain>`
     - `clashctl rule list | add <rule> [--prepend|--append] | remove <rule|index>`
3. **连接筛选与 TUI 联动 (`internal/obs/connections.go`, `internal/cli/obs.go`, `internal/tui`)**：
   - `clashctl connections` 新增 `--network tcp|udp` 与 `--filter <kw>`。
   - TUI `Inspect -> Connections` 支持 `[n]` 循环切换协议筛选（`all -> tcp -> udp`），并在 `ActionMenu` 中提供“为当前连接域名添加 `DIRECT`/`PROXY` 规则”。
4. **测速增强 (`internal/cli/nodes.go`)**：
   - `clashctl test` 新增 `--filter <kw>`、`--retry <n>`、`--select`、`--max-rate <float>`。

## 阶段 4：M5 (`v1.4`) — 开发者组合式生态原语

### 设计要点
1. **`clashctl run -- <command...>` (`internal/cli/env.go`)**：
   - 仅对子进程注入 `http_proxy`、`https_proxy`、`all_proxy`、`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY` 及 `no_proxy` / `NO_PROXY`（来自 `proxy.bypass`），透传 stdin/stdout/stderr 与退出码。
2. **`clashctl status --oneline` (`internal/cli/proxy.go`)**：
   - 单行低开销输出，适配 SketchyBar / SwiftBar / tmux / Raycast（例如：`HK-01 · rule · 7897 · tun:off`）。
3. **`clashctl export [--redact-secrets] [--output <path>]` (`internal/cli/export.go`)**：
   - 导出 `config.yaml`、`profiles.yaml` 与声明式规则补丁摘要；`--redact-secrets` 自动脱敏 `api.secret` 与远程订阅 URL 中的路径/查询凭据。

## 验证清单
- [ ] `go test ./...` 全量通过（含新增 DNS 备份恢复、双模式服务、规则补丁、`trace`、`test --retry/--filter/--select`、`run`、`status --oneline`、`export --redact-secrets` 单元测试）。
- [ ] `make build` 编译通过。
- [ ] `README.md`、`CHANGELOG.md`、`.agent/skills/clashctl/SKILL.md` 与 `docs/roadmap/` 同步更新。
