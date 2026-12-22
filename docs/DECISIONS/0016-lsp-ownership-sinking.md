# ADR-0016：LSP 进程与诊断所有权下沉到 `internal/core/session`（G7）

- 状态：implemented（G7a–G7d 2026-12-19，见 §执行记录）
- 日期：2026-12-19
- 决策者：AI 起草；人类批准方向（参照 ADR-0014「AI 起草、人类批准方向」先例）
- 涉及层级：L1 共享核心（`internal/core/session`）、L3 宿主适配（`internal/ui`、`gui/`）
- 前置决策：ADR-0012（双前端定位）、ADR-0014（服务协调下沉）、ADR-0015（GUI 真会话；G6 已把 git 状态下沉）
- 关联：ADR-0015 §后果「剩余待做（服务所有权下沉的后续）」明确把 LSP 下沉列为「需要各自的阶段，不在 G6 范围」——本文就是那个阶段（G7）的裁定与范围。

## 背景

G6（2026-12-19，commit `a3bee08`）把**工作区状态的读侧**（git 状态轮询）下沉到
`internal/core/session`：一个 `GitPoller`、一份投影、两个适配器共享同一份事实。这是
「服务所有权下沉」的第一步，验证了模式：

- 核心持有一个**轮询器**，在会话 context 上跑，`Close` 即取消；
- 核心暴露**只读事实**（`GitStatus`/`GitChanged`/`RefreshGit`）+ 一个**适配器自持事件循环的启动入口**（`StartGitPoller`）；
- 适配器只保留**交互**（写、模态、树标记）与**线程编排**（把事实拷到自己的 UI 线程）；
- 核心用自己的类型镜像服务字段，不 import 服务包（lint 规则 5/8），所以轮询器可被任何能喂状态的东西驱动。

ADR-0015 §后果把下一步点名：

> LSP 进程与诊断的轮询/发布仍在适配器（`ui/language_server.go`），`Frame.Diagnostics`
> 未接、GUI 仍只读。这些需要各自的阶段，不在 G6 范围。

### 现状事实（实测，2026-12-19 HEAD `a3bee08`）

LSP 的**规则**早已在核心（ADR-0014 stage 2.3），缺的是**所有权**：

| 能力 | 现状 | 位置 |
|---|---|---|
| 激活状态机 | 核心 | `session.Activate` / `Activator`（`activator.go`） |
| didOpen/didChange/didClose 状态机 | 核心 | `session.Documents`（`document.go`） |
| 陈旧判定 / 轮询间隔 | 核心 | `session.PollStale` / `PollInterval`（`activator.go`） |
| 修订计数 + 诊断缓存 | 核心 | `session.Revisions` / `Cache`（`revisions.go`、`diagnostics.go`） |
| 诊断投影（UTF-16 列、severity） | 核心 | `session.ConvertDiagnostics` / `ViewDiagnostics`（`text.go`、`projection.go`） |
| **激活 goroutine** | **适配器** | `ui.activateLanguageServer`（`language_server.go:50`） |
| **诊断轮询 goroutine** | **适配器** | `ui.pollLanguageServer`（`language_server.go:69`，200ms ticker） |
| **诊断缓存的持有与消费** | **适配器** | `ui.revisions session.Revisions`、`refreshEditorDiagnostics`（`build.go:245`） |
| **`Frame.Diagnostics`** | **未接** | GUI `Frame()` 不填 `Diagnostics`（`gui/session.go:62`） |

后果：**两个适配器各跑一套 LSP 轮询逻辑**（TUI 有、GUI 完全没有），诊断的「何时拉、
拉了算不算数、算数了给谁」在 TUI 里手写；GUI 想显示诊断必须把整套轮询再写一遍。
这正是 G6 修掉的 git 双轨问题的 LSP 版本。

### 与 G6 的关键差异（决定本阶段不能照抄）

1. **线程模型。** git 轮询器是**纯后台读**：没有线程约束，`signalChanged` 一个水平信号
   就够。LSP 轮询的**陈旧判定必须读「适配器当前正显示的文档」**（`PollStale(taken, current)`
   的 `current` 来自 UI 线程的 `activeEditor`），所以轮询循环**不能**整体搬进核心后自顾自跑——
   它要么保留适配器的线程编排，要么核心改用「适配器推送当前文档」的模型。
