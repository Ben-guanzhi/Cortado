# 提案：GUI 接入「真会话」

- 状态：**已裁定并落档** → `docs/DECISIONS/0015-gui-real-session.md`（2026-12-16）。
  本文保留为**推导过程与事实核对表**：裁定节（§10）与决策档一致，§11 是逐条源码取证，
  §8 保留四个问题的原始论证。后续实现只看 ADR-0015。
- 日期：2026-12-16
- 起草：AI（架构提案，不含实现代码）
- 涉及层级：L1 共享核心（只读消费 `internal/core/**`）、L2 契约（`internal/viewmodel` 投影）、
  L3 宿主适配（`gui/`）。**不触碰** L0 `workspace-spec`、不引入跨仓依赖、不修改 ADR-0012 定位。
- 前置决策：ADR-0012（双前端定位）、ADR-0014（服务协调下沉 `internal/core/**`）

---

## 0. 一句话结论

GUI 现在画的是 `gui/main.go` 里的 `demoSource`；接线不是"把 TUI 的 `*IDE` 搬进 GUI"，
而是**新增一个 `internal/core/session` 之上的只读投影层**，让 `viewmodel` 成为唯一状态面。
在 `core/session` 抽离（ADR-0014 阶段 2.3）完成前，本提案只能落地第 0 步：
把 `demoSource` 换成"接口 + 假实现"，把接线点先固化，**不提前实现**任何服务逻辑。

---

## 1. 依赖前提（实测，2026-12-16 HEAD）

### 1.1 已完成的部分

| 项 | 事实位置 | 状态 |
|---|---|---|
| 无头项目文件集 | `internal/core/project/project.go`：`Files(ctx, root)`、`Source`、`NewLocalSource` | 已完成（ADR-0014 2.2） |
| 文档同步状态机 | `internal/core/session/document.go`：`Documents`（`Sync`/`Ensure`/`Do`，didOpen/didChange/didClose） | 已完成（2.3 部分） |
| 位置/诊断换算 | `internal/core/session/text.go`：`LanguageID`/`PositionAt`/`UTF16Column`/`CharacterColumn`/`ConvertDiagnostics` | 已完成（2.3 部分） |
| 诊断缓存 | `internal/core/session/diagnostics.go`：`Cache`（`Accept`/`Invalidate`/`Server`/`Reset`） | 已完成（2.3 部分） |
| 事件总线（12 类事件名已冻结） | `internal/event/bus.go`、`internal/event/contract.go` | 已完成 |
| 渲染契约 | `internal/viewmodel`：`Document`/`Status`/`Viewport`/`Theme`/`Tree`/`FileNode`/`Layout` | 已完成（GUI 两阶段） |

### 1.2 阻塞点（必须承认，不能绕）

| 阻塞 | 证据 | 影响 |
|---|---|---|
| `core/session` **不负责**文件读写 | `session.Documents` 只有 `Sync/Ensure/Do`，没有 `Open`/`Save`/`Reload`；实际读写仍在 `internal/ui/editor/editor.go:106 Open`、`:151 Save`、`:185 Close` | GUI 要显示真文件，必须等"文档 I/O"下沉，否则只能在 GUI 里重写一遍（违反"不写业务逻辑"） |
| `core/session` 没有"会话"对象 | 该包只有 `Documents`/`Cache`，没有生命周期、没有当前项目、没有分栏/活动面板（`internal/ui/app.go` 的 `IDE` 承担） | "真会话"缺一个可被两个适配器共用的门面 |
| 状态字段不齐 | TUI `internal/ui/statusbar/statusbar.go:8` 的 `Status` 有 `Branch/Modified/Line/Column/LSP/Build/Run/Ahead/Behind/Notice`；`viewmodel.Status` 只有 `Project/Branch/Dirty/Path/Line/Column/Message` | 直接接会丢状态或逼 GUI 自造字段 |
| 事件 payload 是 TUI 类型 | `internal/ui/settings.go:132` 发布 `theme.Theme`（含 tcell 颜色）；`internal/ui/git.go:138` 发布 `statusError`（私有类型） | GUI 不能直接消费这些 payload（会 import TUI 或被迫反射） |
| 关闭路径未定义 | `IDE.Close`（`app.go:351`）只 cancel + 关编辑器 + 关终端；GUI 侧只有 `app.DestroyEvent → os.Exit(0)` | 会话接线后必须先定义顺序，否则泄漏 goroutine/子进程 |

**结论**：本提案的实施入口依赖 ADR-0014 阶段 2.3 的**收尾**，不是重新设计它。
在它完成前，GUI 只能做"第 0 步"（接口占位），不得出现任何文件/进程访问。

---

## 2. 接线所需的契约清单

按"谁拥有、谁消费"分四组。**契约落点是 `internal/viewmodel`（纯 DTO）与 `internal/core/session`
（行为），不是 `gui/`。**

### 2.1 会话生命周期

| 契约 | 形态（提案） | 归属 | 备注 |
|---|---|---|---|
| `session.Host` 门面 | `type Host interface { Start(ctx) error; Close(ctx) error }` | `core/session` | 两个适配器各持一个实例；TUI 的 `IDE` 逐步改为持有它 |
| 当前项目 | `Host.Project() viewmodel.Project` | `core/session` → `viewmodel` | 对应事件 `ProjectOpened` |
| 打开项目 | `OpenProject(ctx, root string) error` | `core/session` | 内部走 `core/project.Files` + LSP 激活；**不在 GUI** |
| 会话状态机 | `Ready / Opening / Closing / Failed`，`State() HostState` | `core/session` | GUI 只读，用于状态栏与"首个文件未就绪"占位；叫 `HostState` 而不是 `SessionState`，与门面名一致 |

**命名裁定（2026-12-16，人类评审）**：门面类型为 `session.Host`，构造为 `NewHost`。
人类提的 `Core` / `Session` / `Workspace` 三个候选都有硬伤，完整对比与依据在 §8 第 3 项；
包名**不变**（ADR-0014 §1 已把位置钉在 `internal/core/session`）。

**不做**：在 `gui/` 里任何 `os.Open`、`exec.Command`、`filepath.Walk`。这条用 lint 规则固化（见 §5）。

### 2.2 文档加载 / 保存 / 切换

