# GoIDE 发布检查清单

## 发布物与边界

- 每个目标目录包含 `gide`（Windows 为 `gide.exe`）、`VERSION`、`BUILD_TIME`；使用 `make package` 时另含 `runtime.zip`、`JDT-LS-LICENSE`、`SPRING-BOOT-LS-LICENSE.txt` 和 `SHA256SUMS`。
- 主二进制目标小于 50 MiB，不包含 JDT-LS、Spring Boot LS 或 JRE。tree-sitter 的 Java/YAML/Properties/XML parser 通过 CGO 静态编入主二进制，不需要单独 grammar 文件。
- 运行环境要求 JDK 21 或更新版本（随包 JDT-LS 1.57.0 使用 Java 21 字节码）。被开发的 Spring Boot 项目仍可 targeting Java 17；IDE 自身不依赖 Java 进程，Java 仅用于后台 LSP。
- `runtime.zip` 是 Java 语言服务资源，不参与主二进制体积门禁。

## 构建

工具链以 `go.mod` 的 `go`/`toolchain` 指令为准（当前 `go 1.26.0` / `toolchain go1.27.4`）；
不要在命令里固定 `GOTOOLCHAIN`（固定旧版本会让本地 `make check` 直接失败，而 CI 因读取
go.mod 仍为绿）。tree-sitter 依赖 CGO，不能设置 `CGO_ENABLED=0`。

| GOOS | GOARCH | 原生构建命令 | 非原生构建额外变量 |
| --- | --- | --- | --- |
| linux | amd64 | `make build-linux/amd64 VERSION=x.y.z` | `CC_linux_amd64=x86_64-linux-gnu-gcc` |
| linux | arm64 | `make build-linux/arm64 VERSION=x.y.z` | `CC_linux_arm64=aarch64-linux-gnu-gcc` |
| darwin | amd64 | `make build-darwin/amd64 VERSION=x.y.z` | `CC_darwin_amd64=o64-clang` |
| darwin | arm64 | `make build-darwin/arm64 VERSION=x.y.z` | `CC_darwin_arm64=oa64-clang` |
| windows | amd64 | `make build-windows/amd64 VERSION=x.y.z` | `CC_windows_amd64=x86_64-w64-mingw32-gcc` |
| windows | arm64 | `make build-windows/arm64 VERSION=x.y.z` | `CC_windows_arm64=aarch64-w64-mingw32-gcc` |

推荐在六个原生 runner 上分别构建。非原生 CGO 交叉编译不仅需要目标 C 编译器，还需要目标系统头文件/链接器；Makefile 会拒绝未指定目标编译器的跨平台构建。`make build`/`make release` 会依次构建六目标，`make check` 执行测试、vet 和构建，`make smoke` 在当前原生 runner 上构建并执行自动化冒烟测试。

`BUILD_TIME` 默认是 UTC RFC3339 时间，可通过命令行覆盖。验收版本信息：

```text
gide -version
GoIDE x.y.z (built YYYY-MM-DDTHH:MM:SSZ)
```

## GUI 适配器（gide-gui，预览）

GUI 是独立的嵌套 Go 模块（`gui/`，`module gide/gui`），**不并入**默认 `make build`
的六平台产物与体积门禁（ADR-0012 §3、ADR-0013 §2）。它依赖 CGO 与系统 GL/EGL，
因此不进入 `make check`（该目标必须在无 CGO/GL 的机器上可跑），改用独立入口：

```sh
make check-gui    # gui/ 的 lint + vet + test + build，产物 dist/gide-gui
cd gui && go build -o ../dist/gide-gui .   # 或手工构建（Windows: gide-gui.exe）
```

- 每平台需要对应 C 工具链：Windows = MinGW-w64，Linux = X11/Wayland + EGL，macOS = Metal；
- 当前为**只读预览**（文件树/文档/视口/状态栏/git 标记），无编辑写回与 LSP 客户端；
- 体积、启动、内存预算按构建目标分账，不与 TUI 共用 `docs/perf-budgets.json` 的口径
  （ADR-0012 §5）；GUI 预算条目待有 CI 口径的 `scripts/perf` 数据后再登记。

## 应用内自更新通道（P4-1，ADR-0010）

`gide update` 从发布目录拉取 `manifest.json` + `manifest.sig`（Ed25519 分离
签名），下载后核验 SHA-256，原子替换自身。发布步骤：

