# ADR-0015：GUI 接入「真会话」的接线契约

- 状态：accepted（人类 2026-12-16 逐条裁定四个待定问题）
- 日期：2026-12-16
- 决策者：人类（裁定 ①②③④）+ AI 起草与实测取证
- 涉及层级：L1 共享核心（`internal/core/session`）、L2 契约（`internal/viewmodel`、
  `internal/event`）、L3 宿主适配（`gui/`）
- 前置决策：ADR-0012（双前端定位）、ADR-0013（Gio 选型）、ADR-0014（核心下沉）
- 来源提案：`docs/PROPOSALS/PROPOSAL-2026-12-16-gui-real-session.md`（本文是其裁定节，
  该提案保留为推导过程与事实核对表）

## 背景

ADR-0012 把产品定为「无头核心 + 两个薄适配器」，ADR-0013 选定 Gio，但 GUI 至今画的是
`gui/main.go` 里的 `demoSource`。把它接到真实会话不是「把 TUI 的 `*IDE` 搬进 GUI」，
而是补一层**只读投影**：核心产出事实，`viewmodel` 做 DTO，两个适配器各自渲染。

接线前有四件事悬着，任何一件在实现中途改主意都会变成破坏性返工，所以先裁定、后编码：

1. 事件 payload 里混着 TUI 类型（`theme.Theme` 含 tcell、`git.go` 的私有 `statusError`），
   GUI 若消费就必须 import TUI 或反射；但**改哪些、改到什么程度**没有定论。
2. `viewmodel.Frame` 要不要包含 `Viewport`——这决定分栏/多适配器能否共享同一滚动位置。
3. 会话门面叫什么。`Core`/`Session`/`Workspace` 三个候选在实现前都能过 code review，
   但都与本仓已有词撞车。
4. 接线是否必须等 ADR-0014 阶段 2.3 收尾——2.3 声称搬走的部分实际只搬了一半。

事实基线（2026-12-16，HEAD `e44ea6d`，逐条见提案 §11）：

| 论断 | 证据 |
|---|---|
| `core/session` 无文件 I/O | 该包只有 `Documents`(Sync/Ensure/Do)、`Cache`、`text.go` 换算；`Open`/`Save`/`Close` 仍在 `internal/ui/editor/editor.go:106/151/185` |
| 无会话门面 | `internal/core/session` 无 `Host` 类型；生命周期在 `internal/ui/app.go` 的 `*IDE`（`Close` 在 `:351`） |
| `ThemeChanged` payload 是 tcell 类型 | `internal/ui/settings.go:132/184` 发布 `theme.Theme`，消费点 `:66` 直接断言并交给 `applyTheme`（`:77-93` 十几处 `colors.Colors[...]`） |
| `DiagnosticsUpdated` payload 不能改形状 | `remoteserver/server.go:153-160` 把 `[]protocol.Diagnostic` 直接 JSON 序列化 |
| GUI 零订阅事件总线 | 7 处 `Subscribe` 全在 `internal/ui/**`、`internal/remoteserver/**`、`cmd/gide/**` |
| `viewmodel` 在主仓零引用 | `grep gide/internal/viewmodel internal cmd` 无匹配，只有 `gui/**` import |
| 2.3 未完成 | `internal/ui/language_server.go:46/67` 仍是 `activateLanguageServer`/`pollLanguageServer`，`app.go:605/611` 仍是诊断状态机 |

## 决策

### 1. payload 中立化 = 交集最小集 P1/P2/P3（不是全量）

| 阶段 | 事件 | 现 payload | 目标 |
|---|---|---|---|
| **G1b** | `ThemeChanged` | `theme.Theme`（含 tcell） | `viewmodel.Theme` |
| **G1b** | `ProjectOpened` | `string` 路径 | `viewmodel.Project{Name, Root}` |
| **G3** | `DiagnosticsUpdated` | `lsp.DiagnosticsUpdate` | **保留原 payload**，另加 `session.ConvertDiagnostics → []viewmodel.Diagnostic` 投影 |
| — | 其余 9 类 | — | **不改** |

理由分三条，缺一条这个裁定就不成立：

- **GUI 走拉取式，不订阅总线**（见 §3），所以 payload 中立化对 GUI **没有功能价值**；
  它的收益是**结构性的**——防止 tcell 类型渗入契约。因此只改真正会渗入的那三个。
- **其余 9 类本已是中立标量或 TUI 内部细节**（`string`、`git.OperationProgress`、
  `build.BuildOutput`、`keymap.Action` …）。为它们造中立类型等于给每个 TUI 私有类型
  找一个没人用的替身。
- **不引入双轨共存期**：TUI 消费侧已是「类型断言 + `continue`」的写法
  （`settings.go:66-69`、`git.go:112-124`），所以发布侧可以在 G1b 一次换完而不弄坏 TUI。
  双轨会让「哪个 payload 是当前契约」变成运行时问题。

`DiagnosticsUpdated` 单独处理的理由是硬的：`remoteserver` 直接序列化
`[]protocol.Diagnostic`，改形状会破坏远程桥；所以它只能**加投影**，不能换 payload。

**12 类事件名与 payload 表已经落进 `internal/event/contract_test.go`**
（`TestEventPayloadTypes` 记录当前类型、`TestNeutralPayloadsAreRecordedSeparately`
登记 P1/P2/P3 计划）。表**先落、不改**：G1b 只改两个期望值，不动表结构。