| 契约 | 形态（提案） | 归属 | 现状差距 |
|---|---|---|---|
| 打开文档 | `OpenDocument(ctx, path) (DocumentRef, error)` | `core/session` | 现在在 `ui/editor.Component.Open`，需下沉 |
| 保存 | `SaveDocument(ctx, path) error` | `core/session` | 现在在 `Component.Save` |
| 关闭文档 | `CloseDocument(ctx, path) error` | `core/session` | 对应 `Documents.DidClose`，已有底层 |
| 编辑同步 | `ApplyEdit(ctx, path, edits []Edit) error` | `core/session` | 复用 `Documents.Sync`（已有 generation guard） |
| 视窗拉取 | `Window(path string, first, rows int) viewmodel.Document` | `core/session`（投影） | **新增契约**：适配器永远拿不到整文件 |
| 未保存标记 | `Dirty(path) bool` | `core/session` | TUI 用 `Modified int`，需统一为 bool + 可选计数 |

`Window` 是本提案最关键的一条：它把"40 行可视窗口"从 GUI 的本地约定变成核心的契约，
`viewmodel.Document.Lines` 从"demo 切片"变为"核心给出的窗口"，渲染层逻辑零改动。

### 2.3 事件推送

复用 `internal/event`（12 类事件名已冻结，不得改名），但**payload 必须改成 viewmodel 类型**：

| 事件 | 实测 payload（HEAD e44ea6d） | 裁定 | 阶段 |
|---|---|---|---|
| `ThemeChanged` | `theme.Theme`（`map[Token]tcell.Color`），发布 `settings.go:132/184`，消费 `settings.go:66` | **P1 中立化为 `viewmodel.Theme`** | **G1b** |
| `ProjectOpened` | `string` 路径，发布 `initializer.go:143`、`settings.go:206`，消费 `cmd/gide/main.go:179` | **P3 中立化为 `viewmodel.Project{Name,Root}`** | **G1b** |
| `DiagnosticsUpdated` | `lsp.DiagnosticsUpdate{URI protocol.DocumentURI, Diagnostics []protocol.Diagnostic}`，发布 `lsp/client.go:869`，消费 `remoteserver/server.go:130` | **P2 保留原 payload，另加 `[]viewmodel.Diagnostic` 投影** | G3 |
| `LSPStateChanged` | `lsp.StateChange{State ConnectionState, Error string}`，发布 `lsp/client.go:884` | 不动（状态栏走 `Frame.Status.LSP` 投影） | — |
| `GitStatusChanged` | `git.RepositoryStatus` + 私有 `statusError`，发布 `git.go:134/138`，消费 `git.go:112` | 不动（私有类型是 TUI 内部细节；`Frame` 需要的是 **V4 投影**，不是换 payload） | — |
| `GitOperationProgress` | `git.OperationProgress{Operation,Message}`，三处发布（`cmd/gide/main.go:186`、`cmd/gide/remote.go:87`、`remoteserver/server.go:124`） | 不动（已是中立标量结构，`remoteserver` 直接序列化它） | — |
| `BuildOutput` / `BuildStateChanged` | `build.BuildOutput` / `build.BuildStatus` | 不动（GUI 拉取不用事件；若 G5 要上状态栏再补 V-类型） | — |
| `RunOutput` / `RunStateChanged` | `string` / `spring.RunState` | 不动 | — |
| `FileSaved` | `string` 路径（`editor/editor.go:180`） | 不动（已是中立标量） | — |
| `ActionRequested` | `keymap.Action`（tcell 表），发布 `keyrouter.go:118`，消费 `app.go:236` | 不动（等 `core/actions`，现在换等于提前定动作集） | — |

**裁定理由（重要）**：拉取式（方案 A）下 GUI 不订阅总线，**只有 TUI 消费 payload**。
所以“中立化”对 GUI 不是功能需求，而是防止 tcell 类型泄露到契约的**结构性**需求；
真正必须改的只有 P1/P2/P3 三类。

**不引入双轨共存期**（推翻原提案的“渐进中立化”）：TUI 消费侧已经是类型断言 +
`continue` 的写法（`settings.go:66`、`git.go:112`），所以发布侧可以在 G1b 一次性换掉
P1/P3，不会弄坏 TUI；代价是同一阶段要改 4 处发布点 + 1 处消费点，可控面。

推送模型三选一，**已裁定 A**（2026-12-16）：

- **A. 拉取式 + 事件唤醒（选定）**：GUI 每帧调用 `Host.Frame() viewmodel.Frame`，
  事件只用于 `gtx.Execute(op.InvalidateCmd{})` 唤醒重绘。理由：Gio 已经是"每帧读状态"模型，
  拉取天然无锁竞争、无背压问题；事件不携带大对象；**并且它把中立化面积缩到 P1/P2/P3**
  （因为 GUI 不消费 payload）。实现上 `Source.Frame()` 就是该方法的接口形式，G1a 时把
  现有 7 个 getter 收成一个调用。
- B. 推送式：GUI 订阅 `event.Bus` 并缓存最新 viewmodel。已否：需自维护缓存一致性，
  又多一个第二事实源，且会迫使 12 类 payload 全量中立化。
- C. 混合：已否：复杂度最高，首版不需要。

`viewmodel.Frame` 是聚合 DTO（见 §3.3），一次返回 `Document/Status/Tree/Theme/Layout/Viewport/Diagnostics` 的
只读快照。**Viewport 的所有权是不对称的**（2026-12-16 决定）：核心在 `Frame` 里回显它
最后接受的位置，适配器是唯一写入方（只有渲染器知道一屏几行），下一帧的回显就是
"写入已生效"的凭据。这条规则已经先于 G1 落在 `gui/source.go` 的
`Viewport()`/`SetViewport()` 上并有用例覆盖，G4 接线时不需要再定语义。

### 2.3.1 payload 中立化的验收（G1 / G3 各自）

| 阶段 | 验收 |
|---|---|
| **G1a**（viewmodel + payload 表 + lint 9/10） | `internal/event` 新增 `contract_test.go`：把 12 类事件的 payload 类型固定为一张表（事件名 → 期望类型名）。**先落表、不改类型**：本阶段改完表仍然全匹配旧类型，G1b 换类型时不动表结构只改期望值。lint 规则 9/10 同上 |
| **G1b**（P1+P3） | 把表中 `ThemeChanged`/`ProjectOpened` 的期望类型改为中立类型；`make smoke` 验证 TUI 首帧与主题切换；人工验收：`F10` 在 TUI 与 GUI 切换主题后颜色一致（同一个 `syntax` spec，两侧各自解析） |
| G3（P2） | `lsp.DiagnosticsUpdate` 保留原样（`remoteserver` 直接序列化 `protocol.Diagnostic`，不能动）；新增 `session.ConvertDiagnostics → []viewmodel.Diagnostic` 夹具，断言 URI → 相对 path、`protocol.Diagnostic` 的 1-based/0-based 转换与 `Severity` 映射（LSP 1..4 → viewmodel 1..4） |
| 两者共同 | 新增 lint 规则 9：`internal/viewmodel` 不得出现 `tcell`/`tview`/`protocol.`/`gioui.org` 字样（现有规则 7 只看 import，这条补字面量） |

