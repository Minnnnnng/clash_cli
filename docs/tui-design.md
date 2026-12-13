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

> 详细交互重构设计见：[2026-12-13-tui-ux-simplification-design.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/docs/superpowers/specs/2026-12-13-tui-ux-simplification-design.md)。

### 3.1 屏幕区域划分

整个 TUI 采用「固定顶栏 + 自适应主视口 + 固定底栏」三段式布局：

1. **顶部 Chrome（自适应 Tab 栏 + 提示横幅）**：
   - **宽屏模式**（终端宽度 `> 80` 列且内宽 `>= 64`）：完整展示带 `1-5` 编号的 5 个顶层 Tab：
     `1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings`
   - **窄屏模式**（终端宽度 `<= 80` 列或内宽 `< 64`）：保留 3-Tab 展开窗口（展开当前及邻近 3 个 Tab 名称，其余折叠为图标）。
   - **横幅提示行**（存在需重启核心等全局提醒时展示）：如 `! Core config saved — restart core to apply (Settings > Core or Ctrl+R)`；自动保存失败时提示 `! Settings auto-save failed — press Ctrl+S to retry`。
2. **主视口（自适应剩余高度与宽度）**：
   - 宽屏模式（终端宽度 `> 80` 列）：Overview 采用多卡片仪表盘，Proxies / Profiles / Settings 采用左右分栏布局（左栏列表/分类、右栏详情/字段/动作行），Inspect 采用全宽单栏 + 顶部二级子标签条。
   - 窄屏模式（终端宽度 `<= 80` 列）：单列堆叠或按栏切换，统一使用 `←/→`（兼容 `h/l`）在左栏/右栏与二级子视图之间切换。
3. **底部 Chrome（2 行）**：
   - **Toast 通知条**：异步展示操作结果或正在执行的后台动作（如 `✓ Switched Proxy -> HK-IEPL-01 (42ms)`、`⟳ Testing 24 nodes...`、`✗ TUN failed: mihomo not running as root`），非错误提示 4 秒自动消退。
   - **统一快捷键提示栏**：`[1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit`，右侧固定对齐 `[?]Help`。

### 3.2 统一导航规范（5-Key 零学习成本模型）与全局控制键

**所有页面与弹窗严格遵守统一「5-Key 核心导航 + 辅助键」模型；`←/→` 彻底归还页内与弹窗使用，不拦截顶层 Tab 切换：**

1. **输入态与弹窗优先（最高优先级）**：
   - 文本输入框（`/` 搜索过滤、新增订阅表单、行内/弹窗文本编辑）激活时，按键录入文本；`Esc` 退出输入态、`Enter` 提交。
   - 弹窗（确认框、连接详情、操作菜单、帮助浮层等）激活时，由当前弹窗独占键盘焦点；其中确认框与连接详情底部按钮支持 `←/→`（`h/l`）切换焦点、`Enter` 执行。
2. **顶层 Tab 切换（全局）**：
   - `1` / `2` / `3` / `4` / `5`：直接切换至 `1:Overview`、`2:Proxies`、`3:Profiles`、`4:Inspect`、`5:Settings`。
   - `Tab` / `Shift+Tab`：顺序 / 逆序循环切换 Tab。
3. **5-Key 页内统一导航**：
   - `↑` / `↓`（兼容 `j` / `k`）：在当前聚焦列表、动作行或只读视口中**上下移动光标 / 滚屏**；`g` / `G` 跳至首行 / 末行，`Ctrl+d` / `Ctrl+u` 半页翻滚。
   - `←` / `→`（兼容 `h` / `l`）：在**页内左右栏**、**Inspect 二级子视图（Connections ↔ Logs）**、**弹窗底部按钮**之间切换焦点（位于最左侧根视图或 Doctor 返回外无副作用，**绝不误退出 TUI**）。
   - `Enter`：确认选择、切换代理节点、编辑配置项、执行可选动作行，或在 Profiles 列表项上打开操作菜单。
   - `Esc`：返回上级栏、关闭操作菜单/弹窗、或清除当前搜索/过滤/测速状态。
