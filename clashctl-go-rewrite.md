# `clashctl`（Go 重构与 Clash Verge 核心功能移植）可行性评估与完善实施计划

## 1. 目标与背景

将现有的 730 行 Bash 3.2 脚本 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash) 用 **Go 1.22+** 重写为完全独立于 `Clash Verge.app` 的 macOS 本地代理控制 CLI（`clashctl`），直接驱动 Homebrew 安装的 `mihomo` 内核，并移植 Clash Verge Rev 的核心运维能力（订阅管理、YAML 增强链、系统代理、开机托管、日志/连接/流量观测、一键迁移）。

本计划基于对原草案与现有脚本 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash) 的逐项审计修订而成，修正了原草案中的 7 类结构性缺陷，并将 11 个阶段重整为可逐步交付的 3 个里程碑（M1 → M2 → M3）。

---

## 2. 关键设计变更与评审要点

> [!IMPORTANT]
> **`script.js` 必要性评估结论：v1 不内嵌 JS 引擎**
>
> 经分析 Clash Verge Rev 用户使用 `script.js` 的真实场景：
> 1. **约 90%+ 场景无需 JS**：增删规则、追加节点/策略组、覆盖 DNS/TUN/Sniffer 等，均可通过声明式 YAML 增强链（`merge.yaml` 深度合并 + `prepend-*/append-*` + `rules/proxies/groups` 的 `prepend/append/delete`）完整表达。
> 2. **动态按正则筛选节点也无需 JS**：`mihomo` 内核原生支持在 `proxy-groups` 中使用 `include-all: true` + `filter` / `exclude-filter` 正则动态分组（包括过滤流量/过期信息节点）。
> 3. **内嵌 JS 引擎（如 `goja`）收益低、成本高**：会增加 2~3MB 二进制体积与依赖复杂度，且 `goja` 对现代 ES 语法与 Clash Verge 的 Boa/QuickJS 存在兼容性差异，还需处理死循环/超时沙箱。
>
> **决策**：v1 **不引入 JS 引擎**；完整实现 Clash Verge 声明式 YAML 增强链，同时移植原 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash#L563-L578) 的 `chain_trivial` 检测器——在 `migrate` 和 `profile update` 时若发现非空 `Script.js` / profile `script`，直接明确报错并提示改用 `merge.yaml` 或传 `--ignore-script` 跳过。若未来确有纯 YAML 无法表达的强需求，再通过外部 hook 命令或独立扩展支持。

> [!WARNING]
> **必须修正的 4 项高风险架构变更（相对原草案）**
> 1. **统一进程模型，消除 `core.pid` 与 `launchd` 双头冲突**：`launchd` 不再直接拉起 `mihomo`，而是拉起内部包装命令 `clashctl boot`（复用 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash#L396-L497) 已验证的模式）；`CoreManager` 感知 `launchd` 状态，已安装服务时 `start/stop/restart` 走 `launchctl`（含 `bootout` 异步等待），避免 `SIGTERM` 被 `KeepAlive` 立即拉起。同时 plist 中所有路径必须展开为绝对路径（`launchd` 不展开 `~`）。
> 2. **移除 `spf13/viper` 依赖**：`viper` 会强制将 map key 转为小写，会破坏大小写敏感的 Clash/mihomo 配置（如 `Proxy`、`DIRECT`、`GLOBAL`）。全项目统一使用 `gopkg.in/yaml.v3`。
> 3. **补齐 Unix Socket 与 `mihomo` 协议约束**：校验 macOS `sun_path` **104 字节上限**；以 `~/.local/state/clashctl` 目录 `0700` 权限作为 IPC 安全边界；所有 API 方法注入 `context.Context`；生成 `runtime/config.yaml` 时强制写入 `profile.store-selected: true`，重载使用 `PUT /configs?force=true` 以保留 `cache.db` 节点选择。
> 4. **保留原 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash) 的高价值体验**：`GLOBAL.all` 策略组排序与默认组推导、节点流量倍率列（`流量倍率:x`）与 CJK/Emoji 对齐（`go-runewidth`）、订阅请求 Clash User-Agent 与代理自动回退、TUN 开启前的 `root` 校验与 `PATCH /configs` 后回读确认（防止 mihomo 静默回滚）、`Clash Verge.app` 端口冲突识别。

---

## 3. 总体架构与关键流程

