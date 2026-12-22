# Cortado 演进计划（2026-12）

> 研读对象：zed-industries/zed、DEEIX-AI/Winc、l0ng-ai/openidea、1lck/Lithe-IDEA
> 本计划只覆盖 Cortado 自身仓（Cortado 为独立产品，外部件定位，遵 D2 裁定：
> 不进 go.work、零代码级跨仓引用、满足 EVOLVE-BASELINE）。

## 一、四个参照仓库的研读纪要

| 仓库 | 栈 | 对 Cortado 有迁移价值的做法 |
|---|---|---|
| **Zed** | Rust + 自研 GPUI（GPU UI） | ① 扩展生态把 LSP/DAP/context-server 统一为「扩展」打包分发；② AI 助手面板 + MCP 支持是内置一等公民；③ `AGENTS.md` + `.agents/skills/` 把 AI 协作规则做成可加载的 Skill（单一真源）；④ 许可证合规自动化（cargo-about 进 CI） |
| **Winc** | Rust + 自研 CPUI（CPU 渲染） | ① **性能预算制**：`cargo xtask bench` 对启动/内存/滚动设硬预算并持续测量（95ms 冷启、1ms 击键到帧）；② 编辑器内核（winc-core：文本/编辑/撤销/diff）与 UI 完全解耦；③ 语法高亮预编译 DFA 表，运行时零开销；④ 重模块（Git/终端/SSH）可整体关闭，首启设置页按需装；⑤ CLI 集成（`wince --wait` 可作 Git 编辑器）；⑥ 远端开发 = 远端常驻 server 进程 + watch 进程；⑦ 签名应用内自更新；⑧ Fluent i18n 生成词条 + CI 校验 |
| **OpenIDEA** | Tauri + Rust（Rust 核心） | ① IntelliJ 复刻策略：**以「IDEA 行为即基准」的规范文档**（DESIGN.md + tokens.css，token 即插件主题契约）；② `ide-*` 一域一 crate，ide-host 独立 server 二进制支撑远端开发；③ 插件 = 沙箱 WASM 组件，`wit/` 接口版本化；④ 质量体系成建制：`evals/`（golden 基准）、`fixtures/`、`perf/budgets.json`、`e2e/`、每语言 smoke；⑤ **PR 证据表**：按改动类型规定必须附的证据（截图/录屏/测试/基准）；⑥ 公开对标 IntelliJ 的基准数据（0.9s 开窗 vs 3.1s） |
| **Lithe-IDEA** | Viva（Go 原生工作台）+ Rust Core | ① 与 Cortado 栈最近的参照：**Go 原生 UI + 独立核心**，Viva 经 commit pin 的 fork 维护、上游 PR 回流；② **按需插件**：LSP/构建/调试器「用到才挂，零空闲占用」；③ 插件契约单一真源（contract/v1 + 能力版本号 + API 编号目录 + 协议变更日志），四语言 SDK；④ 增量自更新按发布包字节哈希生成补丁，运行时 bundle 只读校验；⑤ Agent Note（中文）做架构决策真源 + skill 入口；⑥ 编辑器/工作台性能预算 + 平台特性矩阵公开跟踪 |

### 共性结论（四仓都有、Cortado 缺的）

1. **性能预算 + 基准公开**：Winc/OpenIDEA/Lithe 全部有预算文件与基准脚本，且 PR 必须附性能证据；
2. **AI 协作制度化**：AGENTS.md / skills / agent notes，把「AI 怎么写这个仓」文档化；
3. **决策真源化**：把架构取舍写成带日期的记录，而不是散在对话里；
4. **契约与版本纪律**：插件/主题/i18n 全部生成 + 校验脚本进 CI；
5. **远端开发 = 独立 server 进程**：三家（Zed/Winc/OpenIDEA/Lithe 全部）都这么解。

## 二、Cortado 现状基线（本计划的事实前提）