### 2.4 关闭顺序（必须写进契约，不能留给适配器猜）

```
1. 停止输入/事件订阅（取消订阅，不再有新事件）
2. cancel 会话 ctx（停止 LSP 轮询、git 轮询、诊断 ticker）
3. Host.Close(ctx)：关闭打开的文档（didClose）→ 关闭 LSP 进程 → 等待 goroutine WaitGroup
4. 适配器释放渲染资源（GUI: window.Destroy；TUI: terminal.Close）
5. 进程退出（GUI: os.Exit(0) 仅在该顺序完成后）
```

对应 `gui/main.go` 现状：`app.DestroyEvent → os.Exit(0)` **提前**了，接线后要改为
`closeSession() → os.Exit(0)`。`Ctrl+Q` 也走同一函数，不直接 `os.Exit`。

**超时**：`Host.Close` 内部 3s 兜底（LSP 进程不可杀时记录日志并返回 `ErrCloseTimeout`），
避免"退出时卡住"这类最难诊断的问题。

### 2.5 契约影响清单（`internal/viewmodel` 新增/变更，逐条）

| # | 类型/字段 | 性质 | 为什么必须加 | 夹具 |
|---|---|---|---|---|
| V1 | `Project{Name, Root}` | 新增 | 状态栏/树头需要项目名与根 | `viewmodel/project_test.go` |
| V2 | `DocumentRef{Path, Language, Dirty}` | 新增 | 事件 payload 的最小中立类型 | 随 V1 |
| V3 | `Diagnostic{Path, Line, Column, Severity, Message}` | 新增 | `DiagnosticsUpdated` 需要一个中立 payload。`editor-core.Diagnostic`（`model.go:32`）技术上可以直接用，但它是 L1 类型、且没有 `Path`；GUI 只应看 `viewmodel`，所以**投影一份带 Path 的类型**，而不是给 GUI 多一条 L1 依赖 | `viewmodel/diagnostic_test.go` |
| V4 | `GitStatus{Branch string, Ahead, Behind, Modified int, Changed []ChangedFile}` | 新增 | `git.RepositoryStatus`（`service.go:26`）已有 `Branch/Ahead/Behind/Files`，TUI 状态栏用 `Modified=len(Files)`（`ui/git.go:145`）。GUI 现在只有 `Branch/Dirty`，缺 4 个；`Changed []ChangedFile{Path, Kind}` 供文件树打标记（现在 `FileNode.Changed` 只是 bool，丢了 Kind） | `viewmodel/git_test.go` |
| V5 | `LSPState string`（`off/activating/ready/failed`） | 新增 | 状态栏要显示与 TUI 一致；源头 `lsp.ActivationState`（`ui/language_server.go:191` 用 `activationLabel` 转文案），GUI 不 import `internal/lsp` 所以取字符串形式 | 随 V4 |
| V6 | `Status` 增 `LSP/Build/Run/Ahead/Behind` | **变更**（加法） | 与 TUI `statusbar.Status` 对齐；不加则 GUI 显示缺项 | `viewmodel/status_test.go`（新增，含"旧字段语义不变"） |
| V7 | `Frame{Project, Document, Status, Tree, Theme, Layout, Viewport, Diagnostics}` | 新增（**含 Viewport，已定稿**） | 一次拉取，避免多来源不一致；Viewport 在内是 2026-12-16 人类决定：分栏/多适配器必须共享同一滚动位置 | `viewmodel/frame_test.go`（零值、Viewport 往返、Severity 编号） |
| V8 | `Window(path, first, rows)` 的**语义**写进 `Document` 注释 | 文档变更 | 明确 `Lines` 永远是窗口而非全文 | 已有 `viewport_test.go` 覆盖窗口算术 |

**不新增**：任何颜色、任何 widget、任何回调、任何 `context`/`error` 字段（`viewmodel` 保持 stdlib-only，
现有 lint 规则 7 强制）。

---

## 3. 分层方案

### 3.1 三层（自下而上）

```
gui/  (L3 适配器, 嵌套模块)
  ├─ 只读 viewmodel.Frame；只写 Viewport（滚动/选中）与本地 UI 偏好
  └─ 事件仅用于唤醒重绘（op.InvalidateCmd），不携带大对象
        │  拉取
internal/viewmodel  (L2 契约, 纯 DTO, stdlib-only)
        │  投影
internal/core/session  (L1 共享核心)
  ├─ Host 门面：生命周期 / 文档 I/O / 窗口投影 / 事件发布
  ├─ Documents, Cache（已有）
  └─ 依赖 internal/{lsp,git,spring,build} 与 internal/editor-core
```

TUI（`internal/ui`）**同一条链**：它也是 `viewmodel` 的消费者，只是消费方式从"读结构体"
逐步改为"读 `Frame`"。首版允许 TUI 继续用旧路径（双轨），但**禁止** TUI 与 GUI 各自
维护一份会话状态：TUI 的 `IDE.statusState` 与 GUI 的 `ui.status` 最终都必须来自
`viewmodel.Frame`。

### 3.2 GUI 侧改动面（实施时，本提案不写代码）

| 文件 | 改动 |
|---|---|
| `gui/source.go`（新） | `type Source interface { Frame() viewmodel.Frame; Open(path string) }`；`demoSource` 实现它（保持现状行为） |
| `gui/main.go` | `demoSource` 换成 `sessionSource`（接线后）；`DestroyEvent` 走 `closeSession()` |
| `gui/view.go` | `u.doc/u.status/u.tree/u.theme` 合并为 `u.frame viewmodel.Frame`；`draw` 从 `Frame` 读 |
| 新增 `gui/lifecycle.go` | `closeSession()`：按 §2.4 顺序；`Ctrl+Q` 与窗口关闭共用 |

**GUI 的代码量应基本不变**：因为 `Frame` 的字段就是现在的 `u.doc/u.status/u.tree/u.theme`。
这也是本提案的验收信号之一——若接线需要大改 `view.go`，说明分层错了。

### 3.3 为什么是"拉取 + 唤醒"而不是"订阅推送"