4. **通用辅助与无冲突全局控制键**：
   - `Space`：在 Proxies、Profiles、Inspect 光标位置呼出上下文 **`ActionMenu`**；在 Settings 用于切换布尔/枚举字段或执行当前动作行。
   - `/`：打开页面内搜索或过滤框（Proxies 节点搜索、Inspect 连接与日志过滤）。
   - `Ctrl+T`：切换 TUN 模式（调用 `PatchTun` 并回读 `/configs` 校验是否因非 root 被回滚）。
   - `Ctrl+R`：重建运行时配置并安全重启核心（弹出确认框）。
   - `S`（核心离线时可用）：直接启动 `mihomo` 核心（`core.Manager.Start`）。
   - `?`：打开/关闭全量快捷键帮助浮层。
   - `q` / `Ctrl+C`：退出 TUI（Settings 采用即改即存，正常编辑后可直接退出；仅当自动落盘失败残留未保存状态时才弹窗确认）。

### 3.3 各 Tab 视图结构与通用 `ActionMenu` 设计

| Tab | 主视图 / 栏位结构 | 二级子视图 / 弹窗 | 上下文 `ActionMenu`（`Space` / `Enter`） |
| --- | --- | --- | --- |
| **1:Overview** | 实时流量、Top 连接、Totals/Processes/Probes | Doctor 12 项健康诊断子页（`d` 进入，`←/Esc` 返回） | —（直接提供 `d`/`m`/`p`/`t`/`r`/`S` 快捷控制） |
| **2:Proxies** | 左栏：`Groups`；右栏：节点列表（`←/→` 切栏） | `/` 节点搜索过滤 | 左栏：Open Nodes / Test Group / Reload；右栏：Switch Node / Test Node / Test Group / Sort / Search / Reload |
| **3:Profiles** | 左栏：`Profiles` + 底部 2 个可选动作行（Add / Update All）；右栏：详情与 `Backups` | Diff 对比视图 / Add 表单 / 确认弹窗 / `$EDITOR` | Profile（`Enter`/`Space`）：Activate（首项，双击 `Enter` 激活）/ Update / Diff / Backup / Edit Merge / Delete；Backup：Diff / Restore / Backup |
| **4:Inspect** | **全宽单栏 + 顶部二级子标签条**（`Connections` \| `Logs`，`←/→` 直切并自动启停日志流） | 连接详情弹窗（含 `←/→` 切换 `Close Connection` / `Back` 按钮） | Connections：Details / Close / Filter / Sort / Close All；Logs：Pause(`p`) / Level(`v`) / Filter(`/`) / Clear(`C`) |
| **5:Settings** | 左栏：8 个配置分组；右栏：结构化字段 + **可选动作行**（`↑/↓` + `Enter` 执行） | 行内文本编辑 / `services`·`bypass` 列表弹窗 / Reset 确认框 / `$EDITOR` | —（所有操作已直接内联为可选动作行） |

**通用 `ActionMenu` 组件规范（[internal/tui/modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go)）**：
- 数据模型：`modalActionMenu` 配合 `actionMenuItem{ID, Label, Key, Danger, Disabled, Hint}`，支持上下选择自动跳过禁用项、右侧展示 `(Hint)` 与 `[Key]`、按下对应加速键直达执行。
- 视觉语义：禁用项（如本地 Profile 的 Update、自动策略组的 Switch）以灰显呈现；危险项（如 Delete Profile、Restore Backup、Close All Connections、Clear Logs）以红色警示呈现。
- 防覆盖机制：触发菜单项执行前，先提取上下文并关闭 `modalActionMenu`，再派发目标动作；避免需要二次确认弹窗（`modalConfirm`）的危险动作被菜单关闭逻辑误清或互相覆盖。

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