### 2. `viewmodel.Frame` 包含 `Viewport`，且所有权不对称

`Frame` 有 `Viewport` 字段。规则是：

- **核心是唯一生产者**：`Frame` 里回显它最后接受的位置；
- **适配器是唯一写入方**：经 `Source.SetViewport`（GUI）/ TUI 等价调用写入，
  因为只有渲染器知道一屏几行；
- **回显即凭据**：下一帧读到的 `Viewport` 是 clamp 后的结果，适配器据此判断写入生效。

不带 `Viewport` 的代价是真实的：分栏或两个窗口会各自维护滚动位置，「同一 buffer
两个位置」变成契约允许的状态。带上它，代价只有一个字段与一次每帧浅拷贝。

### 3. 门面命名：`session.Host` / `NewHost`，包名不变

`type Host interface { Start(ctx) error; Close(ctx) error; Frame() viewmodel.Frame; ... }`，
构造 `NewHost`，位置仍是 `internal/core/session`（ADR-0014 §1 已钉死包位置，
所以只能靠类型名消歧，不能靠改包名）。

| 候选 | 硬伤 |
|---|---|
| `Core` | `internal/editor-core` 的包名**就是** `core`，而 `session/text.go:31` 已经写着 `core.Position`；再加 `session.Core` 会让同一文件里出现 `core.Position` 与 `session.Core` 两个 `core` |
| `Session` | `session.NewSession()` 重复包名（Go 惯例明确反对）；且 `Session` 已被三处占用：`remote.Session`、`ui.RemoteSession`、`cmd/gide` 的 `runProjectSession`/`runRemoteSession` |
| `Workspace` | 语义最大，但它并不只拥有「一个工作区」：它还持有 LSP 进程、构建/运行状态与关闭顺序。叫 Workspace 会让人以为可以把 git/LSP 拆到它外面，反而模糊职责 |

选 `Host` 的理由：它是本仓已有的词（工作区宪法把 `gui/` 与 TUI 都叫宿主适配，
GUI 是 `Host` 的**客户**而非 `Host` 本身，方向不歧义）；与 `editor-core`、
`remote.Session`、`ui.RemoteSession` 都不撞词；不宣称拥有服务，只宣称
「持有并供给一个会话」。

**命名冻结**：`Host`/`NewHost`/`Host.Frame` 一旦进 `core/session` 即契约，改名是破坏性变更。
lint 规则 10 已强制：`internal/core/session` 内不得出现 `type Core|Session|Workspace`
与 `func NewCore|NewSession|NewWorkspace(`。

### 4. G1 拆为 G1a（立即做）与 G1b（等 2.3 收尾）

裁定依据是**文件交集**而非风险偏好：

- **G1a 与 2.3 零交集**：G1a 只动 `internal/viewmodel/**`、`internal/event/**`、
  `gui/**` + 两条 lint 规则；2.3 的待搬面是 `ui/app.go`（诊断状态机）、
  `ui/language_server.go`（激活/轮询）、`ui/navigation.go`。且 `viewmodel` 在主仓
  **零引用**，纯加法对 TUI 是死代码，不存在「弄坏 2.3」的路径。
- **G1b 必然碰 TUI 运行路径**：`ui/settings.go:184` 的 `cycleTheme` 发布
  `theme.Theme`，消费侧 `:66` 断言后交给 `applyTheme`（十几处直接喂 tcell）。
  中立化需要 TUI 侧经 `theme.Resolve`（`theme.go:61`，已存在）反推回 `theme.Theme`。
  编译不会坏，**回归面在运行期**。

所以：G1a 立即做（已完成）；G1b 排在 2.3 收尾之后，因为它在拉取式下对 GUI 无功能价值，
把它塞进有回归风险的工作里性价比最低。

### 5. 推送模型：拉取式 + 事件唤醒（否掉订阅推送）

GUI 每帧调 `Source.Frame() viewmodel.Frame`，事件只用于 `op.InvalidateCmd` 唤醒重绘。

- Gio 本就是「事件循环 → 重绘 → 读状态」，拉取天然无锁竞争、无背压问题、无第二份缓存；
- 拉取把中立化面积从「12 类全量」缩到「P1/P2/P3」，因为 GUI 不消费 payload；
- 推送式需自维护缓存一致性（多一个第二事实源），混合式复杂度最高，首版都不需要。

代价是每帧一次 `Frame()` 调用，缓解方式是 `Frame()` 内部只做浅拷贝 + 窗口切片，
`Window(path, first, rows)` 让适配器**永远拿不到整文件**。

### 6. 关闭顺序写进契约，不留给适配器猜

```
1. 停止输入/事件订阅
2. cancel 会话 ctx（停 LSP 轮询、git 轮询、诊断 ticker）
3. Host.Close(ctx)：didClose → 关 LSP 进程 → 等 WaitGroup
4. 适配器释放渲染资源（GUI: window.Destroy；TUI: terminal.Close）
5. 进程退出（GUI 的 os.Exit(0) 仅在此之后）
```

`Host.Close` 内部 3s 兜底（LSP 杀不掉时记日志并返回 `ErrCloseTimeout`），
避免「退出时卡住」这类最难诊断的问题。

