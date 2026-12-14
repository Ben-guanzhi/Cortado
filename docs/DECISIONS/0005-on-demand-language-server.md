# ADR-0005：语言服务器按需挂载（非 Java 项目零 Java 进程）

日期：2026-12-08
状态：已采纳（P1-1，EVOLUTION-PLAN-2026-12）

## 背景

此前每个会话都在启动时构造并激活 JDT-LS，即使用户打开的是纯 Go、文档或
非 Java 项目，也会拉起 Java 运行时并占用内存与 CPU。Lithe 的经验是「按需
挂载、空闲零占用」；Cortado 的定位只服务 Spring Boot，但仓库日常（本工作区
即一例）与 Go 项目频繁。

## 决策

1. 会话启动时用 `internal/lsp.IsJavaProject` 做一次**带预算的有界探测**
   （50,000 条目上限，跳过 `.git`/`node_modules`/`target` 等目录；命中
   `*.java`、`pom.xml`、`build.gradle(.kts)` 或 `src/{main,test}/java`
   即判定为 Java 项目）。
2. 探测为非 Java 项目时，`newLanguageServer` 返回 nil，UI 层**不启动任何
   LSP 进程**，状态栏显示 `LSP: Java off`。UI 对 nil 服务器本来就是
   nil-safe 的（document_sync / navigation 均有守卫），无需改动语义。
3. 探测到 Java 项目时行为与改动前完全一致（立即激活 JDT-LS）。

## 边界与例外

- 探测预算耗尽仍未命中 → 判定为非 Java（超大非 Java 仓库不会被拖慢；
  反例——Java 文件藏得比 5 万条目更深的项目——罕见，接受该取舍并在
  `IsJavaProject` 注释中写明）。
- 「打开第一个 Java 文件才启动」的懒启动方案被否：它能为 yaml 场景更快
  但增加状态歧义（无 Java 打开时状态栏语义不清），探测方案一次到位。

## 证据

- `internal/lsp/project_test.go`：Java 源码 / 构建定义 / 嵌套模块 /
  非 Java 拒绝 / 跳过目录 / 预算截断 / 缺失路径 / 取消上下文，8 个用例全绿。
- `cmd/gide/language_server_test.go`：非 Java 项目返回 nil，Java 项目构造成功。
- `internal/ui/app_test.go`：无服务器会话状态栏显示 `Java off`。
- 回归：16 个包 go test 全绿，-race 四包通过。

## 回滚

在 `cmd/gide/language_server.go` 的 `newLanguageServer` 中去掉探测分支
（保留 `Java off` 状态标签即可），单文件回滚，无接口变更。