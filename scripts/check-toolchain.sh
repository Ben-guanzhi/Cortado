#!/usr/bin/env bash
# 工具链守卫（债务 D1）。
#
# 背景：go.mod 声明 `go 1.26.0` + `toolchain go1.27.4`，而 Makefile 曾把
# GOTOOLCHAIN 固定成 go1.22.12。结果是 CI（setup-go 读 go.mod）一直绿，本地
# `make check` 却对每个包报 "requires go >= 1.26.0"，且报错位置离真正的根因很远。
#
# 规则：go.mod 的 go/toolchain 指令是唯一真源。本脚本只做一件事——在跑测试前
# 用一条明确的错误指出"当前 go 版本低于 go.mod 要求"，并提示怎么修。
set -euo pipefail
cd "$(dirname "$0")/.."

required=$(awk '$1 == "go" && $2 ~ /^[0-9]/ { print $2; exit }' go.mod)
if [ -z "${required:-}" ]; then
	printf 'toolchain: 无法从 go.mod 读取 go 指令\n' >&2
	exit 2
fi

current=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
if [ -z "${current:-}" ]; then
	printf 'toolchain: 无法获取当前 go 版本（go env GOVERSION 为空）\n' >&2
	exit 2
fi

if ! awk -v cur="$current" -v req="$required" 'BEGIN {
	n = split(cur, c, "."); m = split(req, r, ".")
	for (i = 1; i <= 3; i++) {
		cv = (i <= n) ? c[i] + 0 : 0
		rv = (i <= m) ? r[i] + 0 : 0
		if (cv > rv) exit 0
		if (cv < rv) exit 1
	}
	exit 0
}'; then
	printf 'toolchain: 当前 %s 低于 go.mod 要求的 %s\n' "$current" "$required" >&2
	printf '           检查 GOTOOLCHAIN 环境变量（应留空或 auto），不要在命令里固定旧版本。\n' >&2
	exit 2
fi

printf 'toolchain: ok (go%s, go.mod requires %s)\n' "$current" "$required"
