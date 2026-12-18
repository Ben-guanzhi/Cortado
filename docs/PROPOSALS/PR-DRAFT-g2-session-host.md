# PR 草稿：core/session 补 Host 门面骨架（G2）

> **状态：草稿，未提交。** 这份文件只是把 PR 描述按
> `.github/pull_request_template.md` 的骨架写出来供审阅，**不是提交**。
> 提交边界仍未定（见文末「为什么没提交」）。
>
> 起草：2026-12-18 · 依据：ADR-0015 §7 G2 + §G2 执行记录

---

类型：feat

<!-- 一次 PR 只解决一件事。本草稿只覆盖 G2；2.3 收尾、G1a、G1b 属于其它 PR。 -->

## 功能点

**新增 `internal/core/session/host.go`（会话门面）**

- `Host` / `NewHost(root, HostOptions)`：会话门面，命名依 ADR-0015 §3 裁定
  （`Core`/`Session`/`Workspace` 三候选均被否，理由见该节）；lint 规则 10 强制。
- `Start(ctx) error`：读项目文件集并转入 Ready。
  - 走 `project.Files`（默认 `project.NewLocalSource`，可注入 `HostOptions.Source`）；
  - **I/O 失败不是致命的**：记下错误、留一棵空树、`Err()` 仍可取，UI 能显示
    「没有文件 + 原因」而不是崩掉（与 `project.Files` 对非目录 root 的容忍一致）。
- `Close(ctx) error`：幂等关闭，第二次调用不再跑关闭工作。
  - 幂等是硬要求：关闭常从两处被调（动作处理器 + teardown），跑两次就是杀两次进程；
  - `CloseTimeout = 3s` 兜底，超时返回 `ErrCloseTimeout` 且**仍标记为已关闭**
    （卡死的子进程不能拖住编辑器不退出）。
- `State() HostState`：5 相（`opening`/`ready`/`closing`/`closed`/`failed`）+
  `String()`。零值是 `opening`，所以「构造了但没 Start」不会报一个没发生过的阶段。
- `Root()` / `Project()` / `Err()` / `Tree()` / `Refresh(ctx)`。
  - `Refresh` 失败的语义是「保留旧树」而不是清空窗口——瞬时错误不该让界面变白。
- `HostOptions.CloseWork`：G3 挂 `didClose` / LSP 进程 / WaitGroup 的接口位，G2 为空。

**新增 `internal/core/session/tree.go`（文件集 → 树投影）**

- `FileTree` / `BuildTree(root, files)` / `Nodes()` / `View(...)` / `RootName(root)`。
- `Nodes()` 把 `project.Files` 的**扁平文件列表**压成 `viewmodel.Tree` 要的
  pre-order 行。**目录行由路径前缀合成**——文件列表里没有目录条目，而树必须有。
- `Nodes()` 是纯函数、无锁、无 I/O：同样输入永远同样输出，两个适配器与 golden
  测试无需协调即可一致。
- `View(expanded, cursor, open)` 应用折叠状态；**折叠状态不进 `FileTree`**，因为
  它是每窗口 UI 状态，不能住在核心的文件集里。

**明确不做（留给 G3）**

- `Host.Frame()` **不在本 PR**。ADR §7 把 G2 写成「`Host` 骨架（`Start/Close/State`）」，
  而 `Frame()` 需要文档窗口与诊断，那些 G3 才下沉。现在加就得为「还不会有的字段」
  造假值。`Host.Frame` 仍是**冻结名**，只是实现待 G3。
- 没有 `Window` / `OpenDocument` / `SaveDocument`：那些仍在 `internal/ui/editor`。
- **`internal/ui` 零改动**（见下「纪律自查」）。

## How it was verified

本机：windows/amd64，go1.27.4，`GOWORK=off`（Cortado 不进 `go.work`）。