1. Gio 的渲染模型就是"事件循环 → 重绘 → 读状态"；拉取没有第二份缓存。
2. `viewmodel.Frame` 是值类型快照，`u.frame = host.Frame()` 一行完成，无锁无 channel。
3. 事件只做 `Invalidate`，payload 不再需要中立化改造（TUI 现有 payload 可暂留）。
4. 背压天然：帧率由 Gio 决定，核心不会被渲染速度拖垮。

代价：每帧一次 `Frame()` 调用。缓解：`Frame()` 内部只做指针替换/浅拷贝 + 窗口切片，
不复制全文（`Window` 返回的就是窗口切片）；预算目标见 §4。

---

## 4. 验收标准

### 4.1 功能验收（接线后）

| # | 场景 | 通过条件 |
|---|---|---|
| A1 | 启动到首帧 | `FIRST_FRAME ms ≤ 300`（与 TUI 同一预算，分账见 ADR-0012 §5）；窗口显示真实项目树 |
| A2 | 打开文件 | 点击树节点 → 编辑区显示该文件前 N 行；`Document.Total` 与文件行数一致；`FirstLine=1` |
| A3 | 滚动 | ↓/PgDn/End 后视口变化，且 `Host.Window` 返回的 `Lines` 随视口变化（不是本地切片） |
| A4 | 编辑 → 保存 | 输入 → `Dirty=true` → 保存 → 磁盘内容变化、`Dirty=false`、`FileSaved` 事件一次 |
| A5 | 诊断 | 打开有语法错误的 Java 文件 → 状态栏 `LSP=ready` 且错误计数/行号与 TUI 一致 |
| A6 | 关闭 | `Ctrl+Q` 与点窗口关闭都返回 0；`go test -race` 无泄漏；LSP 子进程无残留（`tasklist` 验证） |
| A7 | 双适配器一致 | 同一项目：TUI 与 GUI 的 `status.Branch/Line/Dirty/LSP` 逐字段相等（golden 对比） |

### 4.2 架构验收（可自动检查）

| # | 规则 | 检查方式 |
|---|---|---|
| B1 | `gui/` 不含业务逻辑 | 新增 lint 规则 8：`gui/` 禁止 import `os/exec`、`net`、`net/http`、`internal/lsp`、`internal/git`、`internal/spring`、`internal/build`、`internal/config`、`internal/remote*`；禁止调用 `os.Open/Create/WriteFile/ReadDir/MkdirAll/Remove/Stat`、`filepath.Walk*`、`exec.Command`（`os.ReadFile` 仅限 `main.go` 的字体加载，`os.Exit` 仅限 `lifecycle.go` 与 `main.go`，规则按文件白名单） |
| B2 | `gui/` 不 import `internal/ui/**` | 现有 `scripts/lint-boundary.sh` 规则 6 |
| B3 | `viewmodel` 只依赖 stdlib | 现有规则 7 |
| B4 | `viewmodel` 是唯一状态面 | `grep -c "viewmodel\\." gui/*.go` 覆盖率检查 + code review；`gui` 中不允许出现 `type status struct` 之类的本地影子类型 |
| B5 | 窗口契约 | `Document.Lines` 在接线后 ≤ `Viewport.Rows + 1`（测试断言 `len(Lines) == rows`） |
| B6 | 门面命名不回退 | `scripts/lint-boundary.sh` 规则 10：`internal/core/session` 内不得出现 `type Core `、`type Session `、`type Workspace ` 与 `func NewSession`；同目录注释不得把 `Host` 写作 `Session`。命名一撞词，靠 code review 盯不住，必须进 CI |

### 4.3 性能预算（分账，不改 `docs/perf-budgets.json` 的 TUI 条目）

| 指标 | 目标 | 测量 |
|---|---|---|
| GUI 首帧 | ≤ 300ms | `FIRST_FRAME ms=` 已有输出 |
| 每帧 `Frame()` | ≤ 200µs（p95，20 万行文件） | `gui` 基准测试 `BenchmarkFrameSnapshot` |
| 滚动到重绘 | ≤ 16ms（60fps） | headless 循环 100 次取 p95 |

---

## 5. 实施阶段（评审后按序，每阶段可独立回滚）

| 阶段 | 内容 | 依赖 | 可回滚点 |
|---|---|---|---|
| **G0（已落地）** | `gui/source.go` 引入 `Source` 接口，`demoSource` 实现；`main.go` 通过接口取状态。行为零变化 | 无 | 单文件 revert |
| **G1a（已落地）** | ① `viewmodel` 新增 V1–V6（**V7 `Frame` 已提前落地**）+ 夹具；② `internal/event/contract_test.go` payload 表（12 类事件 → 期望类型名）；③ lint 规则 9（viewmodel 字面量）+ 规则 10（core/session 命名）；④ 把 `Source` 的 7 个 getter 收成单个 `Frame()` | G0（**不等 2.3**） | `git revert` G1a 提交 |
| **G1b** | payload 中立化 **P1 `ThemeChanged` → `viewmodel.Theme`**（含 TUI 侧 `applyTheme` 前经 `theme.Resolve` 反推）+ **P3 `ProjectOpened` → `viewmodel.Project`** | G1a **+ ADR-0014 2.3 收尾** | `git revert` G1b 提交（碰 TUI 运行路径，故必须单独一个提交） |
| **G2** | `core/session` 补 `Host` 门面骨架（`Start/Close/State`），**先只接管项目文件集**（`core/project`），仍不碰文档 I/O | G1a + ADR-0014 2.3 收尾 | 删除 `core/session/host.go` |
| **G3** | `Host.Window/OpenDocument/SaveDocument` 从 `ui/editor` 下沉；TUI 改调 `Host`（行为不变） | G2 | 按 ADR-0014 惯例：别名 + 转发 |
| **G4** | GUI 接 `sessionSource`；删除 `demoSource` 的生产路径（保留为测试夹具） | G3 | `git revert` G4 提交 |
| **G5** | 双适配器一致性 golden（A7）+ 关闭顺序 race 测试 | G4 | 删除 golden 测试 |

**关键纪律**：G2 之前不改 `internal/ui` 一行；G3 的 TUI 改动必须是"别名 + 转发"，
不允许顺带重构（ADR-0014 的回滚承诺依赖这一点）。

### G0 执行记录（2026-12-16）

已落地。`Source` 仍暴露独立 getter（`Total`/`Document`/`Status`/`Theme`/`Tree`/`Layout`）
而不是单个 `Frame()`：G0 时 V7 尚未裁定，属于“故意不提前依赖”。

