GO ?= go
VERSION ?= dev
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
DIST_DIR ?= dist
RUNTIME_ARCHIVE ?= assets/runtime.zip
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
BUILD_TARGETS := $(addprefix build-,$(PLATFORMS))
PACKAGE_TARGETS := $(addprefix package-,$(PLATFORMS))
SMOKE_TESTS := TestNativeSmokeCompletionAndDefinition|TestIDEFirstFrameUnder300ms|TestDocumentSync|TestSelection|TestComponentOpenEditUndoAndSave|TestComponentFindAndReplace|TestComponentTabCursorAndDiagnostics|TestHighlighterLanguages|TestEditorViewDrawsGutterDiagnosticsAndTokens|TestComponentCloseStopsHighlightWorker
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)
HOST_OS := $(shell $(GO) env GOHOSTOS)
HOST_ARCH := $(shell $(GO) env GOHOSTARCH)
export VERSION BUILD_TIME

# 工具链单一真源是 go.mod 的 go/toolchain 指令（D1）。不要在本文件或命令行里固定
# GOTOOLCHAIN：固定到低于 `go` 指令的版本，会让每个包报 "requires go >= ..."，
# 而 CI 因为直接用 setup-go + go.mod 一直是绿的，本地却悄悄坏掉。

.PHONY: all build release package check check-gui toolchain smoke smoke-terminal smoke-lsp bench clean

all: build

build:
	@set -eu; \
	for platform in $(PLATFORMS); do \
		target=$$(printf '%s' "$$platform" | tr '/' '-'); \
		$(MAKE) --no-print-directory build-$$platform DIST_DIR="$(DIST_DIR)"; \
	done

$(BUILD_TARGETS): build-%:
	@set -eu; \
	platform='$*'; \
	target=$$(printf '%s' "$$platform" | tr '/' '-'); \
	goos=$${platform%/*}; \
	goarch=$${platform#*/}; \
	case "$$platform" in \
		linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;; \
		*) printf 'unsupported platform: %s\n' "$$platform" >&2; exit 2 ;; \
	esac; \
	cc='$(CC_$(subst /,_,$*))'; \
	if { [ "$$goos" != "$(HOST_OS)" ] || [ "$$goarch" != "$(HOST_ARCH)" ]; } && [ -z "$$cc" ]; then \
		printf 'cross-build %s requires a target C compiler; set CC_%s\n' "$$platform" '$(subst /,_,$*)' >&2; \
		exit 2; \
	fi; \
	output="$(DIST_DIR)/$$target/gide"; \
	if [ "$$goos" = windows ]; then output="$$output.exe"; fi; \
	mkdir -p "$(DIST_DIR)/$$target"; \
	printf 'building %s\n' "$$platform"; \
	CGO_ENABLED=1 GOWORK=off GOOS="$$goos" GOARCH="$$goarch" CC="$$cc" \
		$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o "$$output" ./cmd/gide; \
	size=$$(wc -c < "$$output"); \
	if [ "$$size" -ge 52428800 ]; then \
		printf 'binary %s is %s bytes; maximum is 52428800 bytes\n' "$$output" "$$size" >&2; \
		exit 2; \
	fi; \
	printf '%s\n' "$$VERSION" > "$(DIST_DIR)/$$target/VERSION"; \
	printf '%s\n' "$$BUILD_TIME" > "$(DIST_DIR)/$$target/BUILD_TIME";

release: package

package: $(PACKAGE_TARGETS)

