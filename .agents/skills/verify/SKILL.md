---
name: verify
description: 启动 Cortado 做交互验证（TUI 冒烟）
---

# 交互验证

## 前置

```sh
make build   # dist/<os>-<arch>/gide
```

冒烟终端需要真实 TTY：不要在 CI 容器里直接跑主界面（`go test` 冒烟集已覆盖无头路径）。

## 推荐流程

1. 用 `tmux` 新会话跑：创建会话、进入项目目录、执行
   `dist/.../gide .`，然后 `tmux capture-pane -p -t <name>` 抓屏输出。
2. 键盘序列验证（每步 capture 一次）：
   - 打开文件、编辑、保存（`Ctrl+S`）
   - `Ctrl+B` 折叠/展开文件树（路由走事件总线，见 `TestIDECtrlBRoutesThroughEventBus`）
   - 补全触发（Java 文件里输入点号）
   - Git 视图状态、`Ctrl+P` 类快速跳转（若已实现）
3. Spring 项目：跑一次 runner，确认控制台输出与热重载提示。
4. 关闭路径：`Ctrl+C`（SIGINT）两次或窗口关闭，确认无残留进程
   （`pgrep -f 'gide|jdtls|java'` 应为空）。

## 记录格式

PR 里给「编号步骤 → capture 输出片段」即可（TUI 不需要截图，文本即证据）。