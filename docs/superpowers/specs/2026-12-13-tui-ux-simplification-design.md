# `clashctl` TUI 交互降维与极简 UX 重构设计

## 1. 背景与重构目标

`clashctl` 交互式 TUI（[internal/tui](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go)）已打通 Overview、Proxies、Profiles、Inspect、Settings 五大功能域与全部控制闭环。但在实际日常使用中，键位模型、页面信息架构与状态机暴露出明显的交互摩擦，导致用户学习成本偏高、高频操作路径不直觉。

本次重构聚焦**交互降维与极简 UX**，在不改变单二进制纯 Go 架构与 `0700` Unix Socket 安全边界的前提下，实现以下目标：

- **5-Key 零学习成本**：绝大多数高频操作仅靠方向键（`↑/↓/←/→`）、`Enter`、`Esc` 与 `Tab`/`1-5` 即可完成。
- **上下文操作显式化**：引入通用 `ActionMenu`（`Space` 呼出，`Enter` 在主列表项上直接或优先呼出），消除对隐晦单字母热键的死记硬背。
- **消除隐式状态与死键**：Settings 改为「即改即存 + 分级生效提示」，Inspect 改为「全宽单栏 + 顶部二级子标签自动启停流」，彻底清理伪双栏与无效死键。
- **界面文案与导航一致**：全英文 TUI 界面文案与顶栏/底栏提示完全对齐，保留无冲突单键加速键以兼顾熟练用户效率。

---

## 2. 根因诊断

通过对现有 [internal/tui/app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go)、[internal/tui/chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go)、[internal/tui/modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go) 及 5 个 Tab 模块的走查，定位到以下 5 类核心问题：

### 2.1 `←/→` 在顶层被全局绑死于 Tab 切换，阻断页内导航
- **现状问题**：[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go) 底栏提示 `[1-5/←/→/Tab]Tabs`，[app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go) 将 `←/→` 定位为全局 Tab 切换语义（同时帮助浮层也如此标注），而双栏页面内部和弹窗（确认框、连接详情）缺少统一的 `←/→` 焦点导航。
- **用户痛点**：用户在 Proxies / Profiles / Settings 左右分栏间切换、在 Inspect 两个视图间切换、或在弹窗底部按钮间移动焦点时，直觉上会按 `←/→`，却遭遇顶层语义抢占或无法在按钮间移动的问题；Overview 离线引导也存在 `[←/→]` 的错误指引。

### 2.2 除 Overview 外存在 25+ 上下文快捷键，且跨页同键异义严重
- **现状问题**：Proxies、Profiles、Inspect、Settings 堆叠了超过 25 个上下文单字母、大小写区分及 `Ctrl` 组合键，且多个核心高频键在不同页面含义完全不同：
  - `Enter`：Proxies 左栏进入右栏、右栏切换节点；Profiles 左栏直接触发激活、右栏却直接打开 Diff；Settings 打开编辑或子列表；Inspect 打开连接详情。
  - `u`：在 Profiles 是更新单个订阅；在 Settings 非 Updates 分组会直接重置当前分类配置为默认值（无确认框的高危误触），在 Updates 分组却变成更新 GeoData。
  - `d`：在 Overview 是打开 Doctor；在 Profiles 是打开 Diff。
  - `s`：在 Proxies 是延迟排序；在 Inspect 是连接排序；在 Settings -> Updates 却是更新全部订阅。
  - `p`：在 Overview 是开关系统代理；在 Settings -> Updates 却是刷新 Providers。
  - `a`：在 Profiles 是新增订阅；在 Settings -> Proxy 是重应用系统代理；在 ListEditor 弹窗中是新增列表项。
- **用户痛点**：用户必须记住当前聚焦在哪个 Tab 甚至哪一栏，才能预测按键结果，极易误触重置或错误动作。

