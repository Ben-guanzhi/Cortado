# Cortado（gide）项目结构深度分析

> 分析基线：分支 `feat/p1-on-demand-lsp-and-editor-core`，提交 `2796d67`（2026-12-20）
> 统计口径：`cmd/` 与 `internal/` 下的 `.go` 文件；行数为物理行，**不等于有效代码行或测试覆盖率**。
> 本文是结构说明，不替代 `docs/DECISIONS/` 中的架构决策记录。

---

## 1. 结论摘要

Cortado（内部模块名 `gide`）是一个**面向 Spring Boot 的 IDE**，形态为「无头核心 +
两个薄适配器」（ADR-0012/0013）：默认产物是终端 TUI 单二进制（界面基于
`tview/tcell`），另有一个只读的 Gio GUI 预览（`gide-gui`，嵌套模块）。编辑高亮基于
tree-sitter，Java 语言能力外置为 JDT-LS 进程，Git 操作通过 `go-git` 在进程内完成，
并额外提供远程开发、进程外插件、MCP 工具注册表和签名自更新。

关键数据：

| 指标 | 数值 |
|---|---:|
| Go 包数量 | 31（29 个 `internal` 包 + 2 个 `cmd` 包）；另有嵌套模块 `gide/gui`（不计入主模块 `go list`） |
| 源码文件 / 测试文件 | 104 / 83 |
| 源码行数 | 24,233 |
| 测试代码行数 | 15,584（测试/源码行数比 ≈ 0.64） |
| 现有 `gide.exe` | 约 28.3 MiB（29,681,672 B） |
| 构建产物目录 `dist/windows-amd64` | 约 68.2 MiB（含运行时资源，不等于二进制体积） |
| 性能预算 | `docs/perf-budgets.json`，冷启动/首帧/大文件/内存等，报告不阻塞 |

结构上的四个主动设计：

1. **无头核心 + 两个薄适配器**：会话/服务协调收敛在 `internal/core/**`（`Host` 门面），
   渲染契约是 `internal/viewmodel`（纯 DTO），TUI 与 GUI 都是只读投影（ADR-0012/0013）。
2. **视图与逻辑分离**：语法高亮等纯逻辑位于 `internal/editor-core`，不依赖
   `tview/tcell`；tview 耦合集中在 `internal/ui/editor/view.go`。
3. **外部进程边界**：LSP、插件 sidecar 都是独立进程，通过 stdio JSON-RPC 通信，
   主进程不内嵌语言服务或插件运行时。
4. **事件驱动的 UI 解耦**：后台服务（Git、构建、运行、LSP）通过 `internal/event`
   总线向 UI 推送状态，UI 不直接持有所有服务内部状态。

同时存在几处需要关注的结构性风险，集中在第 12 节：构建工具链版本不一致、
`ui.IDE` 职责偏重、`remoteserver` 缺少包内测试、远程协议 v0.1 能力有限、
资源分发与二进制预算的耦合。

---

## 2. 项目定位与能力边界

### 2.1 产品定位

- 轻量、键盘优先的 Spring Boot IDE；默认产物是终端 TUI 单二进制，另有只读 GUI 预览。
- 无头核心 + TUI/GUI 两个薄适配器（ADR-0012/0013）；不做 Web 端、索引数据库、调试器。
- Java 仅用于**语言服务器**（JDT-LS / Spring Boot LS），IDE 本体是纯 Go 二进制。
- 不在 `go.work` 中，不引用工作区其他产品代码，零跨仓依赖。

### 2.2 能力矩阵

| 能力 | 入口/实现 | 说明 |
|---|---|---|
| 代码编辑 | `internal/ui/editor` + `internal/editor-core` | 多行编辑、选择、查找、诊断标记、tree-sitter 高亮 |
| 语法高亮 | `internal/editor-core/highlight.go` | Java/Spring 配置等语言的 tree-sitter 解析，worker 异步计算 |
| Java LSP | `internal/lsp` | 按需启动 JDT-LS，诊断、补全、定义、工作区符号 |
| Spring Boot 支持 | `internal/lsp/spring.go`、`internal/spring` | Spring Boot 语言服务器、运行配置、主类发现、进程托管 |
| 构建 | `internal/build` | 探测 Maven/Gradle（含 wrapper），执行构建并输出到控制台 |
| 运行 | `internal/spring/runner.go`、`internal/ui/run.go` | 运行 Spring Boot 应用，状态与输出事件化 |
| Git | `internal/git` + `internal/ui/git.go` | 状态、暂存、提交、分支、stash、worktree、提交图 |
| 文件树/搜索 | `internal/ui/filetree`、`internal/ui/search.go` | 项目树、Search Everywhere、符号/文件/动作检索 |
| 终端 | `internal/ui/terminal.go`、`internal/ui/console` | UI 主循环、更新队列与命令输出面板 |
| 远程开发 | `internal/remote`、`internal/remoteproto`、`internal/remoteserver` | `gide --remote` 连接 `gide server`，文件/Git/LSP 远程化 |
| 插件 | `internal/pluginregistry`、`internal/pluginproto`、`internal/pluginruntime` | 进程外 sidecar，贡献命令到 Search Everywhere |
| MCP 注册表 | `internal/mcpconfig` | 只读加载 `.gide/mcp.json`，`gide mcp list|validate` |
| 自更新 | `internal/update` | Ed25519 签名清单 + SHA-256 + 原子替换 |
| 配置 | `internal/config` | `~/.gide/config.json` 与 `~/.gide/keymap.json`，JSON 持久化 |
| 项目脚手架 | `internal/ui/initializer.go`、`internal/ui/modal/initializer.go` | 新建 Spring Boot 项目骨架 |
| 主题 | `internal/ui/theme`、`internal/ui/modal/theme.go` | 内置主题与颜色覆盖 |
| GUI 适配器 | `gui/`（嵌套模块，`module gide/gui`） | 只读 Gio 预览：经 `viewmodel` 投影 `core/session.Host`，画文件树/文档/视口/状态栏/git 标记；无编辑与 LSP 客户端 |

