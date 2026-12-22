# gide GUI adapter（嵌套模块）

这是 ADR-0012 的第二个前端：一个只做渲染的薄适配器。数据来自无头会话
`internal/core/session`（经 `viewmodel` 投影），颜色来自 `internal/syntax`。

## 为什么是独立模块

主仓 `go build ./...` 与 CI 的 `go build ./...`/`go test ./...` 不能因为 GUI 去编译
Gio（那会要求每台机器和每个 CI runner 都装 C 工具链 + GL 头文件）。`gui/` 是嵌套
模块（`module gide/gui` + `replace gide => ../`），Go 的 `./...` 不会跨进嵌套模块，
所以：

- 主模块：`go build ./...` / `go test ./...` 行为不变，TUI 产物不含 Gio；
- GUI：只在这里构建，仍可 import `gide/internal/**`（因为模块路径前缀是 `gide/`）。

## 构建与运行

```sh
cd gui
go build -o ../dist/gide-gui .     # Windows: -o ../dist/gide-gui.exe
../dist/gide-gui [PROJECT]         # 省略 PROJECT 时用当前目录
```

需要 CGO（Gio 的窗口/渲染层），Windows 用 MinGW-w64，Linux 需要 X11/Wayland + EGL。

## 边界（违反即 ADR-0012 失效）

1. **这里不许有业务逻辑**：不开 LSP、不跑 git、不读配置、不构造服务。
   一切状态只能来自 `internal/viewmodel`。
2. **不许 import `internal/ui/**`**：那是 TUI 的渲染层；GUI 与 TUI 是兄弟，不是父子。
3. **颜色只从 `internal/syntax` 的 spec 解析**，不在本模块写死色值
   （TUI 走 tcell 的终端调色板索引，GUI 走 `syntax.RGBOf` 的真彩色，两者同源）。
4. **中文字体必须显式加载**：Gio 自带 gofont 没有 CJK 字形，不加载系统字体时
   中文会变成豆腐块（`loadFonts` 就是为此存在）。
5. 新增字段到 `viewmodel` 属于契约变更：同步补适配器测试，并跑
   `internal/viewmodel` 的契约夹具。

## 文件分工

| 文件 | 职责 | 可否有视图依赖 |
|---|---|---|
| `main.go` | 窗口循环、字体加载、根目录参数、两条退出路径的关闭顺序 | 只 app/Gio 窗口 |
| `session.go` | `sessionSource`：`core/session.Host` → `viewmodel.Frame` 的唯一投影；树按 revision 缓存，视图状态写回 Host | 只 internal/core/session + viewmodel |
| `lifecycle.go` | `closeSession`：进程退出前跑 `Host.Close`（3s 兜底），两条退出路径共用 | 只 core/session |
| `source.go` | `Source` 接口（`Frame`/`Window`/`Open`/`SetViewport`/`SetTheme`/`SetLayout`/`SetTree`）+ `sourceSink` | 只 internal/viewmodel |
| `source_test.go` | 接口可替换 + 每帧只取一次快照/一屏 + 演示实现契约 + V4/V6 接入断言 | 无 |
| `session_test.go` | 真会话：真磁盘项目 → 树/打开/窗口/视口夹取/主题/树状态回显/关闭幂等 | 无 |
| `demo_source_test.go` | 测试夹具 `demoSource`（20 万行假缓冲），仅测试编译 | 无 |
| `view.go` | 布局、焦点路由、事件排空；持有 `frame viewmodel.Frame`（每帧一次快照） | layout/widget |
| `git.go` | `gitLocalSource`：`git status --porcelain` shell-out → `session.RepositoryStatus`（lint 规则 8 的唯一 `os/exec` 豁免；GUI 不链接 `internal/git`，但喂同一个会话轮询器，G6） | 只 core/session 类型 + os/exec |
| `consistency_test.go` | 双适配器一致性 golden（G5/A7）：与 `internal/ui/consistency_test.go` 断言同一份 `internal/viewmodel/testdata/adapters-golden.json` | 无 |
| `lifecycle_test.go` | 关闭顺序 race（G5/ADR-0015 §6）：两条退出路径并发 `closeSession` 不重复关闭 | 无 |
| `bench_split_test.go` | 高亮引擎成本基准（4/10/40 行窗口） | 无 |
| `highlight.go` | 逐 token 着色：`internal/editor-core` 的 tree-sitter 引擎 → `viewmodel.Span`（同一套语法与词汇表，TUI/GUI 不会漂移） | 只 internal/editor-core + syntax |
| `highlight_test.go` | span 拆分/重组、颜色同源、无语法降级、语言切换重建、缓存不跨文档 | 无 |
| `keys.go` | 键位 → 视图意图（纯函数） | 无 Gio 之外依赖 |
| `palette.go` | `syntax.Resolve`/`RGBOf` spec → 真彩色（全 11 个 token） | 只 internal/syntax |
| `layout.go` | 响应式宽度决策、固定尺寸常量（全部布局参数集中于此）+ `treeWindow` 滚动算术 | 无 |
| `layout_test.go` | 三宽度类 + 比例稳定 + 编辑器剩余宽度 + 行高 + 树窗口/游标可见 | 无 |
| `hl_test.go` | headless 真渲染：颜色同源 + 三栏分割像素断言 | 无 |
| `palette_test.go` | 颜色同源 + 主题切换 + 覆盖项 | 无 |
| `keys_test.go` | 键位表驱动 | 无 |
| `view_test.go` | 焦点/滚动/IME/树焦点路由（无窗口） | 无 |