1. **一次性设密**（维护者离线保存私钥）：
   ```sh
   go run ./cmd/gide-release keygen
   ```
   公钥编入每个发布二进制（ldflags），私钥只经环境进入签名工具、绝不入库：
   ```sh
   go build -ldflags "-s -w -X main.version=1.2.3 -X gide/internal/update.DefaultPublicKeyHex=<公钥hex>" ...
   ```
2. **每个平台生成清单与签名**（`GIDE_RELEASE_PRIVKEY` 传私钥）：
   ```sh
   go run ./cmd/gide-release manifest --binary dist/windows-amd64/gide.exe \
       --version 1.2.3 --url https://<host>/cortado/gide/1.2.3/gide.exe
   GIDE_RELEASE_PRIVKEY=<hex> go run ./cmd/gide-release sign \
       --manifest dist/windows-amd64/manifest.json
   ```
3. **上传平台目录**：`gide-*`、`manifest.json`、`manifest.sig` 三件套同目录。
4. **验收**：`GIDE_UPDATE_URL=<目录> GIDE_UPDATE_PUBKEY=<hex> gide update --check`
   报告更新可用；真实 apply 用 `--target` 副本验证哈希一致、替换后可运行。

约束与已知限制：

- 私钥只从 `--privkey-hex` / `GIDE_RELEASE_PRIVKEY` 进入，绝不写入仓库、
  绝不编入发布二进制；`gide-release` 是维护者侧工具，与用户二进制分开构建。
- manifest 字段顺序由 `encoding/json` 固定（version/url/sha256），签名只覆盖
  服务端原样提供的字节；改字段即破坏旧签名，须先升级工具再重签。
- 密钥轮换：新版本用新公钥签名后，**旧二进制无法用新签名自更新**（公钥在
  构建期固定）——轮换意味着一次手工重装新版，公钥随新版重测。
- 未嵌入公钥的构建 `gide update` fail-closed 报错（`self-update is
  unconfigured`），不静默跳过。

## 内嵌 JDT-LS 配置来源

内嵌配置取自 Eclipse JDT-LS **1.57.0** 官方发行包 `jdt-language-server-1.57.0-202602261110.tar.gz`：

- 下载地址：<https://download.eclipse.org/jdtls/milestones/1.57.0/jdt-language-server-1.57.0-202602261110.tar.gz>
- 发行包 SHA-256：`f7ffa93fe1bbbea95dac13dd97cdcd25c582d6e56db67258da0dcceb2302601e`
- 许可证：Eclipse Public License 2.0；文本位于 `internal/lsp/resources/jdtls/LICENSE`，打包时复制为产物目录中的 `JDT-LS-LICENSE`。
- 许可证来源：<https://raw.githubusercontent.com/eclipse-jdtls/eclipse.jdt.ls/v1.57.0/LICENSE>
- 随二进制嵌入 `config_linux`、`config_linux_arm`、`config_mac`、`config_mac_arm`、`config_win`；Linux/macOS ARM64 必须使用对应的 `_arm` 配置，不能复用 x86_64 原生 fragment。

这些配置仅用于补齐已安装 JDT-LS 发行版的配置目录，不替代 Equinox launcher、OSGi 插件或 Spring Boot LS jar。测试会校验配置中的 JDT-LS 版本、平台 fragment、OSGi framework 和许可证。

## Spring Boot JDT-LS 扩展来源

随包使用 VMware Spring Boot VS Code 扩展 **1.58.0** 中面向 JDT-LS 的 OSGi 扩展，而不是新版独立 Spring Boot Language Server 启动器：

- 下载地址：<https://open-vsx.org/api/VMware/vscode-spring-boot/1.58.0/file/VMware.vscode-spring-boot-1.58.0.vsix>
- VSIX SHA-256：`5a67a12a16f8f99e0c84fdf01621a2a9bc0043b44ed62cc12b61a6a071c521be`
- 许可证：Eclipse Public License 1.0；文本位于 `internal/lsp/resources/spring-boot/LICENSE`，打包时复制为 `SPRING-BOOT-LS-LICENSE.txt`。
- `extension/jars/jdt-ls-extension.jar` 安装后改名为 `jdtls/plugins/spring-boot-language-server.jar`，其 `Bundle-SymbolicName` 为 `org.springframework.tooling.jdt.ls.extension`。
- 同时安装 `jdt-ls-commons.jar`、Reactor、Reactive Streams、STS Gradle tooling、commons-lsp-extensions 和 xml-ls-extension；缺少任一官方扩展 jar 时运行时视为不完整。

