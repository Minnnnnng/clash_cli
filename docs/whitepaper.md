# `clashctl` 产品白皮书

> **macOS 原生 `mihomo` 控制平面：架构设计、操作指引与网络维护手册**
>
> - **适用版本**：`v1.1.0`（已合入 `main`）及 `feat/v1.2-v1.4-evolution`（演进分支，文中以 `[v1.2+]` / `[v1.3+]` / `[v1.4+]` 标注）
> - **目标读者**：中高级 macOS 开发者、SRE 与极客团队
> - **运行环境**：macOS（Apple Silicon / Intel）、Homebrew `mihomo`、`launchd`

---

## 目录

1. [产品定位与设计哲学](#1-产品定位与设计哲学)
2. [系统架构与控制面拓扑](#2-系统架构与控制面拓扑)
3. [安全边界与配置事务模型](#3-安全边界与配置事务模型)
4. [快速部署、迁移与日常操作指引](#4-快速部署迁移与日常操作指引)
5. [TUN 模式与 `LaunchDaemon` 提权专题](#5-tun-模式与-launchdaemon-提权专题)
6. [路由排障与声明式规则工作流](#6-路由排障与声明式规则工作流)
7. [5-Tab 交互式 TUI 操作手册](#7-5-tab-交互式-tui-操作手册)
8. [网络维护、自愈与应急恢复 SOP](#8-网络维护自愈与应急恢复-sop)
9. [配置参考与开发者生态集成](#9-配置参考与开发者生态集成)
10. [常见故障速查表（Runbook）与附录](#10-常见故障速查表runbook与附录)

---

## 1. 产品定位与设计哲学

`clashctl` 是完全独立于 `Clash Verge.app` 的 **macOS 原生 `mihomo` 控制平面**。它由单一纯 Go 二进制构成，通过 `0700` 权限的 Unix Domain Socket 与 Homebrew 安装的 `mihomo` 内核通信，借助 `launchd` 实现低内存常驻自治，并用防误伤的 `networksetup` 封装接管 macOS 系统代理与 DNS 状态。

### 1.1 与主流新一代代理客户端的差异化对比

近年来，Clash Verge Rev、Mihomo Party、FlClash、Karing 等客户端的迭代重心转向了底层框架轻量化（Tauri 2 / Flutter）、系统接管稳定性、配置去 YAML 化与全生命周期运维。`clashctl` 选择了一条更克制、更贴合开发者工作流的差异化路线：

| 维度 | 桌面/跨端 GUI 客户端（Verge Rev / FlClash 等） | `clashctl` |
| --- | --- | --- |
| 运行时开销 | Tauri WebView / Electron / Flutter 渲染进程 | **纯 Go 单二进制**，无 GUI 壳与 CGo，常驻增量极低 |
| 控制面通道 | 本地 HTTP 端口（部分附带提权 RPC 服务） | **`0700` 目录下的 Unix Socket**（无额外监听端口） |
| 规则与配置 | GUI 表单 / YAML / Merge / `Script.js` | **纯声明式 YAML 增强链 + CLI 托管补丁**，拒绝内嵌 JS 引擎 |
| 内核策略 | 单内核（Mihomo）或双内核（Mihomo + sing-box） | **深耕 `mihomo` 单内核**，通过 Homebrew 独立升级 |
| 交互与自动化 | 鼠标点击与托盘菜单为主 | **5-Key 交互式 TUI + 非交互 CLI + `--json` 契约** |
| 配置同步 | 内置 WebDAV / 云端同步 | **纯文本 YAML + `--redact-secrets` 导出**，原生契合 Git / dotfiles |

### 1.2 核心护城河与克制清单（Non-Goals）

`clashctl` 坚持以下 **坚决不做（Non-Goals）** 的架构边界，以确保长期可维护与安全可靠：

1. **不做桌面 GUI / 原生菜单栏托盘 App**：状态栏可视性通过 `clashctl status --oneline` 对接 SketchyBar / SwiftBar / tmux / Raycast 零成本解决。
2. **不内嵌 JS 引擎执行 `Script.js`**：检测到非空 `Script.js` 时主动告警并阻断（可显式传 `--ignore-script` 跳过），避免引入 JS 运行时体积与安全债务。
3. **不做多内核转译抽象（mihomo + sing-box）**：避免配置转译与行为对齐的指数级复杂度，传输协议演进直接继承上游 `mihomo`。
4. **不内置 WebDAV 同步后端或闭源特权 Helper**：提权仅使用 macOS 原生透明的 `LaunchDaemon`，卸载即可彻底移除。

---

## 2. 系统架构与控制面拓扑

`clashctl` 采用 **“单监督进程 + 短命子进程 + Unix Socket 控制面”** 架构：

```mermaid
flowchart LR
    subgraph User["交互层"]
        CLI["clashctl CLI (--json)"]
        TUI["clashctl dashboard (5-Tab TUI)"]
        Bar["SketchyBar / SwiftBar / tmux"]
    end

    subgraph Control["控制面 (~/.local/state/clashctl, 0700)"]
        Sock["mihomo.sock (sun_path < 104B)"]
        AutoState["autonomy.json"]
        DNSBak["dns-backup.json [v1.2+]"]
        AutoLog["logs/autonomy.log (2 MiB 滚动)"]
    end

    subgraph Launchd["launchd 托管层"]
        Boot["clashctl boot (单进程监督 + 调度器)"]
        Child["短命子进程: profile update --if-changed"]
        Core["mihomo 内核 (mixed-port 7897)"]
    end

    subgraph OS["macOS 网络层"]
        SysProxy["networksetup 系统代理 / DNS"]
        Utun["utun 虚拟网卡 (TUN)"]
    end

    CLI --> Sock
    TUI --> Sock
    Bar --> CLI
    Boot --> Core
    Boot --> AutoState
    Boot --> AutoLog
    Boot -- "到期派生 (退出即回收内存)" --> Child
    Child --> Core
    Boot -- "Proxy Guard (读优先/避让)" --> SysProxy
    Core --> Sock
    Core --> Utun
    CLI --> DNSBak
```

### 2.1 低内存单进程监督机制

- `clashctl boot` 是 `launchd` 调用的隐藏入口，负责拉起并监督 `mihomo` 前台进程，同时挂载轻量自治调度器（`internal/autonomy`）。
- **零分配热感知**：每次巡检 tick 先通过 `os.Stat` 比对 `config.yaml`、`profiles.yaml` 与 `autonomy.json` 的 `ModTime + Size`，文件未变化时不触发磁盘读取与 YAML 反序列化。
- **重任务内存隔离**：订阅到期需要拉取、校验、编译时，`boot` 不在自身堆内建立公网 TLS 连接池或解析大 YAML，而是派生一次性短命子进程执行 `clashctl profile update <name> --if-changed --json`，执行完毕由 macOS 内核 100% 物理回收峰值内存。
- **不与 `mihomo` 重复调度 Providers**：`proxy-providers` / `rule-providers` 由 `mihomo` 按 YAML 内 `interval` 原生刷新；`subscription.geo_auto_update` 默认 `false`，避免内核在线解压 Geo 数据库抬高常驻 RSS。

---

## 3. 安全边界与配置事务模型

### 3.1 控制面与系统代理安全边界

- **Unix Socket 强约束**：默认路径 `~/.local/state/clashctl/mihomo.sock`，父目录权限强制收敛为 `0700`，并严格校验 macOS `sockaddr_un.sun_path < 104` 字节限制。
- **不开启 `external-controller` HTTP 端口**：运行时编译时强制置空 `external-controller`，仅暴露 `external-controller-unix`，消除本地未鉴权 HTTP 接口攻击面。
- **防误伤系统代理（Anti-clobber）**：执行 `clashctl off` 时，仅关闭当前开启且指向 `127.0.0.1:<mixed_port>` 的协议，绝不改动指向 Charles（`8888`）、Proxyman、企业代理或其他代理软件的设置。

### 3.2 声明式配置编译链与事务回滚

`clashctl` 编译 `runtime/config.yaml` 时严格按以下顺序叠加，确保个人规则优先级最高且订阅更新永不覆盖：

```text
原始订阅 YAML
  └─> 1. Profile 级增强补丁 (rules / proxies / groups: prepend / append / delete)
        └─> 2. 全局 Merge.yaml (递归字段级深合并 + prepend-*/append-*)
              └─> 3. Profile 级 Merge.yaml (递归字段级深合并)
                    └─> 4. 用户托管规则补丁 clashctl-rules.yaml [v1.3+]
                          └─> 5. 控制面强制字段注入 (mixed-port, unix socket, store-selected)
```

- **DNS 覆写保护告警 `[v1.2+]`**：当 `Merge.yaml` 或 Profile Merge 修改了订阅原本存在的敏感 `dns` 字段（`nameserver`、`nameserver-policy`、`fake-ip-filter`、`enhanced-mode`）时，编译流程保持递归字段级局部合并并输出非阻断警告，防止误伤订阅精细分流 DNS。
- **原子落盘与快照回滚**：配置写入均经过 `.tmp`（权限 `0600`）→ `mihomo -t` 预检 → 备份至 `backups/`（保留最近 10 份）→ 原子 `rename` → `PutConfigs` 热重载（失败自动从快照回滚）。
- **无变更短路（No-op Short-circuit）**：`profile update --if-changed` 在远端字节与编译后 `runtime/config.yaml` 均无变化时，仅更新时间戳与流量配额，跳过备份与热重载，避免冲刷历史快照或中断在线 SSH / 视频会议。

---

## 4. 快速部署、迁移与日常操作指引

### 4.1 安装依赖与构建

```bash
brew install mihomo go
git clone <your-repo> clashctl && cd clashctl
make build
make install   # 原子安装到 /opt/homebrew/bin/clashctl 并注入 Git Tag 版本信息
clashctl version --json
```

### 4.2 首次初始化或从 Clash Verge Rev 只读迁移

**方式 A：从 Clash Verge Rev 只读迁移（推荐，不修改原目录）**

```bash
clashctl migrate --from clash-verge
clashctl doctor
```

**方式 B：全新初始化**

```bash
clashctl init
clashctl profile add main "https://example.com/subscription" --use --interval 1440
clashctl doctor
```

### 4.3 启动、停止与开机自启

```bash
clashctl start                 # 启动 mihomo（启用 launchd 时走服务托管）
clashctl service enable        # 安装并启用用户级 LaunchAgent (开机自启 + 崩溃拉起)
clashctl status                # 查看系统代理、核心模式、TUN 与当前策略组节点
clashctl restart               # 重建并校验运行配置，安全重启核心
clashctl stop                  # 停止核心并关闭由 clashctl 托管的系统代理
```

### 4.4 节点浏览、筛选、测速与切换

```bash
# 列出默认或指定策略组节点，支持关键字过滤
clashctl nodes
clashctl nodes Proxy --filter HK

# 并发测速（支持筛选、超时自动重测、自动切换最快且低倍率节点）[v1.3+]
clashctl test Proxy --top 5 --concurrency 8
clashctl test Proxy --filter SG --retry 1 --select --max-rate 1.5

# 按 1-based 序号、精确名称或唯一子串切换并回读确认
clashctl use Proxy HK-01
clashctl use Proxy 3

# 切换路由模式 (rule|r, global|g, direct|d)
clashctl mode rule
clashctl mode global
```

### 4.5 订阅管理、更新与回滚

```bash
clashctl profile list
clashctl profile add backup-sub "https://example.com/sub2" --interval 720
clashctl profile interval main 360          # 单订阅设为 6 小时
clashctl profile interval main default      # 恢复跟随全局 subscription.update_interval_min
clashctl profile interval main off          # 禁用该订阅后台自动更新

# 安全更新与差异对比
clashctl profile backup
clashctl profile update --all --if-changed
clashctl profile diff

# 改坏配置时回滚
clashctl profile backup --list
clashctl profile restore <backup-name>
```

### 4.6 终端代理注入（全局会话 vs 单命令）

```bash
# 方式 1：为当前 Shell 会话开启/关闭代理（推荐在 ~/.zshrc 中配置 eval "$(clashctl env init)"）
eval "$(clashctl env on)"
clashctl env status
eval "$(clashctl env off)"

# 方式 2：仅对单次子进程注入代理环境变量（含 no_proxy，不污染系统或当前 Shell）[v1.4+]
clashctl run -- curl -I https://api.github.com
clashctl run -- git clone https://github.com/example/repo.git
```

---

## 5. TUN 模式与 `LaunchDaemon` 提权专题 `[v1.2+]`

macOS 创建 `utun` 虚拟网卡要求 `mihomo` 以 `root` 权限运行。`clashctl` 采用**分级、显式、透明**的双模式 `launchd` 设计，绝不强制提权：

| 模式 | Plist 位置 | `launchd` 域 | 适用场景 | 安装/卸载权限 |
| --- | --- | --- | --- | --- |
| **User Agent**（默认） | `~/Library/LaunchAgents/local.clashctl.plist` | `gui/<uid>` | 日常 HTTP/SOCKS 系统代理 | 普通用户 |
| **System Daemon**（可选） | `/Library/LaunchDaemons/local.clashctl.plist` | `system` | 终端 CLI / Docker / UDP 全流量 TUN | 仅安装/卸载时需 `sudo` |

### 5.1 启用与切换步骤

```bash
# 1. 启用系统级 LaunchDaemon（会自动卸载用户级 LaunchAgent 防止双实例冲突）
sudo clashctl service enable --system

# 2. 建议开启 TUN 与系统代理互斥联动，避免双重代理与回环
clashctl config set proxy.auto_off_on_tun true

# 3. 开启 / 查看 / 关闭 TUN
clashctl tun on
clashctl tun status
clashctl tun off

# 4. 如需彻底退回零提权模式
sudo clashctl service disable --system
clashctl service enable
```

### 5.2 TUN 期间 macOS DNS 备份与恢复机制

```mermaid
flowchart TD
    A["执行 clashctl tun on"] --> B["CaptureDNS: networksetup -getdnsservers"]
    B --> C{"dns-backup.json 已存在?"}
    C -- "否" --> D["原子写入 ~/.local/state/clashctl/dns-backup.json"]
    C -- "是" --> E["保留原始快照 (防覆盖)"]
    D --> F["PatchTun(true) + 回读校验"]
    E --> F
    F --> G{"proxy.auto_off_on_tun == true?"}
    G -- "是" --> H["自动关闭 macOS 系统代理"]
    G -- "否" --> I["保持当前系统代理"]

    J["执行 clashctl tun off"] --> K["PatchTun(false) + 回读校验"]
    K --> L["RestoreDNS: 按备份执行 -setdnsservers"]
    L --> M["删除 dns-backup.json"]
    M --> N["按配置恢复系统代理"]
```

- **异常后手动还原 DNS**：若 `mihomo` 异常退出导致系统 DNS 残留未恢复，直接运行：
  ```bash
  clashctl dns restore
  ```
- **双实例冲突防护**：`clashctl service status` 与 `clashctl doctor` 会自动检测用户级 `LaunchAgent` 与系统级 `LaunchDaemon` 是否同时存在，发现冲突时明确提示保留一侧。

---

## 6. 路由排障与声明式规则工作流 `[v1.3+]`

将“发现某域名走错 → 定位原因 → 加减规则热生效”压缩到 1～2 条命令：

### 6.1 一键链路追踪与规则检视

```bash
# 查看 mihomo 当前生效规则
clashctl rules --filter openai

# 直接通过 mihomo 内部解析器查询 DNS
clashctl dns query openai.com --type A

# 聚合诊断：DNS 解析结果 + 命中规则行 + 相关活跃连接
clashctl trace openai.com
```

### 6.2 管理持久化的个人规则补丁

所有通过 `clashctl rule` 添加的规则均保存在 `~/.config/clashctl/profiles/clashctl-rules.yaml`，在编译链末尾叠加，**订阅怎么更新都不会覆盖**：

```bash
# 前置高优先级规则（默认 --prepend，自动备份并热重载）
clashctl rule add DOMAIN-SUFFIX,openai.com,Proxy
clashctl rule add DOMAIN-SUFFIX,corp.internal,DIRECT

# 追加规则到末尾或暂不热重载
clashctl rule add DOMAIN-KEYWORD,telemetry,REJECT --append --no-reload

# 查看与删除（支持精确规则文本或 prepend 1-based 序号）
clashctl rule list
clashctl rule remove 1
clashctl rule remove DOMAIN-SUFFIX,corp.internal,DIRECT
```

### 6.3 活跃连接筛选、观测与精准断开

```bash
# 按协议（tcp|udp）或关键字（域名/IP/规则/节点链）筛选
clashctl connections --network udp
clashctl connections --network tcp --filter github --sort traffic

# 实时刷新连接或流量速率
clashctl connections --watch
clashctl traffic --watch

# 精准断开卡死或走错的连接
clashctl kill --domain example.com
clashctl kill <conn-id-prefix>
clashctl kill --all

# 刷新 proxy-providers / rule-providers
clashctl providers list
clashctl providers update --type rule
```

---

## 7. 5-Tab 交互式 TUI 操作手册

执行 `clashctl dashboard`（别名 `dash` / `ui`，图标乱码时加 `--ascii-icons`）启动 5-Tab 交互式控制中心：

### 7.1 全局快捷键

| 按键 | 功能 |
| --- | --- |
| `1` – `5` / `Tab` | 切换 `Overview` / `Proxies` / `Profiles` / `Inspect` / `Settings` |
| `h/j/k/l` 或方向键 | 焦点面板切换与列表上下导航（`g` 跳顶，`G` 跳底，`Ctrl+d/u` 翻页） |
| `Space` | 呼出当前上下文统一操作菜单（ActionMenu） |
| `/` | 启用当前列表搜索/过滤 |
| `?` / `q` | 查看帮助 / 退出 TUI |

### 7.2 各 Tab 核心操作速查

| Tab | 主要能力 | 高频快捷键 |
| --- | --- | --- |
| **1. Overview** | 核心状态、网速趋势、系统代理状态、12 项自诊断（Doctor） | `p` 切换系统代理（同步 `desired_proxy`）、`f` 执行 `doctor --fix`、`F` 清空 FakeIP/DNS |
| **2. Proxies** | 策略组与节点浏览、实时延迟、快速测速与切换 | `Enter` 切换选中节点、`Space` 菜单测速/筛选 |
| **3. Profiles** | 订阅列表、配额与到期时间、后台自动更新间隔与结果 | `i` 编辑单订阅更新间隔、`Space` 更新/切换/备份/回滚 |
| **4. Inspect** | 活跃连接监控与实时日志流 | `←/→` 或 `h/l` 切换 Connections/Logs、`s` 切排序、`n` 循环协议筛选（`ALL/TCP/UDP`）`[v1.3+]`、`x/X` 关闭单条/全部、`v` 切日志级别 |
| **5. Settings** | 8 大分类即时编辑并持久化 `config.yaml`（Core / Proxy / Subscription / Test / Service / Files / UI / Updates） | `Space` 切换布尔/枚举、`Enter` 编辑文本或列表、`Ctrl+s` 保存、`E/D/K` 启用/禁用/重启服务、`F` 清空 DNS 缓存 |

---

## 8. 网络维护、自愈与应急恢复 SOP

### 8.1 `Proxy Guard` 状态机与防误伤逻辑

`clashctl boot` 监督循环默认每 `30s`（`proxy.guard_interval_sec`）执行一次读优先巡检：

```mermaid
stateDiagram-v2
    [*] --> CheckPreconditions
    CheckPreconditions --> Skip: guard=false 或核心离线
    CheckPreconditions --> Skip: desired_proxy == "off" (尊重用户 off/TUI)
    CheckPreconditions --> InspectNIC: 条件满足

    InspectNIC --> NoOp: HTTP/HTTPS(/SOCKS) 均已指向 127.0.0.1:mixed_port
    InspectNIC --> AvoidClobber: 任一协议指向其他活跃地址/端口 (第三方代理)
    InspectNIC --> Heal: 协议被清空或新接入网卡未配置

    AvoidClobber --> LogAudit: 写入 autonomy.json + autonomy.log (去重)
    Heal --> LogAudit: 补齐代理与 bypass，写入审计日志
    NoOp --> [*]
    LogAudit --> [*]
```

### 8.2 日常维护与自愈命令

```bash
# 1. 全链路 12 项自诊断（返回非 0 表示存在 FAIL）
clashctl doctor

# 2. 确定性安全自愈（修复 0700 目录权限、stale socket/pid、死端口代理漂移）
#    红线：绝不擅自启动离线核心，绝不覆盖有活跃监听的第三方代理端口
clashctl doctor --fix

# 3. 切网/休眠唤醒后清除陈旧 FakeIP 映射与用户态 DNS 缓存
clashctl dns flush

# 4. 审计后台自治日志（Proxy Guard 恢复/避让、订阅定时更新、退避重试）
clashctl log --autonomy -n 50
clashctl log -n 50 --level error
```

### 8.3 后台订阅自动更新与失败退避策略

- 全局开关：`subscription.auto_update`（默认 `true`）、`subscription.update_interval_min`（默认 `1440` 分钟 / 24 小时，`0` 关闭全局兜底）。
- 单订阅覆盖：`profiles.yaml` 中 `option.update_interval`（`> 0` 覆盖全局、`0` 继承全局、`-1` 显式禁用）。
- 失败指数退避：休眠唤醒或远端临时 5xx/超时时，按 **`5m → 15m → 60m`** 退避重试，避免断网期间高频刷日志；成功后立即清零计数。

### 8.4 应急恢复：脱离 `clashctl` 的 macOS 原生兜底命令

当 `clashctl` 二进制损坏、`mihomo` 僵死、或出现“关掉软件后断网”的极端情况时，直接使用 macOS 原生命令恢复：

```bash
# 1. 查看所有活跃网络服务名称
networksetup -listallnetworkservices

# 2. 强制关闭指定网卡（如 Wi-Fi）的系统 HTTP / HTTPS / SOCKS 代理
networksetup -setwebproxystate "Wi-Fi" off
networksetup -setsecurewebproxystate "Wi-Fi" off
networksetup -setsocksfirewallproxystate "Wi-Fi" off

# 3. 将指定网卡 DNS 还原为 DHCP 默认（解决 TUN 异常退出后无法解析域名）
networksetup -setdnsservers "Wi-Fi" Empty
dscacheutil -flushcache
scutil --dns | head -n 40

# 4. 检查并清理占用端口（如 7897）的残留进程
lsof -nP -iTCP:7897 -sTCP:LISTEN
pkill -f mihomo

# 5. 检查与强制卸载残留的 launchd 服务
launchctl print "gui/$(id -u)/local.clashctl"
launchctl bootout "gui/$(id -u)/local.clashctl"
# 若曾启用 --system 模式：
sudo launchctl bootout "system/local.clashctl"
sudo rm -f /Library/LaunchDaemons/local.clashctl.plist
```

---

## 9. 配置参考与开发者生态集成

### 9.1 `config.yaml` 核心字段速查（通过 `clashctl config set` 修改）

| 配置键 | 默认值 | 说明 | 生效方式 |
| --- | --- | --- | --- |
| `core.mixed_port` | `7897` | 本地 HTTP/HTTPS/SOCKS 混合代理端口（`1..65535`） | `restart` |
| `core.log_level` | `info` | 内核日志级别（`debug\|info\|warning\|error\|silent`） | `restart` |
| `api.socket` | `~/.local/state/clashctl/mihomo.sock` | Unix Socket 控制面路径（`< 104` 字节） | `restart` |
| `proxy.enabled` | `true` | 启动时是否默认开启系统代理 | 下次启动/重启 |
| `proxy.socks` | `true` | 是否同时配置系统 SOCKS 代理 | 下次 `on` |
| `proxy.bypass` | `127.0.0.1,localhost,*.local,192.168.0.0/16,10.0.0.0/8` | 系统代理绕过列表（同时复用为 `run` 的 `no_proxy`） | 下次 `on` / `run` |
| `proxy.guard` | `true` | 是否启用切网/休眠系统代理守卫 | 热感知生效 |
| `proxy.guard_interval_sec` | `30` | Proxy Guard 巡检间隔（`5..3600` 秒） | 热感知生效 |
| `proxy.auto_off_on_tun` `[v1.2+]` | `false` | 开启 TUN 时自动关闭系统代理，关闭时恢复 | 即时生效 |
| `subscription.auto_update` | `true` | 后台订阅定时自动更新总开关 | 热感知生效 |
| `subscription.update_interval_min` | `1440` | 全局默认更新间隔（`0` 或 `15..43200` 分钟） | 热感知生效 |
| `subscription.geo_auto_update` | `false` | 是否低频后台刷新 GeoIP/GeoSite（默认关闭控内存） | 热感知生效 |
| `subscription.geo_update_interval_hours` | `168` | GeoData 刷新间隔（`1..720` 小时） | 热感知生效 |
| `subscription.proxy_mode` | `auto` | 下载订阅策略（`auto\|direct\|force`） | 下次更新 |
| `test.url` / `timeout_ms` / `concurrency` | `gstatic.../generate_204` / `5000` / `8` | 并发测速参数 | 下次 `test` |
| `service.label` / `auto_start` | `local.clashctl` / `true` | `launchd` 服务标识与开机自启 | 下次 `service enable` |
| `ui.theme` | `tokyo-night` | TUI 配色主题（`tokyo-night\|catppuccin\|one-dark`） | 即时生效 |

> 使用 `clashctl config list --json` 可随时获取最新完整键表与校验值。

### 9.2 状态栏微件、Dotfiles 脱敏导出与 `--json` 契约

```bash
# 状态栏精简单行输出（适配 SketchyBar / SwiftBar / tmux / Raycast）[v1.4+]
clashctl status --oneline
# 示例输出：HK-01 · rule · 7897 · tun:off

# dotfiles 友好导出（自动将 api.secret 与订阅 URL 路径/查询凭据替换为 REDACTED）[v1.4+]
clashctl export --redact-secrets -o ~/dotfiles/clashctl-export.yaml
clashctl export --redact-secrets --json

# 自动化与 AI Agent：几乎所有查询/变更子命令均支持 --json
clashctl status --json
clashctl doctor --json
```

---

## 10. 常见故障速查表（Runbook）与附录

### 10.1 常见故障速查矩阵

| 症状 | 常见根因 | 排查命令 | 修复动作 |
| --- | --- | --- | --- |
| 代理连不上 / 浏览器报错 | 核心离线、端口冲突或权限漂移 | `clashctl doctor` | `clashctl doctor --fix && clashctl start` |
| 切网/休眠唤醒后部分网站打不开 | FakeIP 缓存陈旧或系统代理被清空 | `clashctl log --autonomy -n 20` | `clashctl dns flush`（必要时 `clashctl on`） |
| `clashctl on` 后不久被跳过 | 网卡指向 Charles / Proxyman 等第三方活跃代理 | `clashctl status --json`（看 `skipped_conflicts`） | 退出第三方代理或忽略避让提示 |
| `tun on` 报错需要 root | 当前核心运行在用户级 `LaunchAgent` | `clashctl service status` | `sudo clashctl service enable --system` |
| 关闭 TUN 后完全无法解析域名 | 异常退出导致系统 DNS 残留 | `scutil --dns` | `clashctl dns restore` 或 `networksetup -setdnsservers "Wi-Fi" Empty` |
| `doctor` 提示双安装冲突 | `LaunchAgent` 与 `LaunchDaemon` 同时存在 | `clashctl service status` | 保留一侧：`clashctl service disable` 或 `sudo clashctl service disable --system` |
| 某个域名明明想直连却走了代理 | 订阅规则匹配优先级或命中旧连接 | `clashctl trace <domain>` | `clashctl rule add DOMAIN-SUFFIX,<domain>,DIRECT && clashctl kill --domain <domain>` |
| 订阅更新失败且持续不更新 | 远端超时/5xx 触发指数退避或含非空 `Script.js` | `clashctl log --autonomy -n 50` | 手动 `clashctl profile update <name>`；JS 脚本改写为 YAML 规则 |
| 端口被 `Clash Verge.app` 占用 | 旧客户端未退出 | `clashctl doctor` | 退出 `Clash Verge.app` 后 `clashctl start` |

### 10.2 目录结构与权限总表

| 路径 | 权限 | 用途 |
| --- | --- | --- |
| `~/.config/clashctl/` | `0700` | 配置根目录（纯文本 YAML，适合纳入 dotfiles） |
| `~/.config/clashctl/config.yaml` | `0600` | `clashctl` 主配置文件 |
| `~/.config/clashctl/profiles.yaml` | `0600` | 订阅列表、激活项与单订阅更新间隔 |
| `~/.config/clashctl/profiles/clashctl-rules.yaml` | `0600` | `[v1.3+]` 用户托管声明式规则覆写 |
| `~/.config/clashctl/runtime/config.yaml` | `0600` | 编译后的 `mihomo` 运行时配置 |
| `~/.config/clashctl/backups/` | `0755` | 自动/手动快照备份（保留最近 10 份） |
| `~/.local/state/clashctl/` | `0700` | 运行态隔离目录（不污染 Git 工作区） |
| `~/.local/state/clashctl/mihomo.sock` | `0600` | Unix Domain Socket 控制面（`< 104` 字节） |
| `~/.local/state/clashctl/autonomy.json` | `0600` | 自治调度器状态、`desired_proxy` 与退避记录 |
| `~/.local/state/clashctl/dns-backup.json` | `0600` | `[v1.2+]` TUN 启用前捕获的 macOS 原始 DNS 快照 |
| `~/.local/state/clashctl/logs/core.log` | `0600` | `mihomo` 核心运行日志 |
| `~/.local/state/clashctl/logs/autonomy.log` | `0600` | 后台自治审计日志（上限 2 MiB 自动滚动为 `.1`） |
