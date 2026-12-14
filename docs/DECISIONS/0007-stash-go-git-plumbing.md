# ADR-0007：stash 纯 go-git plumbing 实现

- 状态：已采纳（2026-12-08）
- 相关：P2-2a（演进计划）、`internal/git/stash.go`

## 背景

P2-2a 需要 stash（保存工作区、恢复、链管理）。调研结论：

1. **go-git 任何版本都没有 stash 库 API**（v5.13.2 / v5.14.0 / v5.19.4 均确认）；
2. v5.19.4 将 `object` 包挪到 `plumbing/object`，但本仓未直接依赖旧路径，升级无碍
   （顺带带入 x/text v0.44.0、x/tools v0.52.0）；
3. go-git 的 `Worktree.Checkout` 在目标树中没有的文件会**删除工作区文件**——包括
   untracked（与真实 `git stash` 语义冲突：stash 后 untracked 应保留）。

## 决策

- stash 实现走**纯 plumbing**：手工编码 tree/commit 对象（body-only 文本，写入
  `Storer.SetEncodedObject`），不经过 go-git 的高层 Worktree 操作；
- stash 提交带内部 trailer `[gide-stash]`，`stashChain` 沿首父遍历时据此把 stash
  条目与 HEAD 历史区分开（自定义 message 也不会破坏链检测）；
- 工作区恢复统一走 `applyTreeToWorktree`：读树对象 → 写 blob → 删除 base 树中
  缺失的已跟踪文件 → `SetIndex` 重建 index。untracked 文件（不在 base 树里）
  永不被删除；stash 恢复 = base=HEAD 树、目标=stash 树；
- 删除中间条目时**重写链提交**（存储层没有 reflog 接口，无法像 git 那样
  从 reflog 摘条目）：保留条目按原 tree/message/author 重编码，首父重新连接。

## 后果

- 好处：零 CLI 依赖、单二进制纯净、stash 语义（untracked 保留、链结构）与 git
  一致；对象格式简单（tree 条目 `"mode name\0hash"`、commit body-only）；
- 代价：绕过了 go-git 高层 API，tree/commit 编码是手写的，未来 go-git 若提供
  原生 stash API 应迁移；编码细节集中在两个函数（`buildStashTree` /
  `encodeCommit`），迁移面可控；
- 约束：stash 与 worktree（P2-2b，用户拍板纯 plumbing）的相关路径必须保持
  在仓储层（`internal/git`）内，UI 只调 Service 接口。