### 7. 阶段划分（每阶段一次提交，独立可回滚）

| 阶段 | 内容 | 依赖 | 状态 |
|---|---|---|---|
| G0 | `gui/source.go` 引入 `Source` 接口，`demoSource` 实现 | 无 | 已落地 |
| G1a | viewmodel V1–V6 + 夹具；event payload 表；lint 规则 9/10；`Source` 收成单个 `Frame()` | G0 | 已落地 |
| G1b | P1 `ThemeChanged` + P3 `ProjectOpened` 中立化（含 TUI 侧转换） | G1a + **2.3 收尾** | **已落地**（2026-12-18，见下） |
| G2 | `core/session` 补 `Host` 骨架（`Start/Close/State`），先只接管项目文件集 | G1a + 2.3 收尾 | **已落地**（2026-12-18，见下） |
| G3 | `Host.Window/OpenDocument/SaveDocument` 从 `ui/editor` 下沉；P2 诊断投影 | G2 | **已落地**（2026-12-18，见下） |
| G4 | GUI 接 `sessionSource`，删除 `demoSource` 生产路径 | G3 | **已落地**（2026-12-18，见下） |
| G5 | 双适配器一致性 golden + 关闭顺序 race 测试 | G4 | **已落地**（2026-12-19，见下） |

**纪律**：G2 之前不改 `internal/ui` 一行；G3 的 TUI 改动必须是「别名 + 转发」，
不允许顺带重构（ADR-0014 的回滚承诺依赖这一点）。

### G1b 执行记录（2026-12-18）

两个事件换成中立 payload，**只改发布点、订阅点与一张契约表**：

| 事件 | 旧 payload | 新 payload | 改动点 |
|---|---|---|---|
| `ThemeChanged` | `theme.Theme`（`map[Token]tcell.Color`） | `viewmodel.Theme{Name, Overrides}` | 发布：`ui/settings.go` 的 `cycleTheme` / `applySetup`（统一经 `themeSelection`）；订阅：`consumeThemeEvents` 用 `theme.Resolve(selection.Selected(), selection.Overrides)` 反推回 tcell 调色板 |
| `ProjectOpened` | `string` 路径 | `viewmodel.Project{Name, Root}` | 发布：`ui/settings.go` 的 `openProject`（经 `projectRef`）、`ui/initializer.go` 的 `openGeneratedProject`；消费：`cmd/gide/main.go` 的 `runProjectSession` 断言 `Root` 后 `resolveProjectPath` |

三个刻意的取舍，改动时别当成遗漏：

1. **`Overrides` 必须随 payload 走**。TUI 发布的是**已解析**的调色板，但契约类型只有
   名称；不带 `Overrides` 的订阅方会丢掉 `config.ThemeColors` 的用户覆盖，颜色静默
   变回内置值。`ui/settings_test.go` 把这条钉死（`keyword=#123456` 必须出现在 payload 里）。
2. **`cycleTheme` 要在 store 更新前抓 overrides**。`JSONStore.Update` 把整份配置换成
   磁盘上的版本回调，若在回调之后读 `a.settingsOptions.config.ThemeColors`，payload 描述的
   可能不是刚刚解析并应用的那套颜色。测试曾因此报 `Overrides: map[string]string(nil)`。
3. **TUI 订阅侧反解失败只提示、不崩**。`theme.Resolve` 报错（手工发布的坏 payload）
   经 `setNotice` 显示，与「坏主题名保持上一套调色板」的既有行为一致。

**验证（全部实跑）**：`./scripts/lint-boundary.sh` ok；`go vet ./...` / `go build ./...`
clean；`go test -count=1 ./internal/ui ./internal/event ./cmd/gide` 全绿（含新增的
payload 类型断言）；全仓 `go test -count=1 -p 2 ./...` 见提交说明。

**G1b 回滚**：把 `event/contract_test.go` 表里两项期望值改回旧类型，`settings.go` /
`initializer.go` / `cmd/gide/main.go` 的 payload 与断言恢复 `theme.Theme` / `string`
即可；`themeSelection` 与 `projectRef` 两个小函数随之一并删除。

### G2 执行记录（2026-12-18）

新增两个文件，**`internal/ui` 零改动**（已用 `find -newermt` 核实：本轮只有
`core/session/{host,tree}{,_test}.go` 四个新文件）：

| 新文件 | 内容 |
|---|---|
| `core/session/host.go` | `Host` / `NewHost` / `HostOptions`；`Start`/`Close`/`State`/`Root`/`Project`/`Err`/`Tree`/`Refresh`；`HostState`（5 相 + `String()`）；`ErrCloseTimeout` / `CloseTimeout = 3s` |
| `core/session/tree.go` | `FileTree` / `BuildTree` / `Nodes` / `View` / `RootName`：把 `project.Files` 的扁平文件集压成 `viewmodel.Tree` 要的 pre-order 行（目录行由路径前缀合成，因为文件列表里没有目录条目） |

三个设计取舍，改动时别当成遗漏：

1. **`Frame()` 不在 G2 里**。ADR §7 把 G2 写成「`Host` 骨架（`Start/Close/State`）」，
   而 `Frame()` 需要文档窗口与诊断，那些在 G3 才下沉。G2 的 `Host` 因此先只供
   `Tree()`/`Project()`；`Frame()` 留到 G3 与 `Window`/`OpenDocument` 一起加，
   否则要为「还不会有的字段」造占位值。**`Host.Frame` 仍是冻结名**，只是实现待 G3。
