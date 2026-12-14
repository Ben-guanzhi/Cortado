# ADR-0003 · LSP/DAP 类服务器一律外部进程

- 状态：accepted
- 日期：2026-12-12
- 决策者：AI 起草（技术必然性），人类追认（初始设计即如此）

## 背景

JDT-LS 是 Java 写的 Equinox/OSGi 服务器，Spring Boot LS 是 JVM jar；把它们
嵌进 Go 进程不可能。正确的问题是：stdio JSON-RPC 还是 TCP socket 承载协议。

## 决策

语言服务器全部作为外部子进程，经 **LSP stdio**（stdin/stdout JSON-RPC）通信；
启动、就绪等待、退出由 `internal/lsp/runtime.go` 统一管理；配置与许可证文本
随包分发（`internal/lsp/resources/`，版本与哈希固化在 RELEASE_CHECKLIST.md）。

## 被否方案

- TCP socket 通信：多一层鉴权/端口/防火墙面，stdio 足够且天然随父进程退出；
- 网关进程集中管理：增加一层进程，违背轻量；
- 内嵌 JDT 实现（jdt.core 移植）：不可行。

## 后果

- IDE 自身零 Java 依赖（无 Java 项目时零 Java 进程；P1-1 将把「按需启动」制度化）；
- 服务器升级 = 换 runtime.zip，二进制不动；
- **已知代价**：JDK 21+ 是硬运行要求（RELEASE_CHECKLIST.md 已声明）。

## 回滚

无（这是事实约束而非可撤销选择）。协议承载若需变更，走新的 ADR。