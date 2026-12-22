# ADR-0010 · 签名自更新（gide update）

- 状态：accepted
- 日期：2026-12-08
- 决策者：AI 起草、人类批准（P4-1 范围确认）

## 背景

参照仓库（Lithe）都有自己的更新机制。桌面 TUI 应用的更新通道如果裸奔
（HTTP 下载直接替换自身），中间人可以在下载与替换之间塞进任意二进制——
这是本机安装包之外最危险的攻击面。Cortado 是单二进制分发，更新必须：
不依赖包管理器、可回滚、可验证。

同时注意 ADR-0002 的边界：`gide update` 是**进程内的维护子命令**，不是
插件运行时（P4-2 暂缓），也不改变「TUI 单二进制」定位。

## 决策

1. 新增 `internal/update` 与 `gide update [--check] [--target PATH]`：
   `gide update` 检查签名清单 → 下载 → 校验哈希 → **原子替换**自身。
2. 信任模型：发布清单 `manifest.json`（version/url/sha256/notes）+
   独立 `manifest.sig`（Ed25519 分离签名）。私钥由维护者持有；
   公钥内嵌构建期（空则 fail closed，报「self-update is unconfigured」）。
   运行期可用 `GIDE_UPDATE_PUBKEY`（hex）/`GIDE_UPDATE_URL` 覆盖，
   供 CI 与迁移期使用。
3. 替换语义：下载到同目录临时文件 → 校验 SHA-256 与清单一致 → 换名。
   Windows 下先 `exe → exe.old` 再落新名（运行中的 PE 可改名）；
   Unix 上 `rename(2)` 直接原子替换。任何一步失败回滚，临时文件清理。
4. 版本比较：纯数字点分三段（`v` 前缀容忍），`--check` 只报告。
5. 更新后打印重启提示（不 exec 自身——Windows 下运行时替换无法原地重启，
   由用户手动重启；保持行为一致）。

## 被否方案

- **不校验直接替换**（curl | sh 式）：攻击面过大，否。
- **GPG/Minisign 签名**：生态重（密钥管理、Web of Trust），Ed25519 一把
  密钥 + 分离签名已满足单机信任模型，且零外部依赖（crypto/ed25519 标准库）。
- **自动更新（UI 提示后自动替换）**：替换运行中的二进制会引入「更新后
  状态不确定」问题（配置迁移、插件）；P4 阶段只做显式 `gide update`。
- **复用 GitHub Releases asset manifest**：仓库未推送、格式随平台变；
  自持清单契约更稳，发布流程由 ADR-0010 附录固定。

## 附录 · 发布渠道（维护者操作）

1. 维护者持有私钥（`ed25519` 私钥 hex），**不入仓库**。
2. CI 发布时：
   - 下载构建产物；
   - `gide-release manifest --binary gide-<v>-<os>-<arch> --version <v> --url <asset-url>` 生成 manifest.json；
   - `GIDE_RELEASE_PRIVKEY=<hex> gide-release sign --manifest manifest.json` 生成 manifest.sig；
   - 上传 `gide-<version>-<os>-<arch>[.exe]`、manifest.json、manifest.sig
     到发布资产。
3. 构建期把公钥 hex 编入二进制：
   `-ldflags "-X gide/internal/update.DefaultPublicKeyHex=<hex>"`；
   或用户级 `GIDE_UPDATE_PUBKEY`。
4. `DefaultReleaseBaseURL` 在仓库推送后改为真实 releases 目录。

## 后果

正面：真原子替换 + 密码学验证；零新依赖；`--check` 支持 CI。
负面：维护者要管私钥（丢失 = 失去签名能力，只能换密钥重启版本线）；
清单契约需要发布脚本遵守；首次发布前必须配置公钥，否则 `gide update`
明确报错而非静默跳过。

## 回滚

删除 `internal/update` 与 `gide update` 子命令；无用户数据形态，删除即回滚。

执行记录：

- 2026-12-08：`internal/update`（Check/Apply/SignManifest/版本比较）+ `cmd/gide/update.go`；9 个测试覆盖签名通过、篡改拒绝、错钥拒绝、未配置
  fail-closed、哈希不匹配、原子替换、目录自愈、取消 ctx。无外部依赖。
- 2026-12-08（发布基础设施适配）：维护者侧 `cmd/gide-release`（keygen/manifest/sign，
  私钥只经 `GIDE_RELEASE_PRIVKEY`/参数进入、绝不入库、不编入发布二进制）；
  RELEASE_CHECKLIST 新增「应用内自更新通道」发布章节（设密→生成→签名→上传→验收，
  含密钥轮换限制说明）；`gide update` 补交互确认提示。工具全链路经集成测试
  （manifest→sign→Check 接受、错钥拒绝）。
- 2026-12-08（安全审查加固，依据独立代码审查）：①公钥长度校验前移——
  短公钥曾导致 `ed25519.Verify` panic，现 fail-closed 报错（CLI 层提示
  `GIDE_UPDATE_PUBKEY` 须 32 字节）；②`Apply` 重验签名——`Release` 携带
  Check 验证过的原始清单字节与签名，手工构造的 Release 无法跳过验签
  （此前只有哈希完整性）；③相对 URL 按通道 base 解析；④下载后 fsync
  再 rename（断电不留撕裂二进制）；⑤非 Windows 平台 chmod 0755 保持
  可执行位（此前 0600 临时文件替换后二进制不可执行）；⑥回滚失败时错误
  信息告知活二进制在 `.old`。新测试覆盖：错钥长度、未签名 Release、
  ctx 取消（目标不动、无临时残留）、可执行位。