2. **激活失败是交互。** TUI 激活失败要弹模态（`modal.Error`），这是 UI，不能进核心。
   核心只能报告「激活失败 + 状态」，弹不弹由适配器决定（`Activate` 已经为此返回
   `ActivationResult` 而非裸 error）。
3. **诊断有两个来源。** TUI 的编辑器诊断 = build 诊断 + LSP 诊断（`refreshEditorDiagnostics`
   合并）。核心只拥有 **LSP 那一半**；build 诊断留在适配器。核心若直接产出「最终诊断」
   就会越权吃掉 build 的所有权。
4. **LSP 客户端进程归 cmd。** `newLanguageServer` 在 `cmd/gide` 创建并 spawn 进程
   （`main.go:185`），`ui.LanguageServer` 是注入的接口。核心**不拥有进程生命周期**，
   只拥有「对已注入句子的轮询/缓存」——与 G6 的 `Git GitStatusSource` 注入同构。
5. **远程模式。** `internal/remote.NewLanguageServer` 返回代理 `ui.LanguageServer`，
   与本地客户端满足同一接口；下沉后轮询循环对两者一视同仁（都走注入的 `Activator`）。

## 决策

把 **LSP 诊断的轮询与缓存所有权**下沉到 `internal/core/session`，作为 `Host` 的一部分，
与 G6 的 `GitPoller` 同构。分四步（G7a–G7d），每步可独立验证、独立回滚。

### G7a · 核心：`LSPPoller` + Host 接线

新增 `internal/core/session/lspsync.go`：

- `LSPPoller`：持有 `Activator`（激活 + 取诊断）、`*Documents`（didOpen/didChange）、
  `*Revisions`（修订 + 缓存）、当前文档快照来源。
- `Start(ctx, interval)`：在会话 context 上起轮询 goroutine，每 `interval`（默认
  `PollInterval`）跑一次 `pollOnce`：
  1. 读当前文档快照（path/text/revision）——**由适配器经 `SetCurrent` 推送**（见下）；
  2. `Documents.Sync` 把文本喂给服务器；
  3. `server.Diagnostics(uri)` 取批次；
  4. `PollStale(taken, current)` 判陈旧、`Cache.Accept` 判是否新批次；
  5. 接受则 `signalDiagnosticsChanged`（水平信号，同 `GitChanged`）。
- 暴露：`Diagnostics() []viewmodel.Diagnostic`（最新已接受批次，经 `ViewDiagnostics` 投影）、
  `DiagnosticsRevision() uint64`、`DiagnosticsChanged() <-chan struct{}`、`LSPState()`、`LSPChanged()`。
- **惰性**：`Activator` 为 nil（Java off）或无打开文档时不起 goroutine、不轮询——
  与 `GitPoller` 的「非仓库零 goroutine」同一纪律。
- 激活（`Activate`）**不在轮询器里**：激活是一次性动作，由适配器的启动路径触发
  （保留 TUI 现有 `activateLanguageServer` 的模态编排），轮询器只在 `LSPState()==Ready`
  后取诊断。这样「激活失败弹模态」留在适配器，核心不碰 UI。

`HostOptions` 增加 `LSP LSPActivator`（注入的 `Activator`，nil = Java off）、
`LSPDocuments *Documents`（可选，复用适配器已建的 `Documents`；nil 则 Host 自建）。
`Host` 增加 `StartLSPPoller(ctx)`（同 `StartGitPoller`：给自持事件循环、从不调 `Start`
的适配器用）、`LSPDiagnostics()`、`LSPDiagnosticsChanged()`、`LSPState()`、`SetCurrentDocument(path, text)`。

**当前文档如何进核心（解决差异 1）**：适配器在**自己的 UI 线程**上把「当前文档」推给
Host（`SetCurrentDocument`），核心轮询器只读这份推送值做 `PollStale` 的 `current`。
这与 G6「适配器写、核心回显」一致（viewport/theme 同模式）：核心不伸手进适配器的
编辑器，只拿适配器告诉它的当前值。TUI 在 `syncDocument`/编辑回调处推送；GUI 在
`OpenDocument` 后推送（GUI 暂无编辑面，推送一次即可）。

### G7b · TUI：删轮询循环，改读 Host

- 删 `pollLanguageServer`（`language_server.go:69`）与 `Run` 里对它的 `workers.Add(2)` 之一；
  `activateLanguageServer` 保留（激活 + 模态是交互）。