2. **`Close` 的超时是真的会 cancel worker 的**。初版实现只用超时停止「等待」，
   worker goroutine 会继续活着 —— 每次 Close 泄漏一个。现在超时后 `stopWork()`
   取消 worker 自己的 context，且 `ErrCloseTimeout` 记进 `Err()` 而不是被吞掉。
3. **`Close` 把 session context 交给 worker，不是调用方的 context**。初版传错了，
   于是「Close 是否真的取消了会话」这条断言直接把它抓了出来（`runWork` 因此有
   `bound` 与 `session` 两个参数，职责不同）。

**验证（全部实跑）**：

```sh
gofmt -l internal/ gui/                       # clean
./scripts/lint-boundary.sh                    # boundary lint: ok（规则 10 允许 Host）
GOWORK=off go vet ./internal/...              # clean
GOWORK=off go test -count=1 -p 2 ./...        # 全仓绿
GOWORK=off go test -count=1 -race -run TestHost ./internal/core/session   # 15 pass
GOWORK=off go test -count=1 -race ./internal/ui                            # ok
GOWORK=off go test -count=1 ./internal/viewmodel                           # ok
# GUI（嵌套模块）
cd gui && GOWORK=off go vet ./... && GOWORK=off go test -count=1 ./... && GOWORK=off go build -o ../dist/gide-gui.exe .
```

写测试过程中被夹具抓出的三个真问题（都不是「测试写错了」）：

- `path.Clean("//")` 得到 `"/"`，逃过了空路径守卫，产出一行空名字的目录行 →
  改为按 segment 拆分后判空；
- `Close` 传的 context 与超时的 context 混为一谈（见上）；
- 一个 `make(map[string)viewmodel.FileNode, len(nodes))` 的括号错位（纯手误）。

**G2 回滚**：删 `core/session/host.go` 与 `tree.go`（含两个 `_test.go`）即可，
无调用方依赖它们 —— G2 是纯新增，TUI 与 GUI 都还没接。

### G3 执行记录（2026-12-18）

文档面下沉到 `core/session`，TUI 侧只做「注入 + 转发」，`internal/ui` 的**视图层
零重构**：

| 文件 | 内容 |
|---|---|
| `core/session/buffer.go`（新） | `Buffer` / `NewBuffer(files)`：`Open`/`Save`/`SetText`/`Text`/`Path`/`Language`/`Dirty`/`Ref`/`Revert`/`Reset`/`Window(first, rows)`；`ErrNoFile` / `ErrUnsavedChanges`。行切分按 text 缓存（一次编辑付一次 `strings.Split`，不是每帧），`Window` 只在越界/零行时返回空 `Lines` 且保留 `Path`/`Total`；CRLF 仅在投影时去掉 `\r`，磁盘文本不改 |
| `core/session/projection.go`（新） | `ViewDiagnostics(root, uri, diagnostics, text)` + `RelativePath`：P2 投影，保留 LSP 四级 severity（editor-core 的 `Diagnostic` 只有 error/warning），UTF-16 列经 `CharacterColumn` 换算；root 外的路径保留绝对 slash 形式而不是折叠成 `../` |
| `core/session/host.go` | `HostOptions.Files`（nil = 本地盘，remote 注入代理）；`Buffer`/`OpenDocument`/`SaveDocument`/`CloseDocument`/`SetDocumentText`/`Window`/`Document`/`Diagnostics`；路径比较统一 `Clean` + `EqualFold`（Windows） |
| `ui/editor/editor.go` | `WithBuffer(*session.Buffer)` 注入宿主缓冲（未注入时自建本地缓冲，供独立单测）；组件自带的 `WithFileAccess` 删除（I/O 归 buffer，remote 的访问走 `ui.WithFileAccess` → `HostOptions.Files`）；`path`/`savedText`/`dirty` 三个字段删除，全部读 `Buffer`；`ErrNoFile`/`ErrUnsavedChanges` 变为 `session` 的**别名**（同一错误值），`ErrEditorClosed` 留在视图层（组件生命周期，不是文档状态） |
| `ui/app.go` | `IDE.host = session.NewHost(projectRoot, HostOptions{Files: files})`；`newEditor` 注入 `host.Buffer()`（remote 的 `ui.WithFileAccess` 改为喂 `HostOptions.Files`） |

三个刻意取舍：

1. **`Host.Frame()` 仍未实现**，尽管 G2 记录说它「留到 G3」。G3 的 `Host` 只拥有
   `Project`/`Tree`/`Document`；`Frame` 的 `Theme`/`Status`/`Layout`/`Git` 分别归
   配置、状态栏、视图与 git 轮询（G4/G5 才接线）。现在给 `Frame` 填一半字段就是把
   G2 明确拒绝的「占位值」补回去，GUI 会画一个空状态栏。**结论：`Frame` 随 G4 的
   `sessionSource` 一起落地**，届时由适配器提供 theme/status 并合并 `Host` 拥有的
   四个字段；冻结名不变。
