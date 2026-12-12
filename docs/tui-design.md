# `clashctl` 交互式 TUI 设计文档

## 1. 背景与设计目标

`clashctl` 目前已具备完整的命令行控制面以及基于 `charmbracelet/bubbletea` + `charmbracelet/lipgloss` 的只读监控面板 `clashctl dashboard`（[internal/dashboard](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/dashboard/model.go)）。但在日常使用中，用户仍需要记忆多组子命令与 flag（如 `nodes`/`use`/`test`、`profile update/diff/restore`、`connections`/`kill`/`log`、手动编辑 `config.yaml` 等）。

本设计的目标是在**不新增常驻 TCP 端口、不破坏 `0700` Unix Socket 安全边界、保持单二进制纯 Go 架构**的前提下，将只读 `dashboard` 演进为全功能**交互式终端控制中心**：

- **零记忆成本**：通过顶部 5 个带 Nerd Font 图标的功能标签页、统一 Vim 级联导航（`h/j/k/l`）与底部上下文快捷键提示栏，覆盖节点切换、测速、订阅管理、排障与系统配置。
- **保留脚本能力**：所有既有 CLI 子命令（`on`/`off`/`use`/`profile`/`doctor` 等）完全保留，自动化与管道场景不受影响。
- **安全护栏内建**：危险操作（删订阅、回滚备份、断全连接、重启核心）统一走二次确认弹窗；配置修改统一走原子写入与 `mihomo -t` 校验。
- **安全优先于 Web**：维持 [internal/enhance/runtime.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/enhance/runtime.go) 中 `external-controller: ""` 的设计，不暴露常驻本地端口。

---

## 2. 入口命令、兼容性与运行模式

### 2.1 CLI 入口与参数

升级既有 `clashctl dashboard` 命令，增加 `ui` 作为别名，并新增可选图标降级参数：

```bash
clashctl dashboard [--tab <overview|proxies|profiles|inspect|settings>] [--interval 1s] [--probe-interval 10s] [--ascii-icons]
clashctl dash ...
clashctl ui ...
```

- `--tab`：指定启动后默认定位的标签页，默认 `overview`。
- `--interval` / `--probe-interval`：沿用现有监控刷新与 4 站点探测周期。
- `--ascii-icons`：关闭 Nerd Font 图标，降级为纯 ASCII 符号（也可通过环境变量 `CLASHCTL_ASCII_ICONS=1` 开启）。
- **待确认拓展**：是否在无子命令直接执行 `clashctl`（且标准输出为交互式 TTY）时默认启动 TUI，而在非 TTY 或传 `--help` 时保持输出帮助信息（见第 8 节待确认项）。

### 2.2 终端运行模式

- 启用 `tea.WithAltScreen()`，退出后自动恢复原终端屏幕内容，不污染 shell 历史。
- 可选启用 `tea.WithMouseCellMotion()` 支持点击切换 Tab、点击选中列表行与滚轮滚动；所有交互保证 **100% 纯键盘可完成**，无鼠标依赖。
- 复用 `--no-color` 与 `NO_COLOR` 环境变量降级能力。

---

## 3. 整体信息架构与全局交互规范

### 3.1 屏幕区域划分

整个 TUI 采用「固定顶栏 + 自适应主视口 + 固定底栏」三段式布局：

1. **顶部 Chrome（3 行正文 + 边框）**：
   - 状态摘要行：`clashctl` 版本、`mihomo` 版本、核心在线状态与模式（`Online (rule)` / `Offline`）、`SysProxy` 状态、`TUN` 状态、当前时间。
   - 健康/提示行：`Doctor` 12 项自诊断摘要（全通过显示 `Health: 12/12 OK`，存在异常或未保存设置时展示首条高亮提示）。
   - 标签导航栏：`[1: Overview]` `[2: Proxies]` `[3: Profiles]` `[4: Inspect]` `[5: Settings]`。
2. **主视口（自适应剩余高度与宽度）**：
   - 宽屏模式（终端宽度 `> 80` 列）：采用多卡片或左右分栏布局（左栏为 L1 上级菜单，右栏为 L2 下级菜单/详情/操作区）。
   - 窄屏模式（终端宽度 `<= 80` 列）：单列堆叠，统一使用 `l` 进入下级菜单、`h` 返回上级菜单的栈式下钻导航。
3. **底部 Chrome（2 行）**：
   - **Toast 通知条**：异步展示操作结果或正在执行的后台动作（如 `✓ Switched Proxy -> HK-IEPL-01 (42ms)`、`⟳ Testing 24 nodes...`、`✗ TUN failed: mihomo not running as root`），成功提示 4 秒自动消退。
   - **上下文快捷键提示栏**：根据当前 Tab 与菜单层级动态渲染可用按键。

### 3.2 统一导航规范与无冲突全局快捷键

**所有页面严格遵循同一套 Vim 导航模型，且任何子页面都不允许覆盖 `1-5` 与 `h/j/k/l`（文本输入/搜索输入态除外）：**

1. **输入态优先（最高优先级）**：
   - 文本输入框（`/` 搜索、新增订阅表单、Settings 行内字符串/数字编辑）激活时，按键录入文本；`Esc` 退出输入态、`Enter` 提交。
   - 确认弹窗激活时，`y`/`Enter` 确认，`n`/`h`/`Esc` 取消。
2. **Tab 切换（全局）**：
   - `1` / `2` / `3` / `4` / `5`：直接切换至 `1:Overview`、`2:Proxies`、`3:Profiles`、`4:Inspect`、`5:Settings`。
   - `Tab` / `Shift+Tab`：向后 / 向前循环切换 Tab。
3. **Vim 层级菜单导航（全局统一）**：
   - `j` / `k`（兼容 `↓` / `↑`）：在当前聚焦菜单/列表中**上下移动光标**，或在只读视口（Doctor、Diff、Logs、Help）中**上下滚动**；`g` / `G` 跳至首行 / 末行，`Ctrl+d` / `Ctrl+u` 半页翻滚。
   - `l`（兼容 `→` / `Enter`）：**进入下级菜单**（从左栏 L1 进入右栏 L2、从 L2 进入 L3 子页/详情弹窗/字段编辑态）。
   - `h`（兼容 `←` / `Esc`）：**返回上级菜单**（关闭 L3 子页/弹窗回到 L2、从右栏 L2 回到左栏 L1）。位于 L1 根菜单时按 `h` 无副作用（**绝不误退出 TUI**）。
