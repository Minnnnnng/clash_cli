# `clashctl` 全量实施完成总结（Milestones 1 ~ 3）

## 1. 完成内容总览

已按照 [clashctl-go-rewrite.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/clashctl-go-rewrite.md) 完成全部 3 个里程碑的开发、集成与测试验证，原 Bash 脚本 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash) 保持原样未改动。

### Milestone 1 — 核心控制与迁移（已完成）
- **配置与路径层**：[paths.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/config/paths.go)、[config.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/config/config.go)、[profiles.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/config/profiles.go)
- **YAML 增强链与 Clash Verge 只读迁移**：[script.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/enhance/script.go)、[patch.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/enhance/patch.go)、[merge.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/enhance/merge.go)、[runtime.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/enhance/runtime.go)、[verge.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/migrate/verge.go)
- **mihomo Unix Socket 客户端与终端渲染**：[types.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/mihomo/types.go)、[client.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/mihomo/client.go)、[selector.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/mihomo/selector.go)、[style.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/ui/style.go)
- **系统代理与 launchd 服务**：[sysproxy.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/sysproxy/sysproxy.go)、[plist.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/service/plist.go)、[launchd.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/service/launchd.go)
- **核心生命周期与 12 项自诊断**：[inspect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/core/inspect.go)、[manager.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/core/manager.go)、[doctor.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/doctor/doctor.go)

### Milestone 2 — 订阅管理与实时观测（已完成）
- **Profile 完整生命周期**（`internal/profile`）：
  - [subscription.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/subscription.go)：Clash User-Agent 下载、直连失败/非 Clash 配置自动走本地代理重试、`subscription-userinfo` 解析、`proxies` / `proxy-providers` 校验。
  - [backup.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/backup.go)：时间戳快照备份（保留最近 10 份、`cache.db` 最佳努力复制）、校验恢复与热重载。
  - [diff.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/diff.go)：节点/策略组/规则增删对比。
  - [manager.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/manager.go)：`Add` / `Remove` / `List` / `Use` / `Update` / `UpdateAll`（先编校验 `mihomo -t` 再落盘，`PUT /configs?force=true` 失败自动从备份回滚）。
- **实时观测与连接管理**（`internal/obs`）：
  - [logs.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/obs/logs.go)：`core.log` 尾部读取与 `-f` 实时流式过滤（支持 `--level`、`--grep`、`--file`）。
  - [connections.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/obs/connections.go)：连接排序（`traffic|time|host`）、表格渲染、`--watch` 轮询、`kill`（支持 ID/唯一前缀/`--domain`/`--all`）。
  - [traffic.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/obs/traffic.go)：单次与 `--watch` 实时上传/下载速率及累计流量展示。

### Milestone 3 — Providers、`init` 与文档（已完成）
- **Providers 与初始化**：[providers.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/obs/providers.go)、[init.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/init.go)、[profile.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/profile.go)、[obs.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/obs.go)、[root.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/root.go)（含 Cobra 原生 `completion zsh|bash|fish`）。
### 入口与文档
- **入口与 CLI 命令层**：[main.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/cmd/clashctl/main.go)、[root.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/root.go)、[adapters.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/adapters.go)、[core.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/core.go)、[proxy.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/proxy.go)、[nodes.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/nodes.go)、[migrate.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/migrate.go)、[doctor.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/doctor.go)
- **使用文档**：[README.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/README.md)（安装、迁移、全命令参考、Shell 补全与从 Bash `clash` 平滑切换指南）。

---

## 2. 全仓审计修复与增强项

1. **配置与权限安全收紧**：
   - `~/.config/clashctl` 目录收紧为 `0700`；`config.yaml`、`profiles.yaml`、`profiles/*.yaml`、`runtime/config.yaml` 及快照备份均以 `0600` 原子写入（`~/Library/LaunchAgents/*.plist` 保持 `0644`）。
   - `service.label` 自定义后动态联动 plist 路径；`service.auto_start` 控制 plist 的 `RunAtLoad` 布尔值。
   - `LoadConfigWithPaths` 修复了自定义/未初始化路径场景下默认配置回写用户真实 `$HOME` 的问题。
