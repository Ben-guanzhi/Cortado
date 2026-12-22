# ADR-0004 · 演进计划采纳（2026-12研读）

- 状态：accepted
- 日期：2026-12-12
- 决策者：人类（研读 Zed/Winc/OpenIDEA/Lithe 后要求生成演进计划）

## 背景

四个参照仓库（Zed、Winc、OpenIDEA、Lithe）呈现共同范式：性能预算制、AI 协作
制度化（AGENTS.md + skills）、决策真源化（ADR/agent notes）、按需挂载（零空闲占用）、
远端开发 = 独立 server 进程。Cortado 已具备 CI 与冒烟，但缺预算登记、决策落档、
按需挂载与解耦纪律。

## 决策

采纳 `docs/EVOLUTION-PLAN-2026-12.md` 的五阶段路线：

- **P0** 纪律对齐（README/AGENTS.md/DECISIONS/perf-budgets/CONTRIBUTING）—— 纯文档与脚本，无用户可见变更；
- **P1** LSP 按需启动 + `editor-core` 与 tview 解耦（纯重构）；
- **P2** Search-everywhere、worktree/stash、`.gide/run.json`、首启设置页、CLI `--wait`；
- **P3** 远端开发（`gide-server` 协议先行）——**修订 ADR-0002 的「不实现远程开发」，需人类另行批准**；
- **P4** 自更新 / 进程外扩展 / MCP 配置 —— 按信号触发，不排期。

## 被否方案

- 一次性大重写（换 Rust/GPUI）：违背 ADR-0001，且与「减法代」工作区纪律冲突；
- 直接上插件系统（Zed 扩展模型）：在按需挂载（P1）与解耦（P1-2）未完成前，
  插件协议会建立在未收敛的接口上（演进计划风险节）。

## 后果

- P0 起每个架构触及型 PR 附预算前后对比（bench skill）；
- 决策一律走 ADR；P3 若批准会新增 ADR-0005+；
- 不触碰工作区 L0–L3，维持独立外部件定位。

## 回滚

计划文档整体删除即可（描述性文档）；已落地的阶段按演进计划第五、六节各自回滚。