### 2.3 过度套用 `L1/L2` 双栏术语，Inspect 伪双栏与静态提示、死键并存
- **现状问题**：
  - 所有分栏面板标题均硬加上 `L1` / `L2` 工程术语（如 `L1 Groups`、`L1 Inspect`、`L2 Core & API`），缺乏面向用户的业务语义。
  - [tab_inspect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_inspect.go) 左侧菜单仅有 `Connections` 和 `Logs` 两项，却固定占用 1/3 屏幕宽度（`splitPaneLeftWidth`），严重压缩右侧连接表格和日志视口的可用列宽；且选中 `Logs` 后默认处于未订阅状态，还需二次按 `l`/`Enter` 进入右栏才调用 `startLogStreamCmd()` 启动日志流。
  - [tab_settings.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_settings.go) 的 `Service` 分组将 `[E] Install & enable`、`[D] Disable & remove`、`[K] Restart launchd`、`[r] Refresh` 渲染为不可选中的静态文本行，无法通过 `↑/↓` 移动光标后按 `Enter` 执行。
  - `Inspect -> Connections` 存在死键 `[w]Wide`（提示栏长期暴露 `[w]Wide` 且维护 `wideTable` 布尔字段，但渲染逻辑并未切换出真正的宽表视图）。

### 2.4 Settings 采用隐式草稿 + `Ctrl+S` + `Ctrl+R` 状态机，认知与操作负担重
- **现状问题**：在 Settings 修改字段、切换开关或增删 `bypass`/`services` 后，仅修改内存中的 `working` 副本并标脏（`dirty = true`），必须再按 `Ctrl+S` 才通过 `saveSettingsCmd()` 落盘；若用户忘记按 `Ctrl+S` 而直接按 `q` 退出，就会被 `confirmQuitUnsaved` 挽留弹窗打断。对于 `core.*`/`api.*` 变更，用户还需同时理解「改完 -> `Ctrl+S` 保存 -> `Ctrl+R` 重建重启」三段式心智模型。

### 2.5 顶栏宽屏不显示 `1-5` 编号且仅展开 3 个 Tab 名称
- **现状问题**：[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go) 的 `renderTabBar` 无条件对 5 个 Tab 使用 `scrollWindow(..., 3)` 窗口，宽屏终端下依然把 2 个非邻近 Tab 折叠为孤立图标，且不显示 `1-5` 数字编号；而底栏却一直提示 `[1-5]` 直达，导致顶栏与底栏信息割裂，宽屏空间利用率低。

---

## 3. 领域模型设计

### 3.1 导航与焦点域（5-Key 模型与自适应顶栏）

将交互优先级收敛为清晰的三层结构，所有 Tab 与弹窗严格遵守统一规则：

#### 1) 5-Key 核心交互模型（覆盖 100% 常规操作）
| 按键 | 作用域 | 语义与行为 |
| --- | --- | --- |
| `Tab` / `Shift+Tab` 或 `1-5` | 全局（非文本输入/弹窗态） | 顶层 5 个 Tab 切换（`1:Overview`、`2:Proxies`、`3:Profiles`、`4:Inspect`、`5:Settings`） |
| `↑` / `↓`（兼容 `j` / `k`） | 全页面与弹窗列表 | 上下移动光标或滚动视口（辅以 `g`/`G` 首尾、`Ctrl+d`/`Ctrl+u` 半页） |
| `←` / `→`（兼容 `h` / `l`） | 页内 / 子视图 / 弹窗按钮 | 页内左右分栏切换、Inspect 二级子标签切换、弹窗底部按钮焦点切换 |
| `Enter` | 聚焦项 / 动作行 / 弹窗 | 确认选择、切换代理节点、编辑字段、执行动作行或打开当前项 `ActionMenu` |
| `Esc` | 弹窗 / 搜索 / 右栏 / 子页 | 取消/返回上一级（关闭弹窗、退出搜索过滤、从子页/右栏返回、位于根视图无副作用） |

#### 2) 通用辅助键
| 按键 | 语义 | 说明 |
| --- | --- | --- |
| `Space` | 上下文操作菜单 / 字段切换 | 在 Proxies、Profiles、Inspect 任意位置呼出上下文 `ActionMenu`；在 Settings 用于切换布尔/枚举字段或触发动作行 |
| `/` | 搜索 / 过滤 | Proxies 节点搜索、Inspect 连接与日志过滤 |
| `?` | 帮助浮层 | 打开/关闭 `modalHelp` |
| `q` / `Ctrl+C` | 退出 TUI | 正常状态下直接退出（仅在自动保存失败残留未落盘状态时弹窗确认） |