- `refreshEditorDiagnostics` 的 LSP 半边改读 `a.host.LSPDiagnostics()`（缓存与陈旧判定
  已在核心），build 半边不动。
- `syncDocument` 改为经 `host.SetCurrentDocument` 推送当前文档（核心轮询器据此判陈旧），
  `Documents.Sync` 仍可由核心轮询器内部调用——**避免双 didChange**：TUI 不再自己起
  `documents.Sync` goroutine，改由 Host 轮询器统一喂。
- `revisions session.Revisions` 字段交给 Host（`HostOptions.LSPDocuments` 同源），
  适配器经 `a.host` 访问，不再自持。

### G7c · GUI：接 `Frame.Diagnostics`

- `gui/session.go` `newSessionSource` 传 `LSP:`——GUI 当前**无 LSP 客户端**（`cmd/gide`
  只为 TUI 建），所以 GUI 侧 `LSP` 注入 nil 或一个惰性 source；本步只**打通投影通路**：
  `Frame()` 填 `Diagnostics: s.host.LSPDiagnostics()`、`Status.LSP` 填 `host.LSPState()`。
- GUI 无 LSP 时 `Diagnostics` 恒空、`Status.LSP == LSPOff`，与现状一致；将来 GUI 接 LSP
  客户端时只需注入 `LSP`，渲染层零改动。

### G7d · 验证 + 落档

- 单测：`LSPPoller` 的陈旧丢弃（编辑后旧批次不覆盖）、缓存去重（同批次不重复发信号）、
  Java off 零 goroutine、`Close` 取消轮询；沿用 `fakeLanguageServer` 的语义在核心侧复刻一个假 `Activator`。
- TUI 既有测试（`TestLanguageServerPollsActivationAndDiagnostics` 等）必须**不改断言**仍绿——
  它们钉的是用户可见行为（状态栏标签、诊断 notice、编辑后缓存重拉）。
- `make check` + `check-gui` + `-race` 全绿；ADR-0015 §后果的「剩余待做」勾掉 LSP 一项。

## 被否方案

| 方案 | 否决原因 |
|---|---|
| 把整个 `pollLanguageServer`（含线程编排）原样搬进核心 | 陈旧判定的 `current` 必须读适配器 UI 线程上的编辑器；核心拿不到也不该拿。改用「适配器推送当前文档」解耦（G7a） |
| 核心直接产出 build+LSP 合并后的最终诊断 | 越权吃掉 build 所有权（build 在 `internal/build`/适配器）；核心只拥有 LSP 那一半 |
| 核心拥有 LSP 进程生命周期（spawn/kill） | 进程归 `cmd/gide`（`newLanguageServer`），且远程模式是代理；核心只轮询注入的句柄，与 G6 `GitStatusSource` 注入同构 |
| GUI 本步就接真实 LSP 客户端 | GUI 尚无编辑面/无客户端注入点；本步只打通 `Frame.Diagnostics` 投影通路，接客户端是后续独立阶段 |
| 激活也搬进核心轮询器 | 激活失败要弹模态（交互），且激活是一次性动作非轮询；留在适配器启动路径，核心只报状态 |
| 等 TUI/GUI 都成熟再一次性下沉 | 中间态无法验证、回滚粒度变整块，违反 ADR-0014 分阶段纪律（G6 已证伪） |

## 后果

- **正面**：LSP 轮询/缓存/陈旧判定单一实现，两适配器共享；GUI 获得 `Frame.Diagnostics`
  通路；与 G6 同构，维护者只需懂一个模式。
- **契约冻结**：`Host` 新增 `StartLSPPoller/LSPDiagnostics/LSPDiagnosticsChanged/LSPState/
  SetCurrentDocument` 与 `HostOptions.LSP/LSPDocuments`；`viewmodel.Frame.Diagnostics`
  从「未接」变为「已接」。均为新增/接线，不改既有字段语义。
- **负面/代价**：TUI 的 `revisions` 字段易主到 Host，`refreshEditorDiagnostics`/`syncDocument`
  改道；`Documents.Sync` 的调用方从 TUI 变为核心轮询器，需确保**无双 didChange**（G7b 重点）。
- **谁需要知道**：`internal/ui/language_server.go`、`internal/ui/build.go`（诊断合并）、
  `gui/session.go`（Frame）、`cmd/gide`（LSP 注入点不变）。

## 回滚

按阶段逆序 `git revert`，无数据迁移：