```mermaid
flowchart TD
    User["用户 / Shell 管道"] --> CLI["clashctl (Cobra CLI)"]

    subgraph ConfigLayer["配置与增强层 (YAML v3)"]
        AppCfg["~/.config/clashctl/config.yaml"]
        ProfMeta["~/.config/clashctl/profiles.yaml"]
        RawProf["profiles/<name>.yaml"]
        Enhance["增强链: rules/proxies/groups + Merge.yaml + script 检测"]
        RuntimeCfg["~/.config/clashctl/runtime/config.yaml"]
    end

    subgraph RuntimeLayer["运行与托管层"]
        CoreMgr["CoreManager (launchd 感知)"]
        Launchd["launchd (local.clashctl.plist -> clashctl boot)"]
        Mihomo["mihomo (-d runtime -f runtime/config.yaml)"]
        Sock["~/.local/state/clashctl/mihomo.sock (0700)"]
        Port["127.0.0.1:7897 (mixed-port)"]
    end

    subgraph OS["macOS 系统层"]
        NetSetup["networksetup (HTTP/HTTPS/SOCKS + Bypass)"]
        VergeSrc["Clash Verge Rev 数据目录 (只读迁移)"]
    end

    CLI --> AppCfg
    CLI --> ProfMeta
    RawProf --> Enhance
    Enhance -->|"原子写入 + mihomo -t"| RuntimeCfg
    CLI --> CoreMgr
    CoreMgr --> Launchd
    Launchd --> Mihomo
    CoreMgr -.->|"未启用 launchd 时直启"| Mihomo
    Mihomo --> Sock
    Mihomo --> Port
    CLI -->|"HTTP over Unix Socket"| Sock
    CLI --> NetSetup
    VergeSrc -->|"clashctl migrate (只读)"| ProfMeta
```

### 3.1 `start / stop / restart` 统一生命周期

```mermaid
sequenceDiagram
    participant U as User
    participant C as clashctl
    participant L as launchd
    participant B as clashctl boot
    participant M as mihomo

    Note over U,M: 已执行 service enable（plist 存在）
    U->>C: clashctl start
    C->>C: 检查端口冲突 (含 verge-mihomo 识别)
    C->>L: launchctl bootstrap / kickstart gui/$UID/local.clashctl
    L->>B: exec /abs/path/clashctl boot
    B->>B: 清理 stale socket + mihomo -t 校验
    B->>M: 启动 mihomo 子进程
    B->>B: 等待 socket + 7897 就绪
    B->>B: 若 proxy.enabled 则开启系统代理
    C-->>U: 等待就绪并输出 PID 与状态

    U->>C: clashctl stop
    C->>L: launchctl bootout gui/$UID/local.clashctl
    L->>B: SIGTERM
    B->>M: 转发 SIGTERM (超时 5s SIGKILL)
    C->>L: 轮询 launchctl print 确认卸载完成 (防 EIO)
    C->>C: 仅关闭指向 127.0.0.1:mixed_port 的系统代理
    C-->>U: 停止完成
```

---

## 4. 目录结构与依赖选型

### 4.1 依赖清单（极简、可控）

| 依赖 | 用途 | 说明 |
| --- | --- | --- |
| Go `1.22+` 标准库 | `net/http`、`net`、`os/exec`、`log/slog`、`context`、`os/signal`、`syscall` | 原生支持 Unix Socket、HTTP Chunked 流式日志/流量、并发测速 |
| `github.com/spf13/cobra` | CLI 命令树、参数解析、Shell 补全 | 免费获得 `zsh`/`bash`/`fish` completion |
| `gopkg.in/yaml.v3` | `config.yaml`、`profiles.yaml`、YAML 增强链与 `runtime/config.yaml` | 替代 `viper`，严格保持 key 大小写与结构 |
| `github.com/mattn/go-runewidth` | CJK 与 Emoji（如国旗）终端列宽对齐 | 替代 Bash 中的 3-byte UTF-8 近似计算 |

> 不引入：`viper`、`goja`/JS 引擎、`gorilla/websocket`（`/logs` 与 `/traffic` 走原生 HTTP chunked 流即可；`connections --watch` 采用可取消的 1s 定时轮询 `GET /connections`，简单稳定且零额外依赖）。

### 4.2 项目目录结构