```
$ mingw32-make check
toolchain: ok (go1.27.4, go.mod requires 1.26.0)
./scripts/lint-boundary.sh
boundary lint: ok
GOWORK=off go test -count=1 -timeout 300s ./...
ok  	... 31 个包全 ok（含 internal/core/session 6.983s）
GOWORK=off go vet ./...          # clean
GOWORK=off go build ./...        # clean

$ mingw32-make check-gui
boundary lint: ok
ok  	gide/gui	4.645s

$ mingw32-make smoke
native smoke: windows/amd64
--- PASS: TestIDEFirstFrameUnder300ms (0.00s)
--- PASS: TestDocumentSyncOpensChangesAndCloses (0.01s)
--- PASS: TestNativeSmokeCompletionAndDefinition (0.03s)
--- PASS: TestComponentOpenEditUndoAndSave (0.01s)
--- PASS: TestComponentFindAndReplace (0.01s)
--- PASS: TestComponentTabCursorAndDiagnostics (0.01s)
--- PASS: TestEditorViewDrawsGutterDiagnosticsAndTokens (0.01s)
--- PASS: TestComponentCloseStopsHighlightWorker (0.01s)
native smoke passed: windows/amd64 (15054848 bytes)

$ mingw32-make bench
  PASS binary-size        15054848 (budget <= 52428800)
  PASS cold-start             53 (budget <= 100)
  PASS first-frame             0 (budget <= 300)
  SKIP steady-memory (requires /usr/bin/time -v + script; Linux measurement)
```

**G2 自己的夹具（23 个）**

```
$ GOWORK=off go test -count=1 -race -run 'TestHost|TestNodes|TestView|TestEmptyTree' ./internal/core/session
15 Host + 8 tree 全 PASS（-race）
```

CI 口径对齐（CI 跑 ubuntu + `-race`，本机是 windows）：

```
gofmt -l .                          → all clean
go vet ./...                        → clean
go test -race -count=1 -p 2 ./...   → 全仓绿
```

平台可移植性（CI 是 ubuntu，我只有 windows）：

- `tree.go` 只用 `path` 包（slash 语义），**结构上就是可移植的**；
- `host.go` 只在 `absRoot` 用 `filepath.Abs`，而夹具断言的是 `Root != ""`
  而非具体值，所以 ubuntu 上不会因盘符差异挂掉；
- `core/session` 依赖 CGO 的 tree-sitter forest，**无法交叉 vet 到 linux**
  （`GOOS=linux go vet` 报 build constraints exclude），所以这一条是**代码审查
  结论而非实测**。CI 会真正验证。

### 证据表对应项

| 改动类型 | 证据 |
| --- | --- |
| 纯重构（门面 + 投影，无可见行为变化） | 见上「全量测试输出」。**G2 是纯新增**：`Host`/`FileTree` 目前没有任何调用方，TUI 与 GUI 都还没接（G4 才接），所以「无可见行为变化」是结构事实，不是承诺 |
| 性能 | bench 三项 PASS 一项 SKIP；无 before/after 对比，因为**本 PR 没有可测的运行时路径**（无调用方）。`internal/core/session` 新增的开销为 0 |
| 文档/脚本 | 改动 `docs/DECISIONS/0015-gui-real-session.md`（§7 表格标 G2 已落地 + 新增「G2 执行记录」节）；所跑命令见上 |

### 已知未验证项（诚实披露）

- `steady-memory` 预算本机 SKIP（需 Linux `/usr/bin/time -v`）。CI 会真正执行。
- CI 只在 ubuntu 上跑，我没法在本机复现；上面的 `GOOS=linux go vet` 因 CGO 失败。
- **`internal/spring` 的两个测试**（`TestRunnerReportsDevtoolsChanges` /
  `TestRunnerCleansChildProcessTree`）曾在高并发全仓跑时超时，单跑与 `-p 2` 均通过。
  本轮 `make check` 与 `-race` 全仓都过了，未复现。**该包本 PR 未改动**，
  属既有负载敏感 flaky，不在本 PR 范围。

## 决策

- **ADR-0015**（GUI 接入「真会话」的接线契约）§3 门面命名、§7 阶段表 G2、
  以及新增的「G2 执行记录」节。
- 前置：ADR-0012（双前端定位）、ADR-0013（Gio 选型）、ADR-0014（核心下沉，
  其 §阶段 2.3 收尾是本 PR 的依赖）。

### 宪法自查表（AGENTS.md / `.agents/skills/pr`）

- [x] 无 tview/tcell import 进入纯逻辑包——`host.go` 只依赖
      `context`/`errors`/`fmt`/`path/filepath`/`sync`/`time` +
      `internal/core/project` + `internal/viewmodel`；`tree.go` 只依赖
      `path`/`sort`/`strings` + `internal/viewmodel`。两边都零视图依赖，
      `./scripts/lint-boundary.sh` 规则 5 通过
- [x] 新增 goroutine 有退出路径——`runWork` 的两个 goroutine 都在返回前
      `close(done)` 或经 `stopWork()` 取消；`Close(ctx)` 路径有
      `TestHostCloseIsIdempotent` / `TestHostCloseBoundsAWedgedWorker` /
      `TestHostCloseKeepsACallersDeadline` 三个用例
