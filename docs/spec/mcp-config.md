# MCP 工具注册约定（`.gide/mcp.json`）

本文档定义 Cortado 的 MCP（Model Context Protocol）外部工具注册约定（P4-3，
ADR-0009）。该约定**只注册，不执行**：Cortado 自身不启动、不连接任何 MCP
服务器；注册表供 AI 助手在对话里发现并调用这些外部工具。

格式与 Claude Desktop 的 `mcpServers` 约定对齐，便于用户复用已有配置：

```jsonc
{
  "mcpServers": {
    "spring-tools": {
      "command": "npx",
      "args": ["-y", "@vscode/spring-boot"],
      "env": { "SPRING_PORT": "8080" }
    }
  }
}
```

## 加载位置与合并语义

| 层级 | 路径 | 作用 |
|---|---|---|
| 用户级 | `~/.gide/mcp.json` | 本机所有项目可用 |
| 项目级 | `<project>/.gide/mcp.json` | 仅当前项目 |

- 项目级条目**覆盖**用户级同名条目；其余条目合并。
- 任一文件存在但格式非法时**报错**（不静默忽略），错误信息定位到键路径。
- 文件缺失不贡献任何条目。

## 字段

| 字段 | 必填 | 类型 | 约束 |
|---|---|---|---|
| `command` | 是 | string | 非空，≤4096 字节 |
| `args` | 否 | string[] | ≤64 项，单项 ≤4096 字节 |
| `env` | 否 | {string: string} | ≤32 键，键须匹配 `[A-Za-z0-9_]+` 且 ≤255 字节，值 ≤8192 字节 |
| `url` | — | string | **不接受**：Cortado 仅支持 stdio（command/args/env）；含 `url` 的条目报错（`ErrHTTPUnsupported`） |

单文件上限 1 MiB（解析前拒绝，防病态大文件耗尽内存）。

## 服务名约束

`[A-Za-z0-9][A-Za-z0-9._-]{0,63}`，两级合并后总数 ≤32。名称是 AI 助手
引用工具的稳定键。

## 命令行

```bash
gide mcp list [project]     # 打印注册表（不打印 env 值）
gide mcp validate [project] # 同上 + 退出码校验
```

`project` 缺省为当前目录。`list` 为每个条目标注来源等级：项目级条目
带 `[project]` 标记——项目级条目虽覆盖同名用户级条目，但其来源是当前
打开的仓库（信任等级低于用户自己的注册表），AI 助手消费时应区分对待。
注意 `args` 会原样打印（如 `--api-key=...` 的凭据会泄露到屏幕/管道），
env 值永不打印；注册表作者应把凭据放 env 而非 args。

## 安全与信任边界

- 注册表内容由用户手工编辑，与 `run.json` 的 `runtime.javaHome` 同级信任：
  用户为自己的工具链负责，Cortado 不做沙箱化。
- `env` 值是机密：`gide mcp list` 只输出键数量，不输出值。
- 该文件被加入 `.gitignore` 示例无必要——`env` 含密钥时由用户自行
  决定是否入库；Cortado 不读写 git 配置。

## 与工作区治理体的关系

Cortado 是独立产品（ADR-0002 / D2 裁定），本约定不进入 `workspace-spec/`，
不引入任何跨仓契约。