```text
clashctl/
├── cmd/clashctl/
│   └── main.go                 # 入口、signal context、退出码映射
├── internal/
│   ├── cli/                    # Cobra 命令定义与参数绑定（瘦命令层）
│   ├── config/                 # config.yaml / profiles.yaml 加载、默认值、路径展开、sun_path 校验
│   ├── enhance/                # Clash Verge YAML 增强链（rules/proxies/groups/merge）+ script 检测
│   ├── mihomo/                 # Unix Socket HTTP Client + API 数据模型 + 流式读取
│   ├── core/                   # CoreManager（launchd 感知 + boot 守护 + 直启兜底 + 端口/进程检测）
│   ├── service/                # launchd plist 生成、plutil 校验、bootstrap/bootout/kickstart/print
│   ├── sysproxy/               # macOS networksetup 封装（HTTP/HTTPS/SOCKS + bypass + 安全关闭）
│   ├── profile/                # 订阅下载、UA/代理回退、diff、原子更新、备份与回滚
│   ├── migrate/                # Clash Verge Rev 只读数据迁移
│   ├── doctor/                 # 全链路诊断与修复建议生成
│   └── ui/                     # TTY 颜色、runewidth 对齐、流量倍率拆分、表格/测速输出
├── go.mod
└── go.sum
```

---

## 5. 详细模块设计

### 5.1 路径规范、权限与配置 Schema（`internal/config`）

默认路径（所有路径在加载阶段统一经 `ExpandPath` 展开 `~` 为绝对路径）：

```text
CLI 配置:         ~/.config/clashctl/config.yaml
Profile 元数据:   ~/.config/clashctl/profiles.yaml
Profile 与扩展:   ~/.config/clashctl/profiles/
全局增强配置:     ~/.config/clashctl/profiles/Merge.yaml
运行时目录:       ~/.config/clashctl/runtime/          # 保留 cache.db、Country.mmdb、geoip.dat、geosite.dat
运行时配置:       ~/.config/clashctl/runtime/config.yaml
备份目录:         ~/.config/clashctl/backups/          # 保留最近 10 份时间戳目录
状态根目录(0700): ~/.local/state/clashctl/
API Socket:       ~/.local/state/clashctl/mihomo.sock  # 强制校验 len(path) < 104
直启模式 PID:     ~/.local/state/clashctl/core.pid
核心日志:         ~/.local/state/clashctl/logs/core.log
launchd plist:    ~/Library/LaunchAgents/local.clashctl.plist
```

**`~/.config/clashctl/config.yaml` 完整结构：**

```yaml
core:
  binary: ""                               # 为空时按序探测: PATH -> /opt/homebrew/bin/mihomo -> /opt/homebrew/opt/mihomo/bin/mihomo -> /usr/local/bin/mihomo
  workdir: ~/.config/clashctl/runtime
  config: ~/.config/clashctl/runtime/config.yaml
  mixed_port: 7897
  log_level: info

api:
  socket: ~/.local/state/clashctl/mihomo.sock
  secret: ""                               # Unix socket 可留空，安全边界依赖目录 0700 权限

proxy:
  enabled: true                            # start/boot 时是否自动开启系统代理
  socks: true                              # 是否同步配置 SOCKS5 系统代理（对齐 Clash Verge）
  services: []                             # 为空表示所有未禁用的网络服务；可指定如 ["Wi-Fi"]
  bypass:
    - 127.0.0.1
    - localhost
    - "*.local"
    - 192.168.0.0/16
    - 10.0.0.0/8

subscription:
  user_agent: "clash-verge/v2.4.2"         # 避免机场拒绝 Go 默认 UA
  proxy_mode: "auto"                       # auto（直连失败且核心在线时自动走本地代理）| direct | force
  timeout_sec: 60

test:
  url: "http://www.gstatic.com/generate_204"
  timeout_ms: 5000
  concurrency: 8

service:
  label: local.clashctl
  auto_start: true
```

**`~/.config/clashctl/profiles.yaml` 结构（补齐 `uid`、`updated`、`extra`）：**

```yaml
current: main
profiles:
  - name: main
    uid: r123456789                        # 可选，保留 Clash Verge 迁移来源标识
    type: remote                           # remote | local
    url: https://example.com/subscription
    file: main.yaml                        # 相对于 ~/.config/clashctl/profiles/
    updated: 1733800000                    # Unix 秒时间戳
    extra:
      upload: 0
      download: 0
      total: 0
      expire: 0
    option:
      update_interval: 1440
      merge: ""                            # 单 profile merge 文件名
      rules: ""                            # {prepend, append, delete}
      proxies: ""                          # {prepend, append, delete}
      groups: ""                           # {prepend, append, delete}
      script: ""                           # 若非空且非模板默认函数，触发安全拦截提示
```

