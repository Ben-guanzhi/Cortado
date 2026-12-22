# Changelog

本文件记录 Cortado 的全部显著变更，格式遵循
[Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本遵循[语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

## [0.2.0] - 2026-12-22

### Added
- 状态双轨收敛（ADR-0017 G8）：LSP 阶段展示拼写统一为 `Host.LSPLabel()`（细
  `ActivationLabel`，无 server 为 "Java off"），`viewmodel.Status` 新增共享展示字段
  `LSPLabel`，两适配器状态栏不再各显示一套拼写（修掉 TUI "Failed"/GUI "failed"、
  TUI "Java off"/GUI "off" 的词汇漂移）；TUI 状态栏 git 计数（分支/修改/ahead/behind）
  改直读 `Host.GitStatus()` 投影，不再经 `git.RepositoryStatus` 往返。GUI 无 LSP
  客户端时状态栏由 "off" 改为 "Java off"（与 TUI 一致）
- LSP 诊断所有权下沉到无头核心（ADR-0016 G7）：诊断轮询/缓存/陈旧判定从 TUI 适配器
  移入 `internal/core/session`（`LSPPoller`：适配器经 `SetCurrentDocument` 推送当前
  文档，核心轮询器喂 didOpen/didChange、判陈旧、去重并接受批次），`Host` 新增
  `StartLSPPoller/LSPDiagnostics/LSPDiagnosticsRevision/LSPDiagnosticsChanged/LSPState/
  LSPActivationState/LSPChanged/SetCurrentDocument/LSPRevisions` 与
  `HostOptions.LSP/LSPDocuments/LSPRevisions`；TUI 删 `pollLanguageServer`、镜像改读
  Host 两个水平信号并从当前事实重建（修复单 `select` 吞没另一路信号导致状态标签与
  波浪线不刷新的 bug）；GUI `Frame.Diagnostics`/`Status.LSP` 接通投影通路（无客户端
  注入时为诚实零值，将来接客户端渲染层零改动）
- 工作区状态读侧下沉到无头核心（ADR-0015 G6）：git 状态轮询从 TUI 适配器移入
  `internal/core/session`（`GitPoller`：一个轮询器、一份投影、两个适配器共享），
  `Host.GitStatus/RefreshGit/StartGitPoller/GitChanged` 成为唯一读入口；写侧
  （commit/push/pull/stash 与错误 UX）留在适配器。TUI 的 `pollGit` 删除，首读
  保持同步契约；GUI 经 `git status --porcelain` shell-out 接入同一轮询器
  （lint 规则 8 的唯一 `gui/git.go` 豁免），状态栏分支/ahead/behind/变更数不再是空
- 双适配器一致性 golden（ADR-0015 G5）：同一项目在 TUI 与 GUI 下逐字段相等
  （路径、语言、总行数、1-based 光标行列、dirty、git 计数）由
  `internal/viewmodel/testdata/adapters-golden.json` 一份夹具断言；诊断投影的
  UTF-16 列与四级 severity 同源，`editor-core` 只有 error/warning 的既有折叠
  由 golden 显式记录。关闭顺序补并发测试：`Host.Close` 串行化（此前两个退出路径
  同时关闭会二次 `close(done)` panic），GUI 两条退出路径并发调用不再重复关闭
- GUI 适配器接入真实会话（ADR-0015 G4，预览形态）：`gide-gui [PROJECT]` 用
  `internal/core/session.Host` 打开真实项目，文件树来自 `project.Files`（与 TUI
  同一份），点击/Enter 文件经 `Host.OpenDocument` 打开；视口、主题、树折叠/选中
  全部“适配器写、核心回显”（`Source.SetViewport/SetTheme/SetLayout/SetTree`），
  每帧快照不再重置视图状态；投影树按 `Host.Revision()` 缓存（文件集未变不重建）；
  退出经 `Host.Close` 的 3s 兜底（DestroyEvent 与 Ctrl+Q 共用）。演示数据源
  `demoSource` 降为测试夹具；GUI 仍无 LSP/诊断/编辑写回（G5b）
- 进程外插件运行时（P4-2，ADR-0011，`docs/spec/plugin-protocol.md`）：注册表
  `.gide/extensions.json` / `~/.gide/extensions.json`（项目覆盖用户，合并 ≤16，
  命令 argv 上限、env 键数、文件大小全有界）；插件为 stdio JSON-RPC 2.0
  sidecar，显式 `protocolVersion: 1` 握手（版本不符即拒、10s 握手超时杀进程）；
  v1 贡献点仅命令（Search Everywhere 新增 `plugin` 类别，空查询不列出、热贡献
  即时出现、sidecar 死亡贡献点自动摘除）；执行结果 64 KiB 截断后在 modal 展示；
  `internal/pluginregistry` / `internal/pluginproto` / `internal/pluginruntime`
  三包 + conformance 套件（假 sidecar 覆盖握手/不匹配/垃圾进程/死亡摘除/非法
  贡献/多插件隔离/截断/优雅关闭八场景）；CLI `gide plugin list|validate`
- 远端开发客户端侧（P3-2，ADR-0008）：`gide --remote PROJECT` 打开远端项目 =
  本机 UI + `gide server <root>` 子进程；文件树（Search Everywhere）、LSP
  （JDT-LS 惰性激活、跑在远端进程，本机零 Java）、Git 全链路经协议代理；
  `internal/remote` 客户端 + 适配器（`git.Service` / `ui.LanguageServer` /
  `editor.FileAccess` / `ui.FileSource`），`internal/remoteserver` server 侧
  handler；build / run / 新项目在建面守卫提示；集成测试覆盖文件 / Git / 激活语义
- 远端开发协议 v0.1（P3-1，`docs/spec/remote-protocol.md`）：stdio + newline-delimited
  JSON-RPC 2.0、`remote.` 命名空间、握手顺序（版本不匹配 1001）、方法白名单
  （file / git / lsp.request 透明转发，未列方法 -32601）、应用级错误码 1001–1004、
  路径沙箱（`..` 穿越 / 相对路径 / 符号链接逃逸 → 1003）；`internal/remoteproto`
  提供编解码 + `Server.Dispatch` + `ResolvePath`，conformance 套件以 `net.Pipe`
  模拟 server 验证七项语义（ADR-0008，远端开发定位修订经人类拍板）
- 远端连接信息与断线重连（P3-3）：`config.RemoteProjects` 连接信息记录
  （`gide --remote` 与最近项目重开均标记，旧配置无字段兼容读、无迁移）；
  `internal/remote.Session` 断线检测（EOF / 子进程退出）与重连（重新 spawn +
  原子换入，通知处理器跨重连保值适配器）；断线期调用返回 `ErrSessionDisconnected`，
  UI 提示「remote server disconnected」；`Ctrl+Shift+R`（`ReconnectRemote`，本地模式
  no-op）重连，成功后主动刷新 git 状态并清除断线提示（`refreshRemoteState`）；
  `ui.RemoteSession` 接口注入（无 import 环）

### Changed
- 状态栏结构统一（ADR-0018 G8c，无用户可见变化）：`statusbar.Status` 退化为
  `viewmodel.Status` 的类型别名，同字段双结构消失——契约加字段状态栏自动可见，
  TUI 无法再在状态形状上与 GUI 分叉；`Notice`→`Message`、LSP 展示文本归一为
  `LSPLabel`（粗枚举 `LSPState` 保留为分支值），状态栏渲染输出逐字节不变
- 文档与已落地的双前端定位对齐（ADR-0012/0013，纯文档）：两份 README 新增「前端形态」
  功能行与「GUI 适配器（预览）」小节（`gide-gui` 只读预览、嵌套模块、CGO 依赖、构建方式），
  路线图同步双前端已落地；`docs/PROJECT-STRUCTURE.md` 基线刷新到当前提交（31 包、
  `internal/core/**`/`syntax`/`viewmodel`/`gui` 入树、包级规模表与分层图更新、
  ADR 表补 ADR-0012~0017、移除已解决的 `editor-core`→`theme` 反向依赖与工具链钉版风险）；
  `RELEASE_CHECKLIST.md` 新增 GUI 适配器条目（独立 `make check-gui`、不并入六平台产物与
  体积门禁）；演进计划 P0/P4 行标记已交付、P1-2b 标记已落地为 `core/session`、
  「不做清单」的 GUI 条目注明已被 ADR-0012/0013 修订
- TUI 状态栏的「修改:N」不再兼职未保存标记（ADR-0015 G5）：`Modified` 只表示
  git 变更文件数，文档脏状态改为独立的 `Dirty`，有未保存改动时渲染 `*`；无仓库时
  TUI 与 GUI 的状态栏都显示 `-`（此前 TUI 把 `-` 当状态存、GUI 留空）
- 事件契约中立化（ADR-0015 G1b，无用户可见行为变化）：`ThemeChanged` payload
  由 `theme.Theme`（含 tcell 颜色）改为 `viewmodel.Theme`（名称 + 覆盖），TUI 订阅侧
  经 `theme.Resolve` 反解回终端调色板；`ProjectOpened` payload 由 `string` 改为
  `viewmodel.Project{Name, Root}`，CLI 以 `Root` 重开项目。发布点/订阅点全部迁移，
  `internal/event/contract_test.go` 的 payload 表同步改期望值；两条均为 GUI 适配器
  读契约的前置，TUI 行为不变
- 远端 stash 协议扩展（向后兼容）：`remote.git.stash` 新增可选 `author` 字段
  （`{name, email}`），与 `remote.git.commit` 对齐；客户端把 `StashOptions.Author`
  序列化进参数，server 端传入 `git.StashOptions`。缺省行为不变（走 server 全局
  Git identity）；spec `docs/spec/remote-protocol.md` 同步更新
- 依赖升级（修复 govulncheck 报告的 4 个漏洞）：`golang.org/x/net` v0.62.0 →
  v0.64.0（GO-2026-7052/7051），toolchain go1.27.4 → go1.27.5（net/http
  GO-2026-7051/7049、encoding/json GO-2026-7038）；`govulncheck` 现报告无漏洞

### Fixed
- git 状态消费者的启动竞态（ADR-0015 G6）：`startGitPolling` 在 `terminal.Run`
  置 `running=true` 之前就同步首读并发布首个状态事件，而事件消费者与镜像把
  `queueUpdate` 的任何错误当致命错误直接退出——首事件赶在 `running` 翻转前到达
  时 `errUINotRunning` 会让这两个 goroutine 整个会话永久退出，git 状态冻结
  （`waitForState` 2s 超时、`-race` 下必现）。新增 `terminal.queueUpdateWhenRunning`
  对「尚未启动」重试、仅 context 取消或 `closing` 才放弃，两个消费者改用它；
  修复前 `TestGitCommitHistoryBranchAndRemoteWorkflow` `-race` 4/4 红，修复后全绿
- 高亮 worker 的关闭竞态（P1-3）：`HighlightWorker.Stop` 过去会关闭请求通道，
  与并发 `Request`（编辑回调与关闭路径本就走不同 goroutine）撞上即
  `send on closed channel` panic；现在 worker 只经 context 退出，请求通道不关闭，
  `Request` 在发送前后都 select `done`，`Stop` 幂等且不被迟到的编辑阻塞。
  新增测试钉住：4 个发送者与 `Stop` 竞跑 20 轮不 panic、`Stop` 后 `Request`
  是 no-op 且不投递、已取消请求不产生结果、单槽背压只保留最新版本

### Security
- 远端 server 加固（安全复审）：`git.worktree.add` 的 checkout 路径校验
  （非空、相对路径按项目根解析、不得等于项目根本身——否则覆盖 server 自身
  工作区），`git.removeWorktree` 拒绝空 nameOrPath；文件操作沙箱经复审
  确认无缺口（spec §7.5 落档）；自更新与 MCP 注册表加固见前述条目
- 远端路径沙箱补悬挂 symlink 缺口：`remoteproto.ResolvePath` 对 `EvalSymlinks`
  失败的悬挂链接（目标不存在，恰是逃逸向量——OS 在写入/读取时才解析链接）
  改为读 link target 做包含性检查；逃逸即拒（1003），内部合法链接放行；
  `dangling_test.go` 钉住两侧行为
- CLI 增强（P2-5）：`gide --wait FILE` 单文件编辑器（可作 Git 编辑器）；`gide -` 读 stdin
- MCP 工具注册约定（P4-3，ADR-0009）：`.gide/mcp.json`（用户级 `~/.gide/mcp.json`
  覆盖合并、Claude Desktop 兼容条目形状、stdio 白名单校验、含 `url` 报错
  `ErrHTTPUnsupported`）；只注册不执行（Cortado 零 MCP 依赖）；`gide mcp list|validate`
  只读视图（env 值不打印）
- 签名自更新（P4-1，ADR-0010）：`gide update [--check]` —— Ed25519 签名清单
  （manifest.json + manifest.sig）验证 + SHA-256 哈希 + 同目录临时文件下载 + 原子替换
  （Windows 先移至 `.old`，失败回滚）；未配置公钥时 fail-closed 报错；
  `GIDE_UPDATE_PUBKEY` / `GIDE_UPDATE_URL` 运行期覆盖；交互确认提示（y/N，EOF 跳过）；
  维护者侧 `cmd/gide-release`（keygen / manifest / sign，私钥只经环境进入、绝不入库）
- 安全审查加固（2026-12-08，独立代码审查后修复）：自更新公钥长度校验
  （短公钥曾 panic）、`Apply` 重验签名（防手工构造 Release 跳过验签）、
  相对 URL 解析、下载后 fsync、非 Windows 保留可执行位、回滚失败报错含恢复位置；
  MCP 注册表单文件 1 MiB 上限、command/env 键补界、项目级条目在
  `gide mcp list` 输出标 `[project]`（来源信任等级区分）
  与 RELEASE_CHECKLIST 发布通道章节
- 首启设置页（P2-4）：`modal.Setup`（主题/语言/模块开关），首启自动弹出并落盘
  `firstRunComplete`；模块开关生效（Git/JDT-LS/终端可关，关闭则不启动对应子系统）
- 运行配置文件（P2-3）：`.gide/run.json` 项目内团队共享，`internal/runconfig` 读写；
  存在时优先于用户级配置，UI 改动写回项目文件；旧用户配置继续可读（需迁移说明：无）
- Worktree 管理 UI（P2-2b UI）：`Worktrees`（Ctrl+Shift+W）面板，'a' 添加（路径输入 +
  Enter 创建）/'d' 删除选中，变更后自动刷新；stash/worktree/图三个面板统一走
  worker + queueUpdate 范式
- 提交图（P2-2c）：`RenderCommitGraph` 纯函数渲染 git log --graph 风格 ASCII 图，
  `HistoryGraph`（Ctrl+Shift+H）在底部面板展示；合并侧道关闭为启发式
- Stash 快捷键（P2-2a UI）：`StashPush`（Ctrl+Shift+S，消息输入 + u 切换 untracked）、
  `StashList`（Ctrl+Shift+D，Enter=pop / a=apply / d=drop），异步执行后状态栏反馈
- git worktree 管理（P2-2b）：`Worktrees/AddWorktree/RemoveWorktree` 纯
  plumbing 实现（写 `.git/worktrees/<name>/` 元数据 + `.git` 指针文件，
  不调 git CLI）；拒绝主仓内路径与已存在路径，删除时清理元数据与管理引用
- git stash 链管理（P2-2a，ADR-0007）：`Stashes/Stash/StashApply/StashPop/StashDrop`
  服务接口 + 纯 go-git plumbing 实现（go-git 无 stash API；checkout 会误删
  untracked，恢复改用手工树应用 + 重建 index）
- EVOLVE-BASELINE（B1–B8）基线对齐（P6 / P7）
- 既有功能集：见 README 与项目文档
- 非 Java 会话按需挂载语言服务器（ADR-0005）：探测非 Java 项目时不启动
  JDT-LS，状态栏显示 `Java off`
- `internal/editor-core` 纯逻辑包：高亮引擎与 HighlightWorker 从
  `internal/ui/editor` 迁出，P1-2；新增 `scripts/lint-boundary.sh`
  视图边界强制（ADR-0006）
- Search Everywhere（P2-1）：Ctrl+E 统一快速框，文件名/符号/动作三类
  结果，单输入过滤，Enter 跳转；`modal.QuickPick` 通用组件

## 版本策略

- 遵循 [语义化版本](https://semver.org/lang/zh-CN/)：MAJOR 用于不兼容的范围修订
  （如 ADR-0002 边界变化），MINOR 向后兼容的新功能，PATCH 为修复；
- 用户可见变更一律先入 `[Unreleased]`，发版时迁入 `## [x.y.z]` 并同步打 tag
  （流程见 `RELEASE_CHECKLIST.md`）；
- 配置结构变更必须向后兼容读旧配置；破坏兼容时同版本升 MAJOR 并在 CHANGELOG 写明迁移步骤；
- 性能预算调值不走版本号，走 `docs/DECISIONS/` 的 ADR。