4. **无冲突全局控制键（避开 `1-5`、`h/j/k/l`、`g/G`、`t/T`、`u/U`、`c/v`）**：
   - `p`：切换 macOS 系统代理（`sysproxy.Manager.On` / `Off`）。
   - `m`：轮换路由模式（`rule -> global -> direct -> rule`）。
   - `Ctrl+T`：切换 TUN 模式（调用 `PatchTun` 并回读 `/configs` 校验是否因非 root 被回滚；改用 `Ctrl+T` 彻底避免与 Proxies 中的 `t`/`T` 测速冲突）。
   - `Ctrl+R`：重建运行时配置并安全重启核心（弹出确认框）。
   - `S`（核心离线时可用）：直接启动 `mihomo` 核心（`core.Manager.Start`）。
   - `?`：打开/关闭全量快捷键帮助浮层。
   - `q` / `Ctrl+C`：退出 TUI（若有未保存设置，先弹出确认提示）。

### 3.3 各 Tab 菜单层级映射表

| Tab | L1 上级菜单（按 `l` 深入） | L2 下级菜单 / 视图（按 `h` 返回 L1） | L3 子页 / 弹窗（按 `h` 返回 L2） |
| --- | --- | --- | --- |
| **1:Overview** | 总览面板（实时流量、Top 5、资源、站点延迟） | Doctor 12 项健康诊断子页（按 `l` 进入） | — |
| **2:Proxies** | 左侧：策略组菜单（`Proxy`, `Streaming`, ...） | 右侧：当前组节点列表（切节点/`/`搜索/`t`/`T`测速） | — |
| **3:Profiles** | 左侧：订阅与本地 Profile 列表 | 右侧：Profile 详情、增强链与快照备份列表 | Diff 对比视图 / 新增表单 / 确认弹窗 / `$EDITOR` |
| **4:Inspect** | 左侧：排障菜单（`Connections` / `Logs`） | 右侧：活跃连接表 / 实时日志流视口 | 连接详情弹窗（完整链路、源目标、断连） |
| **5:Settings** | 左侧：配置分组菜单（`Core`/`Proxy`/`Subscription`/`Test`/`Service`/`Files`） | 右侧：当前分组配置项列表 / 服务操作 / 文件清单 | 行内编辑态 / `services`·`bypass` 列表子页 / `$EDITOR` |

### 3.4 Nerd Font 图标规范与降级策略

