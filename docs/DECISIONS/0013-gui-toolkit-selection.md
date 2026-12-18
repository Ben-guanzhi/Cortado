# ADR-0013：GUI 工具包选型（Gio v0.10.3）

- 状态：accepted（人类 2026-12-16 明确指定 Gio）
- 日期：2026-12-16
- 决策者：人类（选型）+ AI 起草
- 涉及层级：L1（定位延伸）、L2（分层）、L7（分发）、L10（供应链）

## 背景

ADR-0012 决定引入 GUI 适配器。工具包必须同时满足：

- R1：核心零 UI 依赖，GUI 只能吃 `viewmodel`；
- R2：不为 UI 起常驻服务/外部进程依赖；
- R7：六平台（linux/amd64+arm64、darwin/amd64+arm64、windows/amd64+arm64）可发布；
- R8：TUI 不受影响，默认构建不变；
- R9：不自研 UI 框架；
- R10：不得使用未实测的工具包性能数字。

选型过程记录：先按「自绘 + 中文 IME + 可无窗口测试」筛出 mygo / Gio / viva 三家，
Fyne 已由人类否决。2026-12-16 人类在看过三家的源码级证据与 mygo 首轮 spike 后，
**指定 Gio**。本 ADR 记录该决定、被否方案的真实原因，以及据此调整的约束。

## 决策

1. **GUI 适配器基于 `gioui.org` v0.10.3（锁版本，禁止 `@latest`）**，只使用其
   `app` / `io` / `layout` / `op` / `text` / `widget/material` 原语；界面外观自行拼装。
2. **接受 CGO**：GUI 目标携带 C 工具链（Windows = MinGW-w64，Linux = X11/Wayland+EGL，
   macOS = Metal）。这与 tree-sitter 的既有 CGO 合并为同一套发布口径，
   不再坚持「GUI 零 CGO」。
3. **禁止把 `widget.Editor` 当作事实来源**：编辑器 buffer、光标、选区、undo 必须由
   `core` 持有；Gio 的文本组件只允许作为 spike 期的过渡件，`ui/gui` 落地时不得 import。
4. **`app.Main()` 所在线程归 Gio**：所有 UI 调度经 `viewmodel.Dispatcher` 注入，
   `core` 不出现任何 Gio 类型。
5. **中文 IME 以实机为准**：Gio 在 Windows 已实现 `WM_IME_*` 与
   `ImmSetCompositionWindow`（`app/os_windows.go:440/448/512/579`），
   但「有实现」不等于「手感可用」，须过 G3 才允许进入实现阶段。

## 门禁（G1–G8，全部以实测为准）

| 门 | 判据 | 失败处理 |
|---|---|---|
| G1 | windows/amd64 构建成功；linux、darwin 各出一份产物（各自 C 工具链） | 否决 Gio |
| G2 | 10MB 文本「只画可见 34 行」，打开与滚动可用 | 换 mygo |
| G3 | 中文 IME：首字上屏、候选框跟随光标、组合态回车不产生换行 | 换 mygo（其 imm32 路径已过 G6） |
| G4 | 六平台产物 + 运行时依赖清单（系统 GL/EGL）+ 许可证（MIT） | 补清单后再定 |
| G5 | 无显示器可跑契约测试（Gio 需 `headless` 方案或 `-tags` 无窗口构建） | 降级为人工验证并记录 |
| G6 | 运行期无系统 WebView 进程、无额外常驻进程 | 否决 |
| G7 | `ui/gui` 未 import `widget.Editor` 作为状态容器（lint 强制） | 否决该实现 |
| G8 | 近 3 个月破坏性变更次数可接受，且能钉住版本 | 换 mygo |

## 被否方案

| 方案 | 否决原因 |
|---|---|
| **mygo v0.11.1（native 模式）** | **人类 2026-12-16 改选 Gio**。技术面它并无硬伤：峰时构建 48.35 s / 16.16 MiB、窗口 156 ms、10.68 MiB 文件首帧 85 ms、运行期 0 个 WebView 子进程（详见下表）。保留为 G2/G3 失败时的回退项。 |
| Fyne v2.8.5 | 人类否决；控件式模型会把编辑逻辑吸进 widget |
| viva v0.7.0 | 仅 2 个月历史、生态为零，不作唯一前端依赖 |
| Wails / WebView 类 | WebView 即 Web 前端，违反宪法 1 |
| miqt（Qt6）/ gotk4（GTK4） | LGPL + 每平台运行时打包，与单二进制承诺冲突 |
| Ebiten / giu(ImGui) / gotk3 / therecipe-qt | 缺 IME 与文本编辑能力，或已停滞 |

## 首轮 spike 实测（2026-12-16，隔离模块，单次采样）

环境：windows/amd64、`go1.27.4`（`GOTOOLCHAIN=go1.27.4`）、MinGW-w64 gcc 13.2.0、
`GOPROXY=https://goproxy.cn,direct`（`proxy.golang.org` 本机不可达）。
spike 位于系统临时目录的独立 module，**未进入本仓**。

| 项 | Gio（本次选定） | mygo（对照，已被改选） |
|---|---|---|
| 构建 | **成功**，31.69 s，**10.90 MiB**（CGO 开） | 成功，48.35 s，16.16 MiB（CGO 关） |
| 首帧 | **43–50 ms**（`FIRST_FRAME`，n=2） | 156 ms 窗口 / 170 ms 首视图 |
| 空闲内存 | 57.2 MB 工作集（n=1） | 53.6 MB |
| 10 MB 文件 | 载入 13 ms、首帧 43 ms、工作集 80.8 MB | 15 ms 载入 / 85 ms 首帧 |
| WebView 进程 | 无（Gio 无此通路） | 新增 0（父子链路已核） |
| 窗口可见延迟 | **≤1.11 s（仅为上界）**：`EnumWindows` 探针每轮枚举全系统窗口，开销未标定 | 156 ms |

> 以上为单次采样，**不得**据此填写 `docs/perf-budgets.json`；预算须由 CI 上的
> `scripts/perf` 口径产出。窗口可见延迟需要用 `FindWindow` 探针重做后才能下结论。

## 后果

- 发布矩阵新增 GUI 产物条目，且每平台需要对应的 C 工具链；`RELEASE_CHECKLIST.md` 需同步。
- 需先修 D1：`go.mod` 要求 `toolchain go1.27.4`，而 `Makefile` 把 `GOTOOLCHAIN`
  钉在 `go1.22.12`，两者冲突会让 `make check` 直接失败。
- `ui/gui` 的控件外观需自行拼装（Gio 无原生控件集），但状态全部来自 `viewmodel`，
  符合 R1/R3；这也是 G7 必须用 lint 守住的原因。
- 0.x 依赖风险：钉版本 + 只碰窄 API 面。

## 回滚

`ui/gui` 整体删除即回到 TUI-only，`core/**` 与 `viewmodel` 保留。
若换回 mygo（G2/G3 失败时），只需重写 `ui/gui` 的渲染与输入层，
`core`、契约、夹具全部复用。