---

### 5.2 Runtime 配置生成与 Clash Verge YAML 增强链（`internal/enhance`）

严格按 Clash Verge Rev 语义执行确定性合并流水线（操作 `yaml.Node` 或有序 `map[string]any`，保持大小写）：

1. **读取原始 Profile YAML**（`profiles/<file>`）。
2. **脚本安全检查**：检查全局 `profiles/Script.js` 与当前 profile 的 `option.script`。复用 `IsTrivialScript`（去 `//` 单行注释与空白后是否等于 `functionmain(config,profileName){returnconfig;}`）；若存在实质性 JS 逻辑且未传 `--ignore-script`，返回明确错误与替代建议。
3. **单 Profile 列表扩展（`rules` / `proxies` / `groups`）**：
   * 支持 Clash Verge Schema：`prepend: []`、`append: []`、`delete: []`。
   * `rules` 按完整规则字符串删除；`proxies` 与 `proxy-groups` 按 `name` 字段删除；前置/追加分别插入列表头/尾。
4. **合并配置（全局 `Merge.yaml` → 单 Profile `option.merge`）**：
   * 支持特殊列表键：`prepend-rules`、`append-rules`、`prepend-proxies`、`append-proxies`、`prepend-proxy-groups`、`append-proxy-groups`。
   * 其余映射键执行**递归深合并**（Map 递归合并，Scalar/Sequence 覆写）。
5. **强制注入 `clashctl` 控制面字段**：
   * `mixed-port: <config.core.mixed_port>`
   * `external-controller: ""`
   * `external-controller-unix: <abs-socket-path>`
   * `log-level: <config.core.log_level>`
   * 若 `api.secret != ""` 写入 `secret`
   * `profile.store-selected: true`（确保 `cache.db` 保留节点选择）
6. **原子校验与落盘**：
   * 写入 `runtime/config.yaml.tmp` → 执行 `mihomo -t -d <workdir> -f <tmp>` → 仅通过时 `os.Rename` 覆盖 `runtime/config.yaml`；绝不清理 `runtime/` 下的 `cache.db`、`Country.mmdb`、`geoip.dat`、`geosite.dat`。

---

### 5.3 mihomo Unix Socket API 客户端（`internal/mihomo`）

```go
type Client interface {
    Version(ctx context.Context) (*VersionResponse, error)
    Configs(ctx context.Context) (*ConfigsResponse, error)
    PutConfigs(ctx context.Context, path string, force bool) error
    PatchMode(ctx context.Context, mode string) error
    PatchTun(ctx context.Context, enable bool) error

    Proxies(ctx context.Context) (*ProxiesResponse, error)
    PutProxy(ctx context.Context, group, name string) error
    Delay(ctx context.Context, name, testURL string, timeoutMs int) (int, error)

    Connections(ctx context.Context) (*ConnectionsResponse, error)
    DeleteConnection(ctx context.Context, id string) error
    DeleteAllConnections(ctx context.Context) error

    Logs(ctx context.Context, level string) (<-chan LogEvent, <-chan error)
    Traffic(ctx context.Context) (<-chan TrafficEvent, <-chan error)

    ProxyProviders(ctx context.Context) (map[string]ProviderInfo, error)
    RuleProviders(ctx context.Context) (map[string]RuleProviderInfo, error)
    UpdateProxyProvider(ctx context.Context, name string) error
    UpdateRuleProvider(ctx context.Context, name string) error
}
```

关键实现细节：
* **三套超时策略**：基于同一个 Unix Domain Socket `http.Transport`（`DialContext` 绑定 `net.Dialer.DialContext(ctx, "unix", sockPath)`）：
  * 普通 API：`5s`
  * 测速 `Delay`：`time.Duration(timeoutMs)*time.Millisecond + 5*time.Second`（避免客户端先于 mihomo 超时断开）
  * 流式 `Logs` / `Traffic`：`Timeout: 0`（无总时长限制，仅依赖 `ctx` 取消与 `ResponseHeaderTimeout: 5s`）
* **URL 路径安全编码**：节点名/策略组名可能含空格、CJK、Emoji、`/` 或 `%`，构造 `http.Request` 时显式设置 `URL.Path` 与 `URL.RawPath`（使用 `url.PathEscape`）。
* **错误上下文**：所有错误统一包装 socket 路径、HTTP 状态码与截断后的响应体（最多 512 字节）。