#### 3) 自适应顶栏与底栏规范（`internal/tui/chrome.go`）
- **宽屏模式**（`!narrow && innerW >= 64`，即终端宽度 `> 80` 列且内宽 `>= 64`）：顶栏完整展示带 `1-5` 编号的 5 个 Tab：
  `1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings`
- **窄屏模式**（终端宽度 `<= 80` 列或 `innerW < 64`）：保留 `scrollWindow(int(activeTab), 5, 3)` 策略，展开当前邻近 3 个 Tab 的图标与名称，其余折叠为图标。
- **统一底栏提示**：
  `[1-5/Tab]Tabs  [←/→]Pane  [Enter]Open  [Space]Actions  [q]Quit`（右侧固定对齐 `[?]Help`）。

---

### 3.2 通用 `ActionMenu` 组件域（`internal/tui/modal.go`）

为彻底消灭上下文快捷键记忆负担，引入统一的 `modalActionMenu` 模态框组件：

#### 1) 数据模型
```go
type actionMenuItem struct {
    ID       string // 动作唯一标识，如 "activate", "delete", "test_group"
    Label    string // 英文展示标签，如 "Activate & Reload Profile"
    Key      string // 可选无冲突单键加速键，如 "enter", "u", "x"
    Danger   bool   // 危险动作标志（红字警示）
    Disabled bool   // 当前上下文不可用（灰显且跳过光标）
    Hint     string // 右侧辅助说明，如 "Active", "Local profile", "Auto group"
}
```
在 `modalState` 中增加 `menuTitle`、`menuItems []actionMenuItem`、`menuCursor int`、`menuCtx string`、`menuTarget string`。

#### 2) 交互与安全流转规则
1. **打开焦点初始化**：`openActionMenu` 自动将 `menuCursor` 定位到第一个 `Disabled == false` 的菜单项。
2. **导航与加速直达**：
   - `↑/↓`（`j/k`）上下循环选择，自动跳过 `Disabled` 项；`g/G` 跳至首个/末个可用项。
   - `Enter` / `l` / `→` / `Space` 执行当前高亮项；直接按下匹配 `it.Key`（且 `!it.Disabled`）时直达对应动作。
   - `Esc` / `h` / `←` / `q` 关闭操作菜单。
3. **先关菜单再派发动作（防覆盖规则）**：
   - 确认执行某个 `actionMenuItem` 时，**必须先保存 `menuCtx` 与 `menuTarget` 并调用 `m.closeModal()` 关闭 `modalActionMenu`**，然后再调用 `executeActionMenuItem(item, menuCtx, target)`。
   - 这样可以确保诸如 `Delete Profile`、`Restore This Backup`、`Close All Connections` 等需要弹出 `modalConfirm` 的动作不会与菜单产生状态覆盖或被误关。

---

### 3.3 各面板重构规格

> 以下所有 TUI 界面展示均保持与现有代码一致的**英文界面文案**，宽屏示意图按 90 列宽度排版。

#### 3.3.1 Tab 1: Overview
- **主视图与快捷控制**：保留实时流量柱状图、Top 活跃连接、Totals / Processes / Site Latency 三卡片，以及 Overview 专用的无冲突快捷控制键：`[d]` Doctor、`[m]` Mode、`[p]` SysProxy、`[t]` TUN、`[r]` Probe。
- **离线降级引导（`renderOverviewOffline`）**：
  - 将原错误/模糊的 `[←/→]` 跳转提示修正为明确的顶栏编号引导 `[3]`（Profiles）与 `[5]`（Settings），并保留 `[S]` 启动核心与 `[d]` 进入 Doctor。
- **Doctor 12 项健康诊断子页（`renderDoctorSubpage`）**：
  - 标题栏右侧提示更新为 `[r]Rerun [←/Esc]Back`，支持 `←`、`h`、`Esc` 返回 Overview 主视图，`r` 重新执行 12 项检测。

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ Health: 10/12 OK · 1 Fail  [d] | ! Offline  [m] | SysProxy: OFF  [p] | TUN: OFF  [t]   │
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

