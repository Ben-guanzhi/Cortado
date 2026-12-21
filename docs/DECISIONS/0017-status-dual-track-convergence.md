# ADR-0017：状态双轨收敛（G8）

- 状态：implemented（G8a/G8b 2026-12-20；G8c 2026-12-21，见 ADR-0018 执行记录）
- 日期：2026-12-20
- 决策者：AI 起草；人类批准方向（参照 ADR-0014/0016「AI 起草、人类批准方向」先例）
- 涉及层级：L2 契约（`internal/viewmodel`）、L3 宿主适配（`internal/ui`、`gui/`）
- 前置决策：ADR-0012（双前端定位）、ADR-0014（服务协调下沉）、ADR-0015（GUI 真会话；G6 把 git 状态下沉）、ADR-0016（LSP 所有权下沉；G7 把 LSP 诊断下沉）
- 关联：ADR-0015 §后果「剩余待做」点名「状态事实仍有两处并存（`viewmodel.Status` 与 `ui/statusbar.Status`，字段名已对齐、来源仍各自计算）……状态双轨收敛另立阶段」——本文就是那个阶段（G8）的裁定与范围。

## 背景

G6（git 状态下沉）与 G7（LSP 诊断下沉）之后，Host 已是「工作区事实」与「LSP 诊断」的单一来源。
但**状态的展示层**仍由两个适配器各自维护，即 ADR-0015 点名的「事实上的双轨」。

### 现状事实（实测，2026-12-20 HEAD `9d450cb`）

| 事实 | TUI（`internal/ui`） | GUI（`gui/`） |
|---|---|---|
| git 分支/修改/ Ahead/Behind | `applyGitStatus`（`git.go:244`）从 `git.RepositoryStatus` 重算；该值由 `gitStatusFromProjection`（`git.go:176`）从 Host 的 `viewmodel.GitStatus` **反转换**而来 | `Frame()`（`gui/session.go:62`）直接读 `host.GitStatus()` |
| LSP 阶段 | `applyLSPState`（`language_server.go:78`）显示细标签 `session.ActivationLabel`（"Importing workspace"/"Failed"）；无 server 时显示 "Java off"（`app.go:164`），初始/默认 "Not connected"（`app.go:119`、`statusbar/view.go:38`） | `Frame()` 显示粗粒度 `viewmodel.LSPState`（"activating"/"failed"/"off"） |
| 状态结构 | `ui/statusbar.Status`（`statusbar.go:8`，`LSP` 是 string） | `viewmodel.Status`（`viewmodel.go:15`，`LSP` 是 `LSPState` 枚举） |

### 三个具体问题

1. **LSP 词汇漂移（真实缺陷）**：同一「LSP 阶段」事实在两个适配器里有两套拼写。TUI 显示
   `Failed`（首字母大写细标签）、GUI 显示 `failed`（小写粗枚举）；TUI 显示 `Java off`、GUI 显示
   `off`。ADR-0012 §4 说 `viewmodel.LSPState` 「拼写即契约」，但 TUI 状态栏实际并未用它——
   契约与实现已经分叉。
2. **git 往返**：Host 的 `viewmodel.GitStatus` → `gitStatusFromProjection` → `git.RepositoryStatus`
   → `applyGitStatus` 重算四个字段。往返的存在理由是事件总线（`GitStatusChanged`）与远端 server
   仍说 `git.RepositoryStatus`、且树的 `SetGitChanges` 需要 `[]git.FileChange`；但**状态栏计数**
   并不需要这条往返。
3. **同字段双结构**：`viewmodel.Status` 与 `statusbar.Status` 约九成字段重叠
   （Branch/Dirty/Modified/Line/Column/Ahead/Behind/Build/Run、Message↔Notice、LSP），各自维护。

### 为什么 G6/G7 没解决这个

G6/G7 下沉的是**事实所有权**（轮询、缓存、陈旧判定），而**展示层**（状态栏文本由谁计算）仍由
各适配器分别做。本 ADR 收敛的是展示层，不再重复下沉事实所有权。

## 决策

把状态展示层收敛到单一来源，分步（G8a–G8c），每步可独立验证、独立回滚。**本 ADR 只裁定方向；
具体实现在人类批准后进行。**

### G8a · LSP 阶段词汇收敛（修真实漂移，建议先做）

- Host 新增 `LSPLabel() string`（加法）：有 activator 时返回
  `session.ActivationLabel(h.LSPActivationState())`，无 activator 时返回共享的「无 Java」措辞。
  Host 可 import `internal/lsp`（lint 规则 5 只禁视图包），细标签在核心计算，两适配器只读。
- `viewmodel.Status` 新增 `LSPLabel string`（加法字段，旧代码忽略即编译，不破坏契约）。
- 两适配器状态栏读 `LSPLabel` 展示、读 `LSPState` 分支。TUI `applyLSPState` 改读 `host.LSPLabel()`；
  GUI `Frame()` 填 `Status.LSPLabel`。
- **「无 Java」措辞统一为 `Java off`**（TUI 现有出厂措辞，比 `off` 更具描述性）；GUI 从 `off`
  改为 `Java off`。这是改进而非回退——`off` 是粗枚举泄漏，从不是面向用户的契约。
- 「尚未检查」统一为 `ActivationLabel(NotChecked)` = `Not checked`；TUI 初始的 "Not connected"
  归并到该措辞（或保留为 Run 前的渲染默认，实现时定）。
