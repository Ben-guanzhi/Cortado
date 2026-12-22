# ADR-0001 · 终端 TUI 单二进制定位

- 状态：superseded by ADR-0012（2026-12-16：定位改为「无头核心 + TUI/GUI 两个薄适配器」；本文其余条款仅作历史记录）
- 日期：2026-12-12
- 决策者：人类（初始设计，PROMPTS.md 00 号提示词）+ AI 起草本 ADR

## 背景

轻量 IDE 的三条路线：GUI 原生（重构建链）、Electron/Web（违背轻量初衷）、
终端 TUI（Go + tview/tcell 单二进制）。目标用户要在服务器/远程主机上也能用
（SSH 场景），且启动要快（首帧 < 300ms）、内存 < 200MB。

## 决策

Cortado 采用终端 TUI：rivo/tview + gdamore/tcell，单 Go 二进制（含 CGO 编入的
tree-sitter parser），六平台交叉编译，二进制硬门禁 50 MiB。

## 被否方案

- Electron/Web UI：违背单二进制与轻量承诺，且与 SSH 场景优势重复（TUI 在 SSH 里天然可用）；
- Fyne 等 GUI 绑定：当时无 Go 原生跨平台渲染需要；保留为 P1 解耦后的第二绑定候选（见演进计划 P1-2/P2 风险节）；
- Rust GPUI 路线（Zed/Winc）：栈不符、语言服务集成成本不对称。

## 后果

- SSH/无头环境可用；分发即拷二进制；
- TUI 交互上限存在（搜索面板、diff图等），以 `ui.App` 接口隔离，未来可换绑定（ADR-0004 演进计划跟踪）；
- CGO 交叉编译依赖目标平台 C 编译器（RELEASE_CHECKLIST.md 已固化）。

## 回滚

重写 UI 层（`internal/ui/**` 映射到新绑定），编辑器内核与 LSP 桥接不变；ADR-0004 中 P1-2 的
`editor-core` 收敛正是为这一刻做的准备。