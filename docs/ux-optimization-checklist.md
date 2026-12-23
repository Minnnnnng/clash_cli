# `clashctl` 交互体验优化清单

> 基于 `/grill-me` 对齐后的设计决策生成。  
> 适用范围：TUI（`internal/tui/`）与 CLI（`internal/cli/`），保持英文界面与中文文档，零新增外部 Go 依赖。

## 决策基线

- **节奏策略**：分阶段全量推进（`P0` 止血 → `P1` 核心交互重构 → `P2` 体验打磨与 CLI 收敛）。
- **语言策略**：TUI / CLI 保持英文界面（对齐现有测试与终端习惯），README / 文档保持中文。
- **状态栏位置**：精简版 `Mode / SysProxy / TUN / Health` 常驻全局 Header，Overview 移除重复状态卡片。
- **快捷键哲学**：保留 Vim 导航 + 全局不冲突热键，低频/易冲突单键收进 `[Space]` 上下文菜单，并修正 README 宣传口径。
- **图标默认策略**：自动嗅探常见支持 Nerd Font 的终端，未知终端默认降级 ASCII。
- **输入框方案**：增强自研 `textInput`，零新增依赖。
- **错误 Toast**：保留可见性直到用户主动清除，支持按 `Esc` 清除并在 Footer 提示 `[Esc]Clear`。
- **Confirm 弹窗**：全部 `modalConfirm` 默认焦点设为 `Cancel`，保持肌肉记忆安全一致。
- **CLI 命令兼容**：保留 `rule` / `rules` 向后兼容，在 `--help` 中强区分描述并标记未来合并候选。
- **CLI `test` 输出**：TTY 下显示 `[done/total]` 进度并在测完后输出按延迟排序的结果表；非 TTY / 管道保持简洁逐行输出。
- **无参数 `clashctl`**：保持输出 `--help`，在顶部高亮快速入口 `clashctl dashboard` / `clashctl status`。

---

## P0：止血与信任漏洞修复（高优先级）