## 当前状态（2026-12-20 更新）

- 已跑通：窗口、`viewmodel.Document` 可视窗口渲染、`viewmodel.Status` 状态栏、
  中文渲染、纵向滚动、键盘导航（↑/↓/PgUp/PgDn/Home/End）、Ctrl+Q 退出、
  焦点管理（代码区 ↔ 输入条，Esc 归还）、IME 组合文本可输入。
- 已跑通：主题切换（F10 正向 / Shift+F10 反向；Dark ↔ Light ↔ IDEA，仍全部来自
  `internal/syntax`），底部 token 色板条 + 状态栏显示当前主题。
- 已跑通：三栏布局（左文件树 / 中编辑区 / 底部状态栏），树可折叠（Enter）、
  可开关（Ctrl+B）、Tab 切换焦点；窄窗自动收起文件树。
- 已跑通（G0）：数据入口收成 `Source` 接口（`gui/source.go`），窗口循环不再直接
  依赖 `demoSource`；接线真实会话时只换一个实现（提案见
  `docs/PROPOSALS/PROPOSAL-2026-12-16-gui-real-session.md`）。
- 已定稿（2026-12-16）：`Frame` 含 `Viewport`，且“适配器写 / 核心回显”的不对称
  所有权已落在 `Source.SetViewport` 上（见下文“Viewport 的所有权”）。
- 已落地（G1a，2026-12-16）：`Source` 收为单个 `Frame()`；`ui` 持有
  `frame viewmodel.Frame`（每帧一次快照）；状态栏接入 LSP / ↑↓ / 变更数 / 冲突数，
  文件树按 `Frame.Git.Changed` 标行（零值时不显示，不会冒出多余的 `off`）。
- 已落地（2026-12-16）：逐 token 语法高亮（`internal/editor-core` 的 tree-sitter
  引擎 → `viewmodel.Span`，颜色仍全部经 `palette` → `internal/syntax`）；文件树
  滚动与点击选中行（目录行点击同时折叠）。
- 已落地（G4，2026-12-18）：**真会话接线**。`gui/session.go` 把
  `internal/core/session.Host` 投影成 `viewmodel.Frame`，`gui/main.go` 用
  `gide-gui [PROJECT]` 打开真实项目；文件树来自 `project.Files`（与 TUI 同一份），
  点击/Enter 文件经 `Host.OpenDocument` 打开，状态栏路径是根相对路径，视口由
  `Host.SetViewport` 按真实行数夹取后回显。主题/布局/树状态是“适配器写、核心回显”，
  所以每帧快照不会把 F10、Ctrl+B 或树折叠重置掉。`demoSource` 移入
  `demo_source_test.go`，生产路径不再引用。