---

### 5.4 核心进程管理与 `launchd` 服务（`internal/core`, `internal/service`）

* **二进制自动发现**：优先读 `config.yaml` 中 `core.binary`，为空时依次查 `exec.LookPath("mihomo")` → `/opt/homebrew/bin/mihomo` → `/opt/homebrew/opt/mihomo/bin/mihomo` → `/usr/local/bin/mihomo`。
* **端口冲突识别**：启动前若 `127.0.0.1:<mixed_port>` 已被监听且 Unix Socket 不可达，调用 `lsof -nP -iTCP:<port> -sTCP:LISTEN` 识别占用进程；若为 `verge-mihomo` / `clash-verge`，明确提示「检测到 Clash Verge.app 正在运行，请先退出 GUI 或更换端口」。
* **Stale Socket 清理**：启动核心前若 socket 文件存在，先尝试 `net.DialTimeout("unix", sockPath, 300ms)`；仅在连接被拒（`ECONNREFUSED`）时删除残留文件。
* **`clashctl boot`（内部子命令，仅供 `launchd` 调用）**：
  * 生成/校验配置 → 清理 stale socket → 前台启动 `mihomo -d <abs-workdir> -f <abs-config>` 并重定向日志到 `<abs-core.log>` → 监听 `SIGTERM`/`SIGINT`/`SIGHUP` 转发给子进程 → 轮询就绪（进程存活 + `GET /version` + TCP 监听）→ 若 `proxy.enabled` 则打开系统代理 → `Wait()` 子进程退出码透传（便于 `KeepAlive.SuccessfulExit: false` 自动拉起）。
* **`launchd` 管理（`service enable / disable / status / restart`）**：
  * 生成 `~/Library/LaunchAgents/local.clashctl.plist`（全绝对路径，指向当前 `clashctl` 可执行文件的 `filepath.EvalSymlinks` 真实路径 + `boot` 参数），并用 `plutil -lint` 校验。
  * `enable`：若存在手动直启的核心先平滑停止，再执行 `bootout`（含异步卸载轮询 `launchctl print`）→ `bootstrap gui/$UID <plist>` → 等待端口与 socket 就绪。
  * `disable`：`bootout` + 轮询确认卸载 + 删除 plist。
* **`restart` 零误伤流程**：先在临时路径生成并执行 `mihomo -t` 校验 → 校验通过后才记录当前系统代理开关状态 → 停止旧核心 → 启动新核心 → 恢复系统代理状态（若新配置不合法则原地报错，不中断当前在跑的服务）。

---

### 5.5 系统代理管理（`internal/sysproxy`）

* 枚举 `networksetup -listallnetworkservices`，跳过首行提示和 `*` 开头的禁用服务；若 `config.proxy.services` 非空则取交集。
* `on`：设置 HTTP（`-setwebproxy`）、HTTPS（`-setsecurewebproxy`）、可选 SOCKS5（`-setsocksfirewallproxy`）到 `127.0.0.1:<mixed_port>`，并写入 `proxy.bypass`（`-setproxybypassdomains`）。
* `off`：分别检查 HTTP / HTTPS / SOCKS 当前值，**仅当 `Server == 127.0.0.1 && Port == mixed_port` 时才关闭对应协议**，绝不误伤 Charles / Proxyman 等其他代理工具。
* `status`：输出各网络服务的 HTTP/HTTPS/SOCKS 启用状态、是否与当前 `mixed_port` 一致、核心版本/模式/TUN 状态以及各 Selector 策略组当前选中节点。

---

### 5.6 节点、测速、模式与 TUN（对齐原 `clash` 体验）