---

## 3. 仓库顶层结构

```
Cortado/
├── cmd/
│   ├── gide/                  # 主程序：TUI、server、mcp、plugin、update 子命令
│   └── gide-release/          # 发布打包工具（六平台产物 + SHA256SUMS）
├── internal/                  # 全部实现代码（29 个包，见第 5 节）
├── gui/                       # GUI 适配器（嵌套模块 module gide/gui，只读 Gio 预览）
├── docs/
│   ├── DECISIONS/             # ADR-0001 ~ ADR-0018：定位、LSP、远程、插件、双前端、状态栏
│   ├── spec/                  # 远程协议、插件协议、MCP 配置三份规范
│   ├── EVOLUTION-PLAN-2026-12.md
│   ├── perf-budgets.json      # 性能预算（报告不阻塞）
│   └── PROJECT-STRUCTURE.md   # 本文
├── scripts/
│   ├── lint-boundary.sh       # 分层边界检查（editor-core 不得 import tview/tcell）
│   ├── smoke-terminal.ps1     # Windows 终端冒烟
│   └── perf/bench.sh          # 性能基准
├── .agents/skills/            # bench / pr / verify 三个协作 Skill
├── .github/
│   ├── workflows/ci.yml       # gofmt/vet/test -race/build/bench
│   └── pull_request_template.md
├── assets/runtime.zip         # 发布用运行时资源包
├── go.mod / go.sum
├── Makefile                   # build/test/check/smoke/release/bench
├── README.md / README.zh-CN.md
├── CHANGELOG.md
├── RELEASE_CHECKLIST.md
└── gide.exe                   # 本地已有构建产物
```

> `dist/`、`dist-bench/`、`dist-stage12/` 是构建/打包产物，不属于源码结构。

---

## 4. 源码目录树（按职责）

```
cmd/
├── gide/
│   ├── main.go                # 参数解析、子命令分派、TUI 依赖装配、信号处理
│   ├── remote.go              # gide server 模式、远程会话生命周期
│   ├── language_server.go     # JDT-LS/Spring LS 与 UI 的适配
│   ├── editor_wait.go         # 编辑器等待/阻塞模式（编辑器式调用）
│   ├── mcp.go                 # gide mcp list|validate
│   ├── plugin.go              # gide plugin list|validate
│   └── update.go              # gide update [--check]
└── gide-release/
    └── main.go                # 跨平台发布打包、校验和生成

internal/
├── app/                       # 通用 Service 生命周期（按注册顺序关闭）
├── build/                     # Maven/Gradle 探测、命令构造、执行
├── config/                    # Config 模型、JSON Store、迁移/修复、默认值
├── core/                      # 无头核心（ADR-0014）：TUI/GUI 共享的会话与服务协调
│   ├── project/               # 项目文件集探测（project.Files / Source）
│   └── session/               # 会话门面 Host：文件树、文档缓冲、Git/LSP 轮询、诊断缓存
├── editor-core/               # 纯编辑逻辑：tree-sitter 高亮、worker、语言映射
├── event/                     # 类型化事件总线（发布/订阅/关闭）
├── git/                       # go-git 封装：仓库、stash、worktree、提交图
├── keymap/                    # Action 枚举、默认键位、用户覆盖解析
├── lsp/                       # LSP 客户端、路由、JDT-LS 引导、运行时锁、Spring 支持
├── mcpconfig/                 # .gide/mcp.json 只读注册表
├── pluginproto/               # 插件 sidecar 协议类型
├── pluginregistry/            # .gide/extensions.json 加载与校验
├── pluginruntime/             # sidecar 启动、握手、命令执行、关闭
├── remote/                    # 远程客户端会话与本地接口适配器
├── remoteproto/               # 远程协议编解码、握手、路径沙箱
├── remoteserver/              # gide server：file/git/lsp 远程端点
├── runconfig/                 # 项目共享 .gide/run.json
├── spring/                    # Spring 项目发现、主类解析、Runner、配置存储
├── syntax/                    # token 词汇表 + 调色板 spec（无头，ADR-0012）
├── ui/                        # tview 组合层：IDE 外壳、面板、动作、模态
│   ├── editor/                # 编辑器组件（仅有 view.go 直接接触 tview）
│   ├── filetree/              # 文件树视图
│   ├── modal/                 # Git/运行/初始化/主题/插件/QuickPick 模态
│   ├── console/               # 输出面板
│   ├── statusbar/             # 状态栏
│   └── theme/                 # 主题 token 与颜色表
├── update/                    # 签名清单、下载、校验、原子替换
└── viewmodel/                 # 渲染中立契约（纯 DTO，stdlib-only，ADR-0012）
```

> `gui/` 是嵌套 Go 模块（`module gide/gui`，`replace gide => ../`），不在主模块
> `go list ./...` 里，故未列入上面的 `internal/` 树；它只 import `gide/internal/**`
> 的无头包（`core/session`、`viewmodel`、`editor-core`、`syntax`），不 import
> `internal/ui/**`、tview、tcell（边界 lint 规则 6/8）。

---

## 5. 包级职责与规模

