# `clashctl`

完全独立于 `Clash Verge.app` 的 macOS 本地代理控制 CLI（Go + Homebrew `mihomo` + Unix Socket + `launchd`）。

## 特性亮点

- **零运行时外部脚本依赖**：单二进制运行，不再依赖 `jq`、`curl`、`nc` 或 Bash 3.2。
- **Unix Socket 控制面**：所有与 `mihomo` 的交互默认走 `~/.local/state/clashctl/mihomo.sock`（目录权限 `0700`，校验 macOS `sun_path < 104` 字节）。
- **Clash Verge YAML 增强链兼容**：支持 `rules/proxies/groups`（`prepend` / `append` / `delete`）与 `Merge.yaml` 递归深合并及 `prepend-*/append-*`；不内嵌 JS 引擎，若检测到实质性 `Script.js` 会主动告警并阻断（可传 `--ignore-script` 跳过）。
- **安全的 macOS 系统代理与 Guard 自愈**：`off` 时仅关闭指向 `127.0.0.1:<mixed_port>` 的协议，绝不误伤其他代理软件；`clashctl boot` 监督循环内置低开销 System Proxy Guard（`proxy.guard=true`），在尊重 `clashctl off` 用户意图的前提下自动修复切网/休眠漂移，并严格避让第三方活跃代理。
- **低内存后台订阅自治**：复用 `clashctl boot` 单进程调度与 `os.Stat` 零分配热感知，到期后派生一次性短命子进程执行订阅拉取/校验/编译（无变更跳过备份与热重载，失败 `5m -> 15m -> 60m` 指数退避），独立写入 2 MiB 滚动审计日志 `autonomy.log`。
- **统一的 `launchd` 托管**：通过内部 `clashctl boot` 包装器管理 `mihomo` 进程，支持开机自启、崩溃自动拉起与 `bootout` 异步等待。
- **安全的订阅热更新**：带 Clash User-Agent 下载，直连失败可自动走本地代理重试，校验 `mihomo -t` 并创建快照备份（保留最近 10 份），热重载失败自动回滚。
- **Vim 导航交互式 TUI 与全量 `--json`**：内置 5-Tab 控制中心（`clashctl dashboard`，方向键/`h/j/k/l` 导航 + `[Space]` 上下文动作菜单），同时几乎所有非交互查询与操作命令支持 `--json` 结构化输出，便于脚本与 AI Agent 集成。

---

## 快速开始

### 1. 安装依赖与编译

```bash
brew install mihomo go
git clone <your-repo> clashctl && cd clashctl
make build
make install   # 原子安装到 /opt/homebrew/bin/clashctl 并注入 Git Tag 版本信息
```

验证版本与构建元信息：

```bash
clashctl --version
clashctl version --json
```

> 若未通过 `Makefile` 直接使用 `go build ./cmd/clashctl`，程序会自动读取 Go VCS `BuildInfo` 兜底展示 `dev+<short-commit>`。

### 2. 初始化或从 Clash Verge Rev 迁移

**从 Clash Verge Rev 一键只读迁移（推荐，不修改原 Verge 目录）：**

```bash
clashctl migrate --from clash-verge
```

**或全新初始化：**

```bash
clashctl init
clashctl profile add main "https://example.com/subscription" --use
```

### 3. 自诊断、启动与开机自启

```bash
clashctl doctor
clashctl start
clashctl status
clashctl service enable
```

### 日常最常用 5 条命令

```bash
clashctl dashboard     # 打开 5-Tab 交互式 TUI（全 Tab 支持 [Space] 动作菜单）
clashctl status        # 查看模式、系统代理、TUN 与当前选中节点
clashctl on / off      # 开关 macOS 系统代理
clashctl use <ID|名>   # 切换节点并回读确认
clashctl doctor --fix  # 12 项自诊断与安全自愈
```

---

## 命令参考