2.x 扩展的 `spring-boot-language-server-*-exec.jar` 是独立 Spring Boot 启动器，manifest 没有 OSGi `Bundle-SymbolicName`，不能作为 JDT-LS 扩展挂载。VSIX 提取逻辑会明确拒绝该布局，避免生成看似成功但无法激活的运行时。

## 打包语言服务

将官方 JDT-LS 发行版和 Spring Boot LS jar 放入一个 ZIP，保持如下结构：

```text
runtime.zip
└── jdtls/
    ├── config_linux/
    ├── config_linux_arm/
    ├── config_mac/
    ├── config_mac_arm/
    ├── config_win/
    ├── JDT-LS-LICENSE
    ├── SPRING-BOOT-LS-LICENSE.txt
    └── plugins/
        ├── org.eclipse.equinox.launcher_*.jar
        ├── spring-boot-language-server.jar
        ├── jdt-ls-commons.jar
        ├── io.projectreactor.reactor-core.jar
        ├── org.reactivestreams.reactive-streams.jar
        ├── sts-gradle-tooling.jar
        ├── commons-lsp-extensions.jar
        ├── xml-ls-extension.jar
        └── 其他 JDT-LS/OSGi 插件
```

仓库中的 `assets/runtime.zip` 由上述官方资源组成，大小 53,155,699 字节，SHA-256 为 `940a5ba01ad6ef86efe1b72f2fbab4b3eff81156fe7fda5a9ee84b797e210199`。不要只打包内嵌配置而缺少 Equinox launcher 或 Spring 扩展依赖。

```sh
make build-windows/amd64 VERSION=x.y.z
make package-windows/amd64 VERSION=x.y.z RUNTIME_ARCHIVE=/path/runtime.zip
```

`package` 默认构建全部六目标；只需单一目标时使用对应的 `package-<goos>/<goarch>`。发布归档时保留可执行文件与 `runtime.zip` 的同级关系，并附上 JDT-LS/Spring LS 的许可证。

首次激活 LSP 时（UI 已启动），程序验证 ZIP 路径、文件类型和大小，按 SHA-256 内容指纹解压到 `~/.gide/runtime/<fingerprint>/`。解压使用跨进程锁、暂存目录和完成标记；并发启动不会重复解压，升级资源会写入新目录而不覆盖旧版本。Windows 可用 `GIDE_RUNTIME_DIR` 指定缓存根目录。

显式环境变量优先于自动发现：

- `GIDE_JDTLS_HOME`：完整 JDT-LS 目录。
- `GIDE_SPRING_BOOT_JAR`：已安装依赖旁的 Spring JDT-LS 扩展主 bundle（`jdt-ls-extension.jar` 或改名后的 `spring-boot-language-server.jar`）。
- `GIDE_SPRING_BOOT_VSIX`：从中提取并安装完整 Spring JDT-LS 扩展 bundle 及依赖的 VSIX。
- `GIDE_RUNTIME_ARCHIVE`：替代可执行文件同级的 `runtime.zip`。
- `GIDE_RUNTIME_DIR`：替代 `~/.gide/runtime`。

## 已验证的运行时集成

Windows amd64 开发机使用 Temurin JDK 21.0.12.1 和上述 `assets/runtime.zip` 完成了真实 JDT-LS 激活与导航：运行时解压、Java 检测、Equinox stdio 启动、initialize、workspace 配置、导入等待、补全候选、定义跳转和 shutdown/exit 均通过。补全请求返回 2 个候选，定义请求准确解析到变量声明行。Spring 扩展 readiness 当前仍只能按超时推断，没有协议握手。

Windows amd64 已通过真实 ConPTY 原生终端自动冒烟：使用打包后的 `gide.exe`、Temurin JDK 21.0.12.1 和真实 `runtime.zip`，观察到主界面与 JDT-LS Ready，注入 F10、Ctrl+B、Ctrl+S、F3、Ctrl+Space、Ctrl+O、Esc 和 Ctrl+C 后进程以退出码 0 结束。2026-11-27 最终打包复测记录：ConPTY 首个输出 2121 ms，JDT-LS Ready 59.601 s，总耗时 64.492 s，结果写入 `dist/windows-amd64/TERMINAL_SMOKE_RESULT.json`；此前热缓存记录为 256 ms，说明该指标受缓存状态影响，不等同于严格首帧。该结果不是 tcell simulation screen；它仍是自动化按键注入，不替代人工键盘/鼠标验收，也不代表其他平台已通过。