#### 3.3.2 Tab 2: Proxies
- **去术语化与焦点切换**：移除标题中的 `L1` / `L2` 前缀，左栏为 ` Groups (N)`，右栏为当前策略组节点列表。`←/→`（兼容 `h/l`）在左栏策略组与右栏节点列表之间切换焦点。
- **直觉操作**：
  - 左栏按 `Enter` / `→` 进入右栏节点列表；右栏按 `Enter` 直接将当前光标节点设为该策略组选中节点（若为 `URLTest` / `Fallback` 等自动组则提示只读）。
  - 任意一栏按 `Space` 呼出上下文 `ActionMenu`（`menuCtx = "proxy"`）：
    - **左栏（Groups）菜单项**：
      1. `open_nodes` — `Open Nodes List` (`Enter`)
      2. `test_group` — `Test All Nodes in Group` (`T`)
      3. `reload` — `Reload Proxy Groups` (`r`)
    - **右栏（Nodes）菜单项**：
      1. `switch_node` — `Switch to Selected Node` (`Enter`，自动组标为 `Disabled: true` + `Hint: "<Type> auto group"`)
      2. `test_node` — `Test Selected Node` (`t`)
      3. `test_group` — `Test All Nodes in Group` (`T`)
      4. `toggle_sort` — `Sort: By Delay` / `Sort: Config Order` (`s`)
      5. `search` — `Search Nodes` (`/`)
      6. `reload` — `Reload Proxy Groups` (`r`)

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Groups (6) ──────────╮╭───────────────────────────────────────────────────────────╮
│ ▸  Proxy      [Selector] ││  Search: / Filter nodes...                               │
│     HK-IEPL-01       42ms ││ ───────────────────────────────────────────────────────── │
│    Streaming  [Selector] ││   1   HK-BGP-01           1.0x   ██░░░░░░   58ms          │
│     SG-BGP-02        88ms ││ ▸ 2 > HK-IEPL-01          1.5x   █░░░░░░░   42ms          │
│    OpenAI     [Selector] ││   3   HK-IEPL-02          1.5x   ██░░░░░░   67ms          │
│     US-West-03      165ms ││   4   HK-Premium-04       2.0x   ███░░░░░  134ms          │
│    Auto-Best  [URLTest]  ││   5   HK-Backup-06        0.5x   ────────  Timeout        │
│     HK-IEPL-01       42ms ││                                                           │
│ [↑/↓]Select [→/Enter]Open ││ [←]Groups [Enter]Use [Space]Actions [/]Search [t/T]Test   │
╰───────────────────────────╯╰───────────────────────────────────────────────────────────╯
             ╭─── Proxy Node Actions: HK-IEPL-01 ────────────────────╮
             │ ───────────────────────────────────────────────────── │
             │ ▸ Switch to Selected Node                     [Enter] │
             │   Test Selected Node                              [t] │
             │   Test All Nodes in Group (Proxy)                 [T] │
             │   Sort: By Delay                                  [s] │
             │   Search Nodes                                    [/] │
             │   Reload Proxy Groups                             [r] │
             │                                                       │
             │   [↑/↓]Select  [Enter]Run  [Esc]Cancel                │
             ╰───────────────────────────────────────────────────────╯