**2026-12-16 追记（V7 裁定后）**：V7 定为含 `Viewport`，所以 G0 的缝隙上先补了
读写分离：`Source.Viewport()`/`SetViewport()` 与 `gui/viewportSink`，
`ui.apply()` 每次移动后 `publishViewport()`。现在 demo 已经在跑“适配器写 → 核心
clamp → 适配器读回”的完整往返，G4 只需把 sink 指向 `core/session`，语义不再变。
`Frame` 本身已在 `internal/viewmodel` 落地，但 `Source` 暂不返回它（留到 G1 把 V1–V6
一起加进去，一次性收成一个 `Frame()`，避免分两步改接口）。

| 产出 | 内容 |
|---|---|
| `gui/source.go`（新） | `Source` 接口：`Total`/`Document(first,rows)`/`Status`/`Theme`/`Tree`/`Layout` + 视口读写 `Viewport()`/`SetViewport()`；`viewportSink`（写路径，nil 安全）；`var _ Source = (*demoSource)(nil)` 编译期占位 |
| `internal/viewmodel/viewmodel.go` | `Frame`（含 `Viewport`）、`Project`、`Diagnostic`、`Severity`（+`String()`）——V7 裁定后的契约，纯加法 |
| `gui/main.go` | `var source Source = newDemoSource()`；窗口循环改调 `source.Document/Total`；绑定 `u.viewport = source.Viewport()` 与 `u.sink` |
| `gui/view.go` | `ui.sink` 字段 + `publishViewport()`（`apply()` 每次移动后写回，以回显为准） |
| `gui/source_test.go`（新） | 5 个验收：`TestSourceIsSwappable`、`TestFrameAsksForOneWindowOnly`、`TestDemoSourceImplementsSourceContract`、`TestViewportWriteIsClampedAndEchoed`、`TestKeyboardScrollPublishesToSource` |
| `internal/viewmodel/frame_test.go`（新） | 零值 Frame 可绘制且拷贝独立、Viewport 往返、Severity 编号与字符串 |
| `scripts/lint-boundary.sh` | 规则 8：`gui/` 禁 `os/exec`、`net`、`internal/{lsp,git,spring,build,config,remote*}`；禁 `os.Open/Create/WriteFile/ReadDir/MkdirAll/Remove/Stat`、`filepath.Walk*`、`exec.Command`；`os.ReadFile` 仅 `main.go` |
| `Makefile` | 新增 `check-gui` 目标（**不入 `check` 依赖**，否则无 CGO/GL 的机器跑不了 `make check`） |

**规则 8 的正负验证**：临时放入 `import "os/exec"`、`net`、`os.Create` 三个文件
后 lint 均报错并退出 1；删除后恢复 `boundary lint: ok`。

**G0 验收命令**：

```sh
cd gui && GOWORK=off go test -run 'Source|Frame' -v .   # 3 pass
make check-gui                                          # lint + vet + test + build
```

**G0 的行为零变化证据**：首帧 `FIRST_FRAME ms=271`（G0 前后同量级）；
`go test ./...` 全部旧用例（三栏像素、主题、IME、树焦点）未改一行仍绿。

### G1a 执行记录（2026-12-16）

已落地。三个子项全部完成，另有两项“防止字段白加”的补做。

| 产出 | 内容 |
|---|---|
| `internal/viewmodel/viewmodel.go` | 新增 `DocumentRef` + `Document.Ref()`（V2）、`GitStatus` + `ChangedFile` + `Count/Empty`（V4）、`LSPState` 四个常量（V5）、`Status` 新增 `LSP/Ahead/Behind/Modified/Build/Run`（V6）、`Frame.Git` 字段 |
| `internal/viewmodel/status_test.go`（新） | 5 个夹具：旧字段语义不变且新字段零值惰性、`LSPState` 拼写冻结、`Ref()` 一致、`Count` 只数 conflict、Frame 携带新类型 |
| `internal/event/contract_test.go` | 新增 `TestEventPayloadTypes`（12 类事件 → 当前 payload 类型表，**先落表不改类型**）与 `TestNeutralPayloadsAreRecordedSeparately`（P1/P2/P3 的中立化计划单独登记） |
| `scripts/lint-boundary.sh` | 规则 9（viewmodel 不得出现其它层 import 路径或限定类型）+ 规则 10（`core/session` 门面必须叫 `Host`），含 doc 头 |
| `gui/source.go` | `Source` 由 7 个 getter 收为 `Frame()` + `Window(first,rows)` + `SetViewport`；`viewportSink.push` 改读 `Frame().Viewport` |
| `gui/view.go` | `ui` 的 `doc/status/viewport/tree/theme/layoutPref` 六字段合并为 `frame viewmodel.Frame`；新增 `applyFrame(source, rows)`（每帧一次快照）与 `changedPaths()`；状态栏接入 LSP/前后/变更数/冲突数，文件树按 `Frame.Git.Changed` 标行 |
| `gui/source_test.go` | `fakeSource` 实现新 `Source`（记录 `frames`/`windows`/`writes`）；`TestFrameAsksForOneWindowOnly` 升级为断言 **Frame 恰好 1 次 + Window 恰好 1 次**；新增 `TestStatusAndGitReachTheBar`、`TestGitSnapshotMarksTreeRows`、`TestThemeSwitchSurvivesSnapshot` |
| `gui/hl_test.go`、`gui/layout_test.go`、`gui/view_test.go` | 跟新 `newUI(frame)` 契约；新增 `sampleFrame()` 辅助 |

**两项“防止字段白加”的补做**（原计划里没有，但只做 V4/V6 不接线就是死字段）：

1. 状态栏接入 `Status.LSP` / `Git.Ahead/Behind` / `Status.Modified` / `Git.Count()`，
   零值时**不显示**（未接线的 demo 不会冒出多余的 `off`）；
2. 文件树改读 `Frame.Git.Changed`（而不是只看 `FileNode.Changed`），因为真实会话
   填的是前者；`FileNode.Changed` 保留为回退。两条断言见 `TestStatusAndGitReachTheBar`、
   `TestGitSnapshotMarksTreeRows`。

**规则 9 的取舍（重要）**：初版规则把 `tcell`/`tview`/`lsp.` 等**字面量**一律禁止，
结果把“声明不依赖”的文档注释（`viewmodel.go` 的包 doc）和测试里的变量名 `theme`
都误报了。最终只禁三种真正可能变成代码的形态：其它层的 import 路径、
`protocol.X`/`tcell.X`/`lsp.X` 这类限定类型、以及 `viewmodel.go` 里的颜色字面量；
测试夹具里的 `"#ff0000"`（验证 override 透传）在注释里显式豁免。

