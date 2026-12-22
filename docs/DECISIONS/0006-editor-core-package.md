# ADR-0006：editor-core 纯逻辑包与视图边界 lint

日期：2026-12-08
状态：已采纳（P1-2，EVOLUTION-PLAN-2026-12）；2026-12-16 部分修订：Token 词汇表已上移至 `internal/syntax`，见 ADR-0012 / ADR-0013

## 背景

`internal/ui/editor` 是编辑器的逻辑+视图混合包，`go vet` 不检查依赖方向，
「纯逻辑不 import tview/tcell」此前只靠自觉。为将来第二绑定（非 TUI 渲染
栈）铺路，需要把纯逻辑真正搬出渲染包，并用可执行检查替代口头纪律。

## 决策

1. 新建 `internal/editor-core`：**tree-sitter 高亮引擎**（highlighter、
   增量解析、token 映射）与 **HighlightWorker**（后台线程 + 生命周期）。
   该包零视图依赖；唯一工作区依赖是 `internal/ui/theme` 的 Token 词汇表
   （纯字符串枚举，由 theme 统一持有，避免词汇漂移）。
2. `internal/ui/editor` 保留 Component 协调层（版本、dirty、调度），对
   core 的类型用**同包类型别名**（`highlightLine = core.HighlightLine` 等），
   编辑器其余代码无需改名；`view.go` 是唯一允许 import tview/tcell 的
   生产文件，`tview.Primitive` 经 `view.go` 的 `Primitive` 别名暴露给逻辑层。
3. 高亮引擎测试随代码迁入 `internal/editor-core`。
4. `scripts/lint-boundary.sh` 落地两条硬规则并接入 `make check` 与 CI：
   - editor-core 不得 import tview/tcell 或 ui 包（theme 除外）；
   - editor 包除 view.go 与测试外不得 import tview/tcell。

## 未做（P1-2b，显式推迟）

文本缓冲（当前存在 tview.TextArea 内）整体提取为纯模型（lines / edits /
undo / dirty）在本次不做：编辑器全部测试深度依赖 Component 表面，文本存储
迁移风险大收益晚。触发条件：第二绑定提案真正立项时随绑定设计一并提取。

## 证据

- `internal/editor-core`：`go vet`/`go test`/-race 全绿；
- `internal/ui/editor`：组件测试全绿（含并发调度/关闭路径、模拟屏幕绘制）；
- `bash scripts/lint-boundary.sh` 通过；故意注入 `tview` import 验证其
  会把 `make check` 打红（人工验证）。

## 回滚

删除 `internal/editor-core`，将 highlight.go 原样放回 editor 包（git
历史可恢复），移除 lint 脚本与 CI/Makefile 挂钩。类型别名使回滚面局部。