2. **TUI 组件直接持有 `Host.Buffer()`，不经过 `Host` 的方法。** 组件需要每帧读
   `Text`/`Dirty`/`Path`，走 `Host` 只是多一层转发；真正要钉的是「一个文档、一份
   文本」，注入同一个 `*Buffer` 就满足。`Host.OpenDocument` 等方法服务 GUI 与测试，
   两者操作的是同一个对象，不存在第二份状态。
3. **`Component.Close` 重置 buffer，而不是 `Host.CloseDocument` 独占关闭语义。**
   标签关闭与进程关闭是两件事：`Ctrl+W` 后 `newEditor` 复用同一个 `Host.Buffer()`，
   若不清空，新建组件会继承上一个文件的脏标记并拒绝 `Open`。

**验证（全部实跑）**：`./scripts/lint-boundary.sh` ok；`GOWORK=off go vet ./...` clean；
`GOWORK=off go build ./...` clean；`go test -count=1 ./internal/core/session ./internal/ui/...
./cmd/gide` 全绿（含新增 buffer/host/projection 夹具）。

**G3 回滚**：删 `buffer.go`/`projection.go` 与对应 `_test.go`，`ui/editor/editor.go` 恢复
`path`/`savedText`/`dirty` 三字段与 3 个错误值，`ui/app.go` 去掉 `host` 字段与注入
（`newEditor` 恢复 `WithFileAccess`）。回滚后行为与 G2 一致：组件自己读写磁盘。

### G4 执行记录（2026-12-18）

GUI 从演示数据切到真实会话，生产路径不再引用 `demoSource`：