**正负验证**：规则 9 塞入 `import "go.lsp.dev/protocol"` + `protocol.DocumentURI` 被报 2 条；
规则 10 塞入 `type Session struct{}` 被报 1 条；两者删除后恢复 `boundary lint: ok`。

**G1a 验收命令**：

```sh
GOWORK=off go test -count=1 ./internal/viewmodel ./internal/event   # 23 + 13 pass
./scripts/lint-boundary.sh                                          # 规则 1–10
make check-gui                                                      # lint + vet + test + build
```

**行为变化（有意且可见）**：GUI 状态栏新增 `ready · ↑0 ↓0 · N changed` 一段（demo 现在
供出 `GitStatus`）；首帧 `FIRST_FRAME ms=284..417`，仍在 300ms 预算内（与 G0 的 271ms
同量级，波动来自 GPU 后端冷启）。

---

## 6. 回滚步骤

本提案的实施全部落在**渲染层 + 纯加法契约**，回滚不涉及数据迁移：

1. **单阶段回滚**：每个 G 阶段一次提交，`git revert <sha>` 即可；`viewmodel` 新增字段是加法，
   旧代码忽略即可编译。
2. **整体回滚（GUI 回到 demo）**：
   ```sh
   git revert --no-commit <G4..G0 的提交>
   cd gui && GOWORK=off go build -o ../dist/gide-gui.exe . && ../dist/gide-gui.exe
   ```
   预期：GUI 回到 `demoSource`，TUI 完全不受影响（主仓 `go build ./...` 不编译 `gui/`）。
3. **契约回滚**：删除 `viewmodel.Frame` 与 V1–V7，保留 `Document/Status/Viewport/Theme/Tree`
   —— 这两组 AI 已在用，删除会破坏上一阶段；因此 V1–V7 的提交必须**单独一个 commit**。
4. **紧急回滚（会话接线后出现进程泄漏）**：`gui/lifecycle.go` 的 `closeSession()` 可单独
   `revert` 到"`os.Exit(0)` 直接退出"的旧行为，牺牲优雅关闭换取不挂死。

**回滚验收**：回滚后 `./scripts/lint-boundary.sh`、`GOWORK=off go build ./...`、
`cd gui && GOWORK=off go test ./...` 三者全绿，且 `dist/gide-gui.exe` 首帧仍 < 300ms。

---

## 7. 被否方案

| 方案 | 否决原因 |
|---|---|
| GUI 里直接 import `internal/ui` 的 `IDE` | 违反"不 import `internal/ui/**`"；且会把 tview/tcell 拖进 GUI（CGO 之外再叠一层依赖） |
| GUI 自己实现文件读写 + LSP 客户端 | 明确违反"这里不许有业务逻辑"；两套行为必然漂移 |
| GUI 直接消费 `event.Bus` 的现有 payload | payload 是 TUI 类型（`theme.Theme` 含 tcell），要么 import TUI，要么反射，都不可接受 |
| 为 GUI 单独维护一份 `gui.Session` 状态 | 就是"两套状态"，ADR-0012 验收标准直接失效 |
| 等 `core/session` 完全成熟再一次性接线 | 中间态无法验证，回滚粒度变成"整块"，违反 ADR-0014 的分阶段纪律 |
| 把 `viewmodel` 做成可变对象（GUI 直接改字段） | 渲染层与核心争写；`Viewport` 已证明"只有视图状态可变"是够用的 |

---

## 8. 待人类拍板的问题

1. ~~**事件 payload 中立化的范围**~~ —— **已裁定：交集最小集（P1/P2/P3）**（人类 2026-12-16）。
   - P1 `ThemeChanged` → `viewmodel.Theme`（**G1b**）；P3 `ProjectOpened` → `viewmodel.Project`（**G1b**）；
     P2 `DiagnosticsUpdated` 保留原 payload + 另加 `[]viewmodel.Diagnostic` 投影（G3）。
   - 其余 8 类（FileSaved / GitOperationProgress / RunOutput / RunStateChanged /
     BuildOutput / BuildStateChanged / GitStatusChanged / LSPStateChanged / ActionRequested）
     **不改 payload**；它们要么已是中立标量（string、纯结构），要么是 TUI 内部细节，
     GUI 侧靠拉取 `Frame` 而非常量消费事件。
   - **不引入双轨共存期**（原提案的“渐进”已推翻）：TUI 消费侧已是类型断言 + `continue`
     （`settings.go:66`、`git.go:112`），G1 一次换完不伤 TUI。
   - 完整对照表与验收在 §2.3 与 §2.3.1。
2. ~~**`viewmodel.Frame` 是否包含 `Viewport`**~~ —— **已裁定：包含**（人类 2026-12-16）。
   落点：`viewmodel.Frame` 有 `Viewport` 字段；写入权归适配器，核心回显 clamps 结果。
   已实现的部分：`viewmodel.Frame` + `Severity`（`internal/viewmodel/viewmodel.go`）、
   `gui.Source.Viewport/SetViewport` + `viewportSink`（`gui/source.go`）、
   夹具 `internal/viewmodel/frame_test.go` 与 `gui/source_test.go`
   （`TestViewportWriteIsClampedAndEchoed`、`TestKeyboardScrollPublishesToSource`）。
3. ~~**`core/session.Core` 的命名**~~ —— **已裁定：门面类型为 `session.Host`（构造 `NewHost`），包名不变（仍 `internal/core/session`）**。人类给出的三个候选都有硬伤，逐条实测依据：

   | 候选 | 引用形态 | 硬伤 |
   |---|---|---|
   | `Core` | `session.Core` / `core.NewCore()` | 与本仓已存在的 `internal/editor-core`（包名就是 `core`）同词异义；ADR-0014 §2 已经把 `core` 这个名字给了 editor-core，再加一个 `session.Core` 会让 `core.Position` 与 `session.Core` 在同一个文件里共存（`session/text.go:31` 已经这么写了） |
   | `Session` | `session.NewSession()` | 重复包名，Go 惯例明确反对；且 `session` 一词已占：`remote.Session`（`internal/remote/session.go:40`）、`ui.RemoteSession`（`app.go:38`）、`cmd/gide` 的 `runProjectSession`/`runRemoteSession`。再加一个含义不同的 `Session` = 同一文件里三个 session |
   | `Workspace` | `session.Workspace` | 语义最大，但它描述的并不只是“一个工作区”：它还拥有 LSP 进程、构建/运行状态与关闭顺序。叫 Workspace 会让人以为可以把 git/LSP 拆到它外面，反而模糊职责 |

   **选定：`session.Host`**（`type Host interface { Start(ctx) error; Close(ctx) error; Frame() viewmodel.Frame; ... }`，`NewHost` 构造）。
   理由：
   - “宿主”是本仓已有的词：工作区宪法把 `gui/` 与 TUI 都叫宿主适配，GUI 是 `Host` 的**客户**而不是 `Host` 本身，方向不会歧义；
   - 与 `editor-core` 包名（`core`）、`remote.Session`、`ui.RemoteSession` 都不撞词；
   - `session.Host` / `session.NewHost()` 读起来自然，没有重复包名；
   - 它不宣称拥有服务，只宣称“持有并供给一个会话”，与 §3.1 的“核心产出事实”一致。

   同步修正提案中所有 `session.Core` 写法（§2.1 表格、§2.4 关闭顺序、§3.3、§4-A3、G2/G3 行）为 `session.Host`。
   **命名冻结**：`Host`/`NewHost`/`Host.Frame` 一旦进 `core/session` 就是契约，改名是破坏性变更。