`make package-windows/amd64 VERSION=0.1.0 BUILD_TIME=2026-11-27T00:00:00Z` 已生成完整发布目录；`gide.exe` 为 12,372,992 字节，SHA-256 为 `6290318b7f18c83d2e745523db8517d54faae2dea9f2627c56f92b298a7be433`，`-version` 输出正确，`SHA256SUMS` 中二进制、运行时和两份许可证全部校验通过。

Windows amd64 本机补充验证（2026-11-27）：

- Maven 3.9.16 真实项目编译成功并生成 `target/classes`；破坏源码后构建失败，编辑器诊断正确指向第 2 行。测试使用可写的隔离本地仓库，避免默认仓库权限问题。
- Gradle 9.6.1 真实 Java 项目执行 `build -x test` 成功并生成 `build/classes`；破坏源码后构建失败并产生第 2 行诊断。Gradle 测试项目使用 `java { sourceCompatibility = ... }`，兼容 Gradle 9 的配置方式。
- Spring Boot 3.5.0 Maven 项目连续两次启动，均观察到 `Started App`；每次停止后状态为 `STOPPED`，Maven/Java 进程树被回收，第二次启动正常。
- `TestRuntimeResolverKeepsPreviousFingerprintCache` 通过：runtime ZIP 升级后使用新指纹目录，旧缓存与完成标记均保留，两个 Spring Boot jar 内容不同。
- 两个真实 `gide.exe` 进程使用全新共享缓存同时冷启动，均达到 JDT-LS Ready、接受 ConPTY 按键注入并以退出码 0 结束；Ready 分别为 58.172 s 和 59.554 s，缓存中只有一个指纹目录和一个 `.complete`。并发冷启动曾稳定复现 30 秒 `initialize` 超时，已将初始化上限调整为 60 秒；主程序关闭预算调整为 Spring 5 秒加 JDT-LS 30 秒，避免外层 7 秒预算提前中断优雅关闭。JDT-LS 1.57.0 在并发冷启动日志中仍可能记录 m2e `didChangeConfiguration` NPE；默认导入已开启，Ready 与正常退出未受影响，作为上游非致命警告保留并继续观察。
- 无效 JDK 与损坏 runtime ZIP 的 ConPTY 负向冒烟均保持 UI 运行并显示可理解的 `JDT-LS startup failed` 原因，分别包含 Java 版本解析失败和 `zip: not a valid zip file`，未崩溃；结果保留在 `TERMINAL_BAD_JAVA.json` 与 `TERMINAL_BAD_RUNTIME.json`。
- Git 本地 bare/file remote 通过：状态、暂存、提交、日志、推送、拉取、ahead/behind、脏工作区切分支保护和远程分支跟踪均通过；SSH/HTTPS 凭证远程仍未验证。

可重复执行：

```sh
GIDE_TEST_JAVA=/path/to/java \
GIDE_TEST_RUNTIME_ARCHIVE=/path/to/runtime.zip \
GIDE_TEST_SPRING_VSIX=/path/to/VMware.vscode-spring-boot-1.58.0.vsix \
GOWORK=off \
go test -count=1 -timeout 180s -run 'Test(Official|RealJDTLS)' -v ./internal/lsp
```

真实构建与 Spring Boot 生命周期可分别执行：

```sh
GIDE_TEST_MAVEN=/path/to/mvn \
GIDE_TEST_MAVEN_REPO=/path/to/writable/repository \
GOWORK=off \
go test -count=1 -timeout 420s -run '^TestMavenCompileIntegration$' -v ./internal/build

GIDE_TEST_GRADLE=/path/to/gradle \
GOWORK=off \
go test -count=1 -timeout 420s -run '^TestGradleCompileIntegration$' -v ./internal/build

GIDE_TEST_SPRING_MAVEN=/path/to/mvn \
GIDE_TEST_MAVEN_REPO=/path/to/writable/repository \
GOWORK=off \
go test -count=1 -timeout 420s -run '^TestSpringBootMavenRunIntegration$' -v ./internal/spring
```

Spring Boot 首次运行可能需要下载依赖，应使用可写仓库并保留足够超时；不要将只读共享仓库作为验收环境。

## 自动化原生冒烟入口

在对应架构的原生 runner 上执行：

```sh
gmake smoke VERSION=x.y.z BUILD_TIME=YYYY-MM-DDTHH:MM:SSZ
```