- Go 1.26 模块 `gide`，TUI（rivo/tview + gdamore/tcell），单二进制 ≤ 50MB；
- 范围：Spring Boot + Git；JDT-LS / Spring Boot LS 桥接；tree-sitter 高亮（J/YAML/Properties/XML）；
- go-git 集成状态/提交/推送/拉取；Spring Initializr 项目向导；runner + 热重载；主题/快捷键系统；
- 工程面：EVOLVE-BASELINE B1–B8 已对齐；CI 门禁齐全（gofmt/vet/build/test -race/govulncheck/覆盖率/冒烟）；
  38 个测试文件；Makefile 六平台交叉打包；首帧 <300ms 已有冒烟断言。
- **缺口**：无 README（对外门面缺失）；无性能预算登记表与基准脚本（无「预算制」）；
  无决策记录（决策散在对话/PROMPTS 里）；JDT-LS 在无 Java 项目时也常驻（不满足 Lithe 的零空闲占用）；
  编辑器逻辑与 tview 视图耦合（替换 UI 绑定的原始设想未落地为接口纪律）；
  无远端开发；启动页/首次运行体验缺失；无自更新。

## 三、涉及层级声明

- 本计划**全部落在 L4（产品）内部**，不触碰 L0 契约层 / L1 dbcore 内核 / L2 平台服务 / L3 绑定层；
- 维持 D2 裁定：**零跨仓引用、零 replace、不进 go.work**；演进不与 workspace 的其它产品互相 import；
- 唯一与治理体的接口是纪律对齐：继续满足 `EVOLVE-BASELINE.md`（B1–B8）与健康检查口径。

## 四、阶段计划

### P0 · 纪律对齐（0 用户可见变更，2 周内）

| # | 改动 | 参照 |
|---|---|---|
| P0-1 ✅ | 新增 `README.md`（en）+ `README.zh-CN.md`：定位、安装、截图、功能矩阵、路线图 | Winc/OpenIDEA/Lithe |
| P0-2 ✅ | 新增 `AGENTS.md`：AI 协作规则（命名/包边界/测试要求/PR 要求）+ `.agents/skills/`（pr / verify / bench 三个 skill） | Zed/Lithe/OpenIDEA |
| P0-3 ✅ | 新增 `docs/DECISIONS/`：决策记录目录（ADR 格式：日期/背景/决策/被否方案/回滚） | Lithe agent notes |
| P0-4 ✅ | `docs/perf-budgets.json` + `scripts/perf/bench.sh`：基线 = 冷启、首帧、稳态内存、击键延迟、打开 1GB 文件；每次涉及 UI/编辑器/LSP 的 PR 附前后对比 | Winc xtask bench / OpenIDEA budgets |
| P0-5 ✅ | `docs/CONTRIBUTING.md`：含 **PR 证据表**（按改动类型规定证据：UI 截图、性能前后数、LSP 行为、配置迁移） | OpenIDEA |
| P0-6 ✅ | CHANGELOG 保持 Keep a Changelog（已有），补「版本策略」小节 | OpenIDEA |

**验收**：CI 新增 bench 读预算（不阻塞、只报告）；AGENTS.md 可被新会话直接消费。

### P1 · 按需挂载与解耦（性能与架构，1 个迭代）

| # | 改动 | 参照 |
|---|---|---|
| P1-1 ✅ | LSP 服务器**按需启动**：项目探测到 Java/Spring 才拉起 JDT-LS/Spring-LS，纯 Go/Python 项目零 Java 进程（Lithe 零空闲占用；也是内存承诺 <200MB 的最强保障）。已实现：`internal/lsp.IsJavaProject` 有界探测 + `newLanguageServer` 返回 nil（ADR-0005） | Lithe |
| P1-2 ✅ | 编辑器内核收敛：`internal/editor-core` 与 tview 视图分离，`internal/ui/editor` 只做渲染映射。高亮引擎与 HighlightWorker 已迁入 `internal/editor-core`（ADR-0006），边界 lint 强制；P1-2b（文本缓冲提取）随第二绑定立项于 2026-12-16 成立，已落地为 `internal/core/session`（`Host` 门面持有缓冲/文档/轮询，ADR-0014/0015） | Winc winc-core / PROMPTS 原始设想 |
| P1-3 ✅ | 高亮 worker 与 LSP 诊断 worker 的背压与取消路径收口：`HighlightWorker` 的 `Request`/`Stop` 竞态不再 panic（此前 `Stop` 关闭请求通道，并发最后一发就是 send on closed channel；现在只经 `done` 退出，`Request` 前后都 select `done`），单槽背压（最新请求覆盖待处理请求）与「已取消请求不投递」由测试钉住；LSP 诊断轮询的取消路径由 `TestLanguageServerActivationStopsWithUI` / poll 测试覆盖 | Winc（keystroke-to-frame 预算的 Go 侧等价物） |