- 已落地（G5，2026-12-19）：**一致性 golden + 关闭 race**。
  `consistency_test.go` 与 `internal/ui/consistency_test.go` 断言同一份
  `internal/viewmodel/testdata/adapters-golden.json`（同一项目/文件、同样的 UTF-16
  列换算与四级 severity；唯一有意分歧——editor-core 把 Information/Hint 折叠成
  Warning——由 `TestAdapterSeverityGapIsOnlyInfoAndHint` 钉在一处）。
  `lifecycle_test.go` 钉住两条退出路径并发 `closeSession` 只跑一次关闭。
- 已落地（G6，2026-12-19）：**git 状态接会话轮询器**。`git.go` 的
  `gitLocalSource` shell-out `git status --porcelain=1 --branch`（lint 规则 8 的
  唯一 `os/exec` 豁免），喂给 `Host` 的同一个 `GitPoller`——状态栏分支/ahead/
  behind/变更数来自与 TUI 同一份事实，不再是空值。非仓库时返回 nil，
  Host 报零值 GitStatus 且不起轮询 goroutine。
- 已落地（G7，2026-12-19）：**LSP 诊断投影通路**。`Frame.Diagnostics`/
  `Status.LSP` 接通 `Host.LSPDiagnostics()`/`Host.LSPState()`；GUI 尚无 LSP 客户端
  （`HostOptions.LSP` 为 nil），所以投影的是诚实零值（LSPOff、空诊断），
  打开文档时经 `SetCurrentDocument` 推送快照供将来判陈旧——接客户端时渲染层零改动。
- 已落地（G8，2026-12-20）：**状态双轨收敛**。状态栏 LSP 阶段改读共享的
  `Host.LSPLabel()`（与 TUI 同一拼写：无客户端时 "Java off"），不再各显示一套。
- 尚未做：编辑写回（保存/撤销）、GUI LSP 客户端注入（投影通路已通，接客户端是
  后续阶段）；`statusbar.Status` 与 `viewmodel.Status` 的结构统一（G8c）排期外。

## 逐 token 高亮

高亮引擎就是 TUI 用的那一个（`internal/editor-core`，lint 规则 1 保证它零视图依赖），
所以两个适配器不会着色不一致：

```
Document.Lines（纯文本）
   ↓ editorcore.Highlight（tree-sitter，与 TUI 同一套语法）
   []HighlightLine（grapheme clusters + syntax.Token）
   ↓ spansFrom（合并同 token 相邻片段）
   viewmodel.Span{Text, Token string}
   ↓ tokenColour(palette, name)
   color.NRGBA（只从 internal/syntax 的 spec 来）
```

三个保证：

1. **不丢字节**：`TestHighlightSplitsTokens` 断言每行 span 拼接后等于原文
   （拆分丢字节比不高亮更糟）。
2. **不越层**：`Span.Token` 是字符串而不是 `syntax.Token`，因为 `viewmodel` 必须
   stdlib-only（规则 7）；但取值是同一个封闭集，`TestHighlightColoursComeFromPalette`
   逐个断言 `tokenColour == palette.rgb(token)`。
3. **不串文档**：陈旧批次绝不绘制——`Highlighted.Covers` 同时比 `Path` 与
   `FirstLine`，`TestHighlightedBatchRejectsStaleWindow` 覆盖。

### 成本与缓存（实测，不美化）

`BenchmarkHighlightWindow` 与 `BenchmarkEngineScales` 的读数：

| 场景 | 实测 |
|---|---|
| 40 行首次分词 | **≈1.05 ms**（引擎行为：增量路径也这么贵，`40-rows` 基线 1.01ms） |
| 40 行重复帧（已缓存） | **≈4.3 µs** |
| 4 行首次分词 | ≈0.15 ms |
| 状态栏文本拼接 | ≈0.6 µs（不是瓶颈） |

首帧仍付 ≈1ms（Java 文件 + 40 行），GUI 首帧实测 `FIRST_FRAME ms=201..208`
（预算 300ms，有约 90ms 余量）。稳态帧靠缓存降到微秒级：缓存以**整个 source**
为键，所以同一窗口重复帧零分词开销，换文件或换行立即失效。

**已知缺口（如实记录）**：缓存只省“重复帧”，不省首次；引擎对 40 行重复同一 source 也没有走增量捷径（见 `BenchmarkEngineScales`）。要降到亚 100µs 需要在 `internal/editor-core` 里做真正的行级增量，那属于 L1 改动，不在本阶段范围。