没有 `gmake` 别名时可将 `gmake` 替换为 `make`。该入口只接受当前 `GOHOSTOS/GOHOSTARCH`，拒绝把交叉构建冒充原生冒烟；依次验证原生二进制构建、小于 50 MiB、`-version`、首帧门禁、文档同步、补全接受/取消路径所需的 modal 交互、同文件与跨文件定义跳转、多定义选择、脏文件保存保护、编辑/撤销/保存、查找替换、诊断、四种语法高亮和后台 worker 退出。结果写入 `dist/<goos>-<goarch>/SMOKE_RESULT.txt`。

该自动化入口使用 tcell simulation screen 和 fake language server，验证本架构 Go/CGO/UI 代码确实可执行；它不替代真实终端、真实 JDT-LS、Git 远程凭证和 Spring Boot 项目的手动冒烟。

Windows amd64 可额外执行真实 ConPTY 终端冒烟：

```sh
JAVA_HOME=/path/to/jdk-21 \
gmake smoke-terminal VERSION=x.y.z BUILD_TIME=YYYY-MM-DDTHH:MM:SSZ
```

`smoke-terminal` 使用 Windows ConPTY 启动真实 `gide.exe`，验证主界面输出、JDT-LS Ready、F10/Ctrl+B/Ctrl+S/F3/Ctrl+Space/Ctrl+O/Esc/Ctrl+C 输入和正常退出，结果写入 `dist/windows-amd64/TERMINAL_SMOKE_RESULT.json`。该入口目前只支持 Windows amd64，不替代其他平台原生终端或人工交互测试。

真实 JDT-LS 语义冒烟单独执行，避免快速 UI 冒烟依赖 Java：

```sh
GIDE_TEST_JAVA=/path/to/jdk-21/bin/java \
GIDE_TEST_RUNTIME_ARCHIVE=/path/to/runtime.zip \
gmake smoke-lsp
```

| 平台 | 自动化原生冒烟 | 真实 JDT-LS 语义补全/跳转 |
| --- | --- | --- |
| Windows amd64 | 已于 2026-11-27 通过 simulation smoke 与 ConPTY 真实终端 smoke；版本 `0.1.0`，二进制 12,372,992 字节 | 已于 2026-11-27 通过；Temurin JDK 21.0.12.1，2 个补全候选，定义跳转与优雅关闭通过 |
| Windows arm64 | 待原生 runner | 阻断：官方 1.57.0 缺少 Windows ARM64 Equinox fragment |
| Linux amd64 | 待原生 runner | 待测 |
| Linux arm64 | 待原生 runner | 待测 |
| Darwin amd64 | 待原生 runner | 待测 |
| Darwin arm64 | 待原生 runner | 待测 |

## 自动门禁

- [x] `make check` 通过。
- [x] `go test -race -p 1 -count=1 -timeout 360s ./...` 通过（并行 race 在高负载下出现过既有测试时序超时，串行复跑全部通过）。
- [x] Snippet 占位符、默认值、选项、嵌套、转义、首个 Tab 跳转点和 UTF-16 编辑范围有自动测试，并进入 Windows amd64 原生 smoke。
- [ ] 六目标均在原生 runner 构建成功，产物架构正确。
- [ ] `-version` 的版本号和构建时间与发布记录一致。
- [ ] 六个主二进制均小于 50 MiB，记录实际字节数。
- [ ] 发布归档生成 SHA-256 校验和，归档结构与许可证完整。
- [x] 运行时 ZIP 的路径穿越、符号链接、重复路径、超大条目测试通过。
- [x] Windows amd64 真实 JDT-LS 激活、补全、定义跳转和优雅关闭通过（`gmake smoke-lsp`）。
- [x] Windows amd64 ConPTY 原生终端启动、JDT-LS Ready、按键注入和正常退出通过（`gmake smoke-terminal`）。
- [x] Windows amd64 真实 Maven/Gradle 成功构建与错误诊断通过。
- [x] Windows amd64 真实 Spring Boot 启动、停止、子进程回收和再次启动通过。
- [x] runtime ZIP 升级指纹缓存与旧缓存保留通过自动测试。
- [x] Git 本地 bare/file remote 的状态、提交、推送、拉取、ahead/behind 和分支跟踪通过；SSH/HTTPS 凭证远程仍待测。

## 每平台冒烟测试

使用干净用户目录、离线网络和一个包含 Maven 与 Gradle 的 Spring Boot 示例项目。记录 OS/架构、JDK 版本、资源版本和耗时；不要以 `-version` 耗时代替 UI 冷启动。