| 包 | 源文件 | 源码行 | 测试行 | 核心职责 | 关键类型/入口 |
|---|---:|---:|---:|---|---|
| `internal/app` | 1 | 44 | 79 | 服务关闭编排 | `Service`、`Lifecycle`、`NamedService` |
| `internal/build` | 6 | 744 | 537 | 构建工具探测与执行 | `Tool`、`Builder`、`Detect` |
| `internal/config` | 1 | 401 | 241 | 配置模型与 JSON 存储 | `Config`、`Store`、`JSONStore` |
| `internal/core/project` | 1 | 99 | 102 | 项目文件集探测 | `Source`、`Files`、`NewLocalSource` |
| `internal/core/session` | 12 | 2,381 | 2,091 | 无头会话门面（ADR-0014/0015） | `Host`、`Buffer`、`Documents`、`Revisions`、`Cache`、`GitPoller`、`LSPPoller` |
| `internal/editor-core` | 3 | 674 | 278 | 高亮纯逻辑 | `Highlighter`、`HighlightWorker`、`MaxHighlightSize` |
| `internal/event` | 2 | 231 | 345 | 事件总线 | `Bus`、`EventType`、`Subscribe` |
| `internal/git` | 5 | 1,899 | 755 | Git 领域服务 | `Service`、`RepositoryStatus`、`StashInfo`、`WorktreeInfo` |
| `internal/keymap` | 1 | 237 | 138 | 动作与键位 | `Action`、`Binding`、`Resolve` |
| `internal/lsp` | 11 | 3,564 | 2,758 | LSP 客户端/路由/引导 | `Client`、`Router`、`Runtime`、`JDTLS` |
| `internal/mcpconfig` | 1 | 190 | 240 | MCP 配置加载 | `Server`、`Load` |
| `internal/pluginproto` | 1 | 145 | 70 | 插件协议 | `Contribution`、`ExecuteParams`、`ExecuteResult` |
| `internal/pluginregistry` | 1 | 158 | 119 | 插件注册表 | `Extension`、`Load` |
| `internal/pluginruntime` | 1 | 516 | 328 | sidecar 运行时 | `Runtime`、`sidecar` |
| `internal/remote` | 3 | 1,084 | 352 | 远程客户端 | `Session`、`Client`、`Option` |
| `internal/remoteproto` | 4 | 457 | 409 | 远程协议 | `Message`、`HandshakeParams`、`Server`、`ResolvePath` |
| `internal/remoteserver` | 1 | 902 | 34 | 远程服务端 | `Server` |
| `internal/runconfig` | 1 | 67 | 73 | `.gide/run.json` | `File`、`Load`、`Write` |
| `internal/spring` | 4 | 1,165 | 861 | Spring 发现/运行 | `Runner`、`RunConfig`、`Discover` |
| `internal/syntax` | 2 | 233 | 130 | token 词汇表 + 调色板 spec | `Token`、`Palette`、`Resolve`、`RGBOf` |
| `internal/ui` | 14 | 4,010 | 2,649 | TUI 组合与动作 | `IDE`、`App`、`KeyRouter`、`LanguageServer` |
| `internal/ui/console` | 1 | 130 | 70 | 输出面板 | `View` |
| `internal/ui/editor` | 3 | 840 | 349 | 编辑器组件 | `Component`、`Editor`、`View` |
| `internal/ui/filetree` | 2 | 120 | 67 | 文件树 | `View` |
| `internal/ui/modal` | 8 | 1,702 | 573 | 模态框集合 | `Presenter`、`QuickPickEntry`、`InitializerCallbacks`、`RunConfigListCallbacks` |
| `internal/ui/statusbar` | 2 | 138 | 100 | 状态栏 | `View`、`Status` |
| `internal/ui/theme` | 1 | 113 | 46 | 主题 token | `Theme`、`Token` |
| `internal/update` | 1 | 366 | 357 | 签名自更新 | `Manifest`、`Release`、`Check`、`Apply` |
| `internal/viewmodel` | 2 | 622 | 566 | 渲染中立契约（纯 DTO） | `Frame`、`Status`、`Document`、`Theme`、`Layout` |
| `cmd/gide` | 7 | 843 | 769 | 进程入口/装配 | `run`、`runServer`、`remoteSession` |
| `cmd/gide-release` | 1 | 158 | 98 | 发布打包 | `main` |

**规模热点**（按源码行）：

1. `internal/ui`（4,010）
2. `internal/lsp`（3,564）
3. `internal/core/session`（2,381）
4. `internal/git`（1,899）
5. `internal/ui/modal`（1,702）
6. `internal/spring`（1,165）
7. `internal/remote`（1,084）
8. `internal/remoteserver`（902）

`remoteserver` 的包内测试仍很薄（34 行）；其行为主要依赖
`internal/remote/integration_test.go` 的端到端覆盖。

---

## 6. 架构分层与依赖规则

### 6.1 分层视图

```mermaid
flowchart TD
    A[cmd/gide<br/>入口/子命令/装配] --> B[internal/ui<br/>tview 组合层]
    A --> C[internal/app<br/>生命周期]
    A --> D[internal/remoteserver<br/>gide server]
    A --> E[internal/update]
    A --> F[internal/mcpconfig]
    A --> G[internal/pluginruntime]

    B --> S0[internal/core/session<br/>无头会话 Host]
    S0 --> S1[internal/core/project]
    S0 --> S2[internal/viewmodel]
    B --> S2

    B --> H[internal/editor-core]
    B --> I[internal/event]
    B --> J[internal/lsp]
    B --> K[internal/git]
    B --> L[internal/spring]
    B --> M[internal/build]
    B --> N[internal/config]
    B --> O[internal/runconfig]
    B --> P[internal/keymap]

    B --> Q[internal/ui/editor]
    B --> R[internal/ui/modal]
    B --> S[internal/ui/filetree]
    B --> T[internal/ui/console]
    B --> U[internal/ui/statusbar]
    B --> V[internal/ui/theme]

    H --> SY[internal/syntax]
    V --> SY
    J --> I
    D --> K
    D --> J
    D --> I
    A --> W[internal/remote]
    W --> X[internal/remoteproto]
    D --> X

    G --> Y[internal/pluginregistry]
    G --> Z[internal/pluginproto]

    GUI[gui/<br/>Gio 只读适配器<br/>嵌套模块 gide/gui] --> S0
    GUI --> S2
    GUI --> H
    GUI --> SY
```

> `gui/` 是嵌套模块，不在主模块 `go list` 里；它只 import 无头包
> （`core/session`、`viewmodel`、`editor-core`、`syntax`），不 import
> `internal/ui/**`、tview、tcell（边界 lint 规则 6/8）。

