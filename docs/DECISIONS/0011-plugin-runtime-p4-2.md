# ADR-0011：进程外插件运行时（P4-2，2026-12-15）

- 状态：已批准（人类 2026-12-15 拍板重启 P4-2）
- 日期：2026-12-15
- 涉及层级：L4（产品层，全部本仓内实现，零跨仓依赖）

## 背景

P4-2 曾因「无真实扩展需求信号」暂缓（ADR-0004 演进计划，2026-12-08）。
人类 2026-12-15 拍板重启：Cortado 需要第三方贡献点（命令），但必须守住
「轻量 Spring Boot IDE 单二进制」定位（ADR-0001）。

工作区规则 7 的可选件分类在本仓的落地形态：插件 = **进程外 sidecar**
（extension 语义）。禁止 Go `-buildmode=plugin`（与 workspace 经验一致），
不做 WASM 宿主（维持既有裁定）。

## 决策

### 1. 插件 = 进程外 sidecar，stdio JSON 协议

- spawn：`registry.command` + `args` + `env`（注册表白名单校验，
  同 MCP 注册表模式）；host 用 `os/exec` 启动，sidecar 的 stdin/stdout
  承载协议流，stderr 捕获不转发（v1）。
- 协议：newline-delimited JSON（`{"jsonrpc":"2.0",...}`），方法与
  remoteproto 一样显式版本号 `protocolVersion: 1`（见
  `docs/spec/plugin-protocol.md`）。插件协议与远端开发协议**独立演进**，
  不复用 remoteproto 包（两者语义域不同，避免耦合）。
- 生命周期：host.hello 握手 → plugin.contributions 注册贡献点 →
  host.execute 执行 → host.shutdown 优雅退出；sidecar 死亡（EOF）由
  读循环检测，贡献点即时摘除（复用 remote.Session 的断线检测范式）。

### 2. v1 贡献点只有 commands

| 贡献点 | v1 | 说明 |
|---|---|---|
| `commands` | ✅ | 插件命令：`{id, title}`；出现在 Search Everywhere（分类 plugin），执行后输出显示在 modal 控制台 |
| 调试/构建 贡献 | ❌ | Spring Boot 生命周期是产品内建，不开放 |
| 键位绑定 | ❌ | 动态 action 会让 keymap 静态枚举失效（宪法 2 的边界）；v1 只经 Search Everywhere 触发 |
| UI 原语（视图/面板） | ❌ | tview 渲染映射只允许在 ui 层（宪法 2），第三方无法安全注入；留 minor 扩展示例 |
| 热插拔/市场 | ❌ | v1 全有或全无：host 启动时加载注册表，sidecar 死亡即摘除 |

### 3. 信任模型

- 注册表白名单即安全边界（项目级 `.gide/extensions.json` + 用户级
  `~/.gide/extensions.json`，项目覆盖用户，合并 ≤16，命令 argv 上限
  同 mcpconfig）。Cortado **只 spawn 白名单声明的命令**，不执行仓库内
  任意脚本（不做「打开目录即跑扩展」）。
- sidecar 是不可信第三方代码：协议消息全部有界（输出 ≤64KB、命令名
  `[a-z0-9][a-z0-9._-]{0,63}`）；sidecrash 不影响 host（进程隔离天然成立，
  只需协议层容错）。
- 无 URL 传输（进程外插件不存在 http 传输形态，`url` 字段拒绝）；
  无文件系统直通——插件只能经协议与 host 交互，v1 没有 host→plugin 的
  文件访问方法。

### 4. 协议版本与 conformance

- 协议版本是握手显式协商的数字（见 spec §8）。新增方法 = minor；
  删除/改语义 = major。
- `internal/pluginruntime` 附 conformance 套件：伪 sidecar（stdin/stdout
  实现协议）+ 真实 sidecar 双端（复用 remoteproto conformance 的 net.Pipe
  模式），覆盖握手、版本不匹配拒绝、贡献点注册/热更新、执行、
  sidecar 死亡摘除、优雅关闭。

## 执行计划

1. `internal/pluginregistry`：注册表加载/校验/合并（mcpconfig 同款白名单）；
2. `internal/pluginproto`：协议编解码 + 错误码；
3. `internal/pluginruntime`：sidecar 生命周期 + conformance；
4. UI 接线：Search Everywhere `plugin` 分类 + 执行 modal；
5. CLI：`gide plugin list|validate [project]`；
6. spec 落档 `docs/spec/plugin-protocol.md`，CHANGELOG。

## 回滚

纯增量：删除 `internal/plugin*` 三个包、ui 的 plugin 分类与
`WithPluginCommands` 注入点、CLI 子命令；注册表文件不存在时一切照旧，
回滚半径限于本仓。
## 执行记录（2026-12-15 交付）

四条边界全部按批准形态落地：

- `internal/pluginregistry`：注册表加载/校验/合并（项目 `.gide/extensions.json`
  覆盖用户 `~/.gide/extensions.json`，合并 ≤16）；名字正则
  `^[a-z0-9][a-z0-9._-]{0,63}$`、args ≤64、env ≤32、文件 ≤1 MiB。
- `internal/pluginproto`：newline-delimited JSON-RPC 2.0；显式
  `protocolVersion: 1` 握手（host.hello → plugin.hello）；消息行上限
  `MaxLineBytes`（4× 输出上限，覆盖 JSON 转义膨胀），超限即杀 sidecar。
- `internal/pluginruntime`：sidecar 生命周期（spawn/握手/贡献/执行/死亡摘除/
  优雅关闭）；单 reader goroutine 持有 scanner，pending 通道分发（沿用 P3-2
  客户端范式）；输出 64 KiB 截断；命令热贡献（Search Everywhere 即时出现）；
  sidecar 死亡贡献点自动摘除。
- UI：`plugin` 类别接入 Search Everywhere（空查询不列出、动作之后排序）；
  执行走 worker goroutine，结果 modal 展示（`internal/ui/modal/plugin.go`）。
- CLI：`gide plugin list|validate [project]`（env 值永不打印）。
- spec：`docs/spec/plugin-protocol.md`（含 v1 边界清单）。

**审查中发现并修复的真实缺口**：初版 `ReadMessage` 用 `bufio.Reader.ReadBytes`
无界读行——一次 `Read` 跨行会把未消费字节整体丢弃（host 侧读到 EOF 即丢
sidecar 后续消息），且恶意 sidecar 可无界撑爆内存。改为 `bufio.Scanner`
+ 显式 256 KiB 行上限；行长上限与输出截断的交互（输出走单行 JSON，转义膨胀
4×）以 4× 常量对齐，conformance 覆盖超大输出场景。

**仍未做（诚实边界）**：远端模式（`gide --remote`）不加载插件——注册表在
远端磁盘，协议 v0.1 无读取方法；插件 v1 只贡献命令，无键位/面板/调试/构建
贡献点；无注册表签名（信任模型 = 用户自己写的文件）。
