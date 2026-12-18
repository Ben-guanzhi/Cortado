# ADR-0012：双前端定位（无头核心 + TUI/GUI 两个薄适配器）

- 状态：accepted（人类 2026-12-16 指示引入 GUI 前端；同日把 ADR-0001 置为 superseded，并按本文修订 AGENTS.md 宪法 1）
- 日期：2026-12-16
- 决策者：人类（方向与范围）+ AI 起草
- 涉及层级：L1（产品定位）、L2（分层纪律）

## 背景

ADR-0001 把 Cortado 定位为「终端 TUI 单二进制」，但其「后果」节已经写明：
「TUI 交互上限存在（搜索面板、diff 图等），以 `ui.App` 接口隔离，未来可换绑定」。
ADR-0006 的「未做（P1-2b，显式推迟）」节进一步写明：文本缓冲整体提取为纯模型的
触发条件是「第二绑定提案真正立项时」。该条件于 2026-12-16 由人类指示成立。

事实基线（2026-12-16 在本仓实测，与 `docs/PROJECT-STRUCTURE.md` 一致）：

| 项 | 实测值 |
|---|---|
| 规模 | 27 包（25 internal + 2 cmd）、83 个源文件 / 19,230 行、60 个测试文件 / 11,321 行 |
| 前端热点 | `internal/ui` 3,720 行（`app.go` 704 行）、`ui/modal` 1,613 行、`ui/editor` 785 行 |
| 文本存储 | 编辑器文本仍在 `tview.TextArea` 内（`internal/ui/editor/view.go:20`、`:36`），`Component` 只是协调层 |
| 反向依赖 | `internal/editor-core/highlight.go:25`、`internal/ui/editor/editor.go:15`、`internal/config/config.go:15` 均 import `internal/ui/theme`，而 `theme.Theme.Colors` 是 `map[Token]tcell.Color`（`theme.go:28`） |
| 契约单源 | `remote.*` 方法名有 13 个常量（`remoteproto/codec.go:22`–`:43`）+ 17 个字面量（`remoteserver/server.go:170`–`:193`）；26 个 Action（`keymap.go:13`–`:64`）无 golden；12 个事件（`event/bus.go:15`–`:26`）无字符串名 |
| 夹具 | 全仓 **0 个 `testdata` 目录** |
| 调度耦合 | `terminal.queueUpdate`（`ui/terminal.go:127`）是唯一的跨线程投递手段，无抽象接口 |

## 决策

1. **定位改为「无头核心 + 两个薄适配器」**：核心拆为 `core/project`（服务协调：
   FS/LSP/Git/构建/运行/插件）、`core/session`（会话协调：条目、分栏、活动面板、
   动作分发、布局持久化）、`core/actions`（动作单一事实来源）、`viewmodel`
   （纯 DTO）、`syntax`（token 词汇表）；适配器为 `ui/tui`（现有 tview 平移）与
   `ui/gui`（新增）。
2. **依赖单向**：`core/**`、`syntax`、`viewmodel` 不得 import 任何 `internal/ui/**`；
   适配器不得构造服务、不得直接读写配置文件、不得新增独有动作或事件。
3. **TUI 全程可发布**：GUI 建立在独立入口（build tag + `cmd/gide-gui`）之上，
   默认 `make build` 的产物、体积门禁与启动预算不变。
4. **契约冻结先行**：Action id、事件名、配置字段、`remote.*`/`plugin.*` 协议方法与
   错误码在 GUI 消费之前必须有夹具（L4/L5）；改名视为破坏性变更。
5. **预算分账**：二进制体积、启动、内存按构建目标分别核算，不共用 `perf-budgets.json`
   里 TUI 的口径（`docs/perf-budgets.json` 现有 5 条预算保持不动，GUI 另开条目）。
6. **坐标与编码统一**：对外 0-based 行 + UTF-16 列，UTF-8 ↔ UTF-16 转换集中到一个包，
   表驱动测试覆盖中文/emoji/组合字符。

## 被否方案

| 方案 | 否决原因 |
|---|---|
| 在 GUI 里再实现一遍业务 | 直接违反验收标准「单一事实来源 + 两个薄适配器」 |
| 一次性重写 UI 层 | TUI 是唯一可用前端，重写期间无可用产物，违反 R8 |
| 维持 TUI-only | 与人类 2026-12-16 的指示冲突 |
| 以 WebView 作为 GUI 技术底座 | 宪法 1「不做 Web 端」未修订；WebView 方案另需独立 ADR |

## 后果

- **取代** ADR-0001：§决策第 1 条（TUI 单二进制）、§被否方案中「Fyne 等 GUI 绑定」的
  措辞、§后果第 3 条（`ui.App` 隔离）。
- **修订** ADR-0006：§决策.1 的「theme 词汇表例外」改为上移 `internal/syntax`；
  §未做（P1-2b）由「不做」改为「P1 必做」。
- **修订** AGENTS.md 宪法 1：删除「不做 GUI 窗口」，其余五条不变（不 Web 端、不索引库、
  不调试器、不跨仓依赖）。
- 新增发布矩阵条目（GUI 产物）与预算条目；`RELEASE_CHECKLIST.md` 需同步。
- 已知代价：P1 的真实工作量在「文本缓冲从 tview 移出」，不在「拆文件」；按行数估算会失真。

## 回滚

删除 `ui/gui` 与 `cmd/gide-gui`，核心包保留（对 TUI 无回归）；ADR-0001 恢复 accepted，
ADR-0006 恢复原状；预算与发布矩阵移除 GUI 条目。
