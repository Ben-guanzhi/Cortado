类型：feat | fix | docs | release | refactor

<!-- 每个 PR 只解决一件事；功能与重构不要混在同一 PR。 -->

## 功能点

<!-- 逐条列出，细小改动也要列。 -->

- ...

## How it was verified

<!-- 命令与输出（make check / make smoke / smoke-lsp / bench 前后对比……）；
     按下方「PR 证据表」附对应类别的证据。 -->

- ...

## 决策

<!-- 触及宪法的改动附 docs/DECISIONS/ 的 ADR 编号；没有则写「无」。 -->

- ...

<!-- PR 证据表（docs/CONTRIBUTING.md）：

| 改动类型 | 必须附的证据 |
| --- | --- |
| Bug 修复 | 修复前失败、修复后通过的测试；无法自动化时给精确复现步骤与前后行为 |
| 可见 UI | 同一终端尺寸与状态的 before/after（tmux capture-pane 输出或 script 录屏） |
| 交互（多步/键盘/焦点） | 编号步骤 + 各步 capture 输出；快捷键变更附按键序列 |
| 编辑器/高亮 | 冒烟集相关用例输出；语法表变更附测试名 |
| LSP 集成 | make smoke-lsp 输出，或 mock 桥接测试输出 |
| Spring 集成 | runner 相关测试输出；热重载路径的人工验证步骤 |
| 性能 | bench 前后对比（同机器同构建），引用 docs/perf-budgets.json 指标编号 |
| 配置/迁移 | 旧配置文件启动实例验证；CHANGELOG 条目 |
| 纯重构 | 「无可见行为变化」声明 + 全量测试输出 |
| 文档/脚本 | 所跑命令；无用户可见变化时写明 |

性能证据纪律：涉及 UI/编辑器/LSP 的 PR 必须附 bench 前后对比；
预算只报告不阻塞，但新引入的超预算要在 PR 里逐项解释。
禁止：上调预算、删除场景、缩小规模让数据变好看。 -->