| 文件 | 内容 |
|---|---|
| `gui/session.go`（新） | `sessionSource`：`Host` → `viewmodel.Frame` 的唯一投影。`Frame` 组装 `Project`/`Document`/`Status`/`Tree`/`Theme`/`Layout`/`Viewport`；`Open` 把树里的相对 slash 路径按根解析后交 `Host.OpenDocument`，成功后视口回顶并保留测量到的 `Rows`；`SetViewport/SetTheme/SetTree` 写回 Host，`SetLayout` 留在适配器；投影树按 `Host.Revision()` 缓存，折叠状态按路径重建；`message()` 先报 `Host.Err()` 再报最近一次打开失败 |
| `gui/lifecycle.go`（新） | `closeSession(Source)`：两条退出路径（`DestroyEvent`、Ctrl+Q）共用，`Host.Close` 的 3s 兜底经 `session.CloseTimeout` 传入；失败打印到 stderr 而不是吞掉 |
| `gui/source.go` | `Source` 扩为 `Frame/Window/Open/SetViewport/SetTheme/SetLayout/SetTree`；`viewportSink` 更名 `sourceSink`，新增 `setTheme/setLayout/setTree/open/close` |
| `gui/main.go` | `gide-gui [PROJECT]`（省略时用 `filepath.Abs(".")`）；`Start` 失败只打印，窗口仍打开空树；`u.sink = sourceSink{source}`；Ctrl+Q 与 DestroyEvent 都先 `closeSession` 再 `os.Exit` |
| `gui/demo_source_test.go`（新） | `demoSource` 改为**仅测试编译**的夹具（20 万行假缓冲 + 固定树），`source_test.go` 的契约测试继续用它 |
| `gui/view.go` | 树 Enter/点击文件 → `sink.open(path)`（目录仍折叠）；折叠/移动后 `sink.setTree`，F10 后 `sink.setTheme`，Ctrl+B 后 `sink.setLayout`——写回后由下一帧回显，所以快照不会重置视图状态；`quitNow` 删除（关闭顺序上移到 `main`） |
| `core/session` | `Host.Theme/SetTheme`、`Host.Viewport/SetViewport`（按 `Buffer.Total()` 夹取，无文档时只保留 `Rows`）、`Host.Revision()`；`Buffer.Total()` |
| `core/session/tree.go` | `RootName`/`baseName` 先折叠 `\` 再取 basename：GUI 传 `filepath.Abs` 的 Windows 根，旧实现只在 `/` 上切分，树头会显示整条盘路径（`gui/session_test.go` 抓到，`tree_test.go` 的旧“反斜杠原样保留”断言同步改期望） |

三个刻意取舍：

1. **`Frame()` 落在适配器，不是 `Host`。** G2/G3 记录都把 `Host.Frame` 写成冻结名，
   但 `Frame` 要 `Theme`/`Layout`/`Git`/`Status` 这些分属配置、视图与 git 轮询的字段；
   把它们塞进 Host 就是给 G5 造占位值。G4 的结论：`viewmodel.Frame` 由
   `sessionSource` 组装，`Host` 只拥有它真正拥有的（文档、树、主题、视口）。
2. **视图状态必须是“写回 + 回显”，不能只改本地帧。** 适配器每帧用 `Frame()` 覆盖
   `u.frame`；如果 F10/Ctrl+B/树折叠只改本地字段，下一次快照就会把它们重置。
   `SetTree` 还让适配器持有 `Cursor/Expanded`，核心只回放——折叠状态在 `Refresh`
   后按键路径重放，不因文件集重建而丢失。
3. **树按 revision 缓存。** `FileTree.Nodes()` 每次调用都重建整棵行切片；60Hz 下
   一个万文件项目每帧分配一次。`sessionSource` 只在 `Host.Revision()` 变化时重建，
   `SetTree` 直接换缓存值，指针相等的断言钉住了这点
   （`TestSessionSourceServesTheRealProject`）。

**验证（全部实跑）**：`./scripts/lint-boundary.sh` ok；`GOWORK=off go vet ./...` /
`go build ./...` clean；`GOWORK=off go test -count=1 -p 2 ./internal/... ./cmd/...`
全绿；`cd gui && go vet ./... && go test -count=1 -race ./...` ok（含新增
`session_test.go` 的六个真磁盘用例与 `host_view_test.go` 的四个 Host 视图状态用例）。

**G4 回滚**：删 `gui/session.go`/`lifecycle.go`/`session_test.go`，把
`demo_source_test.go` 的内容搬回 `main.go`，`Source` 回到
`Frame/Window/SetViewport`，`view.go` 去掉四处写回与 `sink.open`，`Host` 去掉
Theme/Viewport/Revision/Total。GUI 回到演示数据；TUI 无影响。

### G5 执行记录（2026-12-19）

A7（同一项目：两个适配器逐字段相等）与 §6 的关闭顺序，落成两个模块共享的
golden 与两组 race 测试。**行为上只有一个用户可见变化**：状态栏的「修改:N」
不再兼任「文档有未保存改动」，脏标记单独渲染。

| 文件 | 内容 |
|---|---|
| `internal/viewmodel/testdata/adapters-golden.json`（新） | 唯一的跨模块夹具：一个文件的路径/内容/语言/总行数/首行，状态事实（分支、1-based 光标行列、dirty、git 计数），五个诊断用例（error/warning/info/hint/未指定，含 astral 字符的 UTF-16 列） |
| `internal/ui/consistency_test.go`（新） | TUI 半边：真 `IDE` + 真 `Host` 开夹具文件，断言与 golden 相等；诊断经 `convertDiagnostics`（= `session.ConvertDiagnostics`）断言位置与 core severity |
| `gui/consistency_test.go`（新） | GUI 半边：真 `sessionSource` 开同一文件，断言同一 golden；诊断经 `session.ViewDiagnostics` 断言位置与四级 severity；`TestAdapterSeverityGapIsOnlyInfoAndHint` 把「editor-core 只有 error/warning」这唯一刻意差异钉在 golden 上 |
| `internal/core/session/host_test.go` | `TestHostCloseIsSafeUnderConcurrentCallers`（8 并发 Close，CloseWork 只跑一次、无第二次 `close(done)` panic）、`TestHostServesFramesWhileClosing`（关闭期并发读树/文档/状态） |
| `gui/lifecycle_test.go`（新） | 两条退出路径并发调 `closeSession`、无 `Close` 的 `Source` 直接返回 |
| `internal/core/session/host.go` | `Host.closeMu`：串行化整个 Close；此前两个并发调用都看到「未关闭」，都跑关闭工作并各自 `close(done)` |
| `internal/ui/statusbar/{statusbar,view}.go` | `Status.Dirty` 与 `Modified` 分离（`Modified` 只表示 git 变更文件数）；有未保存改动时渲染 `*` |
| `internal/ui/app.go` | 初始 `Branch` 由 `"-"` 改为空（`"-"` 是渲染默认值，不是状态）；脏标记写 `Dirty`，不再写 `Modified`；关标签时两者都清 |
| `gui/view.go` | 无仓库时状态栏统一显示 `-`（与 TUI 同一拼写），而不是静默留空 |

三个刻意取舍：

1. **golden 放在 `internal/viewmodel/testdata/`，两个模块各读同一份。** 放在任一
   适配器下都会让另一侧用 `../` 猜路径；视图模型是两边共同依赖，夹具跟着它。
2. **`Branch` 的空值语义是「没有仓库」，`-` 只在渲染层出现。** 旧 TUI 把 `-`
   存进状态、GUI 存空串，A7 比对的是同一事实却永远不等；把默认值留在视图里，
   两个适配器的状态字段才是可比的。
3. **`info`/`hint` 的 severity 差异不修。** `editor-core.Diagnostic` 只有
   error/warning（TUI 从未画过另外两级），改它就是改 TUI 词汇表；golden 用
   `wantCoreSeverity`/`wantViewSeverity` 两列显式记录，任何一侧漂移都会红。

**验证（全部实跑）**：`./scripts/lint-boundary.sh` ok；`GOWORK=off go vet ./...` /
`go build ./...` clean；`GOWORK=off go test -count=1 ./...` 全绿；
`go test -count=1 -race ./internal/ui ./internal/core/session` ok；
`cd gui && go vet ./... && go test -count=1 -race ./...` ok。

**G5 回滚**：删两个 `consistency_test.go` 与 golden，删 `Host.closeMu`（并发 Close
会恢复 panic，见测试注释），`statusState.Dirty` 与 `Status.Dirty` 删除、渲染恢复
`Modified`，`Branch` 初值恢复 `"-"`。

### G6 执行记录（2026-12-19）

「服务所有权下沉」的第一步：工作区状态的**读**侧（git 状态轮询）从 TUI 适配器
下沉到 `internal/core/session`。一个轮询器、一个工作区事实的所有者、两个适配器
共享同一份投影。写侧（commit/push/pull/stash/checkout 与错误 UX）留在适配器：
那是交互，不是状态。

| 文件 | 内容 |
|---|---|
| `internal/core/session/gitsync.go`（新） | `GitPoller`：`RefreshGit`（单次读，失败保留旧快照）、`GitStatus`（最新投影，零值 = 「尚无可知」）、`GitStatusRevision`、`GitErr`、`GitChanged`（每次成功轮询关闭一次的水平信号）、`StartGit`（无服务即惰性，非仓库项目零 goroutine）。`RepositoryStatus`/`FileChange` 是 session 自己的类型，镜像 `internal/git` 的字段而不 import 它——lint 规则 8 让 GUI 不得链接服务包，轮询器因此可被任何能读状态的东西喂（TUI 的 `git.Service`、GUI 的 `git status` shell-out、测试假件）。Kind 拼写即契约（`session.ChangeKindLabel`），投影是拷贝不是映射 |
| `internal/core/session/host.go` | `HostOptions.Git`/`GitInterval`/`GitRepoPath`；`Host.GitStatus/GitRevision/GitErr/GitChanged/RefreshGit/StartGitPoller`。`Start` 用会话 ctx 起轮询（Close 即取消）并先跑一次 `RefreshGit`，首帧即有事实；`StartGitPoller` 是给自持事件循环、从不调 `Start` 的适配器（TUI）的入口。`GitRepoPath` 空 = Host root，适配器的服务指向别处（worktree/远端镜像）时在此声明，「把服务交给轮询器」只有一个入口 |
| `internal/ui/git.go` | `pollGit` 删除：状态读交给 Host 轮询器。`startGitPolling` 先同步读一次（与旧 `pollGit` 首 tick 前同步读同一契约，测试与首帧不再竞态轮询 goroutine），再起 `mirrorGitStatus`（在 `GitChanged` 上醒来，把快照经 `queueUpdate` 拷到 UI 线程）。`refreshGit`/`hostGitStatus` 走 Host；无 Host 时回退适配器服务，旧调用点不破。`gitStatusAdapter`/`adaptFileChanges`/`changeKindLabel` 在 session 类型与 `git.Service` 之间翻译 |
| `internal/ui/app.go` | `NewHost` 传入 `Git: gitStatusAdapter{...}`、`GitInterval`、`GitRepoPath: gitOptions.path`（`WithGitService` 先于建 Host 应用） |
| `gui/git.go`（新） | `gitLocalSource`：GUI 的只读工作区门。lint 规则 8 不让 `internal/git` 进 `gui/`，所以 shell out 到**同一个** git 二进制（`git status --porcelain=1 --branch`，10s 超时，卡死的仓库不钉住轮询 goroutine）；`.git` 探测（目录或文件 = worktree/submodule）失败即返回 nil，Host 报零 `GitStatus` 且不起轮询。`parsePorcelainStatus`/`parseBranchLine`/`porcelainKind` 把输出变成 `session.RepositoryStatus` |
| `gui/session.go` | `newSessionSource` 传 `Git: newGitStatusSource(root)`；`Frame()` 填 `Git` 与 `Status` 的 git 字段（分支、ahead/behind、modified） |
| `scripts/lint-boundary.sh` | 规则 8 加唯一豁免 `gui/git.go`（GUI 只此一次进程 spawn，且是仓库自己的 CLI 而非服务包）；豁免锚点用 `[\\/]`（git-bash 下反斜杠路径） |

三个刻意取舍：

1. **读下沉、写留下。** 轮询器只读状态；commit/push/stash 及其错误 UX 留在适配器，
   因为那是交互。TUI 的模态流已经接好，搬它没有收益只有风险。
   **启动竞态修正（2026-12-19）**：`startGitPolling` 在 `terminal.Run` 置
   `running=true` **之前**就同步首读并发布首个状态事件，而事件消费者与镜像
   都把 `queueUpdate` 的任何错误当致命错误直接 `return`——首事件若赶在
   `running` 翻转前到达，`errUINotRunning` 会让这两个 goroutine **整个会话**
   永久退出，git 状态从此冻结（表现为 `waitForState` 2s 超时、race 下偶发）。
   修正：新增 `terminal.queueUpdateWhenRunning`，对「尚未启动」重试、仅
   context 取消或 `closing` 才放弃；镜像与事件消费者改用它。竞态修复前
   `TestGitCommitHistoryBranchAndRemoteWorkflow` race 下必红，修复后
   `-race` 连跑全绿。
2. **session 自己的状态类型，不 import `internal/git`。** `RepositoryStatus` 镜像
   字段而非引用类型：GUI 不得链接服务包（规则 8），而轮询器依赖 session 类型就
   可被任何源喂。事件总线仍说 `git.RepositoryStatus`，所以 `gitStatusFromProjection`
   在边界处换回 git 形状——换形发生在适配器，不发生在核心。
3. **首次读同步。** 旧 `pollGit` 在第一个 tick 前同步读一次；`StartGitPoller` 若把
   首读留给轮询 goroutine，`Run` 后立刻断言 git 事实的调用方（含三个既有测试）会
   竞态 2s 超时。`startGitPolling` 恢复同步首读，轮询 goroutine 只负责后续。

**验证（全部实跑）**：`./scripts/lint-boundary.sh` ok；`GOWORK=off go vet ./...` /
`go build ./...` clean；`GOWORK=off go test -count=1 ./...` 全绿；
`TestGitConflictStatusAndStageResolved` 连跑 5 次全绿（同步首读修复竞态前 2/5 红）；
`cd gui && GOWORK=off go vet ./... && go test -count=1 ./... && go build` ok。

**G6 回滚**：删 `gitsync.go` 与 `gui/git.go`；`HostOptions` 去 `Git/GitInterval/GitRepoPath`、
`Host` 去 git 五方法；`internal/ui/git.go` 恢复 `pollGit`（适配器自轮询）；`gui/session.go`
去 `Git` 注入；lint 规则 8 去 `gui/git.go` 豁免。回滚后 TUI 行为与 G5 一致，GUI 状态栏
git 字段回到空。

## 被否方案

| 方案 | 否决原因 |
|---|---|
| GUI 直接 import `internal/ui` 的 `IDE` | 违反 ADR-0012 §2（适配器不得反向依赖）；会把 tview/tcell 拖进 GUI |
| GUI 自己实现文件读写 + LSP 客户端 | 就是「两套行为」，必然漂移；也违反 `gui/` 的 lint 规则 8 |
| GUI 订阅总线并缓存最新 viewmodel（推送式） | 缓存一致性要自己维护，多一个第二事实源，且迫使 12 类 payload 全量中立化 |
| 全量中立化 12 类 payload | 其中 9 类已是中立标量或 TUI 私有细节，替身无人消费；纯成本 |
| 双轨共存（新旧 payload 并行一段时间） | 让「当前契约是哪个」变成运行时问题；TUI 消费侧已能一次切换 |
| 为 GUI 单独维护一份 `gui.Session` 状态 | 就是「两套状态」，ADR-0012 验收标准直接失效 |
| 等 `core/session` 完全成熟再一次性接线 | 中间态无法验证，回滚粒度变成「整块」，违反 ADR-0014 的分阶段纪律 |
| 把 `viewmodel` 做成可变对象（GUI 直接改字段） | 渲染层与核心争写；`Viewport` 已证明「只有视图状态可变」够用 |
| 门面叫 `Core`/`Session`/`Workspace` | 见 §3 的撞词证据 |

## 后果

- **契约冻结项**：`Host`/`NewHost`/`Host.Frame`（命名）、`viewmodel` V1–V8 字段、
  12 类事件名与 payload 表。改名或改形状都是破坏性变更，先过 `internal/event/contract_test.go`
  与 `internal/viewmodel/**_test.go` 夹具。
- **新增门禁**：`scripts/lint-boundary.sh` 规则 8（`gui/` 无业务逻辑/无文件与进程 I/O）、
  规则 9（`viewmodel` 不得出现渲染器/LSP/颜色的可成码形态）、
  规则 10（会话门面必须叫 `Host`）。三条都做过正负验证。
- **`make check-gui`** 单独存在且**不入 `check` 依赖**：GUI 需要 CGO 与 GL 头，
  无工具链的机器仍须能跑 `make check`（这正是 `gui/` 是嵌套模块的原因）。
- **G0–G7 全部落地**（2026-12-19）。G6 之后 GUI 的 `Frame.Git`/`Status` git 字段
  来自 session 轮询器（与 TUI 同一份事实）。G7（ADR-0016）把 LSP 诊断的轮询/缓存
  所有权下沉到 `internal/core/session`，GUI 的 `Frame.Diagnostics`/`Status.LSP` 已接通
  （无客户端注入时为诚实零值）。**G8（ADR-0017）已收敛状态双轨**（2026-12-20）：
  LSP 阶段展示拼写统一为 `Host.LSPLabel()`（细 `ActivationLabel`，无 server 为 "Java off"），
  `viewmodel.Status.LSPLabel` 为两适配器共享的展示字段；TUI 状态栏计数改直读
  `Host.GitStatus()` 投影，不再走 `git.RepositoryStatus` 往返。**剩余待做**：
  GUI 尚无 LSP 客户端注入点（投影通路已通，接客户端是后续阶段）；
  `statusbar.Status` 与 `viewmodel.Status` 的结构统一（G8c）已由 ADR-0018 完成
  （2026-12-21，`statusbar.Status` 退化为 `viewmodel.Status` 的类型别名）。
- **已知代价**：`Frame.Git` 与 `Status` 的 git 字段是**有意重复**
  （树打标记要文件列表，状态栏要计数，分两次读会让两者在一帧内不一致）。

## 回滚

按阶段逆序，`git revert` 即可，无数据迁移：

1. 单阶段回滚：每个 G 阶段一次提交；`viewmodel` 新增字段是加法，旧代码忽略即编译。
2. 整体回滚（GUI 回到 demo）：`git revert --no-commit <G4..G0>`，
   预期 TUI 完全不受影响（主仓 `go build ./...` 不编译 `gui/`）。
3. 契约回滚：V1–V8 的提交必须**单独一个 commit**，否则删除会连带破坏已在用的
   `Document/Status/Viewport/Theme/Tree`。
4. 紧急回滚：接线后若出现进程泄漏，单独 revert `gui/lifecycle.go` 的 `closeSession()`
   到「`os.Exit(0)` 直接退出」的旧行为，牺牲优雅关闭换取不挂死。

回滚验收：`./scripts/lint-boundary.sh`、`GOWORK=off go build ./...`、
`cd gui && GOWORK=off go test ./...` 三者全绿，且首帧仍 < 300ms。
