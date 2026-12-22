# ADR-0008：远端开发约束修订（P3 立项）

- 状态：已采纳（2026-12-12，人类拍板：`继续`——协议草案评审通过，P3-2 动工）
- 相关：`docs/spec/remote-protocol.md` v0.1（协议契约）、`internal/remoteproto`
  （编解码 + Dispatch + 路径沙箱）、演进计划 P3-1/P3-2/P3-3

## 背景

演进计划（P4 之前的原始约束）明确「不实现远程开发」（PROMPTS 原始约束，
`docs/DECISIONS/0004-evolution-plan-2026-12.md`）。P3 立项即对该约束的
**显式修订**，按治理体规则须人类拍板（同 idea-editor/go.work 处置的追认流程）。

参照系：Winc（winc-server 独立进程）、OpenIDEA（ide-host 代理）、
Lithe（连接信息配置 + 重连）、Gode（JDT-LS 留远端，本机零 Java）。

## 决策

1. **修订「不实现远程开发」**：P3 引入「远端开发 = 本机 UI + 远端 server」
   模式：文件树 / Git / LSP 全部经协议代理，LSP（Java/JDT-LS）跑在 server
   进程，本机零 Java。**仍是 TUI 单二进制**（本机侧），不引入 Web/GUI，
   不违反 ADR-0001/0002 的其余定位条款。
2. **协议先行**（沿用 spec 纪律）：`docs/spec/remote-protocol.md` v0.1 先评审、
   再实现。传输选 **stdio + newline-delimited JSON-RPC 2.0**（评审点 2 的拍板：
   可 grep 调试，二进制参数 base64；管道即凭证，v0.1 不做 TCP，无监听面）。
3. **方法面评审结论**（评审点 1）：v0.1 白名单覆盖 file.read/write/list、
   git.status/stage/commit/branches/checkout/log + stash 全套 + worktree 全套、
   lsp.request 透明转发。watch、push/pull **不排入 v0.1**（面板级操作现阶段
   手动执行）；需要时按 minor 版本新增，不改既有形状。
4. **白名单即演进方式**（评审点 3）：未列方法一律 -32601；新增方法 = 协议
   兼容新增，客户端对 -32601 降级为本地模式。协议版本号（当前 1）握手显式
   协商，不匹配 1001。
5. **安全底线进协议**（§7）：路径沙箱（`ResolvePath`，`..` 穿越 / 相对路径 /
   符号链接逃逸一律 1003）、Git 不出 shell（server 侧全走 `internal/git`
   go-git）、stdio 即边界（不监听端口，凭据不进协议消息）。

## 后果

- 好处：Java 依赖被隔离到远端进程——轻量用户本机零 Java；协议自持于本仓
  （`docs/spec/`），不涉及 L0 跨语言生成；conformance 套件以 `net.Pipe`
  模拟 server 验证握手顺序 / 版本 1001 / id 配对 / -32601 / 路径穿越 1003 /
  通知无响应 / shutdown 拒绝语义；
- 代价与风险：P3-2 客户端是最大新增面（文件树/LSP/Git 全链路代理），
  本地模式与远端模式两套路径都要维护——缓解：协议层隔离，UI 只面对
 统一的 Service 接口；断线重连（P3-3）依赖连接信息配置（复用 JSONStore）；
- 回滚：协议版本号隔离 v1，客户端检测不支持即降级本地模式；P3-2 未落地前
  gide-server 仅是库（`internal/remoteproto`），无运行时副作用。

## 执行记录（P3-2，2026-12-12）

客户端侧落地：

- `internal/remote`：协议客户端（spawn `gide server <root>` 子进程、握手、
  按 id 配对响应、服务端通知分发、shutdown 序列）；适配器把协议适配到既有
  接口（`git.Service`、`ui.LanguageServer`、`editor.FileAccess`、`ui.FileSource`），
  UI 只面对统一 Service 接口，本地/远端双模式共用同一套 UI 代码；
- `internal/remoteserver`：server 侧 handler 全套（file 沙箱三方法 + file.stat、
  git 走 `internal/git` Service、lsp 惰性激活 + 透明转发 + 文档同步、
  git.progress / lsp.diagnostics 通知转发）；
- UI 注入点：编辑器文件读写（`editor.FileAccess`）、Search Everywhere
  （`ui.FileSource`）、定义跳转存在性检查（`FileAccess.Stat`）；build / run /
  新项目在建面提供守卫提示，不引入本地 Maven/Gradle/Java 依赖；
- 协议增补（minor）：`remote.file.stat`；`remote.git.stash` v0.1 不支持 paths
  （传了返回 InvalidParams）；通知面明确 `remote.lsp.diagnostics`；
- 验证：集成测试（真实 server + 真实 go-git 仓库 + 适配器全链路：文件读写/
  列表/stat、git status/stage/commit/log/stash/stashPop/worktree 增删、
  路径穿越 1003、非 Java 项目惰性激活拒绝文档同步），`-race` 全绿。

## 执行记录（P3-3，2026-12-12）

连接信息配置 + 断线重连落地：

- 连接信息存配置：`config.Config.RemoteProjects`（新字段，omitempty；旧配置
  缺字段即空，本地模式不受影响，无需迁移），`gide --remote` 与最近项目
  选择器内重开（`config.IsRemote`）均记录并复用，重新打开自动走远端模式；
- 重连后主动刷新 UI 状态（`refreshRemoteState`：拉取 git status，清除断线
  提示）——断线窗口内 git 轮询全部失败，状态栏与文件树标记补齐；
- `internal/remote.Session`：会话持有当前协议客户端，断线检测（EOF / 子进程
  退出，均经 `sync.Once` 防护的 `done` 通道）与重连（重新 spawn + 原子换入，
  通知处理器跨重连保值适配器无需重新注入）；断线后调用返回类型化
  `ErrSessionDisconnected`，UI 降级为提示而非零响应；
- UI 注入点：`ui.RemoteSession` 接口（结构实现，ui 不 import remote，
  避免 import 环）、`ui.WithRemoteSession`；`consumeActions` 为远端会话
  增加断线 select 臂；新动作 `ReconnectRemote`（Ctrl+Shift+R，重连本地
  项目为 no-op）；
- 验证：配置三测（连接信息记录/去重/上限、normalize 孤儿清理、旧配置无字段
  兼容读）；集成测试新增 `TestRemoteReconnect`（真实 crash：关 server 写端
  模拟进程死亡——断线上报一次、断线期调用返回类型化错误、重连后同一适配器
  恢复读写），`-race` ×3 全绿；全仓测试 / vet / gofmt / 边界 lint / bench 全绿。