全局支持参数：`--config <path>`、`--no-color`、`--json`（用于结构化输出）。

### 核心与服务
| 命令 | 说明 |
| --- | --- |
| `clashctl start` / `stop` / `restart` | 启动、停止（同时关闭系统代理）、重建配置并安全重启核心 |
| `clashctl service enable\|disable\|status\|restart [--system]` | 安装、卸载、查看（支持 `--json` 与双安装检测）与重启 `launchd` 服务（`--system` 安装 `/Library/LaunchDaemons` 以支持 TUN） |

### 代理、节点与策略
| 命令 | 说明 |
| --- | --- |
| `clashctl on` / `off` / `status [--oneline]` | 开关系统代理、查看核心模式/TUN/各策略组当前节点（`status` 支持 `--json` 与状态栏 `--oneline`） |
| `clashctl nodes [group] [--filter kw]` | 列出节点序号、倍率与最近延迟（支持 `--json`，管道输出自动去色） |
| `clashctl use [group] <ID\|query>` | 按序号、精确名称或唯一子串切换节点并回读确认 |
| `clashctl test [group] [--top 5] [--concurrency 8] [--filter kw] [--retry n] [--select] [--max-rate f]` | 并发测速（支持筛选、超时重测与自动选最快节点，`--json`，`Ctrl+C` 中断） |
| `clashctl mode [rule\|r\|global\|g\|direct\|d]` | 查看或切换路由模式（支持 `--json`） |
| `clashctl tun [status\|on\|off]` | 查看或切换 TUN（校验 `root` 进程、自动备份/恢复 DNS、可选 `proxy.auto_off_on_tun` 联动，支持 `--json`） |
| `clashctl env [status\|on\|off\|init]` | 管理终端代理环境变量（`http_proxy`/`https_proxy`/`all_proxy`，支持 `--json` 与 Shell 自动集成） |
| `clashctl run -- <command...>` | 仅对单次子进程注入 `http_proxy`/`https_proxy`/`all_proxy`/`no_proxy` |

### 订阅与配置管理
| 命令 | 说明 |
| --- | --- |
| `clashctl profile list` | 查看已配置的 Profile、节点数与配额信息（支持 `--json`） |
| `clashctl profile add <name> <url\|file> [--use] [--interval <min>]` | 新增远程订阅或本地配置文件（可选设置单订阅自动更新间隔） |
| `clashctl profile remove <name> [--force]` | 删除 Profile |
| `clashctl profile use <name>` | 切换当前激活的 Profile 并热重载 |
| `clashctl profile update [name] [--all] [--if-changed] [--proxy auto\|direct\|force]` | 更新订阅、校验、备份并热重载（`--if-changed` 无变更跳过重载，失败自动回滚，支持 `--json`） |
| `clashctl profile interval <name> [minutes\|default\|off]` | 查看或设置单个远程订阅的后台自动更新间隔（支持 `--json`） |
| `clashctl profile diff [backup]` | 对比当前配置与上次备份的节点/策略组/规则变化（支持 `--json`） |
| `clashctl profile backup [--list]` / `restore <name>` | 手动快照备份与回滚恢复（`backup` 与 `--list` 支持 `--json`） |
| `clashctl rule list\|add\|remove` | 管理独立声明式规则覆写 `clashctl-rules.yaml`（订阅更新不覆盖）；传 `list --runtime [--filter kw]` 可只读查看 `mihomo` 运行态生效规则（支持 `--json`） |
| `clashctl export [--redact-secrets] [-o path]` | 导出便携配置/订阅元数据/个人规则（支持脱敏用于 dotfiles 同步，支持 `--json`） |
| `clashctl config [list\|get\|set\|path]` | 检视、校验并原子更新 `config.yaml`（含 `proxy.guard*`、`proxy.auto_off_on_tun`、`subscription.*`、`ui.theme` 等全部键，支持 `--json`） |
| `clashctl providers list\|update [--type all\|proxy\|rule]` | 查看（支持 `--json`）或刷新 `proxy-providers` 与 `rule-providers` |