- [x] **P0-1 · 修复 `modalConfirm` 默认焦点为 `Cancel`**
  - 文件：[modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go#L86-L97)
  - 改动：将 `openConfirmModal` 中的 `confirmFocus: 0` 改为 `confirmFocus: 1`（默认选中 `Cancel (n)`），覆盖删除 Profile、恢复备份、重置设置、关闭全部连接、重启核心、升级 mihomo 等全部确认弹窗。
  - 验收：打开任意 Confirm 弹窗直接按 `Enter` 不会执行操作，只有显式切到 Confirm 或按 `y` 才执行。

- [x] **P0-2 · 修复 Proxies 离线页 `[S]` 幽灵提示**
  - 文件：[tab_proxies.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_proxies.go#L80-L175)、[tab_proxies.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_proxies.go#L493-L500)（或统一放到 [app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go)）
  - 改动：在 `!m.snap.CoreOnline` 时，支持在 Proxies Tab（或全局非输入态）按 `S` 启动核心，与界面提示 `"Press [S] to start core"` 一致。
  - 验收：核心离线时在 Proxies Tab 按 `S` 能触发 `startCoreCmd()` 并弹出 toast。

- [x] **P0-3 · 修复错误 Toast 永驻且无法清除的问题**
  - 文件：[app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go#L574-L583)、[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go#L204-L239)
  - 改动：
    - 当无 modal、无 inline search/filter、无子页面需返回且存在 `toastErr` 时，按 `Esc` 清除 `m.toast`。
    - 在 Footer 错误提示右侧渲染 ` [Esc]Clear`。
  - 验收：触发任意 `toastErr` 后，用户可在主界面通过 `Esc` 主动清除红字；不干扰 modal / 子页面返回优先级。

- [x] **P0-4 · 修复 `modalAddProfile` 表单排版与反直觉按键**
  - 文件：[modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go#L261-L315)、[modal.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/modal.go#L618-L624)
  - 改动：
    - 修正 `Source (URL/Path):` 缺少空格的问题，并统一三行标签列宽对齐。
    - 移除 `addFocus == 2` 时按 `h` 直接关闭整个弹窗的绑定（仅保留 `Esc` 关闭，避免表单误触丢数据）。
    - 整理 `Enter` 行为：未填完必填项时提示或按清晰顺序跳转，避免“聚焦在 Name 且 Source 已有值时直接报错”的跳跃感。
  - 验收：表单三行对齐清晰；`h` 不会意外退出弹窗；`Enter` 提交/跳转符合预期。

- [x] **P0-5 · 修复 Tab 栏鼠标点击热区算法**
  - 文件：[app.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/app.go#L515-L535)、[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go#L156-L202)
  - 改动：由 `renderTabBar` 计算并返回每个 Tab 实际渲染的 `[startX, endX]` 列区间（含边框与 padding 偏移，兼容宽屏与窄屏），`handleMouse` 按真实热区命中切换 Tab。
  - 验收：在 60 / 80 / 120 / 160 列宽度下，点击每个 Tab 文字/图标均精准切换，点击空白区域不误切。

---

## P1：核心交互重构

- [x] **P1-1 · 全局 Header 常驻精简状态栏**
  - 文件：[chrome.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/chrome.go#L10-L24)、[tab_overview.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_overview.go#L186-L216)
  - 改动：
    - 将精简版 `Mode / SysProxy / TUN / Health` 状态行纳入 `renderHeader`，在所有 5 个 Tab 顶部常驻可见。
    - 移除 Overview 顶部重复的 `renderOverviewStatusCard`，把省出来的高度留给流量图和连接列表。
    - 窄屏（`width <= 80`）下允许状态行优雅换行或紧凑缩写，不截断关键状态。
  - 验收：在 Proxies / Profiles / Inspect / Settings 任一 Tab 都能一眼确认当前路由模式、系统代理开关、TUN 状态与健康摘要。

- [x] **P1-2 · 增强自研 `textInput`（零新增依赖）**
  - 文件：[widgets.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/widgets.go#L11-L139)
  - 改动：
    - 实现基于光标位置的水平滚动窗口（支持 rune/宽字符），粘贴 150+ 字符订阅 URL 时始终保持光标及周围内容可见。
    - 优化光标渲染（反色/块状视觉光标替代硬插 `_`，避免与真实下划线混淆）。
    - 补充常用编辑快捷键：`Ctrl+W`（删除前一词）、`Ctrl+K`（删至行尾）。
  - 验收：长 URL 输入/编辑/光标左右移动时，可视窗口自动跟随；`Ctrl+W` / `Ctrl+K` 正常生效且不破坏 UTF-8 多字节字符。

- [x] **P1-3 · 图标默认值改为终端嗅探 + 安全 ASCII 降级**
  - 文件：[icons.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/icons.go#L111-L118)
  - 改动：
    - 优先级：`--ascii-icons` / `CLASHCTL_ASCII_ICONS=1`（强制 ASCII）→ `CLASHCTL_NERD_ICONS=1`（强制 Nerd Font）→ 终端嗅探（检测 `TERM_PROGRAM` / `TERM` 等常见支持 Nerd Font 的终端，如 Ghostty、Kitty、WezTerm、iTerm.app、Alacritty）→ 未知终端（含默认 macOS `Apple_Terminal`）自动降级为 `ASCIIIcons()`。
    - 更新 README 与 `--ascii-icons` flag 帮助说明。
  - 验收：在默认 `Apple_Terminal` 或无相关环境变量环境下启动不再出现 `□□□` 豆腐块；主流现代终端保留图标体验，且环境变量可强制覆盖。

- [x] **P1-4 · 收束快捷键冲突并修正 “5-Key” 宣传口径**
  - 文件：[tab_overview.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_overview.go)、[tab_proxies.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_proxies.go)、[tab_profiles.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_profiles.go)、[tab_inspect.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_inspect.go)、[tab_settings.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/tui/tab_settings.go)、[README.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/README.md)
  - 改动：
    - 盘点并清理跨 Tab 同键不同义的冲突（优先收束低频键如 `p`/`s`/`d`/`u`/`F`/`c` 等至 `[Space]` 上下文动作菜单，保留 `hjkl`/方向键、`1-5`/`Tab`、`Enter`、`Space`、`/`、`r`、`?`、`q` 等直觉核心键）。
    - 同步更新 `?` Help Modal 内容，确保与实际键位 100% 一致。
    - 修正 [README.md](file:///Users/minnnnnng_/Documents/scripts/clashctl/README.md#L13) 中夸张的 “5-Key 极简” 描述，如实表述为“Vim 导航 + `[Space]` 上下文菜单”。
  - 验收：Help Modal 无幽灵键位；不同 Tab 间核心字母键语义不再矛盾。

---

## P2：体验打磨与 CLI 收敛

- [x] **P2-1 · 强区分 `clashctl rule` 与 `clashctl rules` 帮助信息**
  - 文件：[root.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/root.go)、[routing.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/routing.go)、[obs.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/obs.go)
  - 改动：保持两者向后兼容不改名，但在 `Short` / `Long` 描述中明确区分：
    - `rule`：管理本地声明式规则覆写（`clashctl-rules.yaml`，持久生效）
    - `rules`：查看 `mihomo` 当前运行态生效的路由规则（只读）
    - 在注释/文档中标注未来 v2 合并候选。
  - 验收：`clashctl --help` 中一眼能看出两者的区别。

- [x] **P2-2 · 优化无参数 `clashctl` 的 `--help` 首屏引导**
  - 文件：[root.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/root.go#L59-L80)
  - 改动：保持默认输出 `--help`，在 `Long` 描述中增加精简 Quick Start 提示（高亮 `clashctl dashboard` 与 `clashctl status` 两个最常用入口）。
  - 验收：新用户直接敲 `clashctl` 能立即知道该先运行哪个命令。

- [x] **P2-3 · 优化 `clashctl test` 并发测速输出体验**
  - 文件：[nodes.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/nodes.go#L220-L390)
  - 改动：
    - TTY 环境下输出实时 `[done/total]` 进度指示，测完后统一展示按延迟排序的结果表（不重复刷屏）。
    - 非 TTY / 管道环境下保持简洁逐行输出，兼容现有脚本解析。
  - 验收：交互终端测 50+ 节点时不再乱序滚屏且能预估剩余进度；`--json` 与管道输出不受影响。

- [x] **P2-4 · 动态计算 `clashctl nodes` 节点列宽**
  - 文件：[nodes.go](file:///Users/minnnnnng_/Documents/scripts/clashctl/internal/cli/nodes.go#L82-L99)
  - 改动：在 TTY 下基于终端实际宽度动态计算节点名称列宽（替代硬编码 `34`），设置合理上下限（如 `24..64`）；非 TTY 保持固定默认宽度避免脚本不稳定。
  - 验收：宽屏终端不再大片留白并提前截断长节点名，窄屏终端不换行错位。

---

## 回归验证清单

- [x] 运行 `go test ./...` 确保全部现有单测与 CLI/TUI 测试通过。
- [x] 为新增逻辑补齐单元测试：
  - `modalConfirm` 默认焦点为 Cancel
  - Proxies 离线按 `S` 启动核心
  - `toastErr` 按 `Esc` 清除且不抢占 modal/子页返回
  - `textInput` 长文本水平滚动与 `Ctrl+W`/`Ctrl+K`
  - Tab 鼠标热区计算（宽屏/窄屏）
  - 终端图标嗅探与环境变量覆盖
- [ ] 在真实终端（建议覆盖 `Apple_Terminal` 与至少一个支持 Nerd Font 的终端）手工过一遍 5 个 Tab 与窄屏/宽屏布局。