**验收**：bench 基线全绿；纯 Go 项目运行时零 Java 进程（进程表冒烟）；`internal/editor-core` 无 tview import（go vet / 自定义 lint 检查）。

**P1 执行记录（2026-12-08）**：P0 期 bench 即为改动前基线（见 docs/perf-budgets.json 旁的 bench 输出）；本次改动后 bench 无回归，16 包 go test 与 -race 四包全绿，边界 lint 接入 `make check` 与 CI。零 Java 进程的进程表冒烟在本机无 JDT-LS 运行时的前提下由「nil 服务器 + 不调用 Activate」的接线测试等价性证明。

### P2 · 体验面（1–2 个迭代，均不新增长期约束）

| # | 改动 | 参照 |
|---|---|---|
| P2-1 ✅ | **Search Everywhere 式**快速框（TUI 单输入框：文件名/符号/动作三类结果，路由层已有 Action 枚举可直接复用）。已实现：`SearchEverywhere` 动作（Ctrl+E），文件索引有界走查 + LSP 符号（服务器就绪时）+ 动作清单，Enter 跳转 / Esc 取消，脏文件走原生未保存对话框。**文件树本身仍是占位实现**（只显示 Git 变更节点），本次未改——搜索是首个真实文件索引来源，后续 P2-2 可复用 `projectFiles` | OpenIDEA/Lithe |
| P2-2 ✅ | Git 补强：stash、`git worktree` 管理（Lithe 的一等公民）、提交图简化视图（终端渲染）——子项 P2-2a/b/c 均已交付（见下） | Lithe/Winc |
| P2-2a ✅ | **stash（完整）**：服务接口 + 纯 plumbing git 操作层（见上行 + ADR-0007）+ UI 接线：`StashPush`（Ctrl+Shift+S，消息输入 + u 切换 untracked）与 `StashList`（Ctrl+Shift+D，列表 Enter=pop / a=apply / d=drop），全部经 worker goroutine + presenter | Lithe/Winc |
| P2-2b ✅ | **worktree 管理（git 操作层）**：`Worktrees/AddWorktree/RemoveWorktree`（`internal/git/worktree.go`，纯 plumbing 已拍板）：写 `.git/worktrees/<name>/{HEAD,gitdir,commondir,index}` 元数据 + worktree 根 `.git` 指针文件，检出走树遍历写文件（不碰 index）；列表跳过失效元数据（同 `git worktree list`），拒绝主仓内路径；删除移除元数据与管理引用。UI：`Worktrees`（Ctrl+Shift+W）管理面板，'a' 添加（路径输入）/'d' 删除，变更后自动刷新列表 | Lithe |
| P2-2c ✅ | **提交图简化视图（终端渲染）**：`RenderCommitGraph`（`internal/git/commitgraph.go`）把 `Log` 结果渲染为 git log --graph 风格 ASCII 图（首父链竖线 '*' 列，merge 开侧列并画 '\|' 连接，侧道结束画 '/'）；`HistoryGraph` 快捷键 Ctrl+Shift+H 在底部面板展示。合并拓扑下侧道关闭为启发式（hash→列映射无法表达一提交多列），复杂 DAG 形状以 git CLI 为准 | Lithe/Winc |
| P2-3 ✅ | **运行配置文件 `.gide/run.json`**（Winc 思路：项目内可提交、团队共享）：`internal/runconfig`（Load/Write，缺失静默、坏文件报错并回落用户配置）；存在时优先于用户级 store，UI 增删改都写回项目文件（团队共享）；**迁移说明**：旧的用户级 run 配置继续可读（项目文件不存在时回落），无任何旧数据需要迁移；空 `runConfigs` 列表也被尊重（不再自动探测主类） | Winc |
| P2-4 ✅ | 首次启动设置页（`modal.Setup`：主题 T / 语言 L / Git·JDT-LS·终端开关 G·J·R，Enter 应用）：存在用户 store 且配置未完成首启时自动弹出；选择落盘 `firstRunComplete`、主题变更即时重绘；模块开关生效：关闭 Git 不启动 git worker、关闭 JDT-LS 不激活语言服务器；旧配置无这些字段时 normalize 补默认（全开、语言 en） | Winc |
| P2-5 ✅ | CLI 增强：`gide --wait FILE` 单文件编辑器（Ctrl+S 保存退出、Esc 放弃退出），可作 `git config core.editor "gide --wait"`；`gide -` 读 stdin 写入临时文件并在启动后打开 | Winc |

