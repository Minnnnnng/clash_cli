# `clashctl`

完全独立于 `Clash Verge.app` 的 macOS 本地代理控制 CLI（Go + Homebrew `mihomo` + Unix Socket + `launchd`）。

## 特性亮点

- **零运行时外部脚本依赖**：单二进制运行，不再依赖 `jq`、`curl`、`nc` 或 Bash 3.2。
- **Unix Socket 控制面**：所有与 `mihomo` 的交互默认走 `~/.local/state/clashctl/mihomo.sock`（目录权限 `0700`，校验 macOS `sun_path < 104` 字节）。
- **Clash Verge YAML 增强链兼容**：支持 `rules/proxies/groups`（`prepend` / `append` / `delete`）与 `Merge.yaml` 递归深合并及 `prepend-*/append-*`；不内嵌 JS 引擎，若检测到实质性 `Script.js` 会主动告警并阻断（可传 `--ignore-script` 跳过）。
- **安全的 macOS 系统代理**：`off` 时仅关闭指向 `127.0.0.1:<mixed_port>` 的协议，绝不误伤其他代理软件。
- **统一的 `launchd` 托管**：通过内部 `clashctl boot` 包装器管理 `mihomo` 进程，支持开机自启、崩溃自动拉起与 `bootout` 异步等待。
- **安全的订阅热更新**：带 Clash User-Agent 下载，直连失败可自动走本地代理重试，校验 `mihomo -t` 并创建快照备份（保留最近 10 份），热重载失败自动回滚。

---

## 快速开始

### 1. 安装依赖与编译

```bash
brew install mihomo go
git clone <your-repo> clashctl && cd clashctl
go build -o /opt/homebrew/bin/clashctl ./cmd/clashctl
```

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

---

## 命令参考

### 核心与服务
| 命令 | 说明 |
| --- | --- |
| `clashctl init [--force]` | 初始化 `~/.config/clashctl` 与 `~/.local/state/clashctl` |
| `clashctl start` / `stop` / `restart` | 启动、停止（同时关闭系统代理）、重建配置并安全重启核心 |
| `clashctl service enable\|disable\|status\|restart` | 安装、卸载、查看与重启 `launchd` 服务 (`local.clashctl`) |
| `clashctl doctor` | 执行 12 项全链路自诊断并输出修复命令 |

### 系统代理、节点与策略
| 命令 | 说明 |
| --- | --- |
| `clashctl on` / `off` / `status` | 开关系统代理、查看核心模式/TUN/各策略组当前节点 |
| `clashctl nodes [group] [--filter kw]` | 列出节点序号、倍率与最近延迟（管道输出自动去色） |
| `clashctl use [group] <ID\|query>` | 按序号、精确名称或唯一子串切换节点并回读确认 |
| `clashctl test [group] [--top 5] [--concurrency 8]` | 并发测速并输出最快节点榜单（`Ctrl+C` 随时中断） |
| `clashctl mode [rule\|r\|global\|g\|direct\|d]` | 查看或切换路由模式 |
| `clashctl tun [status\|on\|off]` | 查看或切换 TUN（校验 `root` 进程并回读确认是否回滚） |

### 订阅与配置管理
| 命令 | 说明 |
| --- | --- |
| `clashctl profile list` | 查看已配置的 Profile、节点数与配额信息 |
| `clashctl profile add <name> <url\|file> [--use]` | 新增远程订阅或本地配置文件 |
| `clashctl profile remove <name> [--force]` | 删除 Profile |
| `clashctl profile use <name>` | 切换当前激活的 Profile 并热重载 |
| `clashctl profile update [name] [--all] [--proxy auto\|direct\|force]` | 更新订阅、校验、备份并热重载（失败自动回滚） |
| `clashctl profile diff [backup]` | 对比当前配置与上次备份的节点/策略组/规则变化 |
| `clashctl profile backup [--list]` / `restore <name>` | 手动快照备份与回滚恢复 |

### 可观测性与 Provider
| 命令 | 说明 |
| --- | --- |
| `clashctl log [-f] [-n 50] [--level info] [--grep kw] [--file path]` | 查看历史日志或实时流式过滤日志 |
| `clashctl connections [--watch] [--sort traffic\|time\|host] [--wide]` | 查看或实时监控活跃连接 |
| `clashctl kill [<id> \| --domain <d> \| --all]` | 断开指定连接、域名连接或全部连接 |
| `clashctl traffic [--watch]` | 查看当前或实时上下行速率与总流量 |
| `clashctl providers list\|update [--type all\|proxy\|rule]` | 查看或刷新 `proxy-providers` 与 `rule-providers` |
| `clashctl dashboard\|dash\|ui [--tab ...] [--ascii-icons]` | 启动 5-Tab Vim 交互式 TUI 控制中心（`1-5` 切 Tab，`h/j/k/l` 级联导航，Nerd 图标支持 `--ascii-icons` 降级） |
| `clashctl migrate --from clash-verge [--source dir]` | 从 Clash Verge Rev 只读迁移配置与 Geo 数据 |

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

## 从旧 Bash `clash` 平滑切换

本仓库保留了原 Bash 脚本 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash)。迁移并验证稳定后：

1. 先退出 `Clash Verge.app` 并移除旧自启：
   ```bash
   ./clash disable
   ./clash stop
   ```
2. 使用 `clashctl migrate --from clash-verge` 导入配置并用 `clashctl doctor && clashctl start` 验证。
3. 如习惯 `clash` 命令名，可在 `~/.zshrc` 添加别名：
   ```zsh
   alias clash="clashctl"
   ```