2. **`Script.js` 检测统一与 `--ignore-script` 修复**：
   - 将 `enhance.IsTrivialScript` 统一为全仓唯一实现（支持 `//`、`/* */` 注释与箭头函数默认模板），移除 `doctor` 重复逻辑并修复 `doctor` 优先检查 `profiles/Script.js`（兼容回退 `ConfigDir`）。
   - `migrate` 在遇到实质性 `Script.js` 或 profile `script` 且未传 `--ignore-script` 时会直接阻断报错，不再落盘。
3. **`launchd` 托管、进程识别与日志轮转**：
   - `service enable` 前若存在手动直启的 `core.pid` 进程先平滑停止并清理 stale socket，启用后若 `auto_start: true` 则等待 API 与端口就绪；`launchd` wrapper 日志输出到 `launchd.log`，与 `mihomo` 的 `core.log` 分离。
   - `core.Manager.Boot` 与 `Start` 补齐配置自动构建与 `AutoStart` 感知（避免 `Bootstrap` + `Kickstart` 冲突）；`openLogFile` 超过 10 MiB 自动轮转为 `core.log.1`。
   - `core.FindProcessOwner` 精准匹配 `mihomo` 可执行文件名，排除 Clash Verge 的 `verge-mihomo` 误匹配。
4. **客户端超时、订阅安全与生命周期完善**：
   - `mihomo.UnixClient` 为 `PutConfigs`、`UpdateProxyProvider`、`UpdateRuleProvider` 配置独立 60s 长超时通道。
   - 订阅下载增加 50 MiB 体积上限与空闲连接清理；`profile update` 按字段增量合并 `Subscription-Userinfo`，缺省时保留历史配额。
   - `profile add --use` 与 `profile remove --force`（删除当前配置时）补齐验证、热重载与失败回滚；`profile update --all` 部分失败时仍打印已完成条目；`profile diff` 增补策略组增删明细。
5. **可观测性与 CLI 体验打磨**：
   - `log`（非 `-f`）默认展示全部级别日志（包含无前缀错误输出与 `warning`/`error`），`--level` 按最低级别阈值过滤（`trace < debug < info < warning < error < fatal < panic`）。
   - `status` 展示 HTTP/HTTPS/SOCKS 各协议实际端口并全协议校验一致性；`test` 在 `Ctrl+C` 中断时不再刷出多余 `FAIL` 行。
   - 新增 `--version`（`cli.Version`）；`init`、`help`、`completion` 免受损坏 `config.yaml` 阻断；`go.mod` 已 `go mod tidy` 整理为 `go 1.23`。

---

## 3. 验证结果

- **静态检查与编译**：
  - `go mod tidy`：通过，清理多余 `// indirect` 标记。
  - `go vet ./...`：通过（exit 0）。
  - `go build -o bin/clashctl ./cmd/clashctl`：生成最新单二进制 `bin/clashctl`。
- **全量竞态测试**（`go test -race -count=1`）：全部 **12 个内部包** PASS：
  - `clashctl/internal/cli`（1.477s，含真实 `mihomo -t` 校验及 Unix Socket 端到端集成测试）
  - `clashctl/internal/config`（1.338s）
  - `clashctl/internal/core`（10.605s）
  - `clashctl/internal/doctor`（1.370s）
  - `clashctl/internal/enhance`（1.344s）
  - `clashctl/internal/migrate`（1.363s）
  - `clashctl/internal/mihomo`（1.374s）
  - `clashctl/internal/obs`（1.347s）
  - `clashctl/internal/profile`（1.408s）
  - `clashctl/internal/service`（1.350s）
  - `clashctl/internal/sysproxy`（1.296s）
  - `clashctl/internal/ui`（1.319s）
- **CLI 冒烟测试**：`./bin/clashctl --version`、`./bin/clashctl --help`、`./bin/clashctl log --help`、`./bin/clashctl completion zsh` 均输出正常。

---

## 4. 快速上手

```bash
# 1. 若尚未安装到 PATH，可先安装二进制
cp ./bin/clashctl /opt/homebrew/bin/clashctl

# 2. 从 Clash Verge Rev 只读迁移（或用 clashctl init 全新初始化）
clashctl migrate --from clash-verge

# 3. 检查环境与启动
clashctl doctor
clashctl start
clashctl status
```