- **必须弹窗确认的操作**：删除 Profile、从备份回滚配置、断开全部连接（`kill --all`）、重启 `mihomo` 核心、升级 `mihomo`、重置任意 Settings 分组默认值，以及 Settings 自动落盘失败残留未保存状态时的退出操作。
- **核心离线降级**：当 `mihomo` 未运行或重启中断时，TUI **不退出**。`Overview` / `Proxies` / `Inspect` 展示离线引导（Overview 明确提示按 `[S]` 启动核心、`[d]` 打开 Doctor、`[3]` 进入 Profiles、`[5]` 进入 Settings）；`Profiles`（本地查看/备份/回滚）与 `Settings`（修改 `config.yaml` 与 `launchd` 自启）仍可正常使用。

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

#### 4.1.2 Overview 下级页面：Doctor 12 项健康诊断（按 `d` 进入，`←` / `Esc` 返回）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Overview > Doctor 12 Checks (11 OK, 1 Warn, 0 Fail) ──────── [r]Rerun [←/Esc]Back ╮
│ ▸  1. [OK]   mihomo binary      /opt/homebrew/bin/mihomo (v1.19.2)                     │
│    2. [OK]   config.yaml        valid (~/.config/clashctl/config.yaml)                 │
│    3. [OK]   profiles.yaml      active profile: main (86 nodes)                        │
│    4. [OK]   runtime config     mihomo -t passed (~/.local/state/clashctl/config.yaml) │
│    5. [OK]   socket directory   0700 drwx------ (~/.local/state/clashctl)              │
│    6. [OK]   socket sun_path    41 bytes (< 104 bytes limit)                           │
│    7. [OK]   core API           Unix socket reachable                                  │
│    8. [OK]   system proxy       Wi-Fi HTTP/HTTPS/SOCKS -> 127.0.0.1:7897               │
│    9. [WARN] launchd service    local.clashctl not installed (run: service enable)     │
│   10. [OK]   geodata            Country.mmdb, geoip.dat, geosite.dat present           │
│   11. [OK]   enhancements       Merge.yaml valid, no blocking Script.js                │
│   12. [OK]   log file           core.log writable (1.8 MB)                             │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ Fix: Open [5] Settings -> Service and select Install & Enable Service                  │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

#### 4.1.3 Overview 离线降级页面（核心 `Offline` 时）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ Health: 9/12 OK · 1 Fail  [d] | ! Offline  [m] | SysProxy: OFF  [p] | TUN: OFF  [t]    │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭─── ! Core Offline ─────────────────────────────────────────────────────────────────────╮
│                                                                                        │
│   mihomo Unix Socket unreachable: ~/.local/state/clashctl/mihomo.sock                  │
│                                                                                        │
│   Available actions:                                                                   │
│     [S] Start mihomo core now (core.Manager.Start)                                     │
│     [d]  Open Doctor for 12 health checks & fix hints                                 │
│     [3] Switch to  Profiles to check or restore backup                                │
│     [5] Switch to  Settings to check binary / port / launchd                          │
│                                                                                        │
│   Polling core status every second; data refresh resumes automatically.                │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

---

### 4.2 Tab 2: Proxies（策略组与节点选择 · 宽屏双栏 + ActionMenu）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Groups (6) ──────────╮╭───────────────────────────────────────────────────────────╮
│ ▸  Proxy      [Selector] ││  Search: / hk_______________________________  [Esc clear]│
│     HK-IEPL-01       42ms ││ ───────────────────────────────────────────────────────── │
│    Streaming  [Selector] ││   1   HK-BGP-01           1.0x   ███░░░░░   58ms          │
│     SG-BGP-02        88ms ││ ▸ 2 > HK-IEPL-01          1.5x   ██░░░░░░   42ms          │
│    OpenAI     [Selector] ││   3   HK-IEPL-02          1.5x   ████░░░░   67ms          │
│     US-West-03      165ms ││   4   HK-Premium-04       2.0x   ██████░░  134ms          │
│    GitHub     [Selector] ││   5   HK-Streaming-05     1.0x   ████████  312ms          │
│     DIRECT           12ms ││   6   HK-Backup-06        0.5x   ────────  Timeout        │
│    Auto-Best  [URLTest]  ││   7   HK-Lite-07          1.0x   ░░░░░░░░     -           │
│     HK-IEPL-01       42ms ││ Testing  18/24 (conc 8)... [Esc]Cancel                   │
│ [↑/↓]Select [→/Enter]Open ││ [←]Groups [Enter]Use [Space]Actions [/]Search [t/T]Test   │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 ⟳ Testing group Proxy (18/24)...
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