```

#### 3.3.3 Tab 3: Profiles
- **去术语化与左栏可发现动作行**：移除 `L1` / `L2` 前缀。左栏 ` Profiles (N)` 在订阅列表下方新增 2 个可用 `↑/↓` 选中的动作行：
  1. `+ Add Subscription / Local Profile`（`Enter` 打开 `modalAddProfile`）
  2. `↻ Update All Remote Subscriptions`（`Enter` 触发 `UpdateAll`）
- **双模式 `Enter` / `Space` 操作菜单**：
  - 光标位于左侧 Profile 项时，按 `Enter` 或 `Space` 打开 **Profile Action Menu**（`menuCtx = "profile"`）。首项固定为 `Activate & Reload Profile`，因此对任意 Profile **连按两次 `Enter` 即可完成激活**：
    1. `activate` — `Activate & Reload Profile` (`Enter`，当前已激活项可标记 `Hint: "Current"`)
    2. `update` — `Update Subscription` (`u`，`local` 类型标记 `Disabled: true`, `Hint: "Local profile"`)
    3. `diff` — `Diff vs Latest Backup` (`d`)
    4. `backup` — `Create Config Backup` (`b`)
    5. `merge` — `Edit Merge.yaml ($EDITOR)` (`e`)
    6. `delete` — `Delete Profile` (`x`, `Danger: true` -> 触发 `confirmDeleteProfile` 二次确认)
  - 按 `→`（`l`）进入右侧备份列表后，光标在备份项按 `Enter` 或 `Space` 打开 **Backup Action Menu**（`menuCtx = "backup"`）：
    1. `diff` — `View Diff vs Current` (`d` / `Enter`)
    2. `restore` — `Restore This Backup` (`B`, `Danger: true` -> 触发 `confirmRestoreBackup` 二次确认)
    3. `backup` — `Create New Backup` (`b`)
- **确认弹窗按钮焦点**：`modalConfirm` 底部渲染 `[ ▸ Confirm (y) ]  [ Cancel (n) ]`，支持 `←/→` 切换默认焦点并用 `Enter` 执行。

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭───  Profiles (2) ─────────────────╮╭───  Profile Details: main (Active) ─────────────╮
│ ▸ ●  main                [remote] ││ Type:     remote (86 nodes)                     │
│       86 nodes · 2h ago            ││ Source:  https://sub.example.com/api/v1?token=** │
│       ███████░░░░░  71.0%          ││ Updated: 2026-12-12 12:15:00  Expire: 2027-06-30 │
│   ○  work-vpn             [local] ││  Enhance: Merge ✓ | Rules - | Script -          │
│       12 nodes · 5d ago            ││ ──────────────────────────────────────────────── │
│ ────────────────────────────────── ││  Backups (↑/↓ select, Enter/Space actions):     │
│   + Add Subscription / Local       ││ ▸ 1. 20261212-121500  (2026-12-12 12:15)          │
│   ↻ Update All Remote Subscriptions││   2. 20261211-093012  (2026-12-11 09:30)          │
│ [Enter/Space]Actions [→]Backups    ││ [←]Profiles [Enter/Space]Backup Actions [b]New   │
╰────────────────────────────────────╯╰──────────────────────────────────────────────────╯
             ╭─── Profile Actions: main ─────────────────────────────╮
             │ ───────────────────────────────────────────────────── │
             │ ▸ Activate & Reload Profile          (Current) [Enter]│
             │   Update Subscription                             [u] │
             │   Diff vs Latest Backup                           [d] │
             │   Create Config Backup                            [b] │
             │   Edit Merge.yaml ($EDITOR)                       [e] │
             │   Delete Profile (Danger)                         [x] │
             │                                                       │
             │   [↑/↓]Select  [Enter]Run  [Esc]Cancel                │
             ╰───────────────────────────────────────────────────────╯
```

#### 3.3.4 Tab 4: Inspect
- **全宽单栏 + 顶部二级子标签条**：彻底移除占 1/3 屏宽的左侧 `L1 Inspect` 伪双栏，所有可用宽度全部让渡给连接列表和日志视口。
- **`←/→` 直接切换与自动日志流**：
  - 顶部渲染子标签条：`[  Connections (N) ]    Logs (LIVE|PAUSED|IDLE)`。
  - 按 `←/→`（兼容 `h/l`）直接在 `Connections` 与 `Logs` 间切换。
  - **自动流生命周期**：切换至 `Logs` 且核心在线时，立即自动调用 `startLogStreamCmd()` 订阅实时日志（无需二次按 `l`）；切回 `Connections` 或离开 `TabInspect` 时，自动调用 `stopLogStream()` 取消后台流。
- **删除死键 `[w]Wide`**：清理 `wideTable` 字段及提示，表格自适应全宽列布局。
- **Connections 操作与弹窗按钮**：
  - `Enter` 打开 `modalConnDetail` 连接详情弹窗，底部提供 `[ Close Connection (x) ]` 与 `[ ▸ Back (Esc) ]` 两个按钮，支持 `←/→`（`h/l`）切换焦点 + `Enter` 执行。
  - `Space` 呼出 Connections Action Menu（`menuCtx = "inspect_conns"`）：`View Connection Details` (`Enter`)、`Close Selected Connection` (`x`, `Danger`)、`Filter Connections` (`/`)、`Cycle Sort Mode` (`s`)、`Close All Connections` (`X`, `Danger`，走二次确认)。
