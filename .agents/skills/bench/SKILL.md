---
name: bench
description: 性能基准与预算报告（Cortado perf budgets）
---

# 性能基准

## 用途

`docs/perf-budgets.json` 是预算登记表；`scripts/perf/bench.sh` 测量并对比。
预算**只报告不阻塞**：CI 与本地都 exit 0（脚本自身失败除外）。

## 跑法

```sh
./scripts/perf/bench.sh            # 全部可测量项
./scripts/perf/bench.sh --large    # 额外生成 1GB 文件测大项目冷启
```

## 指标与测量方式

| 指标 | 测量方式 | 预算参考 |
| --- | --- | --- |
| 冷启动（进程到 `-version` 退出，10 次取中位数） | 子进程计时 | < 100 ms |
| 首帧（工作台式新 IDE 实例到首屏） | `TestIDEFirstFrameUnder300ms`（冒烟集） | < 300 ms |
| 稳态内存（pty 中运行 5s 后 RSS） | `script` + `/usr/bin/time -v` | < 200 MB |
| 大文件项目冷启（1GB 文件在项目内） | pty 计时 + RSS | 冷启 < 1.5 s |
| 二进制体积 | `make build` 后 stat | < 50 MiB（硬门禁在 Makefile） |

## 报告纪律

- 同一台机器、同一构建（`-trimpath -ldflags=-s -w`）下取改动前后对比；
- 预算项落 `docs/perf-budgets.json`，改数值必须附 ADR 说明理由
  （**不得仅为了让 PR 变绿而改**）；
- 新引入的超预算：PR 说明里逐项解释，禁止删除场景或缩小文档规模。