### 6.2 硬性依赖规则

| 规则 | 实现/验证 |
|---|---|
| `internal/ui/**` 只做渲染映射，不承载高亮算法 | 高亮逻辑在 `editor-core` |
| 纯逻辑不得 import `tview/tcell` | `scripts/lint-boundary.sh` + `make check` + CI |
| tview 耦合只允许出现在 `internal/ui/editor/view.go` | 组件层通过 `Primitive` 别名隔离 |
| LSP 只作为外部进程，不内嵌实现 | `internal/lsp/client.go` 启动子进程 |
| 跨包只走导出接口 | `ui.RemoteSession`、`spring.Runner`、`build.Builder` 等接口注入 |
| `internal/core/**`、`syntax`、`viewmodel` 不得 import `internal/ui/**` | 边界 lint 规则 1/3/5/7/9（`scripts/lint-boundary.sh`） |
| `gui/` 不得 import `internal/ui/**`、tview、tcell，也不得持有服务/IO | 边界 lint 规则 6/8 |
| 会话门面必须叫 `Host`（不得 `Core`/`Session`/`Workspace`） | 边界 lint 规则 10 |

> 历史例外（`editor-core` → `ui/theme` 的 Token 词汇表反向依赖）已随 ADR-0012
> 消除：词汇表上移为独立的 `internal/syntax`，`editor-core` 与 `ui/theme` 都依赖它。

### 6.3 依赖注入方式

`ui.New(application, options...)` 通过函数式 Option 注入外部能力，避免 UI 直接
构造服务；已确认的 Option 包括：

- `WithLanguageServer`
- `WithBuilder`
- `WithRunner` / `WithRunConfigStore`
- `WithGitService`
- `WithSettings`
- `WithInitialFile`
- `WithRemoteSession`
- `WithPluginCommands`
- `WithEventBus`

这使 `internal/ui` 可以在测试中替换服务实现，也让远程模式能够注入本地/远程适配器。

---

## 7. 启动、运行与关闭生命周期

### 7.1 进程入口

`cmd/gide/main.go` 的 `run()` 先做子命令分派，再进入 TUI：

```mermaid
sequenceDiagram
    participant U as 用户
    participant M as cmd/gide.main
    participant C as internal/config
    participant B as internal/event.Bus
    participant S as 服务(lsp/git/spring/build/plugin)
    participant UI as internal/ui.IDE
    participant L as app.Lifecycle

    U->>M: gide [path] [flags]
    M->>M: parseArgs / 子命令识别
    alt server / mcp / plugin / update
        M->>M: 执行对应子命令并退出
    else TUI
        M->>C: 加载 config.json + keymap.json
        M->>B: 创建事件总线
        M->>S: 构造语言服务器、Git、构建、Spring、插件
        M->>L: 注册可关闭服务
        M->>UI: ui.New(app, options...)
        M->>UI: Run(ctx)
        UI->>UI: 启动终端、布局、键位路由
        UI->>S: 惰性激活 LSP / 轮询 Git / 运行任务
        U->>UI: 按键/动作
        UI-->>U: 渲染与状态更新
        U->>M: Ctrl-C / 退出
        M->>L: Close(ctx) 逆序关闭
    end
```

### 7.2 关闭顺序

`internal/app.Lifecycle` 只做一件事：按注册顺序收集服务，在 `Close(ctx)` 时
**逐项关闭并合并错误**（`errors.Join`）。UI 自身的 `Run` 通过 `terminal.Run(ctx)`
阻塞，退出时由 `cmd/gide` 统一触发生命周期关闭：

- 取消 UI 上下文；
- 关闭事件总线；
- 关闭 LSP 客户端/子进程；
- 关闭插件 sidecar；
- 关闭终端与 tview 应用。

goroutine 纪律要求所有后台循环都监听 `ctx.Done()`，测试覆盖 `Close(ctx)` 路径。

---

## 8. 核心子系统详解

### 8.1 编辑器与高亮（`internal/editor-core` + `internal/ui/editor`）

**分层**：

- `editor-core`：纯逻辑，负责 tree-sitter 解析、语言映射、增量编辑、worker 调度。
- `ui/editor`：组件协调层，负责光标、选择、滚动、诊断渲染、与 tview 的适配。
- `ui/editor/view.go`：唯一允许直接使用 tview 的文件，暴露 `Primitive` 别名。

**关键机制**：

1. `MaxHighlightSize`（1 MiB）限制单文件高亮规模，超过阈值走纯文本/降级路径，
   避免大文件阻塞 UI。
2. `HighlightWorker` 使用请求合并：UI 只关心最新版本，旧请求可被丢弃；
   返回 `(result, version, error)`，组件按版本丢弃过期结果。
3. 增量解析优先：若源码编辑可映射为 tree-sitter `InputEdit`，在旧树上 `Edit`
   后重新 `Parse`；否则回退全量解析。
4. worker 通过 `Close(ctx)` 等待退出，避免关闭时仍有 goroutine 写入已释放视图。

**数据流**：

```mermaid
sequenceDiagram
    participant E as ui/editor.Component
    participant W as editor-core.HighlightWorker
    participant T as tree-sitter
    E->>W: Highlight(source, version)
    W->>T: Parse / incremental Edit
    T-->>W: HighlightResult
    W-->>E: result + version
    E->>E: 若 version 过期则丢弃
    E->>E: 映射为 tview 颜色并渲染
```

### 8.2 LSP（`internal/lsp`）

**组成**：

