# GoIDE 开发提示词手册
> 轻量IDE · Golang实现 · 仅支持Spring Boot + Git
> 使用方法：按当前开发阶段复制对应编号的提示词到AI对话中，每次只发送一个提示词，收到完整代码后再进行下一个。

---

## 目录
- [00 总控提示词（项目启动时使用）](#00)
- [01 项目骨架与目录结构](#01)
- [02 UI框架搭建](#02)
- [03 编辑器组件与语法高亮](#03)
- [04 LSP客户端实现](#04)
- [05 JDT-LS与Spring Boot LS桥接](#05)
- [06 Git状态集成](#06)
- [07 Git提交/推送/拉取](#07)
- [08 Spring Boot运行与热重载](#08)
- [09 Spring Initializr项目向导](#09)
- [10 构建工具封装](#10)
- [11 主题与快捷键系统](#11)
- [12 打包与跨平台发布](#12)

---

<a id="00"></a>
## 00 · 总控提示词（项目启动时使用）

```markdown
# 角色
你是一位精通Golang桌面应用开发、LSP协议和Git实现的资深工程师，
曾主导过编辑器类工具（如vim插件、VSCode扩展）的开发。

# 项目背景
我要用Go开发一个轻量级IDE（名称：GoIDE），复刻IntelliJ IDEA的
核心体验，但功能边界严格限定为：仅支持Spring Boot项目的智能开发
和Git版本控制。目标是单二进制、启动快、内存占用<200MB。

# 技术栈（固定，不可更换）
- UI框架：rivo/tview + gdamore/tcell（终端TUI）
- LSP客户端：go.lsp.dev/protocol + go.lsp.dev/jsonrpc2
- Git操作：go-git/go-git/v5
- 语法高亮：tree-sitter/go-tree-sitter + Java/YAML/Properties grammar
- 外部进程：Eclipse JDT-LS、Spring Boot Language Server、Maven Wrapper
- Go版本：1.22+

# 请为我输出以下内容
1. 完整的项目目录结构（Go module layout规范，包含internal分包）
2. 核心接口定义（LSPClient、GitService、Builder、EventBus）
3. 12周开发计划，每周列出具体任务与验收标准
4. 各阶段的技术风险清单与规避方案

# 硬性约束
- 不实现：索引数据库、代码重构、调试器、插件系统、远程开发
- 不依赖Java进程承载IDE自身逻辑（IDEA是Java写的，我们是Go）
- LSP采用stdio通信（stdin/stdout JSON-RPC），不走网络socket
- 所有goroutine必须有退出机制，禁止泄漏
- 核心模块通过接口解耦，便于后续替换tview为Fyne GUI
```

---

<a id="01"></a>
## 01 · 项目骨架与目录结构

```markdown
# 角色
你是Go项目架构师。

# 任务
为GoIDE项目生成骨架代码：
1. go.mod（module名 gide，Go 1.22，依赖tview/tcell/go-git/go.lsp.dev）
2. 完整目录结构：
   cmd/gide/main.go            入口
   internal/ui/                UI层
   internal/ui/editor/         编辑器组件
   internal/ui/filetree/       文件树
   internal/ui/statusbar/      状态栏
   internal/ui/theme/          配色
   internal/lsp/               LSP客户端
   internal/lsp/jdtls.go       JDT-LS适配
   internal/git/               Git服务
   internal/spring/            Spring专属功能
   internal/build/             构建器
   internal/config/            配置持久化
   internal/event/             事件总线
3. main.go：启动参数解析（gide [项目路径]）、全局context、
   优雅退出（捕获SIGINT/SIGTERM后依次关闭UI、LSP子进程、构建进程）
4. internal/event/bus.go：channel+观察者模式的事件总线，
   支持订阅/取消订阅，事件类型用枚举常量定义
   （如FileSaved、GitStatusChanged、DiagnosticsUpdated、BuildOutput）

# 约束
- 每个包提供明确的对外接口，包内细节私有
- 所有导出函数需要context参数用于取消传播
```

---

<a id="02"></a>
## 02 · UI框架搭建

```markdown
# 任务
用tview实现GoIDE主界面，三栏布局：
- 左侧：文件树（TreeView，占25%宽）
- 中央：编辑器区（后续填充，先放欢迎页，占65%宽）
- 右侧/底部：状态栏（含分支名、行列号、LSP状态、构建状态）
- 顶部：标题栏显示项目名 + 当前打开文件名

# 具体要求
1. Flex布局组织三栏，支持Ctrl+B隐藏/显示文件树
2. 状态栏为多段式：[分支:main] [修改:3] [Ln 42, Col 8] [JDT-LS ✓] 
   用彩色标签区分状态（绿色✓、黄色连接中、红色✗）
3. 全局快捷键路由层：定义Action枚举（Save/Close/Push/Pull/
   GotoDefinition/Completion/ToggleTree），键盘事件→Action→
   通过事件总线分发，不直接在按键回调里写业务逻辑
4. Modal对话框基础设施：确认框、输入框（带表单验证回调），
   用于后续的Git提交、运行配置等弹窗
5. 底部预留控制台面板（预留接口，本阶段显示占位文本）

# 输出
ui/app.go主结构 + 各组件文件 + 快捷键路由代码，可直接编译运行。
```

---

<a id="03"></a>
## 03 · 编辑器组件与语法高亮

```markdown
# 任务
基于tview TextArea扩展GoIDE编辑器组件：

1. 行号列：左侧固定宽度列，随滚动同步，当前行高亮
2. 文件打开/保存：绑定文件路径，didSave时发FileSaved事件
3. 光标位置跟踪：每次光标移动更新状态栏Ln/Col，缓存位置
   供LSP补全请求使用
4. 语法高亮：
   - 集成tree-sitter，Java/YAML/Properties/XML四种grammar
   - 后台goroutine高亮（防大文件卡UI），结果diff后增量更新
   - theme包定义token类型→颜色映射（关键字/字符串/注释/注解）
5. 诊断标记：编辑器左侧2字符宽的标记列，显示LSP诊断
   （红=Error 黄=Warning），光标停在该行时状态栏显示完整消息
6. Tab键插入2空格，Ctrl+S保存，Ctrl+F弹出搜索替换Modal

# 约束
- 编辑器持有dirty标志，切换文件时未保存提示确认
- 大文件(>1MB)降级：关闭tree-sitter高亮，只用基础着色
```

---

<a id="04"></a>
## 04 · LSP客户端实现

```markdown
# 任务
实现Go的通用LSP客户端，这是项目核心模块：

1. 进程管理：
   - os/exec启动语言服务器子进程，stdin/stdout为JSON-RPC通道
   - stderr捕获写入日志（排查语言服务器崩溃用）
   - 子进程退出监听→自动标记断线→指数退避重连（最多5次）

2. 协议实现（基于go.lsp.dev/protocol类型）：
   - initialize握手：rootURI指向项目路径，capabilities声明
     客户端支持的特性（completion/definition/diagnostics）
   - initialized通知
   - didOpen/didChange/didClose全量+增量文本同步
   - textDocument/completion、textDocument/definition请求
   - 接收publishDiagnostics推送→写入诊断缓存→发DiagnosticsUpdated事件
   - shutdown/exit优雅关闭

3. 请求超时：completion 3秒、definition 5秒，超时返回空结果
   不阻塞UI（UI层永远轮询缓存，不发同步请求）

4. 并发安全：单一写goroutine顺序发请求（LSP要求），
   响应用序号匹配；通知可并行

5. 多客户端路由：lsp/router.go按文件后缀分发
   （.java→JDT-LS，.properties/.yml→Spring Boot LS，其他→无）

# 输出
client.go + router.go + 诊断缓存，附单元测试用mock服务器。
```

---

<a id="05"></a>
## 05 · JDT-LS与Spring Boot LS桥接

```markdown
# 任务
实现Java/Spring Boot语言服务器的启动桥接：

1. JDT-LS启动（lsp/jdtls.go）：
   - 命令模板：
     java -Declipse.application=org.eclipse.jdt.ls.core.id1
          -Declipse.product=org.eclipse.jdt.ls.core.product1
          -Dosgi.bundles.defaultStartLevel=4
          -Xmx1G
          -jar plugins/org.eclipse.equinox.launcher_xxx.jar
          -configuration config_win|config_linux
          -data <workspace路径>
   - 启动前检测java版本≥17，失败给用户明确提示
   - config_linux/config_win目录随二进制分发

2. Spring Boot LS挂载：
   - 从VSCode的vscode-spring-boot扩展VSIX中提取
     spring-boot-language-server.jar
   - 作为JDT-LS的OSGi扩展挂载（bundle加载或-javaagent方式）
   - VM参数加 -Dspring-boot.ls.activation=true

3. 启动时序状态机：
   Java检测 → JDT-LS启动 → initialize → workspace导入中
   （等待$/progress通知）→ Spring LS激活 → 就绪
   每个状态映射到状态栏图标，失败状态显示错误详情Modal

4. 项目导入触发：首次打开项目时发workspace/didChangeConfiguration

# 输出
jdtls.go完整实现 + 启动状态机 + Java环境检测代码。
```

---

<a id="06"></a>
## 06 · Git状态集成

```markdown
# 任务
用go-git实现Git状态集成到UI：

1. git/status.go：
   - worktree.Status()获取全量状态
   - 映射为内部枚举：Modified/Staged/Untracked/Deleted/Conflict
   - 防抖轮询（2秒一次）+ FileSaved事件触发立即刷新

2. 文件树集成：
   - 树节点文字加前缀标记：[M]/[U]/[D]，Modified绿色、
     Untracked红色、Staged黄色（tcell颜色）
   - 仅对被跟踪/已修改文件标记，避免全树刷新性能问题

3. 状态栏集成：
   - 当前分支名（HEAD解析）
   - 未提交文件计数
   - 与远程的ahead/behind数

4. 事件流：状态变化→GitStatusChanged事件→UI订阅刷新

# 输出
status.go + 文件树标记渲染代码 + 事件订阅集成，附测试。
```

---

<a id="07"></a>
## 07 · Git提交/推送/拉取

```markdown
# 任务
实现Git操作对话框与底层逻辑：

1. 提交流程：
   - Ctrl+G弹出Modal：暂存文件列表（多选框，默认全选变更文件）
     + commit message输入框（必填，附最近5条message历史可点击复用）
   - worktree.Add→对象签名→repo.Commit
   - 失败场景处理：空message、无变更、身份未配置
     （提示用户全局配置user.name/user.email）

2. Push/Pull：
   - remote.Push/Pull，进度显示在状态栏
   - 冲突处理：检测到Conflict状态→文件树红色标记
     +提示用户在编辑器手动解决后执行git add标记已解决

3. 分支管理：
   - 简易分支切换Modal：列出本地分支+远端分支
   - worktree.Checkout实现切换，未提交变更时阻止并提示

4. 历史：repo.Log遍历最近50条commit，
   底部面板Table展示（hash缩写/作者/message）

# 约束
- 网络操作（push/pull）必须异步+context超时（30秒）
- 凭证问题不在本阶段解决，仅支持SSH或已缓存的HTTPS凭证
```

---

<a id="08"></a>
## 08 · Spring Boot运行与热重载

```markdown
# 任务
实现Spring Boot应用运行管理：

1. 主类识别（spring/runner.go）：
   - 方案A（首选）：LSP请求workspace/symbol搜@SpringBootApplication
   - 方案B（降级）：正则扫描src/main/java下的
     @SpringBootApplication注解类
   - 多个主类时弹出选择Modal

2. 运行封装：
   - 构造命令：./mvnw spring-boot:run
     [-Dspring-boot.run.profiles=用户选择] [-Dspring-boot.run.jvmArguments=...]
   - exec启动，stdout/stderr实时捕获→写入底部控制台面板
     （环形缓冲防内存膨胀，UI可清屏）
   - 控制台面板显示运行状态（●RUNNING绿色/■STOPPED灰色）

3. 停止：Ctrl+C快捷键→SIGTERM→5秒超时→SIGKILL
   同时清理子进程树（process group，防止mvnw孤儿进程）

4. 热重载：
   - pom含spring-boot-devtools时提示用户"已启用热重载"
   - 监听target/classes目录变化（文件系统watch），
     devtools自动完成重启，控制台显示重启日志

5. 多运行配置：config持久化JSON存储
   （名称/主类/profiles/JVM参数/环境变量），运行前选择

# 输出
runner.go + 进程管理 + 控制台面板集成 + 运行配置Modal。
```

---

<a id="09"></a>
## 09 · Spring Initializr项目向导

```markdown
# 任务
集成start.spring.io新建项目：

1. 向导Form（spring/initializer.go）：
   - Step1：项目元数据（Group/Artifact/Name/包名/Java版本/
     构建工具Maven或Gradle/打包jar/war）
   - Step2：Spring Boot版本下拉（REST拉取可用版本）
   - Step3：依赖多选（常用列表：Web/Actuator/Data JPA/
     Security/Redis/Test...+搜索框全量依赖）
   - Step4：目标路径选择，显示生成预览

2. REST调用：
   - GET https://start.spring.io 返回依赖元数据
   - POST生成zip：curl -d type=maven-project ... -o project.zip
   - 下载→解压到目标目录→自动打开新项目→提示是否git init

3. 错误处理：网络失败重试、路径已存在非空时阻止

# 输出
initializer.go + 多步向导UI + HTTP客户端（带超时与重试）。
```

---

<a id="10"></a>
## 10 · 构建工具封装

```markdown
# 任务
实现build/构建器封装：

1. build/maven.go + build/gradle.go，统一Builder接口：
   Detect(path)→BuildTool  // pom.xml→maven，build.gradle→gradle
   Compile(ctx)→error      // mvnw compile / gradlew build -x test
   Resolve(ctx)→deps       // 依赖列表（供后续诊断依赖冲突）

2. mvnw检测：无mvnw时降级找系统mvn，都没有则提示安装

3. 编译输出解析：捕获错误行，定位到具体文件与LSP诊断合并展示

4. 编译进度：$/progress或命令输出关键字匹配→状态栏进度

# 约束
- 构建进程与运行进程分开管理，互不影响
- 所有命令通过Builder接口调用，不散落os/exec调用
```

---

<a id="11"></a>
## 11 · 主题与快捷键系统

```markdown
# 任务
实现可配置的主题与快捷键：

1. theme/theme.go：
   - 内置3套配色（Light/Dark/IDEA仿制版）
   - token→颜色映射表可被JSON配置覆盖
   - 配色实时切换（发事件UI全量重绘）

2. 快捷键映射：
   - 默认表：Ctrl+S保存/Ctrl+B侧栏/Ctrl+G提交/Ctrl+R运行/
     Ctrl+P推送/Ctrl+Space补全/F3跳转定义
   - config/keymap.json可自定义，冲突检测提示
   - tcell按键事件→映射表→Action枚举→事件总线

3. config持久化：JSON文件存最近项目列表/主题/快捷键/运行配置，
   修改即写，损坏时降级默认值不崩溃

# 输出
theme.go + keymap.go + 配置加载，带配置校验。
```

---

<a id="12"></a>
## 12 · 打包与跨平台发布

```markdown
# 任务
实现发布流程：

1. 跨平台编译脚本（Makefile）：
   - linux/darwin/windows三平台 amd64+arm64
   - LDFLAGS注入版本号/构建时间

2. 资源打包：
   - JDT-LS配置目录、Spring Boot LS jar、tree-sitter grammar
     打进二进制（embed.FS）或随包分发
   - 首次启动解压到 ~/.gide/runtime/

3. 启动性能：
   - 冷启动目标<300ms（UI秒开，LSP后台初始化）
   - 二进制体积目标<50MB（不含JDT-LS等Java资源）

4. 发布检查清单：各平台冒烟测试项列表
   （打开项目/编辑/补全/Git提交/运行Spring Boot）

# 输出
Makefile + embed资源加载代码 + 发布检查清单文档。
```

---

## 附 · 技术栈速查（每个提示词都会用到）

| 组件 | 库 | 备注 |
|------|-----|------|
| UI | rivo/tview + gdamore/tcell | TUI方案，后续可换Fyne |
| LSP类型 | go.lsp.dev/protocol | 3.17规范 |
| JSON-RPC | go.lsp.dev/jsonrpc2 | LSP传输层 |
| Git | go-git/go-git/v5 | 纯Go实现 |
| 高亮 | tree-sitter/go-tree-sitter | Java/YAML/Props grammar |
| 语言服务器 | Eclipse JDT-LS + Spring Boot LS | 从VSIX提取jar |
| 构建 | Maven Wrapper命令行 | mvnw spring-boot:run |

## 附 · 使用纪律

1. **一次一个**：每个阶段只发当前提示词，避免AI输出截断
2. **带上下文**：从02开始，附上上一阶段的产出代码摘要再发新提示词
3. **验收先行**：每个提示词收到的代码先本地编译+跑通验收标准，再进入下一个
4. **失败回滚**：某模块连续两次生成不可用，回到上一阶段缩小粒度拆分再生成
