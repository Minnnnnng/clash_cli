# README 技术栈与模块架构更新设计

## 目标

更新 `README.md`，完整总结 `clashctl` 使用的技术框架，加入分层模块架构图，并完善命令说明。文档保持中文、面向使用者和维护者，不修改运行时代码。

## 技术栈

README 将新增技术栈章节，包含：

- **Go 1.24 标准库**：Unix Socket HTTP 通信、进程生命周期、信号处理、并发测速、流式日志与流量读取。
- **Cobra**：CLI 命令树、参数解析、帮助信息与 Shell 补全。
- **YAML v3**：`config.yaml`、`profiles.yaml`、订阅配置、增强链和 runtime 配置解析。
- **go-runewidth**：CJK/Emoji 终端列宽对齐。
- **Bubble Tea / Lip Gloss**：交互式 dashboard 的 TUI 框架，当前作为间接依赖引入。
- **macOS launchd**：后台服务安装、启动、停止和状态管理。
- **macOS networksetup**：系统代理开启、关闭与状态读取。
- **mihomo HTTP API over Unix Socket**：节点、模式、TUN、连接、日志、流量和 Provider 控制。

## 模块架构

README 将使用 Mermaid 分层架构图：

1. **交互层**：`internal/cli` 负责 Cobra 命令和参数绑定；`internal/ui` 负责颜色、对齐和终端输出。
2. **应用服务层**：`internal/profile`、`internal/core`、`internal/doctor`、`internal/obs`、`internal/dashboard` 分别承担订阅管理、核心生命周期、诊断、观测和实时面板。
3. **基础能力层**：`internal/config`、`internal/enhance`、`internal/mihomo`、`internal/service`、`internal/sysproxy` 负责配置、YAML 增强、mihomo API、launchd 和系统代理。

图中箭头表示上层依赖下层能力，不引入跨层反向依赖。

## 命令说明

README 命令参考将：

- 保留现有核心服务、系统代理、节点策略、订阅配置、观测 Provider 命令表。
- 补充 `clashctl boot` 的内部托管入口职责。
- 补充 `clashctl dashboard` 的实时监控说明。
- 补充全局参数 `--config` 与 `--no-color`。
- 保持命令示例与当前 Cobra 实现一致，不虚构未实现命令。

## 验证

- 运行 `go test ./...`，确认文档更新没有影响代码。
- 运行 `./bin/clashctl --help` 或等价构建产物，核对命令清单。
- 人工检查 Mermaid 语法、表格格式和命令说明准确性。

## 非目标

- 不修改 CLI 行为、配置结构或模块代码。
- 不新增独立架构文档。
- 不整理或删除当前未跟踪源码。