---

### 4.3 Tab 3: Profiles

#### 4.3.1 Profiles 主页面（宽屏双栏：左栏底部带动作行 / 右栏详情与备份）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Profiles (2) ─────────────────╮╭───  Profile Details: main (Active) ─────────────╮
│ ▸ ●  main                [remote] ││ Type:     remote (86 nodes)                     │
│       86 nodes · 2h ago            ││ Source:  https://sub.example.com/api/v1?token=** │
│       ███████░░░░░  71.0%          ││ File:    ~/.config/clashctl/profiles/main.yaml   │
│   ○  work-vpn             [local] ││ Updated: 2026-12-12 12:15:00  Expire: 2027-06-30 │
│       12 nodes · 5d ago            ││  Enhance: Merge ✓ | Rules - | Script -          │
│ ────────────────────────────────── ││ ──────────────────────────────────────────────── │
│   + Add Subscription / Local       ││  Backups (↑/↓ select, Enter/Space actions):     │
│   ↻ Update All Remote Subscriptions││ ▸ 1. 20261212-121500  (2026-12-12 12:15)          │
│                                    ││   2. 20261211-093012  (2026-12-11 09:30)          │
│ [Enter/Space]Actions [→]Backups    ││ [←]Profiles [Enter/Space]Backup Actions [b]New   │
╰────────────────────────────────────╯╰──────────────────────────────────────────────────╯
 ✓ Loaded 2 profiles, 2 backups
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

#### 4.3.2 Profiles 动作菜单、Diff 对比视图与弹窗

```text
╭─── Profile Actions: main ────────────────────────────────╮
│ ──────────────────────────────────────────────────────── │
│ ▸ Activate & Reload Profile             (Current) [Enter]│
│   Update Subscription                                [u] │
│   Diff vs Latest Backup                              [d] │
│   Create Config Backup                               [b] │
│   Edit Merge.yaml ($EDITOR)                          [e] │
│   Delete Profile                                     [x] │
│                                                          │
│   [↑/↓]Select  [Enter]Run  [Esc]Cancel                   │
╰──────────────────────────────────────────────────────────╯

╭───  Diff: main vs 20261212-121500 ─────────────────────────── [←/Esc]Back ╮
│ Summary: Proxies +3 / -1   Groups +0 / -0   Rules +12 / -4                 │
│ ────────────────────────────────────────────────────────────────────────── │
│ [Proxies]                                                                  │
│   + HK-IEPL-05 (trojan · 1.5x)                                             │
│   - HK-Legacy-02 (removed)                                                 │
│ (1-6/24) [↑/↓]Scroll [B]Restore [←/Esc]Back                                │
╰────────────────────────────────────────────────────────────────────────────╯

╭─── ! Delete Profile ─────────────────────────────────────╮
│  Delete profile "work-vpn"?                              │
│  (File ~/.config/clashctl/profiles/work-vpn.yaml         │
│   will be permanently removed)                           │
│                                                          │
│    [ ▸ Confirm (y) ]    [   Cancel (n) ]                 │
│                                                          │
│  [←/→]Switch  [Enter/y]Confirm  [Esc/n]Cancel            │
╰──────────────────────────────────────────────────────────╯
```

---

### 4.4 Tab 4: Inspect（全宽单栏 + 顶部二级子标签条）

> 设计要点：移除占 1/3 宽度的左侧伪双栏与死键 `[w]Wide`；顶部子标签条配合 `←/→` 直接在 `Connections` 与 `Logs` 间切换，切入 `Logs` 自动启动流式订阅。