- [x] 无跨仓依赖、无 scope creep——G2 只碰 `internal/core/session` 两个新文件
- [x] 影响定位/架构的取舍已写入 `docs/DECISIONS/`——ADR-0015
- [ ] **CHANGELOG 条目未加**——见下「还差什么」

### 纪律自查（ADR-0015 §7）

> 「G2 之前不改 `internal/ui` 一行」

已核实，不是口头承诺：

```
$ find internal/ui -name '*.go' -newermt '-60 minutes'
（空）
```

本轮改动的文件只有四个，全部是新文件：

```
internal/core/session/host.go
internal/core/session/host_test.go
internal/core/session/tree.go
internal/core/session/tree_test.go
```

## 写测试时被抓出的三个真问题

都不是「测试写错了」，是实现的 bug：

1. **`Close` 泄漏 goroutine**。初版超时只停止「等待」，worker 继续活着——每次
   `Close` 漏一个。改为超时后 `stopWork()` 取消 worker 自己的 context，且
   `ErrCloseTimeout` 记进 `Err()` 而不是被吞掉。
2. **`Close` 传错 context**。把调用方的 ctx 当 session ctx 传给了 worker，于是
   `TestHostCloseStopsTheSessionContext` 直接报「CloseWork saw a live context」。
   `runWork` 因此拆成 `bound`（等多久）与 `session`（给 worker 什么信号）两个参数。
3. **`path.Clean("//") == "/"`** 逃过了空路径守卫，产出一行空名字的目录行。
   改为按 segment 拆分后判空。

另：`RootName` 用 `path.Base`（slash-only）而 TUI 的 `filetree` 用
`filepath.Base`。夹具原本写 `C:\w\cortado → cortado`，**实测失败**。没有改实现去
迁就它——那会让核心去猜分隔符（远程项目在任何主机上都可能回传 slash 路径）。
改为钉住「反斜杠 root 原样透传」并在注释里说明，把这个差异留成显式记录。

## 回滚

删 `internal/core/session/{host,tree}{,_test}.go` 四个文件即可。**无调用方依赖
它们**——G2 是纯新增，TUI 与 GUI 都还没接。`make check` 与 `check-gui` 应恢复绿。

---

## 为什么没提交（给审阅者）

验证已齐，但**提交边界不成立**，这不是验证能解决的：

1. `internal/core/` **整个是 untracked**。git 看到的是「一批新文件」，不是
   「2.3 那批 + G2 这批」。ADR-0014/0015 承诺的**逐阶段 revert** 要成立，前提是
   每阶段一个 commit；现在 2.3 / G1a / G1b / G2 / viewmodel / syntax / gui 全堆在
   未提交状态，边界只能靠文件名猜，不能靠 git 证明。
2. 23 个已跟踪文件的改动里有大量不是本轮的：`internal/syntax` 抽取、
   `internal/ui/theme/theme.go` 163 行重写、`remoteserver/server.go`、
   `AGENTS.md`、`RELEASE_CHECKLIST.md`。把它们打进我的 commit，等于让我认领一批
   我没验证过动机的改动。
3. **只提交 G2 四个文件会造成红 commit**：`core/session` 包里
   `activator.go` / `revisions.go` / `document.go` / `text.go` 还在 git 外面，
   那个包编译不过。

所以三个选项交给人决定：

- **A**（推荐）：按阶段自己切，我只提供每阶段该含哪些文件的清单；
- **B**：一次性提交，message 写明含此前未提交的 syntax 抽取与 2.3/G1a/G2，
  牺牲逐阶段回滚换 CI 绿；
- **C**：先只做本 PR 描述（即这份文件），提交另议。

## 还差什么

- [ ] CHANGELOG 的 `[Unreleased] / Added` 条目（自查表里唯一没打勾的一项）。
      需要人决定它算哪个版本的特性、以及怎么和已有的 syntax 抽取条目并列。
- [ ] 分支名与 `gh pr create --draft`（AGENTS.md 工作流：Draft 只跑 Linux 检查）。
- [ ] `smoke-lsp`（需 `GIDE_TEST_JAVA` 与 `GIDE_TEST_RUNTIME_ARCHIVE`，本机无）。
      本 PR 没碰 LSP 路径，但 2.3 收尾碰了 `activationLabel`/轮询，那个 PR 需要。