## 边界检查

`./scripts/lint-boundary.sh` 共 10 条规则，与本模块相关的三条：

- **规则 6**：不得 import `internal/ui/**`、tview、tcell；
- **规则 8**：禁止 import `internal/{lsp,git,spring,build,config,remote*}`、`os/exec`、
  `net`；禁止 `os.Open/Create/WriteFile/ReadDir/MkdirAll/Remove/Stat`、`filepath.Walk*`、
  `exec.Command`；`os.ReadFile` 仅允许 `main.go` 的字体加载；
- **规则 9**：`internal/viewmodel` 不得出现其它层的 import 路径或限定类型
  （如 `protocol.DocumentURI`、`tcell.Color`），也不得在其中写颜色字面量；
  纯说明性的注释（“不依赖 tview/tcell”）与测试夹具里的覆盖值不受限。

规则 10 管 `internal/core/session`：门面必须叫 `Host`，不得出现 `type Core/Session/
Workspace` 或 `NewSession`（它们会与 `editor-core` 的包名、`remote.Session`、
`ui.RemoteSession` 撞词）。

```sh
make check-gui    # lint + vet + test + build（不并入 make check：GUI 需要 CGO/GL）
```

## 颜色来源对照表（GUI vs TUI，同一 token）

两侧的链条完全一样，只是最后一步的"颜色"类型不同：

```
config.json themeColors / 主题名
        ↓  syntax.Resolve(name, overrides)  ← 两侧共用，唯一校验点
   syntax.Palette: map[syntax.Token]string      ← 唯一 spec 源
        ↓                        ↓
TUI: theme.resolveSpec     GUI: syntax.RGBOf
  名字 → tcell.GetColor       名字 → syntax.colorNames 表
  16 色 → 终端调色板索引       → 0xRRGGBB
  hex  → tcell.NewHexColor     hex → 0xRRGGBB
        ↓                        ↓
tcell.Color                color.NRGBA{R,G,B,0xFF}
```

Dark（默认）实测对照：

| token | spec | TUI `tcell.Color` | TUI 显示 | GUI `color.NRGBA` |
|---|---|---|---|---|
| background | `black` | `0`（调色板索引） | #000000 | #000000 |
| foreground | `white` | `15`（索引） | #ffffff | #ffffff |
| keyword | `skyblue` | `8900331`（truecolour） | #87ceeb | #87ceeb |
| string | `lightgreen` | `9498256` | #90ee90 | #90ee90 |
| comment | `gray` | `8`（索引） | #808080 | #808080 |
| annotation | `yellow` | `11`（索引） | #ffff00 | #ffff00 |
| success | `lightgreen` | `9498256` | #90ee90 | #90ee90 |
| warning | `yellow` | `11`（索引） | #ffff00 | #ffff00 |
| error | `red` | `9`（索引） | #ff0000 | #ff0000 |
| muted | `gray` | `8`（索引） | #808080 | #808080 |
| selection | `darkslategray` | `3100495` | #2f4f4f | #2f4f4f |