沿用 [internal/dashboard/view.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/dashboard/view.go#L37-L43) 已使用的 BMP 私用区（PUA）Nerd Font 编码规范（全部采用稳定单宽占位的 FontAwesome / Octicons 码位，避免 4 字节扩展码位在不同终端中的宽度漂移）：

| 位置 / 菜单项 | Nerd 图标 | Unicode 码位 | Nerd Font 名称 | ASCII 降级 (`--ascii-icons`) |
| --- | --- | --- | --- | --- |
| Tab 1: Overview | `` | `\uf0e4` | `nf-fa-tachometer` | `[*]` |
| Tab 2: Proxies | `` | `\uf0ac` | `nf-fa-globe` | `[P]` |
| Tab 3: Profiles | `` | `\uf15c` | `nf-fa-file_text` | `[F]` |
| Tab 4: Inspect / 搜索 | `` | `\uf002` | `nf-fa-search` | `[I]` / `/` |
| Tab 5: Settings | `` | `\uf013` | `nf-fa-cog` | `[S]` |
| Overview: 流量卡片（复用） | `` | `\uf437` | `nf-oct-pulse` | `~` |
| Overview: 总计卡片（复用） | `` | `\uf1c0` | `nf-fa-database` | `#` |
| Overview: 进程 / Settings: Core | `` | `\uf2db` | `nf-fa-microchip` | `CPU` |
| Overview: 延迟 / URLTest / Settings: Test | `` | `\uf0e7` | `nf-fa-bolt` | `ms` |
| Overview -> Doctor 诊断页 | `` | `\uf0f1` | `nf-fa-stethoscope` | `[+]` |
| Proxies: Selector 策略组 | `` | `\uf0e8` | `nf-fa-sitemap` | `[G]` |
| Profiles: 远程订阅 (`remote`) | `` | `\uf0c2` | `nf-fa-cloud` | `[R]` |
| Profiles: 本地配置 (`local`) | `` | `\uf15b` | `nf-fa-file` | `[L]` |
| Profiles: 增强链 (`Merge`/`Rules`) | `` | `\uf12e` | `nf-fa-puzzle_piece` | `[+]` |
| Profiles: 快照备份 (`backup`) | `` | `\uf1da` | `nf-fa-history` | `[B]` |
| Profiles: Diff 对比视图 | `` | `\uf440` | `nf-oct-diff` | `[D]` |
| Inspect: Connections（复用） | `` | `\uf469` | `nf-oct-plug` | `[C]` |
| Inspect: Logs | `` | `\uf120` | `nf-fa-terminal` | `[L]` |
| Settings: Proxy | `` | `\uf0ac` | `nf-fa-globe` | `[P]` |
| Settings: Subscription | `` | `\uf0ed` | `nf-fa-cloud_download` | `[U]` |
| Settings: Service (`launchd`) | `` | `\uf085` | `nf-fa-cogs` | `[S]` |
| Settings: Files (`$EDITOR`) | `` | `\uf044` | `nf-fa-edit` | `[E]` |

- **默认行为**：默认开启 Nerd Font 图标，与现有 `clashctl dashboard` 视觉风格保持一致。
- **降级开关**：传入 `--ascii-icons` 或设置 `CLASHCTL_ASCII_ICONS=1` 时，自动切换为上表右侧纯 ASCII 标识，确保无 Nerd Font 终端也能整齐排版。

### 3.5 二次确认与离线降级策略

- **必须弹窗确认的操作**：删除 Profile、从备份回滚配置、断开全部连接（`kill --all`）、重启 `mihomo` 核心、放弃未保存的 `Settings` 退出。
- **核心离线降级**：当 `mihomo` 未运行或重启中断时，TUI **不退出**。`Overview` / `Proxies` / `Inspect` 展示离线引导（提示按 `S` 启动核心或按 `l` 进入 `Doctor` 排查）；`Profiles`（本地查看/备份/回滚）与 `Settings`（修改 `config.yaml` 与 `launchd` 自启）仍可正常使用。

---

## 4. 终端 ASCII 布局图（含 Nerd 图标 · 全页面完整清单）

> 说明：以下宽屏页面均按 **90 列**宽度精确对齐，弹窗与窄终端页面均按 **60 列**宽度对齐；左侧 `▸` 表示当前聚焦面板中的选中项。

### 4.1 Tab 1: Overview

#### 4.1.1 Overview 主页面（宽屏）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:10:05 │
│ Health: 12/12 OK                                            [按 l 进入 Doctor 12项诊断]│
│ [1: Overview]  2: Proxies  3: Profiles  4: Inspect  5: Settings           [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  实时流量速率 & 活跃连接 Top 5 (1s) ───────────────────────────────────────────────╮
│ ▲ 上传速率   128.4 KB/s (峰值 642.0 KB/s)    ▼ 下载速率    12.8 MB/s (峰值 28.4 MB/s)  │
│ ▁▁▂▁▁▃▄▃▂▁▁▁▂▃▅▆▄▂▁▁▁▂▃▂▁▂▃▄▃▂▁▁▁▂▃▄▃▂▁      ▂▃▄▆▇█▇▅▄▃▂▃▅▇█▇▆▄▃▂▁▂▄▆▇█▆▅▃▂▃▄▅▆▇█▆▄▂   │
│                                                                                        │
│ 活跃连接 Top 5 (按实时速率)                                  ▲ 上传速率    ▼ 下载速率  │
│  1. rr3---sn-ogueln7e.googlevideo.com    [HK-IEPL-01]          18.2 KB/s     9.4 MB/s  │
│  2. github.com:443                       [SG-BGP-02]            6.4 KB/s     2.1 MB/s  │
│  3. api.openai.com:443                   [US-03]               41.0 KB/s   820.5 KB/s  │
│  4. assets.github.com:443                [SG-BGP-02]            1.2 KB/s   310.0 KB/s  │
│  5. www.baidu.com:443                    [DIRECT]               0.8 KB/s    42.1 KB/s  │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  流量总计与连接 ─────────╮╭───  进程资源占用 ─────────╮╭───  站点延迟 (10s) ─────╮
│ 活动连接数      42           ││ mihomo (PID 4120)          ││ baidu   ███░░░░░░   24ms │
│ 上传总量        1.24 GB      ││   CPU:  4.2%   MEM: 86.5MB ││ github  █████░░░░  118ms │
│ 下载总量       18.67 GB      ││ clashctl (PID 8932)        ││ google  ██████░░░  146ms │
│ 当前 Profile    main         ││   CPU:  0.4%   MEM: 14.2MB ││ youtube ███████░░  184ms │
╰──────────────────────────────╯╰────────────────────────────╯╰──────────────────────────╯
 ✓ Switched Proxy -> HK-IEPL-01 (42ms)
 [1-5]切Tab [l]Doctor诊断 [p]系统代理 [m]模式 [Ctrl+T]TUN [r]站点测速 [Ctrl+R]重启 [q]退出
```

#### 4.1.2 Overview 下级页面：Doctor 12 项健康诊断（按 `l` 进入，`h` 返回）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:10:12 │
│ Health: 11/12 OK · 1 Warn                                                              │
│ [1: Overview]  2: Proxies  3: Profiles  4: Inspect  5: Settings           [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Overview > Doctor 12项健康诊断 (11 OK, 1 Warn, 0 Fail) ───────────────── [h]返回 ─╮
│ ▸  1. [OK]   mihomo binary       /opt/homebrew/bin/mihomo (v1.19.2)                    │
│    2. [OK]   config.yaml         valid (~/.config/clashctl/config.yaml)                │
│    3. [OK]   profiles.yaml       active profile: main (86 nodes)                       │
│    4. [OK]   runtime config      mihomo -t passed (~/.local/state/clashctl/config.yaml)│
│    5. [OK]   socket directory    0700 drwx------ (~/.local/state/clashctl)             │
│    6. [OK]   socket sun_path     41 bytes (< 104 bytes limit)                          │
│    7. [OK]   core API            Unix socket reachable                                 │
│    8. [OK]   system proxy        Wi-Fi HTTP/HTTPS/SOCKS -> 127.0.0.1:7897              │
│    9. [WARN] launchd service     local.clashctl not installed (run: service enable)    │
│   10. [OK]   geodata             geoip.metadb & geosite.dat present                    │
│   11. [OK]   enhancements        Merge.yaml valid, no blocking Script.js               │
│   12. [OK]   log file            core.log writable (1.8 MB)                            │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ 建议修复: 按 [5] 进入 Settings ->  Service 开启开机自启，或执行 service enable        │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [j/k]上下查看  [r]重新执行12项诊断  [h]返回 Overview  [1-5]切Tab  [q]退出
```

#### 4.1.3 Overview 离线降级页面（核心 `Offline` 时）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo -         ! Offline         SysProxy: OFF  TUN: OFF  15:10:20 │
│ Health: 9/12 OK · 1 Fail: core API not reachable (run clashctl start or press S)       │
│ [1: Overview]  2: Proxies  3: Profiles  4: Inspect  5: Settings           [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭─── ! 核心当前未运行 (Offline) ─────────────────────────────────────────────────────────╮
│                                                                                        │
│   mihomo Unix Socket 无响应: ~/.local/state/clashctl/mihomo.sock                       │
│                                                                                        │
│   可用操作:                                                                            │
│     [S] 立即启动 mihomo 核心 (core.Manager.Start)                                      │
│     [l]  进入 Doctor 查看 12 项自诊断与修复建议                                       │
│     [3]  进入 Profiles 检查订阅或从备份快照恢复                                       │
│     [5]  进入 Settings 检查 binary / mixed_port / launchd 配置                        │
│                                                                                        │
│   面板将在后台每秒自动探测核心状态，核心恢复后自动重连流量与监控视图。                 │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 ! Core offline — press [S] to start mihomo
 [S]启动核心  [l]Doctor诊断  [1-5]切换Tab  [?]帮助  [q]退出
```

---

### 4.2 Tab 2: Proxies（策略组与节点选择 · 宽屏双栏）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:10:30 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  [2: Proxies]  3: Profiles  4: Inspect  5: Settings          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 策略组 (6) ────────╮╭───  L2 节点列表: Proxy (24 nodes · 排序:原序) ──────────╮
│ ▸  Proxy        [Selector]││  搜索: / hk_________________________________  [Esc清除] │
│     HK-IEPL-01        42ms ││ ──────────────────────────────────────────────────────── │
│    Streaming    [Selector]││   1    HK-BGP-01           1.0x   ███░░░░░░░    58ms     │
│     SG-BGP-02         88ms ││   2 >  HK-IEPL-01          1.5x   ██░░░░░░░░    42ms     │
│    OpenAI       [Selector]││   3    HK-IEPL-02          1.5x   ████░░░░░░    67ms     │
│     US-West-03       165ms ││   4    HK-Premium-04       2.0x   ██████░░░░   134ms     │
│    GitHub       [Selector]││   5    HK-Streaming-05     1.0x   █████████░   312ms     │
│     DIRECT            12ms ││   6    HK-Backup-06        0.5x   ──────────   Timeout   │
│    Final        [Selector]││   7    HK-Lite-07          1.0x   ░░░░░░░░░░    -        │
│     Proxy             42ms ││                                                          │
│    Auto-Best    [URLTest] ││                                                          │
│     HK-IEPL-01        42ms ││ 进度:  测速中 18/24 (并发 8) ... [Esc]取消测速          │
╰────────────────────────────╯╰──────────────────────────────────────────────────────────╯
 ⟳ Testing group Proxy (18/24)...
 [h/l]上下级切栏 [j/k]上下移动 [Enter]选中节点 [/]搜索 [t]测单节点 [T]测整组 [s]延迟排序
```

---

### 4.3 Tab 3: Profiles

#### 4.3.1 Profiles 主页面（宽屏双栏：L1 列表 / L2 详情与备份）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:10:40 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  [3: Profiles]  4: Inspect  5: Settings          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 订阅与配置 (3) ────╮╭───  L2 配置详情: main (Active) ─────────────────────────╮
│ ▸ ●  main        [remote] ││ 类型:  remote (86 nodes)                                │
│       86 nodes · 2h ago    ││ 来源: https://sub.example.com/api/v1/client?token=***    │
│       ████████░░ 142/200G  ││ 文件: ~/.config/clashctl/profiles/main.yaml              │
│                            ││ 更新: 2026-12-12 12:15:00   到期: 2027-06-30             │
│   ○  work-vpn     [local] ││  增强链: Merge.yaml ✓ | Rules - | Proxies - | Script -  │
│       12 nodes · 5d ago    ││ ──────────────────────────────────────────────────────── │
│                            ││  快照备份列表 (按 j/k 选择, l 查看 Diff, B 恢复):       │
│   ○  backup-sub  [remote] ││ ▸ 1. 20261212-121500  (auto: update main)                │
│       48 nodes · 1d ago    ││   2. 20261211-093012  (manual snapshot)                  │
│       ███░░░░░░░  38/100G  ││   3. 20261210-210400  (auto: before restore)             │
│                            ││                                                          │
│                            ││ 快捷: [Enter]激活 [u]更新 [U]全更 [a]新增 [x]删除 [b]备份│
╰────────────────────────────╯╰──────────────────────────────────────────────────────────╯
 ✓ Loaded 3 profiles, 3 backups
 [h/l]上下级切栏 [j/k]移动 [Enter]激活 [u/U]更新 [a]新增 [x]删除 [d]Diff [b/B]备份回滚 [e]
```

#### 4.3.2 Profiles 下级页面：Diff 对比视图（L3：按 `d` 或选中备份按 `l` 进入，`h` 返回）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:10:48 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  [3: Profiles]  4: Inspect  5: Settings          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Profiles > main > Diff vs 20261212-121500 ───────────────────────────── [h]返回 ──╮
│ 概要: 节点 +3 / -1   策略组 +0 / -0   规则 +12 / -4                                    │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ [Proxies]                                                                              │
│   + HK-IEPL-05 (trojan · 1.5x)                                                         │
│   + SG-BGP-08  (vless · 1.0x)                                                          │
│   + JP-IIJ-03  (ss · 1.0x)                                                             │
│   - HK-Legacy-02 (removed)                                                             │
│                                                                                        │
│ [Rules]                                                                                │
│   + DOMAIN-SUFFIX,anthropic.com,OpenAI                                                 │
│   + DOMAIN-KEYWORD,claude,OpenAI                                                       │
│   - DOMAIN-SUFFIX,old-cdn.example.com,Proxy                                            │
│                                                                                        │
│ (第 1-11 / 24 行)                                                                      │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [j/k]上下滚动  [g/G]首尾行  [Ctrl+d/u]半页翻滚  [B]恢复此备份  [h]返回 Profiles
```

#### 4.3.3 Profiles 弹窗页：新增订阅表单与删除/回滚确认弹窗（居中覆盖）

```text
╭───  新增订阅 / 本地配置 ────────────────────────────────╮
│  名称 (Name):     work-sub______________________________ │
│  来源 (URL/Path): https://sub.example.com/clash_________ │
│  立即设为激活:    [✓] 设为当前 Profile 并热重载          │
│                                                          │
│             [ Enter 确认添加 ]      [ Esc 取消 ]         │
╰──────────────────────────────────────────────────────────╯

╭─── ! 确认操作 ───────────────────────────────────────────╮
│  确定要删除 Profile "backup-sub" 吗?                     │
│  (本地文件 ~/.config/clashctl/profiles/backup-sub.yaml   │
│   将被永久移除)                                          │
│                                                          │
│               [ y / Enter 确认 ]    [ n / Esc 取消 ]     │
╰──────────────────────────────────────────────────────────╯
```

---

### 4.4 Tab 4: Inspect（排障菜单 · 宽屏双栏）

> 设计要点：取消易与 `l` 冲突的旧热键，统一采用左侧 L1 子菜单（` Connections` / ` Logs`）+ 右侧 L2 视图，`l` 进入右侧交互、`h` 退回左侧菜单。

#### 4.4.1 Inspect -> Connections 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:00 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  [4: Inspect]  5: Settings          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 排障菜单 ─────╮╭───  L2 Connections (42) · 排序:速率降序 ·  / github________ ╮
│ ▸  Connections (42)  ││ ID      目标地址                 链路         ▲上传    ▼下载  │
│    Logs       (LIVE) ││ ▸ a8f12 github.com:443           SG-02        6.4K/s   2.1M/s │
│                       ││   91d04 assets.github.com:443    SG-02        1.2K/s 310.0K/s │
│                       ││   4c7b1 api.github.com:443       SG-02        0.5K/s  18.4K/s │
│                       ││   7e220 gist.github.com:443      SG-02        0.0B/s   1.2K/s │
│                       ││   3f09c raw.githubusercontent    SG-02        0.1K/s   0.8K/s │
│                       ││                                                               │
│                       ││ ───────────────────────────────────────────────────────────── │
│                       ││ 选中: TCP · Source 127.0.0.1:54120 -> 140.82.113.4:443        │
│                       ││ 规则: DOMAIN-SUFFIX,github.com · 按 [l] 看完整链路与流量详情  │
╰───────────────────────╯╰───────────────────────────────────────────────────────────────╯
 [h/l]上下级(h回左栏/l看详情) [j/k]上下移动 [/]过滤 [s]排序 [x]断选中 [X]断全部 [w]宽表
```

#### 4.4.2 Inspect -> Connections -> 连接详情弹窗（L3：选中连接按 `l` 打开，`h` 关闭）

```text
╭───  连接详情: a8f12c90-4e11 ────────────────────────────╮
│  目标主机:   github.com:443                              │
│  目标 IP:    140.82.113.4:443 (TCP · Inbound: mixed)     │
│  源地址:     127.0.0.1:54120                             │
│  命中规则:   DOMAIN-SUFFIX (github.com)                  │
│  完整链路:   Proxy -> SG-Group -> SG-BGP-02              │
│  实时速率:   ▲ 6.4 KB/s   ▼ 2.1 MB/s                     │
│  累计流量:   ▲ 148.2 KB   ▼ 12.6 MB  (持续 00:01:42)     │
│                                                          │
│           [ x 断开此连接 ]        [ h / Esc 返回 ]       │
╰──────────────────────────────────────────────────────────╯
```

#### 4.4.3 Inspect -> Logs 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:10 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  [4: Inspect]  5: Settings          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 排障菜单 ─────╮╭───  L2 Logs (LIVE) · 级别:<info> ·  / openai_______________ ╮
│    Connections (42)  ││ 15:11:02 [INFO] [TCP] 127.0.0.1:54012 -> api.openai.com US-03 │
│ ▸  Logs       (LIVE) ││ 15:11:04 [WARN] [DNS] chatgpt.com timeout via 223.5.5.5 retry │
│                       ││ 15:11:05 [INFO] [TCP] 127.0.0.1:54088 -> cdn.oaistatic  US-03 │
│                       ││ 15:11:07 [INFO] [TCP] 127.0.0.1:54101 -> api.openai.com US-03 │
│                       ││ 15:11:09 [INFO] [TCP] 127.0.0.1:54119 -> auth0.openai   US-03 │
│                       ││                                                               │
│                       ││                                                               │
│                       ││                                                               │
│                       ││ ───────────────────────────────────────────────────────────── │
│                       ││ 状态: 流式订阅中 (缓冲 218/1000 条, 自动滚屏 ON)              │
╰───────────────────────╯╰───────────────────────────────────────────────────────────────╯
 [h]回左栏 [j/k]上下滚屏 [g/G]首尾 [v]切换日志级别 [/]关键词过滤 [Space]暂停/恢复 [C]清空
```

---

### 4.5 Tab 5: Settings（6 个分组完整页面布局）

#### 4.5.1 Settings -> Core 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:20 │
│ ! Unsaved changes: core.mixed_port (按 Ctrl+S 保存后按 Ctrl+R 重建核心生效)            │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Core & API 设置 (需重启核心生效) ─────────────────╮
│ ▸  Core (核心与接口)     ││ ▸ mixed_port     [ 7897 ]                      *已修改    │
│    Proxy (系统代理)      ││   log_level      < info >         (debug/info/warn/err)   │
│    Subscription (订阅)   ││   binary         ""               (自动探测: /opt/.../m)  │
│    Test (并发测速)       ││   workdir        ~/.local/state/clashctl                  │
│    Service (launchd自启) ││   config         ~/.local/state/clashctl/config.yaml      │
│    Files ($EDITOR 外编)  ││   api.socket     ~/.local/state/clashctl/mihomo.sock      │
│                           ││   api.secret     (未设置)                                 │
│                           ││                                                           │
│                           ││ ───────────────────────────────────────────────────────── │
│                           ││ 说明: 混合代理端口 (1..65535)。按 [l] 进入编辑，[u]撤销。 │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级切栏 [j/k]选择项 [l/Enter]编辑 [Space]切枚举 [Ctrl+S]校验保存 [Ctrl+R]重启生效
```

#### 4.5.2 Settings -> Proxy 页面（含 L3 `bypass` 列表子页）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:25 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Proxy 系统代理设置 ───────────────────────────────╮
│    Core (核心与接口)     ││   enabled        [✓] 开启 macOS 系统代理                  │
│ ▸  Proxy (系统代理)      ││   socks          [✓] 同时配置 SOCKS5 代理                 │
│    Subscription (订阅)   ││   services       [] (自动检测全部活跃网卡: Wi-Fi) [l]多选 │
│    Test (并发测速)       ││ ▸ bypass         5 entries (127.0.0.1, localhost.) [l]编辑│
│    Service (launchd自启) ││                                                           │
│    Files ($EDITOR 外编)  ││                                                           │
│                           ││                                                           │
│                           ││                                                           │
│                           ││ ───────────────────────────────────────────────────────── │
│                           ││ 提示: 保存后按 [a] 立即重新应用系统代理 (Off -> On)。     │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级(l进子列表) [j/k]移动 [Space]开关布尔 [Ctrl+S]保存 [a]重应用系统代理

╭───  L3 Proxy > bypass 绕过列表 (5) ─────────── [h]返回 ─╮
│ ▸ 1. 127.0.0.1                                           │
│   2. localhost                                           │
│   3. *.local                                             │
│   4. 192.168.0.0/16                                      │
│   5. 10.0.0.0/8                                          │
│                                                          │
│ [j/k]移动 [a]新增条目 [l/Enter]修改 [x]删除 [h]返回上级  │
╰──────────────────────────────────────────────────────────╯
```

#### 4.5.3 Settings -> Subscription 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:30 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Subscription 订阅下载设置 (保存即生效) ───────────╮
│    Core (核心与接口)     ││ ▸ proxy_mode     < auto >           (auto/direct/force)   │
│    Proxy (系统代理)      ││   timeout_sec    [ 60 ]             (单次下载超时秒数)    │
│ ▸  Subscription (订阅)   ││   user_agent     clash-verge/v2.4.2                       │
│    Test (并发测速)       ││                                                           │
│    Service (launchd自启) ││                                                           │
│    Files ($EDITOR 外编)  ││                                                           │
│                           ││                                                           │
│                           ││                                                           │
│                           ││ ───────────────────────────────────────────────────────── │
│                           ││ 说明: auto 模式优先直连，失败后自动通过本地代理重试。     │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级切栏 [j/k]选择项 [l/Enter]编辑 [Space]切枚举 [Ctrl+S]校验并保存 [u]恢复默认值
```

#### 4.5.4 Settings -> Test 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:35 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Test 并发测速设置 (保存即生效) ───────────────────╮
│    Core (核心与接口)     ││ ▸ url            http://www.gstatic.com/generate_204      │
│    Proxy (系统代理)      ││   timeout_ms     [ 5000 ]           (单节点测速超时 ms)   │
│    Subscription (订阅)   ││   concurrency    [ 8 ]              (并发协程数 1..64)    │
│ ▸  Test (并发测速)       ││                                                           │
│    Service (launchd自启) ││                                                           │
│    Files ($EDITOR 外编)  ││                                                           │
│                           ││                                                           │
│                           ││                                                           │
│                           ││ ───────────────────────────────────────────────────────── │
│                           ││ 说明: 作用于 CLI `clashctl test` 与 TUI Proxies 测速。    │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级切栏 [j/k]选择项 [l/Enter]编辑字符串/数值 [Ctrl+S]校验并保存 [u]恢复默认值
```

#### 4.5.5 Settings -> Service 页面

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:40 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Service (launchd 后台服务托管) ───────────────────╮
│    Core (核心与接口)     ││   当前运行状态:  ● Loaded & Running (PID 4120)            │
│    Proxy (系统代理)      ││   Plist 文件:    ~/Library/LaunchAgents/local.clashctl.pl │
│    Subscription (订阅)   ││ ───────────────────────────────────────────────────────── │
│    Test (并发测速)       ││ ▸ label          local.clashctl                           │
│ ▸  Service (launchd自启) ││   auto_start     [✓] 登录时自动启动                       │
│    Files ($EDITOR 外编)  ││                                                           │
│                           ││   [E] 安装并启用开机自启 (service enable)                 │
│                           ││   [D] 卸载开机自启服务   (service disable)                │
│                           ││   [K] 重启 launchd 服务  (kickstart)                      │
│                           ││   [r] 刷新服务状态                                        │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级切栏 [j/k]移动 [l/Enter]编辑 [E]启用 [D]卸载 [K]重启服务 [Ctrl+S]保存配置
```

#### 4.5.6 Settings -> Files 页面（`$EDITOR` 外编 + `mihomo -t` 校验）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  15:11:45 │
│ Health: 12/12 OK                                                                       │
│  1: Overview  2: Proxies  3: Profiles  4: Inspect  [5: Settings]          [?]Help │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  L1 配置分组 ─────────╮╭───  L2 Files (外部编辑器 $EDITOR) ───────────────────────╮
│    Core (核心与接口)     ││ ▸ 1.  config.yaml       ~/.config/clashctl/config.yaml   │
│    Proxy (系统代理)      ││   2.  profiles.yaml     ~/.config/clashctl/profiles.yaml │
│    Subscription (订阅)   ││   3.  Merge.yaml (全局) ~/.config/clashctl/profiles/Me.. │
│    Test (并发测速)       ││   4.  main.yaml (当前)  ~/.config/clashctl/profiles/ma.. │
│    Service (launchd自启) ││                                                           │
│ ▸  Files ($EDITOR 外编)  ││                                                           │
│                           ││                                                           │
│                           ││                                                           │
│                           ││ ───────────────────────────────────────────────────────── │
│                           ││ 流程: [l/Enter] 挂起TUI -> $EDITOR -> 退出自动 mihomo -t  │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 [h/l]上下级切栏 [j/k]选择文件 [l/Enter]用 $EDITOR 打开并校验 [c]新建 Merge.yaml
```

---

### 4.6 全局帮助浮层与窄终端降级页面（`<= 80` 列）

#### 4.6.1 全局 `?` 快捷键帮助浮层

```text
╭───  clashctl TUI 快捷键帮助 ──────────── [h/Esc/?]关闭 ─╮
│  [Tab 切换]                                              │
│   1..5       直达 Overview/Proxies/Profiles/Inspect/Set  │
│   Tab/S-Tab  顺序 / 逆序循环切换 Tab                     │
│  [Vim 层级导航 (全页面通用)]                             │
│   j / k      菜单或列表向下 / 向上 (含视口滚屏)          │
│   l / Enter  进入下级菜单 / 右侧栏 / 详情 / 编辑         │
│   h / Esc    返回上级菜单 / 左侧栏 / 关闭弹窗            │
│   g / G      跳至首行 / 末行 (Ctrl+d/u 半页滚屏)         │
│  [全局控制]                                              │
│   p / m      开关系统代理 / 轮换路由模式                 │
│   Ctrl+T     开关 TUN 模式 (含 root 回读校验)            │
│   Ctrl+R     重建配置并重启核心 (S: 离线时启动核心)      │
│   ? / q      帮助浮层 / 退出 TUI                         │
╰──────────────────────────────────────────────────────────╯
```

#### 4.6.2 窄终端（`<= 80` 列）上下级菜单下钻示意（L1 -> `l` -> L2 -> `h`）

```text
╭───  L1 窄屏上级菜单: 策略组 (6) ────────────────────────╮
│ clashctl v0.2.0 · ● Online (rule) · Proxy:ON · TUN:OFF   │
│ [1: Over] [2: Prox] 3: Prof 4: Insp 5: Set  [?]Help │
╰──────────────────────────────────────────────────────────╯
╭─── 策略组列表 (按 l 进入节点菜单) ───────────────────────╮
│ ▸  Proxy        [Selector]    HK-IEPL-01          42ms  │
│    Streaming    [Selector]    SG-BGP-02           88ms  │
│    OpenAI       [Selector]    US-West-03         165ms  │
│    GitHub       [Selector]    DIRECT              12ms  │
│    Auto-Best    [URLTest]     HK-IEPL-01          42ms  │
╰──────────────────────────────────────────────────────────╯
 [j/k]选择策略组  [l/Enter]进入节点列表  [T]全组测速  [1-5]切Tab

╭───  L2 窄屏下级菜单: Proxy (24 nodes) ──────── [h]返回 ─╮
│  搜索: / hk___________________________                  │
│   1    HK-BGP-01         1.0x   ███░░░░    58ms          │
│   2 >  HK-IEPL-01        1.5x   ██░░░░░    42ms          │
│   3    HK-IEPL-02        1.5x   ████░░░    67ms          │
│   4    HK-Premium-04     2.0x   ██████░   134ms          │
╰──────────────────────────────────────────────────────────╯
 ✓ Selected HK-IEPL-01 (42ms)
 [j/k]移动  [Enter]选中节点  [t]测单节点  [T]测整组  [h/Esc]返回
```

---

## 5. 各 Tab 详细功能与数据流设计

### 5.1 Tab 1: Overview
- **数据来源**：直接复用 [internal/dashboard/collect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/dashboard/collect.go) 的 `TrafficSampler`、`ComputeTopConnections`、`ProbeTargetsViaProxy`、`CollectProcessStats` 与 `SummarizeDoctor`。
- **交互控制**：`p`/`m`/`Ctrl+T`/`Ctrl+R` 异步派发写命令，操作完成后立即触发一次 `collectFastCmd()` 刷新状态栏，并在底部输出 Toast。
- **TUN 回读校验**：沿用 [internal/cli/nodes.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/nodes.go) 的 `tun` 逻辑，调用 `PatchTun` 后重新读取 `Configs`，若 `Tun.Enable` 与目标不一致，提示需以 `root` 运行核心。
- **Doctor 下钻**：在 Overview 按 `l` 展开完整的 12 项检测详情，按 `r` 重检，按 `h` 返回主监控视图。

### 5.2 Tab 2: Proxies
- **分组顺序**：复用 `mihomo.SelectorGroups(resp)` 保持与 `clashctl nodes` 一致的分组排序；同时可展示 `URLTest` / `Fallback` 等只读自动组当前选中节点，选中只读组时禁用节点写入并给出提示。
- **节点展示**：复用 `ui.SplitRate` 提取倍率标签（如 `1.5x`），延迟条与着色阈值与 `dashboard` 保持一致（`<100ms` 绿、`100~250ms` 黄、`>250ms` 或超时红）。
- **并发测速体验**：按 `cfg.Test.Concurrency` 控制并发度，`cfg.Test.TimeoutMs` 控制单节点超时；每测完一个节点即通过 channel/msg 增量更新列表行与底部进度，支持 `Esc` 取消当前批量测速。

### 5.3 Tab 3: Profiles
- **业务调用**：全部委托给 [internal/profile/manager.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/manager.go)（`List`、`Use`、`Update`、`UpdateAll`、`Add`、`Remove`）、[backup.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/backup.go)（`CreateBackup`、`ListBackups`、`RestoreBackup`）与 [diff.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/diff.go)（`DiffProfile`）。
- **Diff 查看器**：按 `d` 或在右侧备份列表选中某条备份按 `l` 进入 `bubbles/viewport` 对比视图，`j/k` 滚屏，`h` 返回。
- **外部编辑器集成**：按 `e` 编辑 `Merge.yaml` 或当前 Profile 补丁时，通过 `tea.ExecProcess` 挂起 TUI 并启动 `$EDITOR`（回退 `vi`）；退出编辑器返回 TUI 后，自动调用 `core.ValidateConfig`（`mihomo -t`）验证语法，校验通过则提示是否立即热重载或重启应用。

### 5.4 Tab 4: Inspect
- **导航与子视图**：左侧 L1 菜单选择 `Connections` / `Logs` 后按 `l` 聚焦右侧，按 `h` 退回左侧（彻底替代旧版会冲突的 `c/l` 快捷键）。
- **Connections 子视图**：每秒或按需刷新 `mihomo.Client.Connections`，支持 `/` 域名/链路过滤、`s` 排序切换、`l` 打开连接详情弹窗、`x` 调用 `DeleteConnection`、`X` 二次确认后调用 `DeleteAllConnections`。
- **Logs 子视图**：**按需订阅**策略——仅当右侧进入 `Logs` 视图时开启 `mihomo.Client.Logs(ctx, level)`，切回 `Connections` 或离开 `Inspect` 时自动 cancel context 关闭流，避免无谓占用内存与 socket 连接；内部维护固定上限（1000 条）环形缓冲区。

### 5.5 Tab 5: Settings
- **编辑副本机制**：进入页面时克隆一份 `config.Config` 作为工作副本，校验规则完全复用 `cfg.NormalizeAndValidate()`，确保 `mixed_port` 范围、`sun_path < 104` 等约束即时拦截错误输入。
- **层级编辑**：左侧 L1 选分组（`Core`/`Proxy`/`Subscription`/`Test`/`Service`/`Files`），`l` 进入右侧 L2 字段列表；标量字段按 `l`/`Enter` 触发行内编辑或枚举切换，数组字段（`services` / `bypass`）按 `l` 深入 L3 列表子页增删，`h` 逐级返回。
- **生效分级提示**：
  - 修改 `test.*` / `subscription.*`：保存后立即生效（下次测速/更新订阅即用新配置）。
  - 修改 `proxy.*`：保存后提示按 `a` 立即重新应用系统代理（`Off` + `On`）。
  - 修改 `core.*` / `api.*`：保存后顶部常驻提示需要重建运行时配置并重启核心（按 `Ctrl+R` 一键生效）。
- **Service 管理**：在 `Service` 分组直接读取 `service.Manager.Status`，提供一键 `E` (`Enable`) / `D` (`Disable`) / `K` (`Kickstart`) 操作。
- **Files 外编**：在 `Files` 分组列出 `config.yaml`、`profiles.yaml`、`Merge.yaml` 与各 Profile YAML，按 `l`/`Enter` 挂起 TUI 打开 `$EDITOR`，退出后自动执行配置校验。

---

## 6. 代码结构与依赖规划

### 6.1 依赖变更
- 零额外外部依赖：直接将 `go.mod` 中已引入的 `github.com/charmbracelet/bubbletea` 与 `github.com/charmbracelet/lipgloss` 提升为直接依赖。
- 在 `internal/tui/widgets.go` 中内置轻量、Rune 安全的输入框（`textInput`）、滚动窗口与进度条辅助，不额外引入第三方组件库，继续保持 **纯 Go 编译、单二进制、零外部运行时脚本依赖**。

### 6.2 目录与模块划分

保留 `internal/dashboard` 现有数据采集函数（或将其抽为公共采集组件供复用），新建 `internal/tui/` 作为统一交互控制中心：

```text
internal/tui/
├── app.go           # 根 Model、全局状态(Toast/Modal/Help)、Tab 路由与离线检测
├── chrome.go        # 顶部状态栏、5-Tab 栏、底部 Toast 与快捷键栏渲染
├── icons.go         # IconSet 统一管理 Nerd Font 图标 (NerdIcons/ASCIIIcons)
├── widgets.go       # 内置轻量 textInput、滚动窗口、配额/延迟条组件
├── styles.go        # 统一 Lipgloss 主题、宽窄屏断点与表格/进度条辅助
├── modal.go         # 确认弹窗、单/多字段输入弹窗、Diff/详情/Help 弹窗
├── tab_overview.go  # Tab 1: 复用 internal/dashboard 采集器 + Doctor 下钻 + 快捷控制
├── tab_proxies.go   # Tab 2: 策略组/节点双栏、搜索过滤、增量并发测速
├── tab_profiles.go  # Tab 3: Profile 列表/详情、更新/新增/删除/Diff/备份/$EDITOR
├── tab_inspect.go   # Tab 4: 左侧排障菜单 + Connections(含详情弹窗) + Logs 按需流
├── tab_settings.go  # Tab 5: 6分组结构化编辑器 + L3 列表子页 + launchd + Files外编
└── tui_test.go      # 各 Tab 状态流转、Vim 层级路由、图标降级、宽窄屏渲染单测
```

`internal/cli/dashboard.go` 中将 `clashctl dashboard`（`dash` / `ui`）指向 `tui.NewApp(...)`，并注入 `App` 既有依赖（`Config`、`Paths`、`Client`、`SysProxy`、`Service`、`Core`、`Doctor`、`profile.Manager`、`IconSet`）。

---

## 7. 分阶段实施路线与分支策略

### 7.1 分支策略
- 开发分支：`feat/interactive-tui`（基于 `main` 创建，设计确认后按 Phase 渐进提交，待全部验证通过后合并回 `main`）。

### 7.2 分阶段实施计划
- **Phase 1（核心控制闭环，优先落地）**：
  - 搭建 `internal/tui/` 外壳（Chrome、`IconSet` Nerd/ASCII 图标、5-Tab 框架、Vim `h/j/k/l` 层级路由、Toast、确认框、Help 浮层）。
  - 完成 `Overview`（含 `Doctor` 下钻、离线页、快捷控制 `p`/`m`/`Ctrl+T`/`Ctrl+R`/`S`）与 `Proxies` 全功能（双栏选组/切节点、`/` 搜索、增量并发测速、延迟排序）。
- **Phase 2（配置与订阅闭环）**：
  - 完成 `Profiles`（切换、更新、全部更新、新增、删除、Diff 查看、备份/回滚、`$EDITOR` 外编）。
  - 完成 `Settings`（6 分组结构化编辑、L3 `services`/`bypass` 列表子页、校验、原子保存、`launchd` 服务管理、`Files` 外编）。
- **Phase 3（排障与体验打磨）**：
  - 完成 `Inspect`（Connections 筛选/详情弹窗/断连 + Logs 按需流式查看）。
  - 补全鼠标点击/滚轮支持、窄终端（`<= 80` 列）下钻体验打磨，以及 [README.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/README.md) 文档更新。

---

## 8. 验收标准与待确认项

### 8.1 验收标准
- `go test ./...` 全部通过，且新增 `internal/tui/` 覆盖 `1-5` Tab 切换、`h/j/k/l` 上下级/上下菜单路由、Nerd/ASCII 图标降级、弹窗取消/确认、核心离线降级、宽窄终端（`120x40` 与 `72x24`）渲染测试。
- TUI 全流程不开放任何 TCP 控制端口，继续通过 Unix Socket 与 `mihomo` 通信。
- 任意配置文件保存前必须通过 `NormalizeAndValidate()` 或 `mihomo -t` 校验，失败时保留原配置不变。

### 8.2 实施前请确认以下 2 项

1. **入口命令行为**：保持仅通过 `clashctl dashboard` / `dash` / `ui` 进入 TUI，还是同时支持“直接运行无参数的 `clashctl`（在 TTY 终端下）自动进入 TUI”？
2. **交付节奏**：在 `feat/interactive-tui` 分支上是**先做完 Phase 1（Overview + Proxies）给你试用反馈后再做 Phase 2/3**，还是**三个 Phase 连续一次性实现完毕再交付验证**？