- [ ] 双击/命令行启动后显示主界面，测得首帧时间小于 300 ms；首次资源解压和 LSP 初始化发生在后台，不阻塞 UI。`TestIDEFirstFrameUnder300ms` 已对 simulation screen 的构造到首帧增加自动门禁；Windows amd64 ConPTY 热缓存首个输出为 256 ms、最终打包冷缓存复测为 2121 ms，但该指标不等同于严格首帧，原生终端首帧仍需逐平台人工记录。
- [x] 状态栏最终显示 JDT-LS 就绪；无运行时资源或 JDK 时显示可理解错误，不崩溃。Windows amd64 已通过真实 Ready 路径，以及无效 JDK、损坏 runtime ZIP 的 ConPTY 负向冒烟。
- [x] 两个进程同时首次启动，只生成一份完整运行时，无锁文件导致的永久等待。Windows amd64 已用全新共享缓存完成双进程真实 ConPTY 冷启动，两个进程均 Ready、按键注入成功、退出码 0，且只有一个 `.complete`。
- [ ] 打开 Java/YAML/Properties/XML 文件，语法颜色正确；编辑、保存、重新打开内容一致。
- [x] 补全和定义跳转已接通 LSP；候选接受/取消、同文件/跨文件、多结果和脏文件保护有自动测试。fake language server 的 UI/协议路径通过。
- [x] 真实 JDT-LS + JDK 21+ 的语义补全和定义跳转已在 Windows amd64 通过；其他平台仍待原生 runner。Snippet 补全支持占位符、默认值、选项、嵌套、转义和首个 Tab 跳转点光标定位；尚未实现 Tab 在多个跳转点间循环。
- [ ] Git 分支/修改状态可见，暂存并提交成功；推送/拉取在配置 SSH 或已缓存 HTTPS 凭证的测试仓库验证。Windows amd64 的本地 file remote 已通过，凭证远程仍待测。
- [ ] 构建 Maven/Gradle 项目成功，错误诊断显示在编辑器/构建控制台。Windows amd64 已用真实 Maven 3.9.16 和 Gradle 9.6.1 验证成功/失败路径；其他平台待原生 runner。
- [ ] 配置主类并运行 Spring Boot，控制台有输出；停止后 Java 子进程回收，再次运行正常。Windows amd64 已用真实 Spring Boot 3.5.0 连续两次验证；其他平台待原生 runner。
- [ ] F10 切换主题、Ctrl+O 最近项目、Ctrl+S 保存、Ctrl+B 侧栏、F3/补全键路由正常。Windows amd64 ConPTY 已注入这些按键并正常退出，simulation 测试另有 F10/Ctrl+O/Ctrl+B 状态断言；其余平台待复测。
- [ ] Ctrl+C/SIGTERM 退出后 UI、LSP、构建和 Spring 子进程全部退出，无遗留进程。Windows amd64 ConPTY 已验证 Ctrl+C 退出时 UI 与 LSP 正常结束；构建/Spring 并发子进程场景仍待测。
- [x] 升级 `runtime.zip` 后使用新指纹目录，旧缓存可保留用于回滚（`TestRuntimeResolverKeepsPreviousFingerprintCache`）。

## 已知阻断项

补全和跳转定义已不再显示 `not available yet`：请求在后台 goroutine 中执行，按文档/导航版本丢弃过期结果，补全编辑范围按 UTF-16 转换，跨文件跳转前保护未保存内容。Windows amd64 的真实 JDT-LS 语义补全/跳转与 ConPTY 原生终端自动冒烟已通过；其他平台的原生终端交互和真实语言服务仍须按平台复测。Snippet 补全已支持常用占位符语法并定位到首个 Tab 跳转点，但尚不支持 Tab 循环编辑。

官方 JDT-LS 1.57.0 的 `config_win` 仅引用 x86_64 Equinox 原生 fragment，发行包没有 Windows ARM64 fragment。Windows ARM64 的 GoIDE 二进制可以构建，但语言服务冒烟测试必须使用经过验证的 x64 JDK 仿真方案或提供包含 ARM64 fragment 的定制运行时；未验证前不得声明该组合可用。

其余五平台原生 runner 冒烟测试、300 ms 首帧实测和各架构产物体积仍需在发布环境中逐项记录；Windows amd64 的 ConPTY 自动冒烟已通过，但仍需人工交互验收，当前开发机验证不能替代这些门禁。
