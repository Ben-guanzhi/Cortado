# ADR-0014 · 服务协调下沉到 `internal/core/**`

- 状态：accepted
- 日期：2026-12-16
- 决策者：AI 起草（第 2 步抽取），人类批准方向（"按顺序 1 → 2 → 3"）

## 背景

ADR-0012 把产品定为「无头核心 + 两个薄适配器」，第 1 步已经跑通 GUI 骨架
（`gui/` 嵌套模块 + `internal/viewmodel`），但**核心还没有真正独立**：
`internal/ui` 里混着大量与 tview 无关的服务协调代码。实测盘点（2026-12-16，
`internal/ui` 39 个生产文件）：

| 文件 | 行数 | 性质 |
|---|---|---|
| `app.go` | 663 | 一半是编排（文档同步、诊断状态机、动作分发），一半是 tview 布局 |
| `git.go` | 636 | git 服务轮询 + 五个弹窗渲染 |
| `editor/editor.go` | 567 | 缓冲协调（可下沉）+ `SetTheme` 直通（渲染） |
| `search.go` | 375 | 文件遍历/排序（可下沉）+ QuickPick 渲染 |
| `run.go` | 374 | 运行配置加载/保存（可下沉）+ 弹窗 |
| `navigation.go` | 311 | LSP 位置换算（纯函数，可下沉）+ 补全弹窗 |
| `language_server.go` | 164 | LSP 激活/轮询/诊断转换（可下沉） |
| `document_sync.go` | 127 | `documentSync` 状态机（纯逻辑，必然要下沉） |

关键阻塞点：`documentSync`、`projectFiles`、`convertDiagnostics` 全部引用
`internal/ui/editor` 的 `Position` / `Diagnostic` / `FileAccess`，而
`internal/ui/editor` 的 `editor.go` 又 import `internal/ui/theme`（→ tcell）。
所以任何 `core/*` 包一旦复用这些类型，就会把 tcell 拖进核心，直接违反宪法第 2 条。

## 决策

1. **核心包位置**：新增 `internal/core/project` 与 `internal/core/session`
   （与已有 `internal/lsp`、`internal/git`、`internal/spring` 同级，`core/`
   只表达"两个适配器共享"这一层含义，不改变既有包）。
2. **中立词汇表下沉到 `internal/editor-core`（包名 `core`）**：
   `Position`、`Severity`、`Diagnostic`、`FileInfo`、`FileAccess`、
   `LocalFileAccess` 移入 `internal/editor-core/model.go`；
   `internal/ui/editor` 用类型别名再导出，调用点零改动（复用 P0-2 的
   `theme.Token = syntax.Token` 手法）。
3. **核心只通过接口与适配器对话**：`core/session` 定义
   `type Buffer interface { Path() string; Text() string; CursorPosition() core.Position }`，
   由 `*editorui.Component` 结构化满足；`core/project` 只依赖 `context` + `os`。
   核心**不得** import `gide/internal/ui/**`、`tview`、`tcell`（新增 lint 规则 5 强制）。
4. **适配器保留渲染**：状态栏文案、弹窗、`tview` 布局、`Status` 结构的可见字段
   仍由 `internal/ui` 决定；核心只产出"事实"（当前文档、诊断集合、项目文件集）。
5. **契约冻结不变**：本 ADR 不改任何 Action id、事件名、配置字段、`remote.*` 常量、
   pluginproto 消息。抽取是纯搬移 + 接口化。

## 抽取清单（按阶段，file:line 为 2026-12-16 HEAD 实测）

### 阶段 2.1（已完成，随本 ADR 落地）

- 新增 `internal/editor-core/model.go`（中立类型 + `LocalFileAccess`）。
- `internal/ui/editor/editor.go` 改为别名（`Position`、`Severity`、`Diagnostic`、
  `FileInfo`、`FileAccess`、`LocalFileAccess` 及两个 Severity 常量）。
- 验证：`go build ./...`、`go vet`、`editor-core`/`ui/**`/`remote`/`cmd/gide` 测试全绿。

### 阶段 2.2 `internal/core/project`（已完成）

新增 `internal/core/project/project.go`：`Files`（预算 `EntryBudget = 50000`、
跳过 `target`/`node_modules`/`.git` 等 13 个目录、返回排序后的相对 slash 路径）、
`Source` 接口、`NewLocalSource`。搬移（纯逻辑，无 tview）：