**验收**：每项有冒烟测试；P2-3 配置文件有迁移说明（旧配置兼容读）。

### P3 · 远端开发（最大新增面，先提案后实施）

| # | 改动 | 参照 |
|---|---|---|
| P3-1 ✅ | `gide-server` 独立进程：stdio/JSON-RPC 协议（**协议先定义在 `docs/spec/`，再写实现**——本仓内自持契约，不涉及 L0 跨语言生成，但沿用「spec 先行」纪律）；实现 `internal/remoteproto`（编解码 + Dispatch + 路径沙箱）+ conformance 套件（`net.Pipe` 模拟 server） | Winc winc-server / OpenIDEA ide-host |
| P3-2 ✅ | 客户端侧：远端项目 = 本机 UI + 远端 server；文件树/LSP/Git 命令全部经 server 代理；LSP 保持在远端进程（Gode 如何做：JDT-LS 也跑在远端，零本机 Java）——已交付：`internal/remote`（客户端 + 适配器）+ `internal/remoteserver`（server handler）+ UI 注入点 + 集成测试；CLI：`gide --remote PROJECT`、`gide server <root>` | Winc/OpenIDEA |
| P3-3 ✅ | 连接信息存配置（复用 JSONStore），断线重连——已交付：`config.RemoteProjects` 连接信息记录（旧配置兼容读、无迁移）、`internal/remote.Session` 断线检测 + 重连（适配器透明换入）、`ui.RemoteSession` + Ctrl+Shift+R 重连动作 | Lithe |

**决策要求**：P3 是对 PROMPTS 原始约束「不实现远程开发」的**显式修订**——按本治理体规则，
约束修订须人类拍板（同 idea-editor/go.work 处置的追认流程）。建议先做 P3-1 协议草案评审，
评审通过再动工，默认不启动。

> **2026-12-12 执行记录**：P3-1 协议草案（`docs/spec/remote-protocol.md` v0.1）完成并经
> 人类拍板（`继续`）：传输选 newline-JSON（可 grep 调试，base64 传二进制）、v0.1 白名单
> 不含 watch/push/pull（按 minor 演进）、方法面覆盖 file/git(status·stage·commit·history·
> stash·worktree)/lsp.request 透明转发。ADR-0008 落地。
>
> **2026-12-12 执行记录（P3-3）**：连接信息存配置 + 断线重连完成（ADR-0008 执行记录段）。
> P3 系列至此全部交付；协议无版本变更（客户端行为，不升 minor）。

**验收**：协议文档 + conformance 测试（模拟 server）；本地 socket 冒烟；文档含安全说明（stdio vs TCP）。

### P4 · 分发与生态（按信号触发，不排期硬承诺）

