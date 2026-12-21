# ADR-0018：状态栏结构统一（G8c）

- 状态：accepted（人类批准「继续」）并已实施（2026-12-21，见 §执行记录）
- 日期：2026-12-21
- 决策者：AI 起草；人类批准方向（参照 ADR-0014/0016/0017「AI 起草、人类批准方向」先例）
- 涉及层级：L3 宿主适配（`internal/ui/statusbar`、`internal/ui`）；L2 契约（`internal/viewmodel`，只读消费，不改）
- 前置决策：ADR-0012（双前端定位）、ADR-0014（服务协调下沉）、ADR-0015（GUI 真会话）、
  ADR-0016（LSP 所有权下沉）、ADR-0017（状态双轨收敛；G8a/G8b 已落地，G8c 排期外）
- 关联：ADR-0017 §G8c 点名「让 `statusbar.Status` 携带/嵌入 `viewmodel.Status`，消灭平行结构。
  改动大：触及 statusbar 包公共 API、TUI 全部状态写入点与大量测试断言。本轮不做；
  G8a/G8b 稳定后另行评估」——本文就是那个「另行评估」的裁定。

## 背景

G8a（LSP 词汇收敛）与 G8b（git 计数直读 Host）落地后，**状态的事实来源与展示拼写**已经统一：
两个适配器读同一份 Host 投影、同一套 `LSPLabel` 拼写。剩下的是 ADR-0015/0017 反复点名的
**「同字段双结构」**：`viewmodel.Status` 与 `ui/statusbar.Status` 是两个平行 struct，
约九成字段重叠，各自维护、各自演化。

### 现状事实（实测，2026-12-21 HEAD `69bdde0`）

两个 struct 的字段对照：

| 字段 | `viewmodel.Status`（`viewmodel.go:15`） | `statusbar.Status`（`statusbar.go:8`） | 差异 |
|---|---|---|---|
| Project | `string` | —（无） | viewmodel 独有 |
| Path | `string`（活动文档路径） | —（无） | viewmodel 独有 |
| Message | `string`（瞬时通知） | `Notice string` | **同义不同名** |
| LSP | `LSPState` 枚举 | `string` | **类型不同**：viewmodel 是分支契约，statusbar 是展示文本 |
| LSPLabel | `string`（G8a 新增） | —（无） | viewmodel 独有 |
| Branch / Dirty / Modified / Line / Column / Ahead / Behind / Build / Run | 有 | 有 | 完全重叠 |

即：11 个字段重叠，2 个 viewmodel 独有（Project/Path），1 个同义不同名（Message↔Notice），
1 个类型分叉（LSP）。

### 消费面（实测）

- `statusbar.Status` 的唯一生产消费者是 TUI：`internal/ui` 的 `IDE.statusState statusbar.Status`
  （`app.go:44`），经 `SetStatus` 推送（app.go 8 处、git.go 2 处、build.go 1 处、run.go 2 处、
  language_server.go 1 处，共 **14 个写入点**）。
- `viewmodel.Status` 的唯一生产消费者是 GUI：`gui/session.go` 的 `sessionSource.Frame()` 构造
  `viewmodel.Status` 填进 `Frame.Status`。TUI **不读** `viewmodel.Status`（实测 `internal/ui`
  非测试代码零引用）。
- `statusbar` 包当前**不 import** `internal/viewmodel`（只 import tview + theme）。
- 测试断言：`statusbar/view_test.go` 4 处直接构造 `Status{...}` 字面量（`TestSetStatus`、
  `TestSetStatusEscapesUserTextAndDefaults` 的三处）；`navigation_test.go:263` 声明
  `var state statusbar.Status`。

### 为什么这是「结构债」而非「缺陷」

G8a/G8b 之后，两个 struct **装的数值已经一致**（都源自 Host 投影），没有显示漂移。剩下的问题
是**维护成本**：往状态栏加一个字段，要同时改两个 struct、两处赋值、两处测试；忘记任何一处
就是静默分叉。G8a 的 `LSPLabel` 就已经是这种双写的第一次体现（viewmodel 加了字段，statusbar
靠 `LSP string` 字段复用，没加 `LSPLabel`）。结构统一消灭的是**未来的分叉面**，不是修今天的 bug。

## 决策

让 `statusbar.Status` **嵌入** `viewmodel.Status`，消灭平行 struct。分三步（G8c-1 ~ G8c-3），
每步可独立验证、独立回滚。**本 ADR 只裁定方向；具体实现在人类批准后进行。**

### G8c-1 · 嵌入与改名（核心改动）

