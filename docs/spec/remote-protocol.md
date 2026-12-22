# gide 远端开发协议（remote protocol）v0.1

- 状态：v0.1（草案评审通过，2026-12-12）
- 实现：`internal/remoteproto`（编解码 + Dispatch + 路径沙箱）+ conformance 套件
- 消费方（P3-2）：`gide-server`（server 端）与 `gide` TUI 客户端（client 端）

## 1. 定位

远端开发 = **本机 UI + 远端 server**：所有文件访问、Git 命令、LSP 请求都经协议
代理，本机不触碰远端文件系统。LSP **留在远端进程**（JDT-LS 跑在 server 侧，
本机零 Java）——这是本仓唯一需要 Java 的场景被隔离到远端的机制。

协议是本仓自持契约（沿用「spec 先行」纪律）：先改本文档，再动实现。

## 2. 传输

- **stdio + newline-delimited JSON-RPC 2.0**：每条消息一个 JSON 对象 + `\n`。
- **v0.1 不做 TCP**：管道即凭证——stdin/stdout 由客户端 spawn 时建立，天然
  限定本机进程边界；TCP（localhost socket）留作 v0.2 扩展，届时必须显式
  加监听鉴权条款。
- 二进制参数（文件内容、LSP 响应体）以 base64 编码在 JSON 里；文本参数直接传。
- 客户端 spawn：`gide-server <projectRoot>`，工作目录不相关，一切路径为
  **项目根绝对路径**（见 §7 沙箱）。

## 3. 消息信封

请求：

```json
{"jsonrpc":"2.0","id":1,"method":"remote.file.read","params":{"path":"src/Main.java"}}
```

响应：

```json
{"jsonrpc":"2.0","id":1,"result":{"content":"..."}}
{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found: remote.x"}}
```

通知（无响应，`id` 省略）：

```json
{"jsonrpc":"2.0","method":"remote.git.progress","params":{"operation":"pull","message":"fetching"}}
```

- 客户端发的通知：仅 `remote.client.ping`（保活，server 回 `remote.server.pong`）。
- server 发的通知：`remote.git.progress`（Git 操作进度，Git 面板进度条）、
  `remote.lsp.diagnostics`（`{uri, diagnostics[]}`，JDT-LS 诊断推送）、
  `remote.server.exit`。

## 4. 握手与生命周期

1. 客户端 spawn 后**第一条消息必须是** `remote.handshake`，params：
   `{"clientVersion":"gide/0.1","protocolVersion":1}`。
2. server 校验 `protocolVersion == 1`：不匹配回错误 **1001** 并退出。
3. 握手前任何其它请求 → **1004**（协议状态错误）。
4. 握手成功后进入工作态；请求/通知按 §5 白名单路由。
5. 客户端发 `remote.shutdown`（通知）→ server 停止接受新请求（之后的请求一律
   **1004**），回 `remote.server.exit` 通知；stdio 关闭时进程退出（exit 0）。
   保留拒绝窗口是为了让并发的迟到请求得到明确错误而不是管道破裂。未 shutdown
   的退出视为异常。
6. 工作态中收到不完整行（EOF 截断）→ server 直接退出（exit 1）。

## 5. 方法面（v0.1 白名单）

未列方法一律 **-32601**（method not found）——白名单是演进方式：新增方法 =
协议兼容新增（minor 版本），客户端对 -32601 降级为本地模式。

### file（`internal/remoteproto` 校验，server 实现）

| 方法 | params | result |
|---|---|---|
| `remote.file.read` | `{path}` | `{content: base64}` |
| `remote.file.write` | `{path, content: base64}` | `{}` |
| `remote.file.list` | `{path, recursive?}` | `{entries: [{path, dir, size, mode}]}` |
| `remote.file.stat` | `{path}` | `{exists, dir, size}` |

### git（高层意图，禁止转发 shell）

| 方法 | params | result |
|---|---|---|
| `remote.git.status` | `{}` | `{branch, ahead, behind, files: [{path, kind}]}` |
| `remote.git.stage` | `{paths: []}` | `{}` |
| `remote.git.commit` | `{message, author?}` | `{hash}` |
| `remote.git.branches` | `{remote?}` | `{branches: [{name, remote, current}]}` |
| `remote.git.checkout` | `{branch, create?}` | `{}` |
| `remote.git.log` | `{limit?}` | `{commits: [{hash, author, message, time}]}` |
| `remote.git.stashes` | `{}` | `{stashes: [{index, hash, message, time}]}` |
| `remote.git.stash` | `{untracked?, message?, author?}`（v0.1 不支持 paths，传了返回 InvalidParams；author 可选，缺省走 server 全局 Git identity） | `{hash}` |
| `remote.git.stashApply` | `{index}` | `{}` |
| `remote.git.stashPop` | `{index}` | `{}` |
| `remote.git.stashDrop` | `{index}` | `{}` |
| `remote.git.worktrees` | `{}` | `{worktrees: [{name, path, branch, detached}]}` |
| `remote.git.addWorktree` | `{path, branch?, create?}` | `{name, path, branch, detached}` |
| `remote.git.removeWorktree` | `{nameOrPath, force?}` | `{}` |

