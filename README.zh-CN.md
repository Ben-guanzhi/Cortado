# Cortado (gide)

面向 **Spring Boot** 开发的轻量键盘优先 IDE —— 一个 Go 单二进制，在终端里启动，
提供真正的编辑器（tree-sitter 语法高亮），后台桥接 Eclipse JDT-LS 与 Spring Boot
语言服务器。没有 Electron，IDE 自身不依赖 Java 进程。

> **Cortado** 为产品名；**gide** 为二进制与 Go module 名。

## 定位

IntelliJ IDEA 的 Spring Boot 体验好但重；VS Code 要装配一整套插件；vim 需要拼装。
Cortado 坚持单二进制承诺：一个可执行文件、一个终端、首帧 300ms 内启动。

## 功能矩阵

| 区域 | 能力 |
| --- | --- |
| 编辑器 | 多标签、撤销/重做、查找替换、多重选择；Java / YAML / Properties / XML 的 tree-sitter 高亮；装订线诊断；Search Everywhere 快速框（文件/符号/动作，Ctrl+E） |
| 代码智能 | JDT-LS（补全、定义、引用、诊断）+ Spring Boot 语言服务器，经 LSP stdio 桥接；仅当项目为 Java 时按需挂载（ADR-0005） |
| Spring Boot | 项目探测、`application.yml`/`properties` 导航、运行配置（存于配置 JSON）、带热重载的 runner |
| Git | 侧栏与状态栏的改动状态、go-git 提交/推送/拉取、暂存与历史视图；stash（Ctrl+Shift+S / 管理面板 Ctrl+Shift+D）、提交图（Ctrl+Shift+H）与 linked worktree（Ctrl+Shift+W，纯 go-git plumbing 实现） |
| 终端 | 项目根目录启动的集成终端 |
| 配置 | 主题、按动作的快捷键覆盖、最近项目，JSON 持久化 |
| 可扩展 | LSP 服务器为外部进程；编辑器纯逻辑收敛在 `internal/editor-core`，UI 收敛在 `ui.App` 之后，为未来的第二渲染绑定留口；MCP 工具注册表 `.gide/mcp.json`（只读，`gide mcp list\|validate`）；进程外插件运行时（P4-2，ADR-0011）：注册表 `.gide/extensions.json` 拉起 stdio JSON-RPC sidecar，向 Search Everywhere 贡献命令（`gide plugin list\|validate`）；Ed25519 签名自更新通道（`gide update [--check]`） |
| 前端形态 | 无头核心（`internal/core/**` + `internal/viewmodel`）+ 两个薄适配器（ADR-0012/0013）：TUI（`gide`，默认，全功能）与只读 Gio GUI 预览（`gide-gui`，嵌套模块，接真实会话——文件树/文档/视口/状态栏/git 标记；尚无编辑与 LSP 客户端） |

## 远端开发

`gide --remote PROJECT` 打开远端项目：本机 UI + `gide server PROJECT` 子进程，
文件树 / Git / 语言服务器（JDT-LS 跑在远端，本机零 Java）全部经协议 v0.1 代理
（[docs/spec/remote-protocol.md](docs/spec/remote-protocol.md)，ADR-0008）。
v0.1 中 build / run / 新项目仅在本地模式可用（远端模式给提示）；watch、
push/pull 等按 minor 版本后续演进。`gide server <root>` 也可独立运行调试协议。
连接信息记入配置（`remoteProjects`）：最近项目里重开远端项目自动重连；
服务器中途崩溃时给出提示，Ctrl+Shift+R 重新拉起（同一套适配器透明续用）。

## GUI 适配器（预览）

第二个前端建立在同一套无头核心上（ADR-0012/0013）：`gide-gui` 是 Gio 渲染器，
经 `internal/viewmodel` 读取 `internal/core/session`——画的是 TUI 看到的同一份
会话事实，自身不含业务逻辑。它是嵌套 Go 模块（`gui/`），默认 `make build` 不会
拉入 Gio，CI 也无需 GL 头文件。

当前是**只读预览**：文件树、打开的文档、视口滚动、状态栏（git 分支/ahead/behind/
变更数、共享 LSP 阶段标签）与树标记。编辑、保存与 LSP 客户端尚未接入。

```sh
cd gui && go build -o ../dist/gide-gui .   # Windows: gide-gui.exe
../dist/gide-gui [PROJECT]                 # 需 CGO：MinGW-w64 / X11+Wayland+EGL / Metal
```

## 环境要求

- **运行时**：支持 256 色的终端模拟器（tmux/screen 友好）。
- **仅语言服务器需要 JDK 21+**：JDT-LS 1.57.0 发行 Java 21 字节码。
  IDE 本身是纯 Go 二进制；只有探测到 Java/Spring 项目时才会拉起 Java 进程。

## 构建

```sh
git clone <repo> Cortado
cd Cortado
make build          # 当前平台二进制 → dist/<os>-<arch>/gide
make smoke          # 构建 + 自动化冒烟（首帧 < 300ms 等）
make release        # 六个目标 + SHA256SUMS（打包需要 runtime.zip）
```

交叉编译基于 CGO（tree-sitter parser 静态编入主二进制）；
各目标平台编译器变量见 `RELEASE_CHECKLIST.md`。

运行：

```sh
./dist/linux-amd64/gide .              # 打开当前目录
./dist/linux-amd64/gide -version
```

## 路线图

见 [`docs/EVOLUTION-PLAN-2026-12.md`](docs/EVOLUTION-PLAN-2026-12.md)。摘要：
先做性能预算与 AI 协作纪律（P0），再做 LSP 按需挂载与编辑器内核解耦（P1），
然后是 Search-everywhere 与更完整的 Git 体验（P2）。远端开发（P3）已交付：
协议 v0.1 + 客户端全链路 + 连接信息与断线重连（[ADR-0008](docs/DECISIONS/0008-remote-development-p3.md)）；
watch / push/pull 按信号触发 minor 演进（P4 之后）。
线协议 v0.1（docs/spec/remote-protocol.md）与 conformance 套件已落地，
客户端/服务端集成（P3-2）与连接信息/断线重连（P3-3）已交付；MCP 工具注册（P4-3，
`.gide/mcp.json` 只注册）与签名自更新（P4-1，`gide update`）已交付；
进程外扩展运行时（P4-2）继续暂缓。双前端改造（无头核心 + TUI/GUI 适配器，
ADR-0012/0013）已落地：GUI 适配器为只读预览（`gide-gui`）；编辑写回与 GUI
LSP 客户端属后续阶段。

## 文档

- [English README](README.md)
- [演进计划](docs/EVOLUTION-PLAN-2026-12.md)
- [贡献指南](docs/CONTRIBUTING.md)
- [AI 协作规则](AGENTS.md)
- [发布检查清单](RELEASE_CHECKLIST.md) —— 打包、内嵌 JDT-LS 来源

## 许可证

本项目采用 MIT 许可证，见 [LICENSE](LICENSE)。
随包第三方运行资源各自携带许可证：
[`internal/lsp/resources/jdtls/LICENSE`](internal/lsp/resources/jdtls/LICENSE)（EPL 2.0）
与 [`internal/lsp/resources/spring-boot/LICENSE`](internal/lsp/resources/spring-boot/LICENSE)（EPL 1.0）。