- `statusbar.Status` 改为嵌入 `viewmodel.Status`：

  ```go
  type Status struct {
      viewmodel.Status
      // LSP 是展示文本（G8a 前 statusbar 用 string 显示 LSP 阶段）。
      // 嵌入后展示文本改读内嵌的 LSPLabel，此字段删除（见 G8c-2）。
  }
  ```

  或者更彻底：`statusbar.Status` 直接退化为 `type Status = viewmodel.Status` 的类型别名
  （两个候选实现时定，见「被否方案」）。
- `Message` ↔ `Notice` 统一为 `viewmodel.Status.Message`（viewmodel 是契约方，statusbar 让位）。
  TUI 的 `statusState.Notice` 全部改 `statusState.Message`。
- `statusbar` 包新增 `import "gide/internal/viewmodel"`（lint 规则 2/5 允许：statusbar 是
  `internal/ui/**` 的渲染层，viewmodel 是渲染中立契约，方向合法；不违反规则 6/8，那两条管 gui/）。

### G8c-2 · LSP 字段归一（消除类型分叉）

- 删 `statusbar.Status.LSP string`，状态栏的 LSP 展示文本改读内嵌 `viewmodel.Status.LSPLabel`
  （G8a 已让两适配器都填 `LSPLabel`）。
- `statusbar/view.go` 的 `stateLabel(status.LSP)` / `stateColor(status.LSP)` 改读 `LSPLabel`；
  分支判断（`stateColor` 里的 "activating"/"failed" 等）改读 `viewmodel.Status.LSP`（`LSPState`
  枚举），展示文本用 `LSPLabel`。这与 GUI `statusBarText` 的读法对齐（G8a 执行记录）。
- `New()` 与 `SetStatus` 里的默认值（`LSP: "Not connected"`）改由 `LSPLabel` 的默认承接；
  "Not connected" 是否保留为渲染默认，实现时定（G8a 已把「尚未检查」归到 `Not checked`）。

### G8c-3 · 写入点与测试迁移（机械替换）

- TUI 的 14 个 `SetStatus`/`statusState` 写入点：字段名不变的重叠字段（Branch/Dirty/Modified/
  Line/Column/Ahead/Behind/Build/Run）零改动；`Notice`→`Message` 机械替换；`LSP` 赋值改 `LSPLabel`。
- `statusbar/view_test.go` 的 4 处 `Status{...}` 字面量改内嵌形式；`navigation_test.go:263` 同步。
- 契约夹具：`internal/viewmodel/status_test.go` 不变（viewmodel 未改）；新增/调整 statusbar 侧
  断言钉住「嵌入后字段语义不变」。

## 被否方案

| 方案 | 否决原因 |
|---|---|
| 保持双 struct，加注释提醒同步 | 注释不防分叉；G8a 的 `LSPLabel` 双写已证明「靠人记」会漏。结构债只能靠结构消 |
| `statusbar.Status` 用类型别名 `type Status = viewmodel.Status` | 最彻底，但 `statusbar.Status.LSP`（string）与 `viewmodel.Status.LSP`（LSPState）类型分叉使别名不能直接成立；须先做 G8c-2 归一，否则编译失败。故归一是前置，别名是 G8c-1 的候选实现之一 |
| 让 TUI 也改读 `viewmodel.Status`、删 `statusbar.Status` | 等价于别名方案的激进版；触及面相同，但丢掉 statusbar 包作为 TUI 状态栏的命名边界。倾向保留 `statusbar.Status` 嵌入（内聚），不裸用 viewmodel |
| 把 `viewmodel.Status` 改成携带展示默认值 | 违反 ADR-0012 §4「viewmodel 只描述画什么，不描述怎么画」；默认值（"Not connected"/"Idle"/"STOPPED"）是渲染层语义，留在 statusbar |
| GUI 也引入 `statusbar.Status` | GUI 不得 import `internal/ui/**`（lint 规则 6）；GUI 继续只读 `viewmodel.Status`，本 ADR 不触及 GUI 生产代码 |
| 本轮连 GUI 编辑写回一起做 | 两件事无依赖；编辑写回是独立多阶段工程，混入会让回滚粒度变整块（违反分阶段纪律） |

## 后果

- **正面**：状态字段单一 struct，加字段只改一处；`Message`/`Notice` 同义分歧消除；LSP 展示
  文本与分支契约各归其位（`LSPLabel` 展示、`LSP` 分支），与 GUI 读法对齐。
- **契约变更**：**无**。`viewmodel.Status` 不改（GUI 与契约夹具零影响）；`statusbar.Status`
  是 TUI 内部类型，非跨模块契约。事件契约不变。