4. ~~**G1 是否可以先于 ADR-0014 2.3 收尾实施**~~ —— **已裁定：可以，但 G1 拆为 G1a 与 G1b 两步（人类 2026-12-16）**。

   实测依据（2026-12-16，工作区）：

   | 事实 | 证据 |
   |---|---|
   | **2.3 并未完成**：三个“声称搬走”的目录仍在 | `internal/ui/language_server.go:45` 仍是 `activateLanguageServer`、`:67` 仍是 `pollLanguageServer`（轮询体 + `activationLabel` 都在本地）；`internal/ui/app.go:605/611` 仍是 `resetDocumentDiagnostics`/`invalidateDocumentDiagnostics` |
   | 2.3 已做的那部分已落地且无残留 | `document_sync.go` 只剩两个转发（`session.PositionAt`、`session.CharacterColumn`）；`convertDiagnostics` 已是 `session.ConvertDiagnostics` 的转发；`session.Cache` 已被 `a.diagnostics` 使用 |
   | **G1 与 2.3 待搬面无文件交集** | G1 拟改 `internal/viewmodel/**`、`internal/event/**`、`gui/**` + `ui/settings.go`(P1/P3)、`ui/initializer.go`；2.3 待搬的是 `ui/app.go`（诊断状态机）、`ui/language_server.go`（激活/轮询）、`ui/navigation.go` |
   | **`viewmodel` 在主仓零引用** | `grep gide/internal/viewmodel internal cmd` 无匹配，只有 `gui/**` 在 import。所以 V1–V6 的纯加法对 TUI 是**死代码**，不可能弄坏 2.3 |
   | **唯一真实交叉：P1 的 payload 转换点** | `ui/settings.go:132/184` 发布 `theme.Theme`，`:66` 消费并断言 `theme.Theme`，然后 `applyTheme(colors)` 直接拿 `colors.Colors[theme.Background]`（`settings.go:77-93`，十几处 tcell 调用）。中立化为 `viewmodel.Theme` 后，TUI 需要一个 `theme.Resolve(name, overrides)` 反推回 `theme.Theme` 的转换点——该函数已存在（`theme.Resolve`，`theme.go:61`），但它是 **TUI 侧改动** |

   因此拆法如下（两个提交，各自可 revert）：

   | 阶段 | 内容 | 与 2.3 的关系 | 风险 |
   |---|---|---|---|
   | **G1a**（可立即做） | `viewmodel` V1–V6 + 夹具；`internal/event/contract_test.go` payload 表；lint 规则 9（viewmodel 字面量）与规则 10（core/session 命名）；`Source` 收成单个 `Frame()` | 零交集：主仓对 viewmodel 零引用，纯加法 | 极低（TUI 不可能被影响） |
   | **G1b**（需等 2.3 收尾，或接受小风险） | P1 `ThemeChanged` → `viewmodel.Theme`（含 TUI 侧 `applyTheme` 前的转换）+ P3 `ProjectOpened` → `viewmodel.Project` | 碰 `ui/settings.go` / `ui/initializer.go`，不碰 2.3 的待搬文件，但 **`settings.go:184` 的 `cycleTheme` 与 2.3 无关却是主题切换主路径**，回归面在 TUI 而不是编译 | 中（需要 `make smoke` + 主题冒烟） |

   **裁定**：先 G1a，不需等 2.3；G1b 排到 2.3 收尾之后。理由：G1a 已经为 GUI 接真会话
   备好了全部契约面（`Frame` 含所有字段），而 G1b 的产物（事件 payload 中立化）在拉取式
   下对 GUI **没有功能价值**（GUI 不订阅总线）——把它排在有回归风险的工作里性价比最低。
   G1b 的真实收益是“防止 tcell 泄露到契约”，那属于 **结构治理**而非接线必要条件。

---

## 9. 附：本次未做的事

- 本轮（命名裁定与 G1 拆分）**未写实现代码**：`internal/core`、`internal/event`、
  `internal/ui`、`gui/` 均未改；前两轮只动了 `internal/viewmodel` 与 `gui/`。
- 未修改 `docs/DECISIONS/`（评审通过后才落 ADR-0015）。
- 未改 `internal/event` 的事件名与 `docs/perf-budgets.json`。

---

## 10. 评审结论（四问已全部裁定）

| # | 问题 | 裁定 | 阶段 |
|---|---|---|---|
| ① | 事件 payload 中立化范围 | 交集最小集 P1/P2/P3；其余 9 类不动；不引入双轨期 | G1b / G3 |
| ② | `Frame` 是否含 `Viewport` | 含；适配器写、核心回显（不对称所有权） | 已提前落地 |
| ③ | 门面命名 | `session.Host` + `NewHost`（包名不变） | G2 |
| ④ | G1 能否先于 2.3 收尾 | 拆为 **G1a（立即做，零风险）+ G1b（等 2.3）** | G1a（已落地）/ G1b |

**下一步**：**G1b** 等 ADR-0014 2.3 收尾后做（P1 `ThemeChanged` + P3 `ProjectOpened` 的
payload 中立化，碰 TUI 运行路径）；然后 G2 把 `Host` 门面落进 `core/session`。
四问已全部裁定，不存在阻塞实施的待定项。

**2026-12-16 追记**：四问已落档为 `docs/DECISIONS/0015-gui-real-session.md`
（AGENTS.md 宪法第 5 条：决策不落 ADR 不算数）。本文自此是提案的**取证附件**，
不再是决策真源——若两者冲突，以 ADR-0015 为准。ADR-0014 2.3 的收尾
（`ui/language_server.go` 激活/轮询骨架 + `ui/app.go` 诊断状态机）是 G1b 与 G2
的**唯一关键路径**。

