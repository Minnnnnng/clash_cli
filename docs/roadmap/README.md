# `clashctl` 演进路线图总纲（Roadmap）

## 1. 项目定位与核心护城河

`clashctl` 是完全独立于 `Clash Verge.app` 的 **macOS 原生 `mihomo` 控制平面**（纯 Go 单二进制 + Homebrew `mihomo` + `0700` Unix Socket + `launchd` + 防误伤 `networksetup` 封装）。

与 GitHub 上主流的开源 mihomo 客户端（**Clash Verge Rev**、**Clash Party / Mihomo Party**、**FlClash**、**Sparkle**）不同，那些项目的核心战场是跨平台桌面/移动 GUI（Tauri / Electron / Flutter）。`clashctl` 选择了一条克制且稀缺的差异化路线：

1. **零重量运行时**：纯 Go 单二进制，不依赖 WebView、Electron、Node.js 或外部脚本解释器（`jq`/`curl`）。
2. **明确的安全边界**：控制面全部收敛在 `~/.local/state/clashctl/mihomo.sock`（目录权限 `0700`，校验 macOS `sun_path < 104` 字节）；`off` 时仅关闭指向 `127.0.0.1:<mixed_port>` 的系统代理协议，绝不误伤其他代理软件。
3. **配置事务可靠性**：声明式 YAML 增强链（`Merge.yaml` + `rules/proxies/groups` 补丁）+ `mihomo -t` 预检 + 快照备份与热重载失败自动回滚。
4. **终端与 AI Agent 原生友好**：同时提供面向人的 5-Key 交互式 TUI（`clashctl dashboard`）与面向脚本/AI Agent 的非交互 CLI + `--json` + Agent Skill（`.agent/skills/clashctl/SKILL.md`）。

---

## 2. 参照主流开源项目的取舍（Non-Goals 克制清单）

为防止个人维护项目陷入功能膨胀与维护泥潭，明确以下 **坚决不做（Non-Goals）** 边界：

| 主流开源 App 常见特性 | 代表项目 | `clashctl` 态度 | 理性依据 |
| --- | --- | --- | --- |
| 桌面 GUI / 原生菜单栏托盘 App | Clash Verge Rev / FlClash / Clash Party | **不做** | 引入 WebView/Cocoa/CGo 会破坏纯 Go 单二进制与极低内存优势；状态栏可视性通过单行输出对接 SketchyBar / SwiftBar / Raycast 零成本解决 |
| 内嵌 JS 引擎执行 `Script.js` | Clash Verge Rev / Clash Party | **继续拒绝** | 现有显式告警阻断策略正确；95% 覆写需求可用声明式 YAML 解决，避免背负 JS 引擎安全与体积债务 |
| 多内核抽象（mihomo + sing-box + xray） | v2rayN / GUI.for.Cores | **不做** | 配置转译与能力对齐呈指数级复杂度爆炸，深耕 `mihomo` 单内核才能保持精悍可靠 |
| 全平台支持（Win / Android / iOS） | FlClash | **暂不做** | macOS 体验深度（`launchd`、`networksetup`、`utun`）比跨平台“大而浅”更有价值；仅保持 `sysproxy`/`service` 接口抽象整洁 |
| 内置 WebDAV 云同步 / 订阅转换后端 | Clash Party / Verge Rev | **不做** | `~/.config/clashctl` 本身为纯文本 YAML，配合 Git / chezmoi / dotfiles 同步远比内置同步器可靠 |
| 过早引入 GoReleaser / Homebrew Tap 外部发布流水线 | 各类成熟发行项目 | **个人维护阶段暂不做** | 先用纯 Git Tag + 极简 `Makefile` 服务本机构建与升级，待对外开源分发诉求明确后再补 CI/Tap |

---

## 3. 演进主轴与迭代节点一览

> **演进主轴**：先收敛 `v1.0` 个人稳定基线，再依次补齐「后台静默自治」「受控 TUN 闭环」「声明式排障与规则工作流」「开发者/Agent 组合式生态」。

| 节点 | 目标版本 | 主题 | 核心解决的真实问题 | 状态 | 详细文档 |
| --- | --- | --- | --- | --- | --- |
| **节点 1** | `v1.0.0` | 基线收敛、版本体系与契约齐平 | 分支收口、Git Tag 版本体系、CLI 配置与 `--json` 契约完整、本地构建顺手 | `Done` | [m1-v1.0-baseline.md](./m1-v1.0-baseline.md) |
| **节点 2** | `v1.1.0` | 静默自治与网络韧性 | 订阅自动更新落空、切网/休眠唤醒后系统代理漂移、FakeIP 缓存污染 | `Done` | [m2-v1.1-autonomy.md](./m2-v1.1-autonomy.md) |
| **节点 3** | `v1.2` | 受控的 macOS TUN 完整闭环 | 终端/CLI/UDP 流量无法走代理、`tun on` 缺少原生低权限提权方案与 DNS 恢复 | `In Progress` | [m3-v1.2-tun.md](./m3-v1.2-tun.md) |
| **节点 4** | `v1.3` | 路由排障与声明式规则工作流 | 分流难定位、改规则需手改 `Merge.yaml`、按关键字/倍率筛选测速选路 | `In Progress` | [m4-v1.3-routing.md](./m4-v1.3-routing.md) |
| **节点 5** | `v1.4` | 开发者与 AI Agent 组合式生态 | Shell 临时代理注入、状态栏微件对接、多机 dotfiles 脱敏同步 | `In Progress` | [m5-v1.4-ecosystem.md](./m5-v1.4-ecosystem.md) |

> 实施细节与验证清单参见：[implementation-plan-v1.2-v1.4.md](./implementation-plan-v1.2-v1.4.md)。
