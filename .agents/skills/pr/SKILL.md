---
name: pr
description: 提交 PR 前的检查清单与证据准备（Cortado）
---

# 提 PR 检查清单

## 流程

1. 从最新 `main` 切分支；`gh pr create --draft`（Draft 只跑 Linux 检查，省 CI 用量）。
2. 本地先跑：
   - `make check`（test / vet / build）
   - `make smoke`（冒烟集：首帧 <300ms、组件查找替换、高亮、worker 退出等）
3. 涉及 UI/编辑器/LSP 性能面 → 跑 `.agents/skills/bench/SKILL.md` 的基准，
   取改动前后对比数字。
4. 修改了配置结构（`internal/config`）→ 从旧版本配置启动验证迁移。

## PR 描述骨架

- 类型：feat / fix / docs / release / refactor（一次 PR 只解决一件事）
- 功能点清单：逐条列出，**细小改动也要列**，让 reviewer 不用猜
- How it was verified：按下面的证据表填
- 决策：若改动触及宪法（见 AGENTS.md），附 `docs/DECISIONS/` 的 ADR 编号

## PR 证据表（Cortado 版）

| 改动类型 | 必须附的证据 |
| --- | --- |
| Bug 修复 | 修复前失败、修复后通过的测试；无法自动化时给精确复现步骤与前后行为 |
| 可见 UI | 同一终端尺寸与状态的 before/after（TUI 用 `script` 录屏或 `tmux capture-pane` 输出） |
| 交互（多步/键盘/焦点） | 编号步骤或录屏；键盘绑定变更附按键序列 |
| 编辑器/高亮 | 冒烟集中相关用例输出；涉及语法表时附测试名 |
| LSP 集成 | `make smoke-lsp`（需 `GIDE_TEST_JAVA` 与 `GIDE_TEST_RUNTIME_ARCHIVE`）或 mock 测试输出 |
| Spring 集成 | runner 相关测试输出；热重载路径的人工验证步骤 |
| 性能 | bench 前后对比（同一机器），引用 `docs/perf-budgets.json` 的指标编号 |
| 配置/迁移 | 旧配置文件启动实例；CHANGELOG 条目 |
| 纯重构 | 「无可见行为变化」声明 + 全量测试输出 |
| 文档/脚本 | 所跑命令；「无可见变化」 |

## 宪法自查表（每个 PR 逐项回答）

- [ ] 无 tview/tcell import 进入纯逻辑包（`internal/ui/editor` 内仅视图文件可 import）
- [ ] 新增 goroutine 有退出路径；`Close(ctx)` 路径被测
- [ ] 无跨仓依赖、无新增长期约束之外的 scope creep
- [ ] 影响定位/架构的取舍已写入 `docs/DECISIONS/`
- [ ] CHANGELOG 条目已加（Keep a Changelog 格式）