* **Selector 排序与默认组**：完全沿用 [clash](file:///Users/minnnnnng_/Documents/scripts/clashctl/clash#L62-L70) 逻辑——优先按 `proxies["GLOBAL"].all` 中 `type == "Selector"` 的顺序排列，缺省组取 `selectors[0]`；若无 `GLOBAL` 则回退按字典序过滤 `Selector`。
* **`nodes [group] [--filter kw]`**：
  * 解析节点名末尾 `流量倍率:([0-9.]+)$` 为独立「倍率」列，用 `go-runewidth` 按固定显示宽度对齐名称，输出 `ID / 当前标记(>) / 节点名 / 倍率 / 最近延迟`。
  * 仅在 stdout 为 TTY 且未设 `NO_COLOR`/`--no-color` 时输出 ANSI 颜色，管道输出严格纯文本。
* **`use [group] <ID|query>`**：
  * 纯数字按 1-based 序号；非数字依次尝试：精确匹配 → 大小写敏感子串 → 大小写不敏感子串；多匹配时打印候选列表并退出非零；`PUT /proxies/<group>` 后**回读 `/proxies`** 确认 `now == target`。
* **`test [group] [--top 5] [--concurrency 8] [--timeout 5s]`**：
  * Worker Pool 并发测速，每完成一个节点即实时打印一行（当前节点标红 `←`），末尾输出按延迟升序的「最快 N 个」榜单；`Ctrl+C` 通过 `ctx` 立即取消所有在途请求。
* **`mode [rule|r|global|g|direct|d]`**：支持单字母简写与查询。
* **`tun [status|on|off]`**：
  * `on` 前检查当前运行 `mihomo` 进程所属用户（非 `root` 时明确拒绝并给出 `sudo` 启动提示，因为 macOS 创建 `utun` 必须 root）。
  * 发送 `PATCH /configs {"tun":{"enable":...}}` 后**必须回读 `GET /configs`** 校验 `tun.enable` 是否生效（mihomo 创建 TUN 失败时也会返回 204 并静默回滚）。

---

### 5.7 Profile 管理、日志/连接/流量、Doctor 与迁移

* **Profile 完整命令集**：
  * `profile add <name> <url|file>`、`profile remove <name>`、`list / use / update [name|--all] [--proxy auto|direct|force] [--ignore-script] / diff [backup] / backup / restore <backup>`。
  * `profile update` 完整事务：带 Clash UA 下载 → `auto` 模式下直连失败且核心在线时自动走 `http://127.0.0.1:<mixed_port>` 重试 → 解析 YAML 校验存在 `proxies` 或 `proxy-providers` → 解析 `subscription-userinfo` 响应头 → 跑增强链生成临时 runtime 配置 → `mihomo -t` 校验 → 创建时间戳备份（保留最近 10 份，`cache.db` 视为可选最佳努力复制避免 bbolt 锁问题）→ 原子替换 `profiles/<file>`、`profiles.yaml`、`runtime/config.yaml` → 若核心在跑则调用 `PUT /configs?force=true` 热重载，失败时自动从刚生成的备份完整回滚。
* **日志 / 连接 / 流量 / Providers**：
  * `log`：不加 `-f` 读取 `~/.local/state/clashctl/logs/core.log` 最近 N 行（支持 `--lines`、`--level`、`--grep`）；加 `-f` 连接 Unix Socket `/logs?level=...` 实时流式输出，可选 `--file` 同步落盘。
  * `connections [--watch] [--sort traffic|time|host]` 与 `kill <id> | --domain <d> | --all`。
  * `traffic [--watch]`：单次或流式展示实时上下行速率与累计流量。
  * `providers list [--type all|proxy|rule]`、`providers update [name]`：同时覆盖 `proxy-providers` 与 `rule-providers`。
* **自诊断 `doctor`**：
  * 逐项检查并输出状态 + 精确修复命令：`config.yaml`、`core binary`、`sun_path < 104`、`core process & user`、端口冲突（含 `verge-mihomo` 识别）、`api socket`、`runtime config (mihomo -t)`、`GeoIP/GeoSite 数据文件`、`system proxy`、`launchd plist & 状态`、`profiles & script.js 检测`、`logs 可写性`。
* **Clash Verge Rev 一键迁移（`migrate --from clash-verge [--source <dir>]`）**：
  * 默认只读读取 `~/Library/Application Support/io.github.clash-verge-rev.clash-verge-rev`：
    * 解析 `profiles.yaml`，将 `uid` 映射为可读且去重的文件名/Profile 名，保留 `url`、`updated`、`extra` 与 `option`。
    * 复制 `profiles/*.yaml`、`Merge.yaml`、引用的扩展文件；检测 `Script.js` 及单 profile `script`，若非空给出告警列表。
    * 读取 `verge.yaml` 中的 `verge_mixed_port` 与 `system_proxy_bypass` 写入新 `config.yaml`。
    * 复制 `cache.db`、`Country.mmdb`、`geoip.dat`、`geosite.dat`、`ASN.mmdb`（存在即复制）到 `runtime/`。
    * 生成初始 `runtime/config.yaml` 并执行 `mihomo -t` 验收；绝不修改 Clash Verge 原目录，不覆盖旧 `clash` 命令。

---

## 6. 分阶段交付里程碑（替代原 11 Phase 平铺）

### Milestone 1（MVP — 已完成）
1. **Bootstrap & Config**：初始化 Go module（`cobra` + `yaml.v3` + `go-runewidth`）、配置与路径展开、`sun_path` 校验。
2. **YAML 增强链与 Runtime 生成**：实现 `rules/proxies/groups` 扩展 + `Merge.yaml` 深合并 + `script.js` 检测 + 原子生成 + `mihomo -t` 校验。
3. **mihomo Unix Socket 客户端**：实现基础 API（`Version/Configs/PutConfigs/PatchMode/PatchTun/Proxies/PutProxy/Delay`）。
4. **Core & launchd 统一生命周期**：实现 `boot / start / stop / restart / service enable|disable|status|restart`。
5. **系统代理与日常控制命令**：实现 `on / off / status / nodes / use / test / mode / tun`。
6. **迁移与自诊断**：实现 `migrate --from clash-verge` 与 `doctor`。

### Milestone 2（完整订阅管理与实时观测 — 已完成）
7. **Profile 完整生命周期**：`profile add / remove / list / use / update / diff / backup / restore`（含 UA、代理自动回退、`PUT /configs?force=true` 热重载与失败自动回滚）。
8. **实时观测与连接管理**：`log [-f]`、`connections [--watch]`、`kill`、`traffic [--watch]`。

### Milestone 3（扩展能力与打磨 — 已完成）
9. **Providers 与 Shell 补全**：`providers list / update`（proxy + rule）、`completion zsh|bash|fish`、`init`。
10. **文档与切换指南**：完成 `README.md`，提供从旧 Bash `clash` 平滑切换指南。

---

## 7. 验证计划（Verification Plan）

### 7.1 单元测试（`go test -race ./...`）
* `internal/config`：路径 `~` 展开、`sun_path >= 104` 报错、binary 探测顺序、`profiles.yaml` 往返序列化不丢字段。
* `internal/enhance`：`rules/proxies/groups` 的 `prepend/append/delete`、`Merge.yaml` 的 `prepend-rules` 与深合并、大小写保留、`IsTrivialScript` 正反例、控制面字段强覆写。
* `internal/mihomo`：使用临时短路径（`/tmp/cc-*.sock`，规避 macOS `t.TempDir()` 路径过长触发 `sun_path` 104 字节限制）起本地 `httptest` Unix Socket mock server，覆盖特殊字符节点名 URL 编码、`Delay` 超时、流式 `Logs`/`Traffic` 的 `ctx` 取消、`PatchTun` 回读。
* `internal/ui` & 选择逻辑：`GLOBAL.all` 排序与无 `GLOBAL` 回退、序号/精确/子串/歧义匹配、`流量倍率:x` 拆分、CJK + Emoji 对齐宽度、无 TTY 时零 ANSI 转义符。
* `internal/profile`：`subscription-userinfo` 解析、`proxies` vs `proxy-providers` 校验、`diff` 增删统计、热重载失败自动回滚。
* `internal/service` & `internal/sysproxy`：plist XML 生成（不含 `~`）、`networksetup` 输出解析、`off` 绝不误关非 `mixed_port` 代理。

### 7.2 macOS 端到端手工验收
1. 安装 `mihomo`（`brew install mihomo`）并编译单二进制 `go build -o bin/clashctl ./cmd/clashctl`。
2. 执行 `clashctl migrate --from clash-verge` → 验证原 Clash Verge 目录未被修改，且 `clashctl doctor` 输出清晰。
3. 执行 `clashctl start` / `status` / `nodes` / `use` / `test` / `mode` / `off` / `on` → 验证 `7897` 监听、`mihomo.sock` 通信、管道输出无 ANSI 乱码。
4. 执行 `clashctl service enable` → `kill -9 <mihomo-pid>` 验证 10s 内自动拉起 → `clashctl stop` 验证不会再被拉起 → `clashctl service disable` 验证移除。
5. 执行 `clashctl profile update`（含故意构造非法配置验证回滚）→ 验证节点选择保留、备份可 `restore`。
6. 执行 `clashctl log -f`、`clashctl connections --watch`、`clashctl traffic --watch` 并按 `Ctrl+C` 验证干净退出。