#### 4.4.1 Inspect -> Connections 页面与连接详情弹窗

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭─── [  Connections (42) ]    Logs (IDLE) ─────────────────────── Sort:Rate · [←/→] ─╮
│  Search: / github____________________________________________________  [Esc clear]    │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ Endpoint                        Node                         ▲ Up Rate    ▼ Down Rate  │
│ ▸  1. github.com:443            [SG-BGP-02]                  ▲ 6.4 KB/s   ▼ 2.1 MB/s   │
│    2. assets.github.com:443     [SG-BGP-02]                  ▲ 1.2 KB/s   ▼ 310.0 KB/s │
│    3. api.openai.com:443        [US-West-03]                 ▲ 41.0 KB/s  ▼ 820.5 KB/s │
│    4. gist.github.com:443       [SG-BGP-02]                  ▲ 0 B/s      ▼ 1.2 KB/s   │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ ID: a8f12c90 · tcp · 127.0.0.1:54120 -> 140.82.113.4:443                               │
│ Rule: DOMAIN-SUFFIX (github.com) · [Enter]Details [Space]Actions [/]Filter [s]Sort     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help

╭───  Connection Details: a8f12c90-4e11 ──────────────────╮
│  Host:     github.com:443                                │
│  Dest IP:  140.82.113.4:443 (tcp · mixed)                │
│  Source:   127.0.0.1:54120                               │
│  Rule:     DOMAIN-SUFFIX (github.com)                    │
│  Chain:    Proxy -> SG-Group -> SG-BGP-02                │
│  Rate:     ▲ 6.4 KB/s   ▼ 2.1 MB/s                       │
│  Traffic:  ▲ 148.2 KB   ▼ 12.6 MB  (uptime 00:01:42)     │
│                                                          │
│    [   Close Connection (x) ]    [ ▸ Back (Esc) ]        │
│                                                          │
│  [←/→]Switch  [Enter]Select  [x]Close  [Esc]Back         │
╰──────────────────────────────────────────────────────────╯
```

#### 4.4.2 Inspect -> Logs 页面（`←/→` 切入自动启动流）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Connections (42)   [  Logs (LIVE) ] ───────────────────── Level:<info> · [←/→] ─╮
│  Search: / openai____________________________________________________________________ │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ [INFO] [TCP] 127.0.0.1:54012 -> api.openai.com:443 match RuleSet using US-West-03      │
│ [WARN] [DNS] chatgpt.com timeout via 223.5.5.5, retrying                               │
│ [INFO] [TCP] 127.0.0.1:54088 -> cdn.oaistatic.com:443 match RuleSet using US-West-03   │
│ [INFO] [TCP] 127.0.0.1:54101 -> api.openai.com:443 match RuleSet using US-West-03      │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ Buffer: 218/1000 lines · Auto-scroll ON                                                │
│ [←/→]Switch View [↑/↓]Scroll [Space]Actions [p]Pause [v]Level [/]Filter [C]Clear       │
╰────────────────────────────────────────────────────────────────────────────────────────╯
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

---

### 4.5 Tab 5: Settings（即改即存 + 全分组可选动作行）

#### 4.5.1 Settings -> Core 页面（改 `core.*`/`api.*` 自动保存并显示重启横幅与动作行）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
│ ! Core config saved — restart core to apply (Settings > Core or Ctrl+R)                │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Settings ────────────╮╭───  Core & API (Auto-save · Restart Required) ───────────╮
│ ▸  Core (Binary & API)   ││   mixed_port     [ 7897 ]               (1..65535)        │
│    Proxy (System Proxy)  ││   log_level      < info >               (Enter/Space)     │
│    Subscription          ││   binary         (auto-detect)                            │
│    Test (Latency)        ││   workdir        ~/.local/state/clashctl                  │
│    Service (launchd)     ││   config         ~/.local/state/clashctl/config.yaml      │
│    Files ($EDITOR)       ││   api.socket     ~/.local/state/clashctl/mihomo.sock      │
│    UI (Theme)            ││   api.secret     (unset)                                  │
│    Updates               ││ ▸ [ ↻ Rebuild & Restart Core ]                            │
│                           ││   [ ↺ Reset Core to Defaults ]                            │
│ [↑/↓]Select [→/Enter]Open ││ [←]Categories [Enter/Space]Edit or Run                    │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
 ✓ Saved config.yaml (restart core to apply)
 [1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit                    [?]Help
```