- `search.go:58 projectFiles`、`:109 isSkipAll`、`:116 FileSource`、
  `:121 newLocalFileSource`、`:129 localFileSource.List`
- `search_test.go` 的三个 `TestProjectFiles*` 一并搬到
  `internal/core/project/project_test.go`，并新增缺目录、非目录 root、
  `Source` 一致性四个用例
- `internal/ui/search.go` 只保留 `type FileSource = project.Source` 与一个
  构造转发，`showSearchEverywhere` 改调 `project.Files`
- 顺带修掉旧实现用 `strings.Contains(err, "SkipAll")` 判定截断的写法，改用
  `errors.Is(err, fs.SkipAll)`
- `navigation.go:267 statDefinitionSource`（只用到 `FileAccess`）—— 留给 2.3
- `settings.go:214 showRecentProjects` 的**数据部分**（最近项目读取/校验），
  弹窗留在适配器

不搬：`search.go:138/145 rankSearchEntries*`（依赖 `KeyRouter` 的 label 与
`PluginCommand`，属于适配器编排）、所有 `show*` 弹窗。

### 阶段 2.3 `internal/core/session`

- `document_sync.go` 全文件：`documentSync`（:22）、`syncDocument`（:30）、
  `update`（:50）、`applyLocked`（:62）、`languageID`（:99）、
  `characterColumnToUTF16`（:114）、`lspPosition`（:136）
- `language_server.go:46 activateLanguageServer`、`:68 pollLanguageServer`、
  `:111 applyLSPState`、`:116 activationLabel`、`:137 convertDiagnostics`、
  `:157 utf16ColumnToCharacter`
- `app.go:606 resetDocumentDiagnostics`、`:614 invalidateDocumentDiagnostics`
  及其持有的 `documentRevision`/`serverRevision`/`editorDiagnostics`/
  `serverDiagnostics`/`serverDocumentPath` 字段（诊断状态机）
- `navigation.go:153/176/188` 位置换算纯函数、`:98 applyCompletion`

### 阶段 2.3 收尾（2026-12-16 追加，GUI 会话提案解锁前置）

2.3 的清单里剩下的三处（诊断状态机、激活/轮询骨架、状态文案）已搬完，
新增三个文件与一个适配器改动：

| 新文件 | 内容 | 搬走了什么 |
|---|---|---|
| `core/session/revisions.go` | `Revisions`（`Bump`/`Invalidate`/`Revision`/`Cache`） | `ui/app.go` 的 `documentRevision` 计数 + `diagnostics session.Cache` 字段；两者合并为一个类型，因为它们回答同一个问题 |
| `core/session/activator.go` | `Activator`、`Snapshot`、`Activate`、`ActivationLabel`、`PollInterval`、`PollStale`、`DocumentURI` | `ui/language_server.go` 的 `activateLanguageServer` 判定、`activationLabel`、`languageServerPollInterval`、轮询里的“批次是否已过时”内联判定 |
| `core/session/merge.go` | `MergeDiagnostics` | `ui/build.go` 的 `mergeDiagnostics`（build + server 两路去重） |

适配器侧现在是**纯转发**（符合本 ADR 的回滚承诺）：

- `activationLabel` → `session.ActivationLabel`
- `convertDiagnostics` → `session.ConvertDiagnostics`（原有）
- `mergeDiagnostics` → `session.MergeDiagnostics`（`ui/build_test.go` 改为直接断言共享实现）
- `languageServerPollInterval` → `session.PollInterval`
- `a.documentRevision` 字段 → `a.documentRevision()` 方法（转发到 `revisions.Revision()`）

三个刻意的取舍，改动时别当成遗漏：

1. **轮询循环仍留在适配器**，核心只提供 `PollStale` 谓词。因为循环要 `queueUpdate`
   跳线程，那是 TUI 专有的；把循环搬进核心就得给核心一个“UI 线程”抽象，属于 ADR-0014
   被否方案里的“为核心再定义一套类型”。谓词是纯函数，测试不需要 ticker/窗口/goroutine。
2. **`editorDiagnostics` 字段删除**，改由 `editorui.Component.Diagnostics()`（新增只读 getter）
   供出结果。理由是合并后的列表只有组件真正持有；适配器再存一份副本就是第二事实源，
   正是本阶段要消灭的东西。`ui/build_test.go` 因此改为读 `ide.activeEditor.Diagnostics()`。