$(PACKAGE_TARGETS): package-%: build-%
	@set -eu; \
	if [ ! -f "$(RUNTIME_ARCHIVE)" ]; then \
		printf 'runtime archive not found: %s; set RUNTIME_ARCHIVE to a runtime.zip containing jdtls/ and the Spring Boot JDT-LS extension bundles\n' "$(RUNTIME_ARCHIVE)" >&2; \
		exit 2; \
	fi; \
	platform='$*'; \
	target=$$(printf '%s' "$$platform" | tr '/' '-'); \
	cp "$(RUNTIME_ARCHIVE)" "$(DIST_DIR)/$$target/runtime.zip"; \
	cp internal/lsp/resources/jdtls/LICENSE "$(DIST_DIR)/$$target/JDT-LS-LICENSE"; \
	cp internal/lsp/resources/spring-boot/LICENSE "$(DIST_DIR)/$$target/SPRING-BOOT-LS-LICENSE.txt"; \
	( cd "$(DIST_DIR)/$$target" && \
		binary=gide; case "$$platform" in windows/*) binary=gide.exe ;; esac; \
		if command -v sha256sum >/dev/null 2>&1; then \
			sha256sum "$$binary" runtime.zip JDT-LS-LICENSE SPRING-BOOT-LS-LICENSE.txt; \
		else \
			shasum -a 256 "$$binary" runtime.zip JDT-LS-LICENSE SPRING-BOOT-LS-LICENSE.txt; \
		fi ) > "$(DIST_DIR)/$$target/SHA256SUMS"

smoke: build-$(HOST_OS)/$(HOST_ARCH)
	@set -eu; \
	case "$(HOST_OS)/$(HOST_ARCH)" in \
		linux/amd64|linux/arm64|darwin/amd64|darwin/arm64|windows/amd64|windows/arm64) ;; \
		*) printf 'unsupported native platform: %s/%s\n' "$(HOST_OS)" "$(HOST_ARCH)" >&2; exit 2 ;; \
	esac; \
	target=$$(printf '%s/%s' "$(HOST_OS)" "$(HOST_ARCH)" | tr '/' '-'); \
	binary="$(DIST_DIR)/$$target/gide"; \
	if [ "$(HOST_OS)" = windows ]; then binary="$$binary.exe"; fi; \
	printf 'native smoke: %s/%s\n' "$(HOST_OS)" "$(HOST_ARCH)"; \
	"$$binary" -version; \
	GOWORK=off $(GO) test -count=1 -timeout 180s -run '$(SMOKE_TESTS)' -v ./internal/ui ./internal/ui/editor ./internal/ui/modal; \
	size=$$(wc -c < "$$binary"); \
	printf 'platform=%s/%s\nversion=%s\nbinary_bytes=%s\ntests=%s\n' \
		"$(HOST_OS)" "$(HOST_ARCH)" "$$("$$binary" -version)" "$$size" '$(SMOKE_TESTS)' \
		> "$(DIST_DIR)/$$target/SMOKE_RESULT.txt"; \
	printf 'native smoke passed: %s/%s (%s bytes)\n' "$(HOST_OS)" "$(HOST_ARCH)" "$$size"

smoke-terminal: build-$(HOST_OS)/$(HOST_ARCH)
	@set -eu; \
	case "$(HOST_OS)/$(HOST_ARCH)" in \
		windows/amd64) ;; \
		*) printf 'ConPTY terminal smoke currently supports windows/amd64 only\n' >&2; exit 2 ;; \
	esac; \
	target=$$(printf '%s/%s' "$(HOST_OS)" "$(HOST_ARCH)" | tr '/' '-'); \
	powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/smoke-terminal.ps1 \
		-Executable "$(DIST_DIR)/$$target/gide.exe" \
		-RuntimeArchive "$(RUNTIME_ARCHIVE)" \
		-JavaHome "$${JAVA_HOME:-}" \
		-ResultPath "$(DIST_DIR)/$$target/TERMINAL_SMOKE_RESULT.json"

smoke-lsp:
	@set -eu; \
	if [ -z "$(GIDE_TEST_JAVA)" ] || [ -z "$(GIDE_TEST_RUNTIME_ARCHIVE)" ]; then \
		printf 'set GIDE_TEST_JAVA (JDK 21+) and GIDE_TEST_RUNTIME_ARCHIVE to run the real JDT-LS smoke test\n' >&2; \
		exit 2; \
	fi; \
	GOWORK=off $(GO) test -count=1 -timeout 210s -run '^TestRealJDTLSActivationAndNavigation$$' -v ./internal/lsp

check: toolchain
	./scripts/lint-boundary.sh
	GOWORK=off $(GO) test -count=1 -timeout 300s ./...
	GOWORK=off $(GO) vet ./...
	GOWORK=off $(GO) build ./...

# check-gui is deliberately NOT a dependency of check: the GUI needs CGO and GL
# headers, and make check must stay runnable on a machine without them (that is
# why gui/ is a nested module at all). Run it where the toolchain exists.
check-gui: toolchain
	./scripts/lint-boundary.sh
	cd gui && GOWORK=off $(GO) vet ./... && GOWORK=off $(GO) test -count=1 -timeout 300s ./... && GOWORK=off $(GO) build -o ../$(DIST_DIR)/gide-gui .

toolchain:
	@./scripts/check-toolchain.sh

bench:
	@./scripts/perf/bench.sh

clean:
	rm -rf "$(DIST_DIR)"