#### 4.5.2 Settings -> Proxy / Service / Updates / Files（全部操作为可选动作行）

```text
╭───  System Proxy (Auto-save) ─────────────────────────────╮
│   enabled        [✓]                 Enable system proxy   │
│   socks          [✓]                 Also set SOCKS5       │
│   services       [] (auto-detect)    [Enter] Select        │
│   bypass         5 entries           [Enter] Edit list     │
│ ▸ [ ↻ Re-apply System Proxy (Off -> On) ]                  │
│   [ ↺ Reset Proxy to Defaults ]                            │
╰────────────────────────────────────────────────────────────╯

╭───  Service (launchd) ────────────────────────────────────╮
│ Status: ● Loaded & Running (PID 4120)                      │
│ Plist:  ~/Library/LaunchAgents/local.clashctl.plist        │
│ ────────────────────────────────────────────────────────── │
│   label          local.clashctl                            │
│   auto_start     [✓]                 Start on login        │
│ ▸ [ ▶ Install & Enable Service ]     (service enable)      │
│   [ ■ Disable & Remove Service ]     (service disable)     │
│   [ ↻ Restart launchd Service ]      (kickstart)           │
│   [ ⟳ Refresh Service Status ]                             │
│   [ ↺ Reset Service to Defaults ]                          │
╰────────────────────────────────────────────────────────────╯

╭───  Updates (Core, Geo & Providers) ──────────────────────╮
│ ▸ mihomo Core    v1.19.2 (up to date)           via brew   │
│   [ ⬆ Upgrade mihomo via Homebrew ]                        │
│   GeoData        3/3 files present        [u] Update Geo   │
│   Providers      Proxy & Rule providers                    │
│   Subscriptions  Remote profiles                           │
╰────────────────────────────────────────────────────────────╯
```

---

### 4.6 全局帮助浮层与窄终端降级页面（`<= 80` 列）

#### 4.6.1 全局 `?` 快捷键帮助浮层

```text
╭───  clashctl TUI Help   [Esc/?] Close ──────────────────╮
│  [5-Key Navigation (All Tabs)]                           │
│   1..5 / Tab Jump or cycle tabs (Shift+Tab reverses)     │
│   ↑/↓ (j/k)  Move cursor or scroll (g/G, Ctrl+d/u page)  │
│   ←/→ (h/l)  Switch pane, sub-view, or modal button      │
│   Enter      Confirm, switch node, or open Action Menu   │
│   Space      Open contextual Action Menu anywhere        │
│   Esc        Back / cancel / close menu or modal         │
│  [Global Controls]                                       │
│   Ctrl+T     Toggle TUN mode (verifies root & reads back)│
│   Ctrl+R     Rebuild runtime config & restart core       │
│   ? / q      Toggle help / Quit TUI                      │
│  [Tab Accelerators]                                      │
│   Overview:  d Doctor | m Mode | p SysProxy | t TUN | r  │
│   Proxies:   / Search | Enter Use | t Test | T Group | s │
│   Profiles:  Enter Actions | u/U Update | a Add | d Diff │
│   Inspect:   ←/→ Conns/Logs | / Filter | s Sort | p Pause│
│   Settings:  Changes auto-save; Enter/Space edits or runs│
╰──────────────────────────────────────────────────────────╯
```

#### 4.6.2 窄终端（`<= 80` 列）切换与操作示意（`←/→` 切栏，`Space` 呼出操作菜单）

