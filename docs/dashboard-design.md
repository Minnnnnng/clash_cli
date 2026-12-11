# `clashctl dashboard` 设计与实施文档

## 1. 概述

为 `clashctl` 新增交互式实时监控面板子命令 `clashctl dashboard`（别名 `dash`），基于 `charmbracelet/bubbletea`（Elm 架构 + `tea.WithAltScreen()` 备用屏幕缓冲区）与 `charmbracelet/lipgloss` 构建，提供无闪烁、响应式（宽屏双列/三列卡片，窄屏 `<= 80` 列自动单列堆叠）的终端监控体验。

---

## 2. 实施范围与数据模型

### 2.1 顶部状态栏与健康告警
- **版本信息**：同时展示 `clashctl` 版本（`cli.Version`）与 `mihomo` 内核版本（`GET /version`）。
- **核心与代理状态**：
  - 核心在线状态（`Online` / `Offline (Reconnecting...)`）及运行模式（`rule` / `global` / `direct`）。
  - macOS 系统代理状态（`SysProxy: ON` / `OFF`，来自 `sysproxy.Manager.Status`）。
  - TUN 模式状态（`TUN: ON` / `OFF`，来自 `GET /configs`）。
- **Doctor 健康摘要**：
  - 定期（如每 10 秒）运行 `doctor.RunAll(ctx)`。
  - 全部通过时显示 `Health: 12/12 OK`；存在 `Warn` / `Fail` 时展示精简告警横幅及首条修复建议。

### 2.2 实时流量速率 & 活跃连接 Top 5（1s 刷新）
- **实时上传/下载速率**：复用 `mihomo.Client.Traffic(ctx)`（`GET /traffic` 流），记录最近 40 个采样点绘制垂直柱状趋势图（`▁▂▃▄▅▆▇█`），并显示当前速率与窗口峰值。
- **活跃连接 Top 5**：
  - 每秒轮询 `mihomo.Client.Connections(ctx)`。
  - 通过对比相邻两次快照（按连接 `ID` 计算 `(curr - prev) / Δt`），计算每条连接的**实时上传速率**与**实时下载速率**。
  - 按当前总速率（`upRate + downRate`）降序排列，速率相同时按累计流量降序，展示目标地址、出站链（最后一个节点或 `DIRECT`）、上传速率与下载速率。

### 2.3 流量总计与连接数（1s 刷新）
- 活动连接总数（`len(resp.Connections)`）。
- 累计上传总量（`resp.UploadTotal`）、累计下载总量（`resp.DownloadTotal`）。

### 2.4 进程资源占用（1s 刷新）
- **`mihomo` 内核进程**：通过 `ps` 查找运行中的 `mihomo` PID 并采集 `%CPU` 与 `RSS` 内存。
- **`clashctl` 面板进程**：通过自身 `os.Getpid()` 采集 `%CPU` 与 `RSS`（或 `runtime.MemStats` 兜底）。

### 2.5 站点延迟测试（10s 自动刷新 + `r` 键手动触发）
- **测试站点**：`baidu`、`youtube`、`google`、`github`。
- **测速方式**：通过本地 `mixed-port`（`http://127.0.0.1:<mixed-port>`）并发发起 HTTP `HEAD`/`GET` 请求，真实反映当前规则分流下（如 `baidu` 直连、其余走代理）的端到端延迟。
- **展示方式**：4 行横向条形柱状图，按延迟分级着色（`<100ms` 绿色、`100~250ms` 黄色、`>250ms` 或 `FAIL` 红色），并显示上次测速耗时距今秒数。

### 2.6 断连容错与快捷键
- 核心未运行或重启断连时，面板**不退出**，状态栏切换为 `Offline / Reconnecting`，每秒自动重连，核心恢复后自动重新订阅 `/traffic` 并恢复数据刷新。
- 快捷键：
  - `q` / `Esc` / `Ctrl+C`：退出面板并恢复终端。
  - `r`：立即触发一轮 4 站点延迟测速。

---

## 3. 代码结构规划