| 文件 | 职责 |
|---|---|
| `client.go` | JSON-RPC 客户端、进程启动、初始化、文档同步、补全/定义/符号、诊断缓存、原始请求转发 |
| `router.go` | 按扩展名路由到不同语言服务器；重复扩展名拒绝 |
| `java.go` | Java 项目探测、JDT-LS 命令构造 |
| `jdtls.go` | JDT-LS 运行时准备、配置目录、启动参数 |
| `spring.go` | Spring Boot 语言服务器支持、类路径/符号辅助 |
| `runtime.go` | 运行时目录、跨进程锁（Unix/Windows 分开实现） |
| `diagnostics.go` | 诊断聚合与版本管理 |
| `project.go` | 项目根/构建文件探测 |

**激活策略**：

- LSP 是**按需激活**的：首次打开 Java 文件或首次使用语言能力时才启动，
  避免非 Java 项目付出进程与内存成本。
- `ActivationState` 覆盖 `checking-java → starting → importing →
  activating-spring → ready / failed / not-checked`，UI 状态栏与诊断面板据此展示。
- `Client` 接口同时提供高层方法（`Completion`、`Definition`、
  `WorkspaceSymbols`）和 `Request` 原始转发，后者服务于远程协议的
  `remote.lsp.request`。
- 诊断通过 `PublishDiagnostics` 推送并缓存，UI 以 200ms 轮询合并到编辑器标记。

**外部进程边界**：LSP 客户端只负责协议与进程生命周期，不实现语言语义；
JDT-LS 的 Java 21 要求由发布文档说明，IDE 本体不需要 JDK。

### 8.3 事件总线与键位路由（`internal/event` + `internal/keymap`）

**事件类型**（`internal/event/bus.go`）：

```
ProjectOpened, FileSaved, GitStatusChanged, GitOperationProgress,
DiagnosticsUpdated, BuildOutput, BuildStateChanged, LSPStateChanged,
RunStateChanged, RunOutput, ThemeChanged, ActionRequested
```

**总线语义**：

- 类型化 `EventType` + `Payload any`；
- `Subscribe` 返回带缓冲的通道，慢订阅者不会阻塞发布者；
- `Publish` 在总线关闭后返回 `ErrClosed`；
- `Close` 等待活跃发布者退出后关闭所有订阅通道，避免 send-on-closed-channel。

**键位层**：

- `keymap.Action` 是可序列化的动作枚举；
- `DefaultBindings()` 提供默认键位，`Resolve()` 合并用户覆盖；
- UI 的 `KeyRouter` 将 tcell 事件翻译为动作，再交给 `IDE.handleAction`；
- 未识别的动作不执行，避免用户配置写错导致误操作。

### 8.4 Git（`internal/git` + `internal/ui/git.go`）

**领域服务**：

- `Service` 接口聚合仓库操作：状态、暂存、提交、分支、日志、stash、worktree；
- `Repository` 基于 `go-git`，不调用系统 `git` 命令，避免外部依赖与 shell 注入；
- `Stash`、`Worktree` 单独封装，便于测试与远程适配；
- `CommitGraph` 提供提交图数据，供 UI 渲染历史。

**UI 侧**：

- Git 面板通过事件总线接收 `GitStatusChanged` / `GitOperationProgress`；
- 操作在后台 goroutine 执行，结果回到 UI 线程；
- 远程模式下由 `remote.NewGitService` 适配到 `remote.git.*` 协议方法，
  UI 不需要感知本地/远程差异。

### 8.5 构建（`internal/build`）

- `Detect(path)` 探测 Maven/Gradle 及 wrapper（`mvnw` / `gradlew`）；
- `Builder` 构造命令并执行，输出通过 `BuildOutput` 事件进入控制台；
- 平台差异（Windows 的 `.cmd`/`.bat`）封装在包内；
- 构建失败只影响状态与输出，不 panic，不阻塞 UI 主循环。

### 8.6 Spring Boot 运行（`internal/spring` + `internal/runconfig`）

**发现**：

- `Discover` 扫描项目，识别 Spring Boot 主类、构建文件和运行配置；
- 主类解析基于源码/类名约定，结果用于运行配置与 Spring LS。

**配置**：

- 全局配置：`~/.gide/config.json` 中的运行配置；
- 项目共享配置：`.gide/run.json`（`internal/runconfig`），随仓库提交、团队共享；
- `spring.ConfigStore` 负责读写与迁移。

**运行**：

- `spring.Runner` 启动子进程，状态机 `RunState`；
- stdout/stderr 通过 `RunOutput` 事件流入控制台；
- 停止/重启通过 context 取消与进程组处理，覆盖 Windows/Unix 差异。

### 8.7 UI 组合层（`internal/ui`）

`IDE` 是组合根，负责：

- 布局：文件树、编辑器、控制台、状态栏；
- 焦点与键位路由；
- 动作分发：保存、关闭、跳转定义、构建、运行、Git、搜索、主题、设置；
- 模态框：`internal/ui/modal` 提供 Git、运行配置、初始化、主题、插件、QuickPick；
- 后台任务：Git 轮询、LSP 状态轮询、构建/运行事件消费；
- 首次运行设置：`firstRunComplete` 为 false 时弹出 Setup。

**线程模型**：

- tview 只在 UI goroutine 修改；
- 后台 goroutine 通过 `terminal.queueUpdate(ctx, func(){...})` 投递更新；
- `queueUpdate` 检查 `running/closing` 状态并登记 `WaitGroup`，关闭时等待在途更新；
- 所有后台循环必须响应 `ctx.Done()`。

**Search Everywhere**：

- 统一入口聚合文件、符号、动作、插件命令；
- 插件命令作为独立分类注入，未安装插件时分类为空；
- 动作项附带键位提示（`actionBindingHint`），便于发现快捷键。

### 8.8 终端与输出（`internal/ui/terminal.go` + `console`）

- `terminal` 包装 `tview.Application`，提供 `Run`、`queueUpdate`、关闭保护；
- `console` 是只读输出视图，接收构建/运行/LSP 日志，内部维护固定容量行缓冲；
- 大输出采用追加后按 `capacity` 裁剪的策略，避免无限增长（性能预算含大文件场景）。

