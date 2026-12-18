# 贡献指南

## 开始之前

- 先读 [AGENTS.md](AGENTS.md)（AI 协作规则与项目宪法）；
- 先读 [演进计划](EVOLUTION-PLAN-2026-12.md) 确认改动落在哪个阶段，
  不在阶段内的改动需要先有 [`docs/DECISIONS/`](DECISIONS/) 的 ADR + 人类批准；
- 功能边界（ADR-0002）限定 Spring Boot + Git；「不做清单」内的需求请开 Issue 讨论，
  不要直接开工。

## 环境

- Go 1.26+（以 `go.mod` 的 `go`/`toolchain` 指令为准，CI 用 `go-version-file`）；
  **不要固定 `GOTOOLCHAIN`**——固定到旧版本会让本地 `make check` 直接失败，
  而 CI 仍然绿（债务 D1）。`make check` 的第一步 `scripts/check-toolchain.sh`
  会先用一条明确错误拦住这种情形；
- `proxy.golang.org` 不可达的环境用 `GOPROXY=https://goproxy.cn,direct`（仅环境影响，
  不写进仓库配置）；若 `GOCACHE` 未定义，先 `export GOCACHE=<本地目录>`；
- 构建/冒烟：`make check`、`make smoke`（CGO 必须开启，tree-sitter parser 静态编入二进制）；
- 真实的 Java/LSP 冒烟：`make smoke-lsp`，需要 `GIDE_TEST_JAVA`（JDK 21+）与
  `GIDE_TEST_RUNTIME_ARCHIVE`（随包 runtime.zip 的路径）；
- 性能测量：`./scripts/perf/bench.sh`（只报告不阻塞）。

## 工作流

1. 从最新 `main` 切分支（`git switch -c <topic> origin/main`）；
2. 本地 `make check && make smoke` 全绿再推；
3. `gh pr create --draft`（Draft 只跑 Linux 检查，省 CI 用量），
   本地验证完成后 `gh pr ready` 再 push；
4. 每个 PR 只解决一件事；一次 PR 同时含功能与重构会拖慢评审。

## PR 描述骨架

```markdown
类型：feat | fix | docs | release | refactor

功能点（逐条列出，细小改动也要列）：
- ...

How it was verified：
- 命令与输出（make check / make smoke / smoke-lsp / bench 前后对比……）
- 按「PR 证据表」附对应类别的证据

决策：
- 触及宪法的改动附 docs/DECISIONS/ 的 ADR 编号
```

## PR 证据表

| 改动类型 | 必须附的证据 |
| --- | --- |
| Bug 修复 | 修复前失败、修复后通过的测试；无法自动化时给精确复现步骤与前后行为 |
| 可见 UI | 同一终端尺寸与状态的 before/after（`tmux capture-pane` 输出或 `script` 录屏） |
| 交互（多步/键盘/焦点） | 编号步骤 + 各步 capture 输出；快捷键变更附按键序列 |
| 编辑器/高亮 | 冒烟集相关用例输出；语法表变更附测试名 |
| LSP 集成 | `make smoke-lsp` 输出，或 mock 桥接测试输出 |
| Spring 集成 | runner 相关测试输出；热重载路径的人工验证步骤 |
| 性能 | bench 前后对比（同机器同构建），引用 `docs/perf-budgets.json` 指标编号 |
| 配置/迁移 | 旧配置文件启动实例验证；CHANGELOG 条目 |
| 纯重构 | 「无可见行为变化」声明 + 全量测试输出 |
| 文档/脚本 | 所跑命令；无用户可见变化时写明 |

**性能证据纪律**：涉及 UI/编辑器/LSP 的 PR 必须附 bench 前后对比；
预算只报告不阻塞，但新引入的超预算要在 PR 里逐项解释。
**禁止**：上调预算、删除场景、缩小规模让数据变好看。

## 决策与范围变更

- 定位/架构/约束取舍 → 新建 `docs/DECISIONS/NNNN-*.md`（格式见该目录 README）；
- 修订「明确不做」清单（索引数据库、调试器、Web/GUI、远程开发、跨仓依赖）→ 必须先有
  ADR + 人类批准，参照演进计划 P3 的处置流程（人类拍板后才动工）。

## 发布

- 版本与打包：`RELEASE_CHECKLIST.md`（六平台、内嵌 JDT-LS 来源与哈希、SHA256SUMS）；
- CHANGELOG：Keep a Changelog 格式，每个用户可见变更进 `[Unreleased]`。