Light：`background=white`/`foreground=black`/`keyword=blue`(#0000ff)/`string=darkgreen`
(#006400)/`selection=lightskyblue`(#87cefa)，其余同 Dark 的同名 spec。
IDEA 全部是 truecolour hex（`#2b2b2b`/`#cccccc`/`#cc7832`/`#6a8759`/`#808080`/
`#bbb529`/`#629755`/`#ffc66d`/`#ff5555`/`#808080`/`#21421f`），两侧 `Hex()` 逐项相等。

**差异只在类型**：TUI 保留调色板索引（`black`→`0` 而不是 `#000000`），因为终端可以把
那 16 色重映射；GUI 没有终端调色板，所以一律取 `#rrggbb`。spec 相同、语义相同。

## 键盘与输入法（本阶段）

键位 → 视图意图在 `keys.go`（`keyIntent`），只有三处"动作"：移动 viewport、
滚动分页、退出进程。**没有** 复刻 `internal/keymap` 的业务 Action（Save/Build/Push…）
——那是 TUI 的 tcell 表层，GUI 要等 core/actions 统一后再接。

| 键 | 作用域 | 行为 |
|---|---|---|
| `↑` / `↓` | 代码区 | `viewport.Move(±1)` |
| `↑` / `↓` | 文件树（聚焦时） | `tree.Move(±1)`，只动树选中行 |
| `Enter` / `Return` | 文件树（聚焦时） | 目录折叠/展开（`tree.Toggle`） |
| `Tab` | 代码区 ↔ 文件树 | 切焦点（状态栏显示当前焦点） |
| `PgUp` / `PgDn` | 代码区 | `viewport.Page(∓1)` |
| `Home` / `End` | 代码区 | `viewport.Top/Bottom` |
| `Esc` | 输入条 / 文件树 | 焦点归还代码区 |
| `Ctrl+B` | 任意焦点 | 显示/隐藏文件树（`Layout.TreeOpen`） |
| `Ctrl+Q`（macOS `⌘Q`） | 任意焦点 | 退出进程 |
| `F10` / `Shift+F10` | 任意焦点 | 主题下一个 / 上一个 |

焦点规则：代码区是默认焦点；点输入条聚焦 IME；点文件树聚焦树。同一个 `↑/↓`
在树里动选中行、在代码区滚视口，由**焦点**决定而不是由键决定。输入条聚焦期间
方向键归编辑器（不抢文本光标），Ctrl+Q / F10 / Ctrl+B 仍然生效。

**鼠标**（2026-12-16 补）：点树行 → 选中该行并聚焦树；点目录行 → 额外折叠/展开
（与键盘 `Enter` 同行为）；点树头 → 只聚焦不选中（那里没有行）；点代码区 → 焦点回代码区。

树滚动是**纯函数** `treeWindow(visibleRows, cursorPosition, capacity)`：游标在上半区
滚到顶、下半区末尾对齐、中间居中，且 `TestTreeScrollKeepsCursorVisible` 对
capacity 1..40 × 200 行穷举断言“游标始终在窗口内”。滚动不改 `viewmodel.Tree`，
游标仍是唯一事实源。

### IME 支持度（Gio v0.10.3 实测）

| 平台 | 现状 |
|---|---|
| Windows | `WM_IME_*` 原生实现：preedit（COMPSTR）+ 提交（RESULTSTR）+ composition 窗口定位，完整 |
| macOS | NSTextInputClient 路径，preedit/commit 均可 |
| Linux/X11 | 通过 IBus（`ibus.ProcessKey`）转成 `key.EditEvent`；无 preedit 下划线 |
| Linux/Wayland | `zwp_text_input_v3`，preedit/commit 均可 |

Gio 的 IME 语义是**事件**而非 API：编辑器（`widget.Editor`）向输入法声明
`key.FocusFilter` + `key.SnippetCmd`/`key.SelectionCmd`，平台层把组合串转成
`key.EditEvent{Range, Text}` 送回来；`key.CompositionEvent` 只用于画组合下划线。
所以「输入法接入」在适配器侧就等于「给一个 widget.Editor 焦点」——本阶段就是这么做的。

降级路径（当前没有真编辑缓冲区，故只做到这一步）：

1. 输入条是 `widget.Editor`（`SingleLine`），组合/提交走 Gio 全平台实现；
2. 若某平台 IME 完全不工作，普通按键仍以 `key.EditEvent` 落地，中文可粘贴输入；
3. 真编辑区要等 `core/session` 暴露可编辑缓冲后再把 `widget.Editor` 换到代码区，
   届时**不需要**改键位路由（焦点/事件分离已经在 `view.go` 做好）。

## 契约影响

`internal/viewmodel` 新增 `Viewport`（`FirstLine`/`Cursor`/`Rows` + `Clamp`/`Move`/
`Page`/`Top`/`Bottom`/`Visible`/`Line`），属于契约变更：夹具在
`internal/viewmodel/viewport_test.go`，GUI 侧适配测试在 `gui/view_test.go`。

`internal/viewmodel` 再新增 `FileNode`、`Tree`（`Visible`/`Position`/`Selected`/
`Move`/`Toggle`/`CollapseAncestors`/`SelectPath`/`RowCount`）与 `Layout{TreeOpen}`，
同样是契约变更：夹具在 `internal/viewmodel/tree_test.go`（7 个用例），GUI 侧在
`gui/layout_test.go` 与 `gui/view_test.go::TestTreeFocusOwnsArrowsAndEnter`。
`Tree` 是**扁平带 Depth 的 pre-order 列表**，不是嵌套 struct：渲染层不需要递归，
“折叠隐藏子树”也是纯前缀深度比较。TUI 将来读同一结构，不再自己 flat。

2026-12-16 又新增两项，都是纯加法：

- `Span` + `Highlighted`（逐 token 高亮的契约）：`Highlighted.LineFor` 与
  `Covers`，夹具在 `internal/viewmodel/frame_test.go::TestHighlightedSpansAreRendererNeutral`，
  GUI 侧在 `gui/highlight_test.go`。`Span.Token` 故意是 **string** 而不是
  `syntax.Token`，因为 `viewmodel` 必须 stdlib-only（规则 7），但取值是同一个封闭集。
- `Source` 的形态从 7 个 getter 收为 `Frame()`/`Window()`/`SetViewport()`（G1a），
  这不是 viewmodel 契约而是适配器内部接口，但它把“每帧一份快照”固定下来。

## 三栏布局与响应式宽度

布局参数**全部**在 `gui/layout.go` 的常量块（不要散在 widget 回调里）：

| 常量 | 值 | 作用 |
|---|---|---|
| `treeFraction` | `0.22` | 树占内容宽度的比例（TUI 树面板是终端宽 25%，同一数量级） |
| `treeMinWidth` | 200dp | 文件名可读下限 |
| `treeMaxWidth` | 360dp | 4K 窗口不把树拉成半屏 |
| `narrowWidth` | 640dp | 低于此值降级：不画树列 |
| `wideWidth` | 1024dp | 仅用于状态栏提示的宽度分类 |
| `layoutTreeRow` | 19dp | 树行高（与代码行同一节奏） |

宽度决策是**纯函数** `specFor(widthDp, treeOpen)`，每帧算一次存进 `u.lastLayout`，
键盘处理与绘制使用同一个结果：

| 宽度类 | 内容宽度 | 树 | 编辑器 |
|---|---|---|---|
| 窄 | < 640dp | 不画（`tree collapsed (narrow)`） | 全部宽度 |
| 中 | 640–1023dp | `clamp(22%, 200, 360)` | 剩余宽度 |
| 宽 | ≥ 1024dp | `clamp(22%, 200, 360)` | 剩余宽度 |

结构 `[树(Rigid)][1dp 分隔线][编辑区(Flexed)]`：窗口变宽时多出来的宽度全部
给代码区，树只在 22% 与 clamp 区间内变——这就是“比例稳定”的具体含义（`
TestSpecForFractionIsStable` 对 1100/1300/1500/1600 逐点断言）。窄窗降级不是把树
压到 100dp：那会让编辑器只剩 380dp，比没有树更差；`Ctrl+B` 仍可手动开关。

## 三宽度验收

```sh
cd gui
GOWORK=off go test -run 'Spec|DrawAt|ThreeColumn|TreeFocus|ToggleTree' -v .
GOWORK=off go test -run TestThreeColumnFramebuffer -v .   # 需要 GPU 后端
```

1. **480dp（窄）**：`specFor` 返回 `ShowTree=false, Narrow=true`；headless 截图在
   `(width/2, height/2)` 是代码背景色（没有树列），状态栏含 `tree collapsed (narrow)`。
2. **800dp（中）**：`ShowTree=true`，树宽 200dp（22% = 176 → clamps 到下限）；
   截图在 `x == treeWidth` 处是 1dp 的 selection token（分隔线），编辑器拿到 599dp。
3. **1600dp（宽）**：树宽 352dp（22%），编辑器 1247dp；截图分隔线仍精确落在
   `x == 352`，证明比例而非固定像素。

手动：拖动窗口从 1600 → 480，树在 640 处消失，状态栏提示同步切换；`Ctrl+B`
强制隐藏/显示；`Tab` 在树与代码区间切焦点（状态栏显示当前焦点）；树内 `↑/↓`
只动树选中行，`Enter` 折叠/展开，代码区滚动位置不变。

像素断言细节（`TestThreeColumnFramebuffer`）：选定行用 `keyword` 反色、未选中行用
`background`，树与代码区背景相同，因此**分隔线**是唯一稳定探针；窄窗则断言
“该位置是代码背景”且 `specFor` 判为窄类。任何 Flex 子项被压成 0 宽都会在这里失败。

`internal/viewmodel` 再新增 `Theme`（`Name`/`Available`/`Overrides` + `Selected`/
`List`/`Cycle`/`WithName`）与 `DefaultThemeName`，同样是契约变更：夹具在
`internal/viewmodel/theme_test.go`，GUI 侧在 `gui/palette_test.go` 与
`gui/view_test.go`。

## 验收步骤（主题）

1. **同一 spec**：
   ```sh
   GOWORK=off go test ./internal/viewmodel -run Theme
   cd gui && GOWORK=off go test -run 'Palette|Theme|Swatch|Framebuffer' .
   ```
   `TestPaletteComesFromSyntax` 对三个主题 × 11 个 token 断言
   `GUI 字节 == syntax.RGBOf(spec)`；`TestThemeSwitchChangesEveryDistinctToken`
   断言三套背景互不相同；`TestOverridesReachTheRenderer` 证明 config 覆盖项走同一条链。
2. **切换生效（像素断言，不是"看起来变了"）**：`gui/hl_test.go` 的
   `TestFramebufferUsesSyntaxColours` 用 `gioui.org/gpu/headless` 真渲染一帧，读
   `(0,0)` 像素 == 当前主题 background；F10 后再截一张 == Light background 且两张不同。
   无 GPU 后端时该测试 `t.Skip`（环境限制，不记为回归）。
3. **手动**：
   ```sh
   cd gui && go build -o ../dist/gide-gui.exe . && ../dist/gide-gui.exe
   ```
   - 底部色板条左侧是主题名（`Dark`），11 个色块按 `syntax.Names()` 顺序；
   - `F10` → 整窗变浅、色板条变 `Light`、状态栏出现 `theme Light`；
   - 再 `F10` → `IDEA`（#2b2b2b 深灰）；`Shift+F10` 反向；
   - 输入条聚焦时 `F10` 仍切换（主题不归 IME 管），方向键仍归输入框；
   - 把 `source.theme()` 的名字改成不存在的值，状态栏显示
     `theme Dark (unknown …, using default)`，窗口不会空白。
4. **主仓不受影响**：`GOWORK=off go build ./...` + `./scripts/lint-boundary.sh` 通过；
   `gui/` 是嵌套模块，主仓 `./...` 不进它；`internal/ui/theme` 未被 GUI import
   （边界规则 6 强制）。

### Viewport 的所有权（2026-12-16 裁定）

`viewmodel.Frame` **含 `Viewport`**，因此滚动位置是共享契约状态而不是纯本地状态：
分栏/多适配器才能对同一 buffer 显示同一位置。所有权不对称，规则如下：

- 核心（G4 起是 `core/session`）在 `Frame`（`Source.Frame()`）里回显它最后接受的
  位置，新接入的适配器从这里起步；
- **适配器是唯一写入方**（只有渲染器知道一屏几行），经 `Source.SetViewport` 写入；
- 回显是权威的：核心的 clamp 可以否决适配器的算术，下一帧读到回显值才算生效。

G0 起这条协议就已经在跑（`gui/source.go` 的 `sourceSink` + `gui/view.go` 的
`publishViewport`），G4 只换 sink 的目标（`sessionSource` → `Host.SetViewport`），
语义未变。主题/布局/树状态自 G4 起走同一套“写回 + 回显”。

夹具：`internal/viewmodel/frame_test.go`（零值 Frame 可绘制、Viewport 往返、
Severity 编号与 `String()`）+ `gui/source_test.go`（`TestViewportWriteIsClampedAndEchoed`、
`TestKeyboardScrollPublishesToSource`）。

`viewmodel.Severity` 采用与 `core.Severity` 相同的编号（Error=1、Warning=2）并扩展
Information/Hint，零值是 `SeverityUnknown` 而不是 error——未设置的严重级别不该被
渲染器静默当错误。