### 8.9 远程开发（`internal/remote` + `remoteproto` + `remoteserver`）

**拓扑**：

```mermaid
flowchart LR
    TUI[本机 gide TUI<br/>internal/remote.Session] <-- stdio JSON-RPC --> SRV[远端 gide server<br/>internal/remoteserver.Server]
    SRV --> FS[远端文件系统]
    SRV --> GIT[远端 Git 仓库]
    SRV --> LSP[远端 JDT-LS / Spring LS]
```

**协议**：`docs/spec/remote-protocol.md` v0.1，newline-delimited JSON-RPC 2.0，
`remote.` 命名空间。方法面：

- `remote.file.read/write/list/stat`
- `remote.git.status/stage/commit/branches/checkout/log/stashes/stash/stashApply/
  stashPop/stashDrop/worktrees/addWorktree/removeWorktree`
- `remote.lsp.activate/request/open/change/close`
- 通知：`remote.client.ping`、`remote.server.pong`、`remote.git.progress`、
  `remote.lsp.diagnostics`、`remote.server.exit`

**关键约束**：

- 首条消息必须是 `remote.handshake`；版本不匹配直接失败；
- 路径必须落在服务端根目录内（`remoteproto.ResolvePath` 做清理与前缀校验）；
- Git 只暴露高层意图，禁止转发任意 shell；
- v0.1 不支持远程 push/pull，也不支持 stash 指定 paths。

**客户端**：

- `remote.Session` 管理子进程、连接、重连与断开通知；
- `remote.Client` 实现请求/通知与握手；
- `remote.adapters.go` 把远程能力适配成 `ui` 需要的接口（文件、Git、LSP），
  使 UI 在本地/远程模式下使用同一套组件。

### 8.10 插件 sidecar（`pluginregistry` / `pluginproto` / `pluginruntime`）

**模型**：进程外扩展，不是 Go 插件，也不是动态库。

1. `.gide/extensions.json` 声明扩展（`pluginregistry` 加载并校验大小/字段）；
2. 主进程按需 spawn sidecar，通过 stdio JSON-RPC 握手（`pluginproto`）；
3. sidecar 返回贡献（命令、标题、分类），合并进 Search Everywhere；
4. 执行命令时转发参数与环境，输出回传 UI；
5. 退出时先优雅关闭，超时后终止，避免僵尸进程。

**安全边界**：

- 注册表文件大小上限，避免恶意/误操作的大文件耗尽内存；
- 协议版本不匹配的贡献直接拒绝，不解释；
- sidecar 是独立进程，崩溃不影响主进程；
- 插件只贡献命令，不直接操作用户文件（由命令实现自行负责）。

### 8.11 MCP 配置（`internal/mcpconfig`）

- 只读加载 `.gide/mcp.json`（项目级）与用户级配置；
- 当前仅支持 stdio 传输的外部 MCP server 描述；
- `gide mcp list` 列出，`gide mcp validate` 校验；
- 该包不启动 MCP server，只做注册表与校验，避免把外部工具生命周期混入 IDE。

### 8.12 配置与磁盘契约（`internal/config`）

**用户级**：

```
~/.gide/config.json     # Config
~/.gide/keymap.json     # map[action]binding
```

`Config` 主要字段：

| 字段 | 用途 |
|---|---|
| `theme` / `themeColors` | 主题与颜色覆盖 |
| `recentProjects` | 最近项目 |
| `remoteProjects` | 远程项目连接信息（旧配置缺省为空，无需迁移） |
| `keymap` | 键位覆盖 |
| `runConfigs` | 运行配置 |
| `modules` | `terminal` / `git` / `jdtls` 模块开关，缺省开启（fail-open） |
| `firstRunComplete` | 首次运行设置标记 |
| 语言/编辑器相关字段 | 语言、编辑器行为 |

**项目级**：

```
<project>/.gide/run.json          # 团队共享运行配置
<project>/.gide/extensions.json   # 插件注册表
<project>/.gide/mcp.json          # MCP 工具注册表
```

**迁移策略**：新增字段使用 `omitempty` 或零值兼容；`remoteProjects` 是典型例子，
旧配置加载为空即可，不需要版本升级脚本。配置损坏时 `Store.Load` 返回错误，
`cmd/gide` 回退默认配置并提示，不阻断启动。

### 8.13 自更新（`internal/update`）

- 拉取签名的 release manifest；
- 使用 Ed25519 公钥验签；
- 下载二进制并校验 SHA-256；
- 原子替换当前可执行文件（平台相关处理）；
- `gide update --check` 只检查不安装；
- 默认更新地址/公钥是占位配置，未配置时更新功能不可用（这是有意的安全默认值）。

---

## 9. 关键端到端数据流

### 9.1 打开文件 → 高亮 → 诊断

```mermaid
sequenceDiagram
    participant U as 用户
    participant IDE as ui.IDE
    participant ED as ui/editor.Component
    participant HC as editor-core.Worker
    participant LSP as lsp.Client
    participant BUS as event.Bus

    U->>IDE: 打开文件 / 输入
    IDE->>ED: Open(path) / ApplyEdit
    ED->>HC: Highlight(source, version)
    HC-->>ED: HighlightResult(version)
    ED->>ED: 渲染 token 颜色
    ED->>LSP: DidOpen / DidChange(version)
    LSP-->>BUS: DiagnosticsUpdated
    BUS-->>IDE: 诊断事件
    IDE->>ED: SetDiagnostics(...)
    ED->>ED: gutter/下划线标记
```

### 9.2 构建/运行

```mermaid
sequenceDiagram
    participant U as 用户
    participant IDE as ui.IDE
    participant B as build.Builder
    participant R as spring.Runner
    participant BUS as event.Bus
    participant C as console.View

    U->>IDE: Build / Run 动作
    IDE->>B: Build(ctx, root)
    B-->>BUS: BuildOutput / BuildStateChanged
    BUS-->>C: 追加输出
    U->>IDE: Run 配置
    IDE->>R: Start(ctx, config)
    R-->>BUS: RunStateChanged / RunOutput
    BUS-->>C: 输出与状态
    U->>IDE: Stop
    IDE->>R: Stop(ctx)
```