- **Logs 操作**：
  - 暂停/恢复热键由原 `Space` 调整为 `p`，统一让出 `Space` 给全局操作菜单。
  - `Space` 呼出 Logs Action Menu（`menuCtx = "inspect_logs"`）：`Pause / Resume Log Stream` (`p`)、`Cycle Log Level` (`v`)、`Filter Logs` (`/`)、`Clear Log Buffer` (`C`, `Danger`)。

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ 1  Overview  2  Proxies  3  Profiles  4  Inspect  5  Settings                     │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭─── [  Connections (42) ]    Logs (IDLE) ─────────────────────── Sort:Rate · [←/→] ─╮
│  Search: / github_                                                                    │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ Endpoint                        Node                         ▲ Up Rate    ▼ Down Rate  │
│ ▸  1. github.com:443            [SG-BGP-02]                  ▲ 6.4 KB/s   ▼ 2.1 MB/s   │
│    2. assets.github.com:443     [SG-BGP-02]                  ▲ 1.2 KB/s   ▼ 310.0 KB/s │
│    3. api.openai.com:443        [US-West-03]                 ▲ 41.0 KB/s  ▼ 820.5 KB/s │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ ID: a8f12c90 · tcp · 127.0.0.1:54120 -> 140.82.113.4:443                               │
│ Rule: DOMAIN-SUFFIX (github.com) · [Enter]Details [Space]Actions [/]Filter [s]Sort     │
╰────────────────────────────────────────────────────────────────────────────────────────╯

╭─── [  Connections (42) ]   [  Logs (LIVE) ] ──────────────── Level:<info> · [←/→] ─╮
│  Search: / Filter log lines...                                                        │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ [INFO] [TCP] 127.0.0.1:54012 -> api.openai.com:443 match RuleSet using US-West-03      │
│ [WARN] [DNS] chatgpt.com lookup timeout via 223.5.5.5, retrying                        │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│ Buffer: 218/1000 lines · Auto-scroll ON                                                │
│ [←/→]Switch View [↑/↓]Scroll [Space]Actions [p]Pause [v]Level [/]Filter [C]Clear       │
╰────────────────────────────────────────────────────────────────────────────────────────╯
```

#### 3.3.5 Tab 5: Settings
- **去术语化**：移除标题中所有 `L1` / `L2` 前缀。
- **即改即存（Auto-Save）与异常处理**：
  - 取消「先改草稿 -> 再记着按 `Ctrl+S` -> 退出还弹挽留框」的工作流。
  - 任意布尔切换、枚举循环、文本提交（`modalTextEdit`）或列表变更（`modalListEditor`）在通过 `candidate.NormalizeAndValidate()` 校验后，**立即调用 `config.SaveConfig` 原子写入 `config.yaml`** 并同步更新 `m.deps.Config`。
  - 仅当磁盘写入失败时才保留 `m.settings.dirty = true`，并在顶部横幅提示 `! Settings auto-save failed — press Ctrl+S to retry`。
- **分级生效与核心重启引导**：
  - 修改 `test.*` / `subscription.*` / `ui.*`：保存即刻生效。
  - 修改 `proxy.*`：保存后提示可执行 `Re-apply System Proxy (Off -> On)` 动作行使系统代理立即刷新。
  - 修改 `core.*` / `api.*`：自动保存后置位 `m.settings.savedNeedsRestart = true`，顶部常驻黄色横幅 `! Core config saved — restart core to apply (Settings > Core or Ctrl+R)`；同时在 `Core` 分组内部提供可选动作行 `[ ↻ Rebuild & Restart Core ]`（按 `Enter` 弹出 `confirmRestartCore` 确认框），并保留全局 `Ctrl+R`。
- **全部静态快捷键动作行化**：
  - `Core`：7 个配置项 + `[ ↻ Rebuild & Restart Core ]` + `[ ↺ Reset Core to Defaults ]`
  - `Proxy`：4 个配置项 + `[ ↻ Re-apply System Proxy (Off -> On) ]` + `[ ↺ Reset Proxy to Defaults ]`
  - `Subscription`：3 个配置项 + `[ ↺ Reset Subscription to Defaults ]`
  - `Test`：3 个配置项 + `[ ↺ Reset Test to Defaults ]`
  - `Service`：2 个配置项（`label`、`auto_start`）+ 4 个可选动作行（`[ ▶ Install & Enable Service ]`、`[ ■ Disable & Remove Service ]`、`[ ↻ Restart launchd Service ]`、`[ ⟳ Refresh Service Status ]`）+ `[ ↺ Reset Service to Defaults ]`
  - `Files`：配置文件条目 + `[ + Create / Edit Merge.yaml ]`
  - `UI`：`theme` 切换 + `[ ↺ Reset UI to Defaults ]`
  - `Updates`：`Check mihomo Version`、`Upgrade mihomo via Homebrew`（非 Homebrew 时标明原因/release 页提示）、`Update GeoData`、`Update Providers`、`Update All Subscriptions`（均支持 `↑/↓` 选中 + `Enter` 执行）。
- **安全 Reset 与退役裸 `u`**：
  - 退役除 `Updates` 之外所有分组的裸 `u` 重置快捷键，杜绝误触清空配置。
  - 各分组底部统一提供 `[ ↺ Reset <Category> to Defaults ]` 动作行，按 `Enter` 后触发 `confirmResetSettings` 二次确认弹窗，确认后恢复默认并立即原子保存。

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

╭───  Service (launchd) ────────────────────────────────────────────────────────────────╮
│ Status: ● Loaded & Running (PID 4120)                                                  │
│ Plist:  ~/Library/LaunchAgents/local.clashctl.plist                                    │
│ ────────────────────────────────────────────────────────────────────────────────────── │
│   label          local.clashctl                                                        │
│   auto_start     [✓]                                                 Start on login    │
│ ▸ [ ▶ Install & Enable Service ]                                     (service enable)  │
│   [ ■ Disable & Remove Service ]                                     (service disable) │
│   [ ↻ Restart launchd Service ]                                      (kickstart)       │
│   [ ⟳ Refresh Service Status ]                                                         │
│   [ ↺ Reset Service to Defaults ]                                                      │
╰────────────────────────────────────────────────────────────────────────────────────────╯
```