Git 全部走已有 `internal/git` Service 实现（不新增逻辑，server 只是代理）。

### lsp（转发，JDT-LS 跑在 server 侧）

| 方法 | params | result |
|---|---|---|
| `remote.lsp.activate` | `{}` | `{java, state}`（state: checking-java/starting/importing/activating-spring/ready/failed/not-checked） |
| `remote.lsp.request` | `{method, params}` → 透传 LSP 请求 | `{result, error?}`（JSON-RPC 响应原文） |
| `remote.lsp.open` | `{uri, languageId, version, text}` | `{}` |
| `remote.lsp.change` | `{uri, version, changes: [{range?, rangeLength?, text}]}` | `{}` |
| `remote.lsp.close` | `{uri}` | `{}` |

`remote.lsp.request` 是**透明转发**：server 侧持有 LSP 连接，把请求原样
交给远端语言服务器，响应原样回传。客户端不知道远端是 JDT-LS 还是别的。
`textDocument/completion`、`textDocument/definition`、`workspace/symbol` 三类有类型化
wire 编解码（避免手写 JSON 对拍）；其余方法原样透传。

watch / push / pull / fetch 等 v0.1 未列：需要时按 minor 版本新增
（`remote.git.push` 等），v0.1 阶段 Git 操作以 status/stage/commit/history
+ stash + worktree 为主，面板级操作（push/pull）走 UI 侧提示手动执行。
`remote.lsp.activate` 在首次 LSP 使用时惰性启动服务端语言服务器（按需挂载，
仅 Java 项目会真正启动 JDT-LS；非 Java 项目返回 `{java: false, state: "not-checked"}`，
文档同步操作对非 Java 项目返回 NotFound）。

## 6. 错误码

JSON-RPC 标准：`ParseError=-32700`、`InvalidRequest=-32600`、`MethodNotFound=-32601`、
`InvalidParams=-32602`、`InternalError=-32603`。

应用级（`internal/remoteproto.Err*`）：

| code | 常量 | 含义 |
|---|---|---|
| 1001 | `ErrVersionMismatch` | 协议版本不兼容（握手时） |
| 1002 | `ErrNotFound` | 资源不存在（文件 / 提交 / 分支） |
| 1003 | `ErrPathEscape` | 路径越出项目根（沙箱拒绝） |
| 1004 | `ErrProtocol` | 协议状态错误（握手前请求、shutdown 后请求、行截断） |

## 7. 安全条款

1. **路径沙箱**：所有带 `path`（或 `paths`）参数的参数在**进入任何 handler
   之前**统一经 `ResolvePath(root, path)`：解析符号链接与 `..` 后必须落在
   项目根内，否则 **1003**。路径参数不接受相对路径（缺 root 语义），空串拒绝。
2. **Git 不出 shell**：server 侧全部走 `internal/git`（go-git），无
   `os/exec` git；`commit.message` 等自由文本不进入任何 shell。
3. **stdio 即边界**：不监听任何端口；凭据（git 凭证、密钥）不出现在协议
   消息里——认证由远端环境（SSH agent / credential helper）负责。
4. **base64 不解码越权**：文件内容只是数据，路径参数仍走沙箱。
5. **git.worktree.add 的 path 是 checkout 位置**（git worktree add 语义，
   通常在项目根之外），不属文件沙箱；但 handler 仍校验：路径非空、
   相对路径按项目根解析、且不得等于项目根本身（否则覆盖 server 自身
   工作区）；`git.removeWorktree` 的 nameOrPath 同样拒绝空串。

## 8. 版本

- 协议版本是**握手显式协商**的数字（当前 1），不是 git tag：
  `protocolVersion` 不匹配 → 1001，客户端降级为本地模式（P3-2 行为）。
- 方法级演进：新增方法 = minor；删除/改语义 = major（bump 版本号，
  并在本文档标 ⚠️ breaking）。