- 效果：同一 LSP 阶段在两个适配器只有一套拼写，修掉 `Failed`/`failed`、`Java off`/`off` 漂移。

### G8b · git 状态栏计数直读 Host 投影（小清理）

- `applyGitStatus` 的状态栏四字段（Branch/Modified/Ahead/Behind）改从 `host.GitStatus()`
  （`viewmodel.GitStatus`）直读；`git.RepositoryStatus` 只用于树的文件列表（`SetGitChanges`）
  与冲突检测。
- 事件总线 `GitStatusChanged` 的 payload 仍是 `git.RepositoryStatus`（不破坏契约）；本步只去掉
  「状态栏计数走往返」这条路。
- 注意：此步是结构性清理，不是正确性修复（两来源的数值已一致）。可做可不做；裁定倾向做，
  以消除往返、让「状态栏计数单一来源」成立。

### G8c ·（可选，本轮不做）结构统一

- 让 `statusbar.Status` 携带/嵌入 `viewmodel.Status`，消灭平行结构。改动大：触及 statusbar 包
  公共 API、TUI 全部状态写入点与大量测试断言。**本轮不做**；G8a/G8b 稳定后另行评估。

## 被否方案

| 方案 | 否决原因 |
|---|---|
| 收敛到 `viewmodel.LSPState` 粗枚举（TUI 放弃细标签） | 丢失 "Importing workspace" 等用户可见进度信息，是 UX 回退；且 `viewmodel.LSPState` 是分支契约而非展示契约 |
| GUI import `internal/lsp` 自行计算细标签 | 违反 boundary lint 规则 8/9（GUI/viewmodel 不得依赖 LSP 协议）；细标签必须在核心计算、适配器只读 |
| 删 `GitStatusChanged` 事件、两适配器直读 Host | 破坏已冻结事件契约（远端 server、contract_test 都依赖）；且树仍需 `git.RepositoryStatus` 文件列表 |
| 本轮连 G8c 结构统一一起做 | 改动大、触及冻结 viewmodel 字段与大量测试，回滚成本高；违反 ADR-0014 分阶段纪律 |
| 等 TUI/GUI 都成熟再一次性收敛 | 中间态无法验证、回滚粒度变整块（G6/G7 先例已证伪） |

## 后果

- **正面**：同一 LSP 阶段 / git 事实在两个适配器只有一套拼写与一个来源，消除 `Failed`/`failed`
  漂移；状态栏计数不再走 git 往返。
- **契约变更**：`viewmodel.Status` 新增 `LSPLabel`（加法）；`Host` 新增 `LSPLabel()`（加法）。
  不改既有字段语义，事件契约不变。
- **负面/代价**：GUI「无 Java」显示从 `off` 改为 `Java off`（用户可见，需写 CHANGELOG）；
  TUI `applyLSPState` 改道。
- **谁需要知道**：`internal/ui/language_server.go`、`internal/ui/app.go`（初始 statusState）、
  `gui/session.go`（Frame）、`internal/viewmodel/viewmodel.go`、`internal/core/session/host.go`。

## 回滚

按阶段逆序 `git revert`，无数据迁移：

- G8a 回滚 = 删 `Host.LSPLabel()` 与 `viewmodel.Status.LSPLabel`，两适配器恢复读 `LSPState`/`activationLabel`；
- G8b 回滚 = 恢复 `applyGitStatus` 从 `git.RepositoryStatus` 重算；
- 回滚后 TUI/GUI 行为与 G7 一致。

## 执行记录

- [x] G8a LSP 词汇收敛（2026-12-20）
  - `Host.LSPLabel()`：有 activator 返回 `ActivationLabel(LSPActivationState())`，
    无 activator 返回共享的 "Java off"。`viewmodel.Status` 新增 `LSPLabel string`
    （加法，旧夹具默认空即惰性）。
  - TUI：`newIDE` 初始 `statusState.LSP = host.LSPLabel()`；`applyLSPState` 改收
    **权威状态**（`session.Activate` 的 `result.State` / 启动时 live server / 镜像时
    `host.LSPActivationState()`）再经 `session.ActivationLabel` 投影。修复了
    「激活失败首帧显示陈旧阶段」：轮询器缓存的 `LSPLabel` 在失败瞬间尚未 tick，
    故读权威状态而非缓存；拼写仍与 `Host.LSPLabel` 同源，两适配器不漂移。
  - GUI：`Frame()` 填 `Status.LSPLabel = host.LSPLabel()`；`statusBarText` 改显
    `LSPLabel`（原为粗枚举 `LSP`）。无 client 时显示 "Java off"（原为 "off"）。
  - 测试：`viewmodel/status_test.go` 惰性断言纳入 `LSPLabel`；`gui/source_test.go`
    `TestStatusAndGitReachTheBar` 改钉 "Ready"。`internal/ui` 全绿（含
    `TestLanguageServerFailureUpdatesStatusAndShowsDetails`）、`gui` 全绿、`-race` 全绿。
- [x] G8b git 计数直读 Host（2026-12-20）
  - `applyGitStatus` 状态栏四字段（Branch/Modified/Ahead/Behind）改读
    `host.GitStatus()` 投影；`git.RepositoryStatus` 仅用于树文件列表与冲突检测。
    无 Host 时（理论上不存在）回退事件 payload。事件契约不变。
- [x] G8c 结构统一（2026-12-21 落地；裁定与执行记录见 ADR-0018）