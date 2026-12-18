# Cortado Agent 规则

本文件是 AI（以及人类贡献者）在本仓协作的单一真源。动手前先读这里，
再读 [`docs/EVOLUTION-PLAN-2026-12.md`](docs/EVOLUTION-PLAN-2026-12.md) 了解阶段计划。

## 项目宪法（硬性）

1. **定位不可漂移**：轻量 Spring Boot IDE，形态为「无头核心 + TUI/GUI 两个薄适配器」
   （ADR-0012，2026-12-16 人类修订）。TUI（tview/tcell）仍是**默认**单二进制产物，
   `make build` 不得引入 GUI 依赖；GUI 走独立入口与 build tag。
   不做 Web 端、不做索引数据库、不做调试器、不做跨仓依赖——除非人类显式修订
   `docs/DECISIONS/` 里的相应决策（参照演进计划「明确不做」清单）。
2. **分层纪律**：`internal/ui/**` 只做渲染映射。高亮引擎等纯逻辑住在
   `internal/editor-core`（零视图依赖，词汇表用 `internal/syntax`）；
   Token 词汇表与内置调色板（纯 RGB）属于 `internal/syntax`，渲染层各自映射
   （TUI 在 `internal/ui/theme` 映射为 tcell 颜色）。`internal/ui/editor` 是组件
   协调层，与 tview 的耦合只允许出现在 `internal/ui/editor/view.go`（视图句柄经
   `view.go` 的 `Primitive` 别名暴露），纯逻辑不得 import tview/tcell。
   `editor-core` / `syntax` / `config` 均不得 import `internal/ui/**`；边界由
   `scripts/lint-boundary.sh` 四条规则强制（`make check` 与 CI 都跑），
   **新代码必须自查**，PR 自查表见 `.agents/skills/pr/SKILL.md`。
3. **LSP 是外部进程**：不内嵌 LSP 实现，不引入 LSP 协议库之外的私有协议；
   桥接只在 `internal/lsp/`。
4. **goroutine 纪律**：所有 goroutine 必须有退出路径（context 取消或 WaitGroup 等待），
   禁止泄漏；测试必须覆盖关闭路径（`Close(ctx)`）。
5. **决策必须落档**：影响定位、架构、约束取舍的决定，写入 `docs/DECISIONS/`
   （ADR 格式），不在对话里口头决定。
6. **性能预算诚实性**：涉及 UI/编辑器/LSP 的 PR 必须附 `.agents/skills/bench`
   出的前后对比；预算只报告不阻塞，但新引入的超预算必须逐项解释，
   **禁止上调预算、删除场景、缩小规模来让数据好看**。

## 工程约定

- Go 1.26+（go.mod 指令 `1.26.0`，toolchain 1.27.4）；`gofmt`/`go vet`/`go test -race` 全绿是 PR 门槛。
- 提交前：`make check`（test + vet + build）；`make smoke` 验证冒烟集（首帧 <300ms 等）。
- 包边界：`cmd/`（入口）、`internal/app`（生命周期）、`internal/ui/**`（渲染）、
  `internal/lsp`（协议客户端）、`internal/git`、`internal/spring`、`internal/build`、
  `internal/config`、`internal/event`（事件总线）。跨包只走导出接口。
- 配置是 JSON（`internal/config`）；用户可见行为变更要考虑旧配置迁移并写迁移说明。
- 界面文案：TUI 目前以内联字符串为主；若引入 i18n，统一走生成 + 校验（见演进计划 P2），
  不在业务代码散写。

## 工作流

- 功能开发从最新 `main` 切分支；PR 先 Draft、本地验证通过后 ready（Lithe 的 CI 用量纪律）。
- 每个 PR 以 `.github/pull_request_template.md` 为骨架，描述包含：功能点清单（细小改动
  也要列）、验证命令与输出、按改动类型的证据（模板内嵌 PR 证据表）。
- Skill 入口：
  - `.agents/skills/pr/SKILL.md` —— 提 PR 前的检查与证据；
  - `.agents/skills/verify/SKILL.md` —— 跑应用做交互验证；
  - `.agents/skills/bench/SKILL.md` —— 性能基准与预算报告。

## 与工作区治理体的关系

Cortado 是独立产品（外部件定位）：不进 `go.work`、不引用 `dbcore`/`host-sdk` 等
工作区内任何产品代码、零跨仓依赖。保持 `EVOLVE-BASELINE.md` 口径的 CI 绿色。
治理体规则以工作区根 `AGENTS.md` 为准，本文件只管本仓内部。