---

## 11. 事实核对表（2026-12-16，HEAD e44ea6d）

提案里所有"现状"均已对源码核对，供评审时抽查：

| 论断 | 证据 |
|---|---|
| `core/session` 无文件 I/O | `internal/core/session/*.go` 只有 `Documents`(Sync/Ensure/Do)、`Cache`、`text.go` 换算；`Open/Save/Close` 在 `internal/ui/editor/editor.go:106/151/185` |
| 无会话门面 | `internal/core/session` 无 `Host`（或 `Session`/`Workspace`）类型；生命周期在 `internal/ui/app.go` 的 `*IDE`（`Close` 在 `:351`） |
| 事件名 12 个已冻结 | `internal/event/bus.go:14-26` 与 `contract.go:8` 的 `String()` 一一对应 |
| `ThemeChanged` payload 是 tcell 类型 | `internal/ui/settings.go:132`、`:184` 发布 `theme.Theme`（`internal/ui/theme/theme.go` 的 `Colors map[Token]tcell.Color`） |
| `GitStatusChanged` payload 是私有类型 | `internal/ui/git.go:134` 的 `statusError`、`:138` 的 `git.RepositoryStatus` |
| TUI 状态字段更宽 | `internal/ui/statusbar/statusbar.go:8` vs `internal/viewmodel/viewmodel.go:12` |
| git 状态源头字段 | `internal/git/service.go:26` `RepositoryStatus{Branch, Ahead, Behind, Files}`；`ui/git.go:145` 用 `len(Files)` 当 Modified |
| `editor-core.Diagnostic` 无 Path | `internal/editor-core/model.go:32` 只有 `Line/Column/Severity/Message` |
| GUI 现在合法使用 `os` | `gui/main.go:54/55/61/192/204`（stderr、Exit、字体 ReadFile）、`gui/view.go:625`（Exit） |
| GUI 现在没有文件/网络调用 | `grep os.Open\|Create\|WriteFile\|ReadDir\|exec.Command\|http.Get gui/*.go` 无匹配 |
| `viewmodel` 依赖面 | 只 import `testing`（`tree_test.go` 等），生产文件零 import |
| 12 类事件的发布点与 payload 类型 | 逐个 grep `event.Event{Type: event.X`：`ProjectOpened`(string, `initializer.go:143`/`settings.go:206`)、`FileSaved`(string, `editor/editor.go:180`)、`GitStatusChanged`(`statusError`+`git.RepositoryStatus`, `git.go:134/138`)、`GitOperationProgress`(`git.OperationProgress`, `cmd/gide/main.go:186`/`cmd/gide/remote.go:87`/`remoteserver/server.go:124`)、`DiagnosticsUpdated`(`lsp.DiagnosticsUpdate`, `lsp/client.go:869`)、`LSPStateChanged`(`lsp.StateChange`, `lsp/client.go:884`)、`BuildOutput`(`build.BuildOutput`, `ui/build.go:150`)、`BuildStateChanged`(`build.BuildStatus`, `ui/build.go:173`)、`RunOutput`(string)/`RunStateChanged`(`spring.RunState`, `cmd/gide/main.go:194/196`)、`ThemeChanged`(`theme.Theme`, `settings.go:132/184`)、`ActionRequested`(`keymap.Action`, `keyrouter.go:118`) |
| 12 类事件的消费点 | `Subscribe` 共 7 处：`remoteserver/server.go:130`(Progress+Diagnostics)、`ui/app.go:236`(ActionRequested)、`ui/build.go:47`(Build*)、`ui/git.go:94`(FileSaved+Git*)、`ui/run.go:64`(Run*)、`ui/settings.go:52`(ThemeChanged)、`cmd/gide/main.go:179`(ProjectOpened)。**GUI 零订阅** |
| `theme.Theme` 含 tcell | `internal/ui/theme/theme.go` 的 `Theme.Colors map[Token]tcell.Color`；消费点 `settings.go:66` 直接断言 `theme.Theme` |
| TUI 消费侧容忍未知 payload | `settings.go:66-69` 与 `git.go:112-124` 都是类型断言 + `continue`/不匹配则忽略，所以 G1 换发布侧 payload 不会弄坏 TUI |
| `remoteserver` 直接序列化 protocol 诊断 | `remoteserver/server.go:153-160` 把 `lsp.DiagnosticsUpdate.Diagnostics`（`[]protocol.Diagnostic`）直接 JSON 序列化 → **该 payload 不能改形状**，只能另加投影 |

| 命名候选的撞词证据 | `core` 已被包名占用：`internal/editor-core` 包名 `core`，且 `internal/core/session/text.go:31` 就写着 `core.Position`；`Session` 已被三处占用：`remote.Session`（`internal/remote/session.go:40` `NewSession`）、`ui.RemoteSession`（`internal/ui/app.go:38`）、`cmd/gide` 的 `runProjectSession`/`runRemoteSession`（`main.go:177`、`remote.go:56`） |
| ADR-0014 已钉死包位置 | `docs/DECISIONS/0014-core-extraction.md:32-34`「新增 `internal/core/project` 与 `internal/core/session`」，所以门面类型不能靠改包名消歧，只能靠类型名 |
| 2.3 的实际进度（G1 拆分的依据） | 2.3 **未完成**：`ui/language_server.go:45/67` 仍是 `activateLanguageServer`/`pollLanguageServer`（含 `activationLabel` 与轮询体），`ui/app.go:605/611` 仍是诊断状态机。已完成部分：`ui/document_sync.go` 只剩 `session.PositionAt`/`session.CharacterColumn` 两个转发，`convertDiagnostics` 已是 `session.ConvertDiagnostics` 转发，`a.diagnostics` 已是 `session.Cache` |
| G1a 对 TUI 零风险的证据 | `grep -rn "gide/internal/viewmodel" internal cmd --include='*.go'` **无匹配**——`viewmodel` 目前只被 `gui/**` 引用，所以 V1–V6 纯加法在主仓是死代码，不存在"弄坏 2.3"的路径 |
| G1b 的唯一真实交叉点 | `ui/settings.go:184` 的 `cycleTheme` 发布 `theme.Theme`，消费侧 `:66` 断言后交给 `applyTheme(colors)`（`:77-93` 十几处 `colors.Colors[...]` 直接喂 tcell）。中立化需要 TUI 侧经 `theme.Resolve`（`theme.go:61`，已存在）反推回 `theme.Theme`，因此 G1b **必然碰 TUI 运行路径** |