- **负面/代价**：触及 TUI 14 个写入点 + statusbar 测试 7 处；`statusbar` 包新增 viewmodel 依赖
  （方向合法）。属机械替换，无行为变化，但改动行数不少。
- **谁需要知道**：`internal/ui/statusbar/statusbar.go`、`internal/ui/statusbar/view.go`、
  `internal/ui/app.go`、`internal/ui/git.go`、`internal/ui/build.go`、`internal/ui/run.go`、
  `internal/ui/language_server.go`、`internal/ui/navigation_test.go`、
  `internal/ui/statusbar/view_test.go`。GUI 与 `internal/viewmodel` 不动。

## 回滚

三步逆序 `git revert`，无数据迁移：

- G8c-3 回滚 = 恢复写入点与测试的旧字段名；
- G8c-2 回滚 = 恢复 `statusbar.Status.LSP string` 与 `stateLabel(LSP)`；
- G8c-1 回滚 = `statusbar.Status` 恢复为独立 struct、去掉 viewmodel 依赖；
- 回滚后 TUI 行为与 G8b 一致（GUI 全程未动，无回滚面）。

## 执行记录

人类批准后实施（2026-12-21）。三步合并为一次提交（结构统一是单一内聚改动，
分三个提交会留下编译不过的中间态）。

- [x] G8c-1 统一与改名
  - **实现时候选定为类型别名**（ADR §被否方案候选 2）：G8c-2 删掉 `LSP string`
    后，`statusbar.Status` 与 `viewmodel.Status` 字段完全一致，故
    `type Status = viewmodel.Status`（别名）是「单一 struct」的最诚实形态，且
    TUI 全部 `Status{...}` 字面量与 `statusbar.Status` 引用零改动。被否的是
    「删类型、TUI 代码裸写 `viewmodel.Status`」——别名保留 `statusbar.Status`
    作为 TUI 的本地词汇。
  - `Notice`→`Message` 机械替换：`statusbar/view.go`、`app.go`、`git.go`、`run.go`
    及 7 个测试文件（`setNotice`/`setGitNotice` 是方法名，未动）。
- [x] G8c-2 LSP 字段归一
  - 删 `statusbar.Status.LSP string`（别名后由 `viewmodel.Status.LSP LSPState`
    承接）。状态栏 LSP 段改渲染 `LSPLabel`（`view.go` 的 `SetStatus` 与 `New()`）。
  - **对 ADR 原稿的一处修正**：原稿写「分支判断改读 `LSPState` 枚举」。实测
    `stateColor`/`stateLabel` 对**每一种** `ActivationLabel` 措辞的映射，与从粗枚举
    分支完全一致（Ready→success、Failed→error、Checking/Starting/Importing/
    Activating→warning、off/not-connected→error），故直接从 `LSPLabel` 渲染即
    **行为不变**，无需在渲染层再分支；粗枚举 `LSP` 保留为契约的分支值（TUI 写入、
    测试断言），渲染不消费。
  - TUI 写入点同时填两字段：`applyLSPState` 设 `LSPLabel`（细标签）+ `LSP`
    （`lspStateOf` 粗枚举，镜像 `Host.LSPState`）；`app.go` 初始读
    `host.LSPLabel()` + `host.LSPState()`。G8a 的「读权威状态而非轮询缓存」修复
    保留——`applyLSPState` 仍收权威 `state`。
- [x] G8c-3 写入点与测试迁移
  - `app.go` 初始字面量 `LSP: "Not connected"`→`LSPLabel: "Not connected"`（展示
    文本归 LSPLabel）。
  - 测试：`statusbar/view_test.go` 的 `LSP: "Ready"`→`LSPLabel: "Ready"`；
    `app_test.go` 改断 `LSPLabel == "Java off"` 且 `LSP == viewmodel.LSPOff`；
    `language_server_test.go` 三处细标签断言改读 `LSPLabel`。
  - `internal/viewmodel` 与事件契约零改动；GUI 生产代码零改动。

### 验证（2026-12-21，本机 Windows）

```
./scripts/lint-boundary.sh                     # boundary lint: ok
GOWORK=off go vet ./...                        # exit 0
GOWORK=off go build ./...                      # exit 0
GOWORK=off go test -count=1 -timeout 300s ./...  # 31 包全部 ok
cd gui && GOWORK=off go vet ./... && GOWORK=off go test -count=1 ./...  # gui 全绿
```

行为不变声明：状态栏渲染输出与 G8b 逐字节一致（LSP 段的措辞与颜色映射不变，
`Notice`→`Message` 仅改字段名不改渲染）；无用户可见变化。