---

### 3.4 快捷键兼容矩阵

#### A. 核心 5-Key 与通用控制键（全页面一致）
| 按键 | 新设计行为 | 变更说明 |
| --- | --- | --- |
| `1-5` / `Tab` / `Shift+Tab` | 切换顶层 5 个 Tab | **唯一**顶层 Tab 切换方式 |
| `←/→`（`h/l`） | 页内切栏 / Inspect 切子视图 / 弹窗切按钮 | **从顶层释放并归还页内** |
| `↑/↓`（`j/k`） | 光标上下移动 / 视口滚动 | 保持一致，新增覆盖动作行与 ActionMenu |
| `Enter` | 确认 / 切节点 / 编辑 / 执行动作行 / 开 ActionMenu | Profiles 左栏改为开 ActionMenu（连按两次即激活） |
| `Space` | 呼出当前上下文 `ActionMenu`（Settings 用于切换/运行） | Inspect Logs 原暂停键让位给 `p` |
| `Esc` | 返回上级栏 / 关闭弹窗 / 退出搜索 | 与 `h/←` 在层级退出上协同 |
| `/` | 搜索 / 过滤（Proxies & Inspect） | 保持不变 |
| `?` / `q` / `Ctrl+C` | 帮助浮层 / 退出 TUI | Settings 正常编辑后退出无挽留弹窗 |
| `Ctrl+T` / `Ctrl+R` / `S` | TUN 开关 / 重建重启核心 / 离线启动核心 | 全局可用且无冲突 |