```text
╭──────────────────────────────────────────────────────────╮
│  Over [ Proxies]  Prof                              │
╰──────────────────────────────────────────────────────────╯
╭───  Groups (6) ─────────────────────────────────────────╮
│ ▸  Proxy        [Selector]    HK-IEPL-01          42ms  │
│    Streaming    [Selector]    SG-BGP-02           88ms  │
│    OpenAI       [Selector]    US-West-03         165ms  │
│    Auto-Best    [URLTest]     HK-IEPL-01          42ms  │
│ [↑/↓]Select  [→/Enter]Nodes  [Space]Actions              │
╰──────────────────────────────────────────────────────────╯

╭─── Proxy: HK-IEPL-01 ───────────────────────── [←]Groups ╮
│  Search: / hk___________________________                │
│   1   HK-BGP-01         1.0x   ███░░░░    58ms           │
│ ▸ 2 > HK-IEPL-01        1.5x   ██░░░░░    42ms           │
│   3   HK-IEPL-02        1.5x   ████░░░    67ms           │
│   4   HK-Premium-04     2.0x   ██████░   134ms           │
╰──────────────────────────────────────────────────────────╯
 ✓ Selected HK-IEPL-01 (42ms)
 [1-5/Tab]Tabs [←/→]Pane [Enter]Open [Space]Actions [?]Help

---

## 5. 各 Tab 详细功能与数据流设计

### 5.1 Tab 1: Overview
- **数据来源**：直接复用 [internal/dashboard/collect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/dashboard/collect.go) 的 `TrafficSampler`、`ComputeTopConnections`、`ProbeTargetsViaProxy`、`CollectProcessStats` 与 `SummarizeDoctor`。
- **交互控制**：`p`/`m`/`t`（或全局 `Ctrl+T`）/`Ctrl+R` 异步派发写命令，操作完成后立即触发一次 `collectFastCmd()` 刷新状态栏，并在底部输出 Toast。
- **TUN 回读校验**：沿用 [internal/cli/nodes.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/nodes.go) 的 `tun` 逻辑，调用 `PatchTun` 后重新读取 `Configs`，若 `Tun.Enable` 与目标不一致，提示需以 `root` 运行核心。
- **Doctor 下钻**：在 Overview 按 `d` 展开完整的 12 项检测详情，按 `r` 重检，按 `←` / `h` / `Esc` 返回主监控视图。

### 5.2 Tab 2: Proxies
- **分组顺序与栏位切换**：复用 `mihomo.SelectorGroups(resp)` 保持与 `clashctl nodes` 一致的分组排序；左栏展示策略组（去掉 `L1` 前缀），右栏展示当前组节点列表，`←/→`（`h/l`）自由切换栏位。选中 `URLTest` / `Fallback` 等只读自动组时，禁止节点写入并给出提示。
- **节点操作与 `ActionMenu`**：右栏选中节点按 `Enter` 直接切换节点；在左栏或右栏按 `Space` 呼出 `proxy` 操作菜单（左栏：Open Nodes List / Test All Nodes in Group / Reload Proxy Groups；右栏：Switch to Selected Node / Test Selected Node / Test All Nodes in Group / Sort toggle / Search / Reload）。
- **并发测速体验**：按 `cfg.Test.Concurrency` 控制并发度，`cfg.Test.TimeoutMs` 控制单节点超时；每测完一个节点即通过 channel/msg 增量更新列表行与底部进度，支持 `Esc` 取消当前批量测速。

### 5.3 Tab 3: Profiles
- **业务调用**：全部委托给 [internal/profile/manager.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/manager.go)（`List`、`Use`、`Update`、`UpdateAll`、`Add`、`Remove`）、[backup.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/backup.go)（`CreateBackup`、`ListBackups`、`RestoreBackup`）与 [diff.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/profile/diff.go)（`DiffProfile`）。
- **左栏底部动作行**：左栏在 Profile 列表之后提供 `+ Add Subscription / Local Profile` 与 `↻ Update All Remote Subscriptions` 两个可选动作行，可直接用 `↑/↓` 选中后按 `Enter` 触发。
- **Profile 与 Backup 操作菜单**：
  - 光标位于左侧 Profile 项时，按 `Enter` 或 `Space` 打开 `profile` 操作菜单（首项为 `Activate & Reload Profile`，因此**连按两次 `Enter` 即完成激活**；同时覆盖 Update Subscription、Diff vs Latest Backup、Create Config Backup、Edit Merge.yaml、Delete Profile）。
  - 光标位于右侧 Backups 列表时，按 `Enter` 或 `Space` 打开 `backup` 操作菜单（View Diff vs Current、Restore This Backup、Create New Backup）。
- **外部编辑器与 Diff**：进入 Diff 后可用 `↑/↓`（`j/k`）滚屏、`←/Esc` 返回；编辑 `Merge.yaml` 时通过 `tea.ExecProcess` 挂起 TUI 启动 `$EDITOR`（回退 `vi`），退出后自动调用 `core.ValidateConfig`（`mihomo -t`）验证语法。

### 5.4 Tab 4: Inspect
- **全宽单栏 + 顶部二级子标签条**：彻底去除原左侧伪双栏与死键 `[w]Wide`，顶部展示 `Connections (N)` 与 `Logs (LIVE|PAUSED|IDLE)` 两个子标签；按 `←/→`（`h/l`）直接切换子视图。
- **Connections 子视图**：每秒或按需刷新 `mihomo.Client.Connections`，支持 `/` 过滤、`s` 排序切换、`Enter` 打开连接详情弹窗（底部支持 `←/→` 在 `[ Close Connection (x) ]` 与 `[ Back (Esc) ]` 间切换）、`Space` 呼出 `inspect_conns` 操作菜单（含 `x` 断当前连接与 `X` 二次确认断全连接）。
- **Logs 自动流生命周期**：切至 `Logs` 子视图且核心在线时**自动启动** `mihomo.Client.Logs(ctx, level)` 订阅，切回 `Connections` 或离开 `TabInspect` 时自动 cancel context 关闭流；内部维护固定上限（1000 条）环形缓冲区；支持 `p` 快捷暂停/恢复、`v` 切换级别、`/` 过滤、`C` 清空及 `Space` 呼出 `inspect_logs` 操作菜单。

### 5.5 Tab 5: Settings
- **即改即存与校验机制**：进入页面加载 `config.Config` 工作副本；每次切换布尔、循环枚举、提交 `modalTextEdit` 或变更 `modalListEditor`，先经 `candidate.NormalizeAndValidate()` 校验（拦截非法端口、`sun_path >= 104` 等），通过后**立即调用 `config.SaveConfig` 原子写入 `config.yaml`** 并同步更新 `m.deps.Config`。仅当落盘失败时保留 `dirty` 标记并在顶部提示按 `Ctrl+S` 重试。
- **分级生效与重启引导**：
  - 修改 `test.*` / `subscription.*` / `ui.*`：保存即刻生效。
  - 修改 `proxy.*`：保存后可通过 `Proxy` 分组内的 `[ ↻ Re-apply System Proxy (Off -> On) ]` 动作行立即重应用系统代理。
  - 修改 `core.*` / `api.*`：自动保存后置位 `savedNeedsRestart`，顶部常驻黄色横幅 `! Core config saved — restart core to apply (Settings > Core or Ctrl+R)`，同时在 `Core` 分组内提供可选的 `[ ↻ Rebuild & Restart Core ]` 动作行（并保留全局 `Ctrl+R`）。
- **全分组动作行化与安全 Reset**：`Service`（Enable / Disable / Kickstart / Refresh）、`Updates`（Check mihomo / Upgrade via Homebrew / GeoData / Providers / Subscriptions）、`Files`（Create/Edit `Merge.yaml`）及各分组底部的 `Reset ... to Defaults` 均支持 `↑/↓` 选中 + `Enter` 执行；所有 Reset 动作均弹出 `confirmResetSettings` 二次确认框，**退役危险的裸 `u` 重置键**（`u` 仅在 `Updates` 分组触发 GeoData 更新）。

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