- `internal/dashboard/model.go`：领域模型（`Snapshot`、`ConnRate`、`ProcStats`、`ProbeResult`）、Bubble Tea `Model`、`Init`、`Update` 异步消息闭环。
- `internal/dashboard/collect.go`：指标采集（`Traffic` 流订阅、`Connections` 快照与单连接速率计算、`ps` 进程资源采集、本地代理 4 站点并发延迟探测、`Doctor` 摘要）。
- `internal/dashboard/view.go`：Lipgloss 样式、Sparkline 柱状趋势图、横向延迟条形图、宽屏/窄屏自适应布局渲染。
- `internal/dashboard/dashboard_test.go`：单元测试（连接速率差值计算、Sparkline/Bar 渲染、Model 状态更新与断连降级、宽窄屏渲染）。
- `internal/cli/dashboard.go` & `internal/cli/root.go`：注册 `clashctl dashboard`（alias `dash`）子命令。

---

## 4. 终端 ASCII 布局草图

### 4.1 宽屏布局（终端宽度 > 80 列）

```text
╭────────────────────────────────────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2   ● Online (rule)   SysProxy: ON   TUN: OFF  22:18:45 │
│ Health: 12/12 OK  (若有异常则高亮显示: ⚠ system proxy: off — run clashctl on)          │
╰────────────────────────────────────────────────────────────────────────────────────────╯
╭─── 实时流量速率 & 活跃连接 Top 5 (1s) ─────────────────────────────────────────────────╮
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
╭─── 流量总计与连接 ──────────────╮╭─── 进程资源占用 ────────────╮╭─── 站点延迟 (10s) ───────╮
│ 活动连接数      42              ││ mihomo (PID 4120)           ││ baidu   ███░░░░░░   24ms │
│ 上传总量        1.24 GB         ││   CPU:  4.2%   MEM: 86.5 MB ││ github  █████░░░░  118ms │
│ 下载总量       18.67 GB         ││ clashctl (PID 8932)         ││ google  ██████░░░  146ms │
│                                 ││   CPU:  0.4%   MEM: 14.2 MB ││ youtube ███████░░  184ms │
╰─────────────────────────────────╯╰─────────────────────────────╯╰──────────────────────────╯
                                                                   [r] 立即测速   [q] 退出
```

### 4.2 窄终端布局（终端宽度 ≤ 80 列）

```text
╭──────────────────────────────────────────────────────────╮
│ clashctl v0.2.0 · mihomo v1.19.2                         │
│ ● Online (rule) | SysProxy: ON | TUN: OFF | Health: 12/12│
╰──────────────────────────────────────────────────────────╯
╭─── 实时流量速率 & 活跃连接 Top 5 (1s) ───────────────────╮
│ ▲ 上传 128.4 KB/s   ▁▁▂▁▁▃▄▃▂▁▁▁▂▃▅▆▄▂▁▁▁▂▃▂▁▂▃▄▃▂▁      │
│ ▼ 下载  12.8 MB/s   ▂▃▄▆▇█▇▅▄▃▂▃▅▇█▇▆▄▃▂▁▂▄▆▇█▆▅▃▂▃      │
│ 1. googlevideo.com    [HK-01]    ▲18.2K/s  ▼9.4M/s       │
│ 2. github.com:443     [SG-02]    ▲ 6.4K/s  ▼2.1M/s       │
│ 3. api.openai.com     [US-03]    ▲41.0K/s  ▼820K/s       │
│ 4. assets.github.com  [SG-02]    ▲ 1.2K/s  ▼310K/s       │
│ 5. www.baidu.com      [DIRECT]   ▲ 0.8K/s  ▼ 42K/s       │
╰──────────────────────────────────────────────────────────╯
╭─── 流量总计 & 进程资源 ──────────────────────────────────╮
│ 连接: 42 | 上传: 1.24 GB | 下载: 18.67 GB                │
│ mihomo (4120) CPU 4.2% MEM 86.5MB | clashctl CPU 0.4%    │
╰──────────────────────────────────────────────────────────╯
╭─── 站点延迟测试 (10s · 上次 3s 前) ──────────────────────╮
│ baidu    ███░░░░░░░░░░░░░    24 ms                       │
│ github   ████████░░░░░░░░   118 ms                       │
│ google   ██████████░░░░░░   146 ms                       │
│ youtube  █████████████░░░   184 ms                       │
╰──────────────────────────────────────────────────────────╯
                                       [r] 立即测速 [q] 退出
```