### 可观测性与诊断
| 命令 | 说明 |
| --- | --- |
| `clashctl doctor [--fix]` | 执行 12 项全链路自诊断，可选安全自愈（`0700` 权限、stale socket/pid、死端口代理漂移，支持 `--json`） |
| `clashctl dns flush\|restore\|query <domain>` | 清空 FakeIP/DNS 缓存、还原 TUN 前备份的系统 DNS、或通过核心直接查询 DNS（支持 `--json`） |
| `clashctl rules [--filter kw]` | *（已废弃并从 `--help` 隐藏，保留向后兼容）* 请改用 `clashctl rule list --runtime [--filter kw]` |
| `clashctl trace <domain>` | 聚合查询单个域名的 DNS 解析、命中规则与活跃连接（支持 `--json`） |
| `clashctl log [-f] [--autonomy] [-n 50] [--level info] [--grep kw] [--file path]` | 查看 `core.log` / `autonomy.log` 历史审计日志或实时流式过滤日志 |
| `clashctl connections [--watch] [--sort traffic\|time\|host] [--network tcp\|udp] [--filter kw] [--wide]` | 查看（支持 `--json` 与协议/关键字筛选）或实时监控活跃连接 |
| `clashctl kill [<id> \| --domain <d> \| --all]` | 断开指定连接、域名连接或全部连接 |
| `clashctl traffic [--watch]` | 查看当前上下行速率与累计流量（非 `--watch` 快照支持 `--json`） |

### 初始化、UI 与版本
| 命令 | 说明 |
| --- | --- |
| `clashctl init [--force]` | 初始化 `~/.config/clashctl` 与 `~/.local/state/clashctl` |
| `clashctl migrate --from clash-verge [--source dir]` | 从 Clash Verge Rev 只读迁移配置与 Geo 数据 |
| `clashctl dashboard\|dash\|ui [--tab ...] [--ascii-icons]` | 启动 5-Tab 交互式 TUI 控制中心（`1-5`/`Tab` 切 Tab，方向键/`h/j/k/l` 导航，`Space` 呼出上下文操作菜单，Footer 动态显示当前视图热键，`?` 帮助；未知终端默认无图标纯文本降级避免豆腐块与前缀噪音，支持 `CLASHCTL_NERD_ICONS=1` / `--ascii-icons` 强制控制） |
| `clashctl version` | 输出完整版本、Commit、构建时间、Go 版本与平台信息（支持 `--json`） |

---

## Shell 自动补全

```bash
# Zsh (macOS 默认)
clashctl completion zsh > "${fpath[1]}/_clashctl"

# Bash / Fish
clashctl completion bash > /opt/homebrew/etc/bash_completion.d/clashctl
clashctl completion fish > ~/.config/fish/completions/clashctl.fish
```

---

## 演进规划与历史文档

- **产品白皮书（完整架构、操作指引与网络维护手册）**：参见 [docs/whitepaper.md](docs/whitepaper.md)。
- **迭代路线图**：参见 [docs/roadmap/README.md](docs/roadmap/README.md)（包含总纲及 M1～M5 节点规划）与 [CHANGELOG.md](CHANGELOG.md)。
- **从旧 Bash `clash` 平滑切换**：原 Bash 脚本已归档至 [scripts/legacy/clash](scripts/legacy/clash)。迁移并验证稳定后：
  1. 先退出 `Clash Verge.app` 并移除旧自启：
     ```bash
     ./scripts/legacy/clash disable
     ./scripts/legacy/clash stop
     ```
  2. 使用 `clashctl migrate --from clash-verge` 导入配置并用 `clashctl doctor && clashctl start` 验证。
  3. 如习惯 `clash` 命令名，可在 `~/.zshrc` 添加别名：
     ```zsh
     alias clash="clashctl"
     ```