#### B. 保留的无冲突单键加速键 vs 退役/修正键位
| 所属页面 | 保留加速键（同步展示于 `ActionMenu` 与 `Help`） | 退役或修正的旧键位 |
| --- | --- | --- |
| **Overview** | `d`(Doctor)、`m`(Mode)、`p`(SysProxy)、`t`(TUN)、`r`(Probe/Rerun)、`S`(Start core) | 离线引导移除 `[←/→]`，改为 `[3]`/`[5]`；Doctor 标题改为 `[r]Rerun [←/Esc]Back` |
| **Proxies** | `Enter`(Use)、`t`(Test node)、`T`(Test group)、`s`(Sort)、`/`(Search)、`r`(Reload) | 左栏去掉 `L1`，右栏去掉 `L2`；`Space` 呼出 `proxy` 操作菜单 |
| **Profiles** | `u`(Update)、`U`(Update all)、`a`(Add)、`d`(Diff)、`b`(Backup)、`B`(Restore)、`e`(Merge)、`x`(Delete) | `Enter` 在 Profile 上打开操作菜单（首项激活），不再直接触发未知切换 |
| **Inspect** | `←/→`(Conns/Logs)、`p`(Logs Pause)、`v`(Logs Level)、`C`(Logs Clear)、`s`(Conns Sort)、`x`/`X`(Close/All)、`/`(Filter) | **删除死键 `[w]Wide`**；**`Space` 从暂停改为呼出 `ActionMenu`** |
| **Settings** | `Ctrl+S`(仅作自动保存失败时手动重试)、`Ctrl+R`(Restart Core)、`u`(仅限 Updates 更新 GeoData) | **退役非 Updates 分组的裸 `u` 重置键**（改为带确认弹窗的 Reset 动作行）；Service/Proxy/Updates 操作全部可光标选中 + `Enter` 执行 |

---

## 4. 分阶段实施计划与验收标准

### 4.1 实施模块拆解

| 阶段 | 涉及文件 | 核心改造内容 |
| --- | --- | --- |
| **Step 1: 设计文档落盘** | [2026-12-13-tui-ux-simplification-design.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/docs/superpowers/specs/2026-12-13-tui-ux-simplification-design.md)<br>[tui-design.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/docs/tui-design.md) | 确定 5-Key 模型、ActionMenu、即改即存、Inspect 单栏及全页面 ASCII 规格 |
| **Step 2: 全局骨架与通用弹窗** | [app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go)<br>[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go)<br>[modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go)<br>[tab_overview.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_overview.go) | 宽屏顶栏展示带编号 5 Tab；底栏更新；实现 `modalActionMenu` + `actionMenuItem` 与先关菜单后执动作规则；`modalConfirm`/`modalConnDetail` 支持 `←/→` 切换按钮；Overview 离线页与 Doctor 提示对齐 |
| **Step 3: 业务面板重构** | [tab_proxies.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_proxies.go)<br>[tab_profiles.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_profiles.go)<br>[tab_inspect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_inspect.go)<br>[tab_settings.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_settings.go) | Proxies/Profiles 去 `L1/L2` 并接入 `ActionMenu` 与左栏底部动作行；Inspect 改为全宽单栏 + 二级标签 + 自动日志流 + 去 `[w]Wide` + `p` 暂停；Settings 改为即改即存、Core 重启横幅/动作行、全分组可选动作行与安全 Reset |
| **Step 4: 测试与构建验证** | [tui_test.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tui_test.go) | 更新并补充 5-Key 导航、ActionMenu、弹窗按钮焦点、Inspect 单栏自动流、Settings 即改即存及宽窄屏渲染单测 |

### 4.2 验收标准

1. **交互行为验收**：
   - `←/→` 在所有分栏页（Proxies/Profiles/Settings）、Inspect 子标签及弹窗按钮之间工作一致，不触发顶层 Tab 切换；`1-5` 与 `Tab`/`Shift+Tab` 稳定切换顶层 Tab。
   - 宽屏（`>80` 列且内宽 `>=64`）顶栏完整显示带 `1-5` 编号的 5 个 Tab；窄屏（`<=80` 列）保留 3 Tab 展开窗口。
   - `Space` 可在 Proxies、Profiles、Inspect 呼出对应 `ActionMenu`，危险项红字显示，不可用项灰显跳过，需要二次确认的动作不会与菜单冲突覆盖。
   - Inspect 进入 `Logs` 即自动启动流式日志订阅，切出即关闭；无 `[w]Wide` 死键残留。
   - Settings 每次合法修改立即原子写入 `config.yaml`，非 `Updates` 分组按 `u` 不再直接重置配置，所有 Reset 均需通过确认弹窗。
2. **自动化测试与构建验收**：
   - `go test -v ./internal/tui` 全部用例通过。
   - `go test -race ./...` 全仓竞态检测通过。
   - `go build ./...` 编译通过且无额外外部依赖。
