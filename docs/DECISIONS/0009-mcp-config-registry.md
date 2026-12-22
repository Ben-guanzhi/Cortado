# ADR-0009 · MCP 工具注册约定（只注册不执行）

- 状态：accepted
- 日期：2026-12-08
- 决策者：AI 起草、人类批准（P4-3 范围确认）

## 背景

AI 编码助手（Codex / Claude Code 等）开始消费 MCP（Model Context Protocol）
外部工具。Cortado 用户希望把 Spring Boot 相关的 MCP 工具（spring-tools 等）
配置在一处，方便助手发现。但 ADR-0002 的定位是轻量 TUI IDE：内嵌 MCP 客户端
会引入一个新的外部进程协议栈，违背「单二进制 + 进程外只有 LSP」的边界（ADR-0003）。

同仓先例：`run.json` 的 `runtime.javaHome`、`.gide/` 目录约定（`config.json`、
`runtime/`）已经建立了「项目级 JSON 声明」的形态。

## 决策

1. 新增 `.gide/mcp.json`（用户级 `~/.gide/mcp.json`，项目级覆盖用户级），
   采用 Claude Desktop 的 `mcpServers` 条目形状（command/args/env），
   使既有 MCP 配置可迁移复用。
2. Cortado **只注册，不执行**：不内嵌 MCP 客户端、不启动任何被注册的进程。
   注册表是供 AI 助手消费的声明。
3. v1 仅支持 stdio 传输；`url` 字段明确拒绝（`ErrHTTPUnsupported`），
   http 传输按 minor 扩展演进，不在 v1 埋点。
4. 加载器 `internal/mcpconfig` 做白名单校验：名字模式、命令必填、args/env
   数量与字节上限、合并总数 ≤32；非法文件报错，不静默忽略。
5. 命令行暴露只读视图：`gide mcp list|validate [project]`；env 值永不打印。
6. Cortado 保持零 MCP 依赖：`go.mod` 不新增任何 MCP 库。

## 被否方案

- **内嵌 MCP 客户端**：违背 ADR-0003 进程外架构，且 MCP 生态协议演进快，
  内嵌会拖住 TUI 的发布节奏。
- **HTTP 远程 MCP**：url 传输需要凭据管理、校验 TLS、考虑 SSRF，v1 收益不足。
- **读 Claude Desktop 自带配置文件**：路径与格式随版本漂移，耦合外部产品
  的未文档化行为；自持 `.gide/mcp.json` 契约更稳。
- **写进 run.json**：run.json 描述 Spring Boot 运行，无关工具注册混入会
  污染语义。

## 后果

正面：AI 助手可发现外部工具；格式兼容 Claude Desktop 降低迁移成本；
校验白名单防止病态配置；零新依赖。
负面：用户需要为每个项目维护一个 JSON（可放用户级）；注册表内容是
建议性的，工具坏了 Cortado 不负责；URL 传输用户会撞到明确错误。

## 回滚

删除 `internal/mcpconfig`、`cmd/gide/mcp.go` 及 `gide mcp` 子命令，
恢复 EVOLUTION-PLAN P4-3 行到未实现状态；`.gide/mcp.json` 约定停用后
无数据迁移负担（纯声明性文件）。

执行记录：

- 2026-12-08：`internal/mcpconfig`（加载/校验/合并）+ `gide mcp list|validate`
  + 11 个单元/集成测试；spec 落档 `docs/spec/mcp-config.md`。协议无版本化
  概念（文件约定，非二进制协议）。
- 2026-12-08（安全审查加固）：单文件 1 MiB 上限（解析前拒绝，防病态大文件
  耗尽内存）；command ≤4096 字节、env 键 ≤255 字节补界；条目携带来源等级，
  `gide mcp list` 为项目级条目打 `[project]` 标记（项目级覆盖同名用户级，
  来源信任等级不同，AI 助手消费时应区分）；spec 补充 args 凭据泄露提示
  （env 值永不打印，args 原样打印，凭据应放 env）。新测试覆盖边界值、
  超大文件拒绝、等级标记。