3. **`PollStale` 不比 `Text`**：`Text` 是给 `Sync` 用的，编辑的唯一信号是 revision。
   `TestPollStaleIgnoresTextEditsThatDidNotBumpTheRevision` 把这条写死，免得后来人以为
   它已经覆盖了文本变化。

**验证（2026-12-18 补齐；改动当时 shell 不可用，是事后验证的）**：

```sh
GOWORK=off go vet ./internal/core/session ./internal/ui        # clean
GOWORK=off go test -count=1 -race ./internal/ui                # ok, 34.8s
GOWORK=off go test -count=1 ./internal/core/session            # ok（14 个新夹具全过）
GOWORK=off go test -count=1 -p 2 ./...                         # 全仓绿
./scripts/lint-boundary.sh                                     # boundary lint: ok
cd gui && GOWORK=off go test -count=1 ./...                    # ok, 12.2s
```

补验证时发现并修掉三处真错（不是文档问题，是编译错）：`language_server.go` 重复声明
`languagePoller.Sync`、`session.PollInterval` 漏加进核心、`pollLanguageServer` 末尾
悬空的 `err`。教训：**没有 shell 时只能靠肉眼比对类型兼容性，那不等于编译通过**——
`editorui.Diagnostic = core.Diagnostic` 是别名这类结论我推对了，但重复声明和漏加常量
肉眼没看出来。

另记：`internal/spring` 的 `TestRunnerReportsDevtoolsChanges` /
`TestRunnerCleansChildProcessTree` 在全仓并发跑时会超时（10s 上限），单独跑或 `-p 2`
都过。该包本轮未改动，属既有负载敏感 flaky，不是 2.3 的回归。

### 阶段 2.4 收尾

- `git.go:59 startGit`、`:80 pollGit`、`:93 consumeGitEvents`、`:127 refreshGit`
  的轮询骨架（服务本身已在 `internal/git`）评估下沉；**本轮不做**，避免与
  2.2/2.3 交叉。
- 适配器只剩：`handleAction` 分发、`rebuildBody`、`currentFocus`、`setNotice`、
  弹窗与主题。

## 被否方案

- **把 `internal/ui` 整个改名为 `internal/tui` 再抽核心**：一次性 3720 行搬移，
  无法分阶段回滚，且会让 GUI 骨架在中间态编译失败。
- **核心直接 import `internal/ui/editor`**：会把 tview 拖进核心，违反宪法第 2 条；
  也不满足 "GUI 不依赖 TUI 代码" 这条验收。
- **为核心里再定义一套 `Position`/`Diagnostic`**：两套同名类型迫使每个边界写转换，
  且容易在两份定义间漂移；别名方案零转换、零调用点改动。
- **现在就抽 `core/build`、`core/run`**：它们与弹窗/控制台渲染耦合更紧，
  收益低、风险高；等 2.2/2.3 稳定后再按同一手法推进。

## 后果

- 正面：TUI 与 GUI 共享同一份文档同步/诊断/文件集逻辑；`core/session` 可被
  GUI 直接调用，`viewmodel` 只做投影；核心包可单独测试（无 tcell 依赖）。
- 负面：多一层间接（接口 + 别名）；`internal/editor-core` 承担了"共享词汇表"
  与"高亮引擎"双重职责，包名略显宽泛，但避免了新包。
- 需要知道的人：后续改 `internal/ui` 的贡献者（新逻辑先问"这是核心还是渲染"）；
  新增 `core/*` 包必须过 lint 规则 5。

## 回滚

每个阶段一次提交，独立可回滚：

- 2.1 回滚 = 删除 `internal/editor-core/model.go`，把类型定义搬回
  `internal/ui/editor/editor.go`；
- 2.2/2.3 回滚 = 删除对应 `core/*` 目录并把函数搬回原文件（别名与接口都不改
  行为，回滚不需要动适配器）。

**2.3 收尾的回滚额外一步**：`Revisions` 把计数器与诊断缓存合为一个类型，
所以回滚时 `ui/app.go` 要同时恢复三个字段（`editorDiagnostics`、`documentRevision`、
`diagnostics session.Cache`）并把 `a.documentRevision()` 的 5 处调用改回字段访问；
`editorui.Component.Diagnostics()` getter 可留着（无调用方不影响编译）。