### 9.3 远程会话

```mermaid
sequenceDiagram
    participant TUI as 本机 TUI
    participant S as remote.Session
    participant P as gide server 进程
    participant H as remoteserver.Handlers

    TUI->>S: 打开远程项目
    S->>P: spawn + remote.handshake
    P-->>S: handshake ack
    S->>P: remote.file.list / read
    P->>H: 路径校验 + 读取
    H-->>S: 内容
    S->>P: remote.git.status
    H-->>S: 状态
    S->>P: remote.lsp.activate
    H-->>S: state
    P-->>S: remote.lsp.diagnostics (通知)
    S-->>TUI: 适配为 UI 事件
```

---

## 10. 测试、构建与质量门禁

### 10.1 本地命令

```bash
make build      # 构建 host 平台二进制到 dist/<os>-<arch>/gide
make test       # go test ./...
make vet        # go vet ./...
make check      # toolchain + lint + test + vet + build（PR 门槛）
make check-gui  # gui/ 的 lint + vet + test + build（不并入 check：GUI 需 CGO/GL）
make smoke      # 构建 + 自动化冒烟（首帧 < 300ms 等）
make bench      # 性能基准（报告不阻塞）
make release    # 六平台产物 + SHA256SUMS（需要 runtime.zip）
```

### 10.2 CI（`.github/workflows/ci.yml`）

- `gofmt` 检查；
- `go vet`；
- `go test -race`；
- `go build`；
- `make bench`：`continue-on-error: true`，只报告不阻塞。

### 10.3 边界检查

`scripts/lint-boundary.sh` 由 `make check` 与 CI 执行，核心规则：

- `internal/editor-core` 不得 import `tview` / `tcell`；
- tview 耦合只允许在 `internal/ui/editor/view.go`；
- `internal/core/**`、`syntax`、`viewmodel` 不得 import `internal/ui/**`；
- `gui/` 不得 import `internal/ui/**`、tview、tcell，也不得持有服务/IO；
- 新代码必须自查，PR 模板要求勾选。

### 10.4 测试分布

- 测试代码约 15.6k 行，覆盖 LSP（2,758）、UI（2,649）、core/session（2,091）、
  viewmodel（566）、Spring（861）、Git（755）、cmd/gide（769）等；
- `remoteserver` 包内测试仍薄（34 行），主要依赖 `remote/integration_test.go` 端到端覆盖；
- `ui` 中部分文件（如 `run.go`、`git.go`）以行为测试/集成测试为主，
  单文件覆盖不均衡；
- 测试重点包括：配置迁移、关闭路径、LSP 路由、插件协议、远程编解码、双适配器一致性 golden。

### 10.5 PR 证据要求

按 `.agents/skills/pr/SKILL.md` 与 PR 模板：

- 功能点清单（细小改动也要列）；
- 验证命令与输出；
- 按改动类型的证据表；
- UI/编辑器/LSP 改动必须附 `.agents/skills/bench` 的前后对比；
- 新引入的超预算必须逐项解释，禁止上调预算、删除场景或缩小规模。

---

## 11. 资源、发布与二进制

- `assets/runtime.zip` 提供 JDT-LS / Spring Boot LS 运行时资源；
- `cmd/gide-release` 生成六平台产物与 `SHA256SUMS`；
- 二进制体积预算 50 MiB（52,428,800 B）；当前 `gide.exe` 约 28.3 MiB；
- `dist/windows-amd64` 约 68 MiB 是**打包目录**（含运行时资源），不能直接与
  二进制预算比较；
- GUI 适配器（`gide-gui`）是独立嵌套模块、独立构建（`make check-gui`），不并入
  默认 `make build` 的六平台产物与体积门禁（ADR-0012 §3、ADR-0013 §2）；
- 第三方运行时资源保留各自许可证（JDT-LS EPL 2.0、Spring Boot LS EPL 1.0）。

---

## 12. 风险、技术债与不一致（基于代码/配置的观察）

### 12.1 构建工具链版本一致性（已解决，保留记录）

- `go.mod`：`go 1.26.0`，`toolchain go1.27.4`；
- 曾把 `GOTOOLCHAIN` 钉在 `go1.22.12`，导致本地 `make check` 对每个包报
  `requires go >= 1.26.0`，而 CI（setup-go 读 go.mod）一直绿，根因难定位。

**处置**：`go.mod` 的 `go`/`toolchain` 指令是唯一真源；Makefile 不再固定
`GOTOOLCHAIN`，`scripts/check-toolchain.sh`（`make check` 的 `toolchain` 步骤）
在版本低于 go.mod 要求时给出一条明确的修复提示。

### 12.2 `ui.IDE` 职责偏重（中优先级）

- `internal/ui/app.go` 约 700 行，集中了布局、动作分发、生命周期、远程状态、
  设置、首次运行、初始文件等职责；
- `internal/ui/modal` 约 1.7k 行，模态框种类多，存在继续膨胀的风险。

**影响**：新增动作/面板时容易修改组合根，测试隔离成本上升。

**建议**：按动作域拆分（文件、Git、构建/运行、LSP、远程），把 `IDE` 收缩为
组合与转发；为高频动作建立表驱动测试。

### 12.3 `remoteserver` 包内测试偏薄（中优先级）

- 902 行、包内测试仅 34 行；
- 远程协议的错误码、握手顺序、路径沙箱主要依赖集成测试。

**影响**：协议边界条件（越界路径、非法 JSON、版本不匹配、关闭顺序）回归成本高。

**建议**：为 `remoteserver` 增加表驱动单测，覆盖 `ResolvePath`、握手、错误码、
`remote.shutdown` 的 1004 行为。