- G7d/G7c/G7b/G7a 各自独立提交，可单独 revert；
- 核心回滚 = 删 `lspsync.go`、`HostOptions` 去 `LSP/LSPDocuments`、`Host` 去 LSP 五方法；
- TUI 回滚 = 恢复 `pollLanguageServer` 与自持 `revisions`/`documents.Sync`；
- 回滚后 TUI 行为与 G6 一致，GUI `Frame.Diagnostics` 回到空。

## 执行记录

- [x] G7a 核心 `LSPPoller` + Host 接线（2026-12-19）
  - 新增 `internal/core/session/lspsync.go`：`LSPPoller`（`SetCurrentDocument` 推送模型、
    `pollOnce` 纯函数、`LSPState/LSPChanged/Diagnostics/DiagnosticsRevision/DiagnosticsChanged`
    水平信号、`StartLSP` 惰性启动）。激活不在轮询器内（留在适配器启动路径）。
  - `Host` 接线：`HostOptions.LSP/LSPDocuments/LSPRevisions`；`StartLSPPoller`（幂等）、
    `LSPDiagnostics/LSPDiagnosticsRevision/LSPDiagnosticsChanged/LSPState/LSPActivationState/
    LSPChanged/SetCurrentDocument/LSPRevisions`；`Start` 在会话 context 上拉起轮询器。
  - 测试 `lspsync_test.go`：接受批次（raw 缓存 + 投影 + 信号一次）、陈旧丢弃（编辑中竞态、
    切文档）、Ready 前不取、Java off 零 goroutine、nil 安全、Host 接线/幂等/off 诚实。
  - 验证：`go test -race ./internal/core/session/` 全绿；`lint-boundary.sh` ok；`go build ./...` ok。
  - **本步为纯增量**：两个适配器尚未改道（G7b/G7c），既有 TUI/GUI 测试零改动。
- [x] G7b TUI 删轮询循环、改读 Host、推送当前文档（2026-12-19）
  - 删 `pollLanguageServer` 与 `Run` 里对应的 worker；`activateLanguageServer` 保留
    （激活 + 模态是交互）。`mirrorLSP` 改读 Host 两个水平信号，**修复水平信号吞没**：
    状态与诊断在同一 `pollOnce` 内先后发信号，单个 `select` 只消费其一、循环重新捕获
    新鲜通道对后被吞的一路永远不再触发（状态标签与波浪线双双不刷新的根因）。改为
    「任一信号唤醒 → 从 Host 当前事实重建两者」，与哪路先唤醒无关。
  - `syncDocument`/编辑回调改经 `host.SetCurrentDocument` 推送当前文档；`Documents.Sync`
    改由 Host 轮询器统一喂（避免双 didChange）。`refreshEditorDiagnostics` 的 LSP 半边
    改读 `host.LSPRevisions().Cache()`，build 半边不动。`revisions` 字段易主到 Host。
  - 核心轮询器去掉 Ready 门：状态照旧镜像，但取诊断不再以 Ready 为条件（Importing 期间
    发布的批次也必须被接受，否则搁浅）。`TestLSPPollerWaitsForReady` 改名为
    `TestLSPPollerFetchesRegardlessOfActivationState` 并钉新契约。
  - 验证：`go test -race ./internal/ui/ ./internal/core/session/` 全绿。
- [x] G7c GUI 接 `Frame.Diagnostics` / `Status.LSP`（2026-12-19）
  - `gui/session.go` `Frame()` 填 `Diagnostics: s.host.LSPDiagnostics()`、`Status.LSP =
    s.host.LSPState()`；`Open` 后经 `pushCurrentDocument` 把打开文档推给会话。
  - GUI 无 LSP 客户端注入点（lint 规则 8 禁 `internal/lsp`），故当前 `Diagnostics` 恒空、
    `Status.LSP == LSPOff`，与现状一致；将来注入客户端渲染层零改动。
  - 测试 `TestSessionSourceReportsLSPOffWithoutAClient` 钉住该诚实零值契约。
  - 验证：`cd gui && go test ./...` 全绿、`go build` ok。
- [x] G7d 验证 + 落档（2026-12-19）
  - `check`（toolchain + boundary lint + test + vet + build）全绿；`check-gui` 等价
    （vet + test + build）全绿；`-race` 全绿。ADR-0015「剩余待做」LSP 项已勾掉。