| # | 改动 | 触发条件 |
|---|---|---|
| P4-1 ✅ | 签名应用内自更新（下载 → 校验 → 原子替换） | 用户要求跨平台一键升级的反馈出现 |
| P4-2 ✅ | **进程外扩展**：注册表 + 插件协议版本号 + conformance（本仓内微型 plugin-runtime） | P3 落地后出现真实扩展需求；在此之前不做（避免重蹈 workspace 规则 7 的进程外复杂度） |
| P4-3 ✅ | MCP 配置约定（`.gide/mcp.json`）：只读注册外部 MCP 工具供 AI 助手用，**不引入任何跨仓依赖** | AI 功能需求出现 |

**P4 执行记录（2026-12-08）**：人类确认只做 P4-3 + P4-1，P4-2 暂缓（进程外
扩展暂不排期）。两项均已交付：P4-3 = `internal/mcpconfig` + `gide mcp list|validate`
（ADR-0009，spec `docs/spec/mcp-config.md`）；P4-1 = `internal/update` + `gide update`
（ADR-0010）。

**P4-2 重启交付（2026-12-15）**：人类拍板重启。ADR-0011 = `internal/pluginregistry`
+ `internal/pluginproto` + `internal/pluginruntime` + Search Everywhere `plugin`
类别 + `gide plugin list|validate`，spec `docs/spec/plugin-protocol.md`；
四条边界（仅命令贡献、注册表白名单即安全边界、协议独立于 remote、无 URL 传输）
全部落地；conformance 八场景绿。

**不做清单（延续原始硬约束，除非人类另行修订）**：
- ❌ 索引数据库（结构索引由 LSP 承担）
- ❌ 调试器（DAP 留作 P3 远端协议的可选能力，不排期）
- ❌ Web 端 / 多窗口 GUI（**2026-12-16 已由 ADR-0012/0013 修订**：引入「无头核心 + TUI/GUI 两个薄适配器」，`gide-gui` 为只读预览；Web 端与多窗口仍不做）
- ❌ 跨仓依赖（dbcore/host-sdk 等一律 versioned require 之外不引入）

## 五、迁移步骤（按阶段）

1. 每阶段从最新 `main` 切分支，PR 走 Draft → ready（参照 Lithe 的 CI 用量纪律）；
2. P0 纯文档与脚本 → 独立小 PR 合入主干；
3. P1 先补基线（bench.sh 记录改动前数）→ 再动代码 → PR 附前后对比；
4. P2 按功能逐个 PR，配置类改动（P2-3）带迁移说明与旧数据读测；
5. P3：先出协议草案 ADR → 人类评审 → 才进 P3-2 实施；
6. 每阶段结束：更新 README 功能矩阵 + CHANGELOG。

## 六、回滚步骤

- 纪律类（P0）：纯文档/脚本删除即回滚，无兼容负担；
- 架构类（P1）：`editor-core` 接口化为纯重构，语义不变可整体 revert；按需挂载回滚 = 恢复启动即拉起 LSP（单 flag）；
- 功能类（P2）：`.gide/run.json`、设置页均为新增文件，不读也能跑；worktree/stash 为纯增量命令；
- 协议类（P3）：协议版本号隔离（v1），客户端检测不支持即降级为本地模式；
- 全程不触碰 L0–L3，不影响工作区其他产品，回滚半径始终限于本仓。

## 七、风险与开放问题

1. **tview 天花板**：TUI 的交互上限（搜索面板、diff 图）可能在 P2 收尾时显现——届时以 P1-2 的解耦为前提，
   评估第二绑定（fyneui/workspace 已有），**不提前**重建 UI；
2. **JDT 深度**：OpenIDEA 的 Java 智能靠 JDT LS + 补丁；Cortado 保持「桥接而非深集成」，Refactor/调试不在路线图；
3. **单二进制 vs 按需模块**：Winc 靠 crate 特性开关，Cortado 用 Go interface + flag 等价实现，注意二进制体积预算（50MB）不被资源附件撑爆；
4. **性能预算的诚实性**：预算只增报告不阻塞（Lithe 口径），但 PR 引入的新超预算必须逐项解释，禁止上调预算/删场景/缩规模「让数据好看」——写进 AGENTS.md 硬规则。