### 12.4 远程协议 v0.1 能力有限（已知边界）

- 不支持远程 push/pull；
- stash 不支持指定 paths；
- Git 只暴露高层意图，不能执行任意命令；
- 远程 LSP 是透明转发，服务端持有连接。

**影响**：远程模式不能完全替代本地开发；需要在 UI 上明确禁用/提示不支持的操作。

### 12.5 核心包依赖 UI 主题包（已解决，保留记录）

- 曾有 `internal/editor-core` → `internal/ui/theme` 的反向依赖（仅用 Token 词汇表）。

**处置**：随 ADR-0012 把词汇表上移为独立的 `internal/syntax`（含调色板 spec），
`editor-core` 与 `ui/theme` 都依赖它；边界 lint 规则 1/3 强制 `syntax` 无头。

### 12.6 资源分发与构建耦合（中优先级）

- `assets/runtime.zip` 是发布必需资源，缺失时 `make release` 无法完整打包；
- 二进制预算与运行时资源体积需要分开核算，避免“二进制没超、分发包超大”的误判。

### 12.7 事件总线背压与关闭语义（需持续关注）

- 订阅通道有缓冲，慢订阅者不会阻塞发布者，但会丢事件或积压；
- `Close` 等待活跃发布者，若某个发布者永久阻塞，关闭会卡住；
- 新增事件类型时需确认 UI 消费端与关闭路径都已覆盖。

---

## 13. 修改指南：从哪里下手

| 需求 | 修改位置 | 需要同步 |
|---|---|---|
| 新增一个键位动作 | `internal/keymap/keymap.go` + `internal/ui/keyrouter.go` + `IDE.handleAction` | 默认键位测试、PR 证据 |
| 新增一个面板/模态 | `internal/ui/modal/*` + `IDE` 布局 | 主题、焦点、关闭路径 |
| 新增语言支持 | `internal/lsp/java.go` / `router.go` / `editor-core` 语言映射 | LSP 测试、激活状态、发布资源 |
| 新增 Git 操作 | `internal/git/service.go` + `ui/git.go` | 远程适配器、协议方法、错误码 |
| 新增构建工具 | `internal/build` 的 `Tool`/`Builder` | 平台命令、输出解析、测试 |
| 新增远程方法 | `docs/spec/remote-protocol.md` + `remoteproto` + `remoteserver` + `remote` | 版本号、错误码、集成测试 |
| 新增插件能力 | `pluginproto` + `pluginruntime` + `pluginregistry` | 协议版本、贡献校验、示例 |
| 新增 MCP 字段 | `internal/mcpconfig` + 规范文档 | `gide mcp validate`、大小限制 |
| 新增配置字段 | `internal/config/config.go` + 迁移说明 | 默认值、旧配置兼容、测试 |
| 修改高亮算法 | `internal/editor-core` | 不得 import tview/tcell；bench 对比 |

---

## 14. 附录

### 14.1 子命令

```text
gide [path]                 # 打开本地项目
gide --wait FILE            # 打开 FILE，保存后退出（Git 编辑器模式）
gide -version               # 版本
gide server ROOT            # 启动远程开发服务端（stdio）
gide --remote PROJECT       # 连接远程项目（协议 v0.1）
gide mcp list|validate [project]      # MCP 注册表
gide plugin list|validate [project]   # 插件注册表
gide update [--check]       # 签名自更新
```

### 14.2 关键环境变量

| 变量 | 用途 |
|---|---|
| `GIDE_RUNTIME_DIR` | 覆盖语言服务器运行时目录 |
| `GOTOOLCHAIN` | Go 工具链选择（唯一真源是 go.mod 的 `go`/`toolchain` 指令；不要固定旧版本，见风险 12.1） |

### 14.3 关键 ADR

| ADR | 主题 |
|---|---|
| ADR-0001 | 终端 TUI 单二进制定位（superseded by ADR-0012） |
| ADR-0002 | Spring Boot 范围 |
| ADR-0003 | LSP 外部进程 |
| ADR-0004 | 2026-12 演进计划 |
| ADR-0005 | 按需语言服务器 |
| ADR-0006 | editor-core 包边界 |
| ADR-0007 | stash 的 go-git plumbing 实现 |
| ADR-0008 | 远程开发 P3 |
| ADR-0009 | MCP 配置注册表 |
| ADR-0010 | 签名自更新 |
| ADR-0011 | 进程外插件运行时（P4-2） |
| ADR-0012 | 双前端定位（无头核心 + TUI/GUI 薄适配器） |
| ADR-0013 | GUI 工具包选型（Gio v0.10.3） |
| ADR-0014 | 服务协调下沉 `internal/core/**` |
| ADR-0015 | GUI 接入真会话 |
| ADR-0016 | LSP 诊断所有权下沉核心 |
| ADR-0017 | 状态双轨收敛 |
| ADR-0018 | 状态栏结构统一（G8c，implemented） |

### 14.4 规范文档

- `docs/spec/remote-protocol.md`：远程开发协议 v0.1；
- `docs/spec/plugin-protocol.md`：插件 sidecar 协议 v1；
- `docs/spec/mcp-config.md`：`.gide/mcp.json` 约定。

---

## 15. 一句话总结

Cortado 的结构是“**无头核心 + 两个薄适配器 + 可注入服务 + 事件总线 + 外部进程边界**”：
`internal/core/**`（`Host` 门面）持有会话与服务协调，`internal/viewmodel` 是渲染中立
契约，TUI（`internal/ui`）与 GUI（`gui/`，只读预览）都是只读投影；`editor-core` 保持
纯逻辑，LSP/插件以独立进程隔离，Git/构建/Spring 作为领域服务被注入。
当前主要的结构性工作不是增加新层，而是**收敛 `ui.IDE` 的职责、补齐 `remoteserver` 的
边界测试、把 GUI 从只读预览推进到编辑写回**，并继续用 ADR 与性能预算守住定位。
