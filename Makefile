GO                ?= go
GZIP              ?= gzip
LINTER            ?= golangci-lint
ALIGNER           ?= betteralign
RUMDL             ?= rumdl
VULNCHECK         ?= govulncheck
VULNCHECK_SOFT    ?= 0
BENCHSTAT         ?= benchstat
BENCH_COUNT       ?= 6
BENCH_REF         ?= bench_baseline.txt

BINARY            ?= dzmap
CMD_PKG           ?= ./cmd/dzmap
CLI_DOCS          ?= CLI.md
OUTPUT_DIR        ?= build
CGO_ENABLED       ?= 0
GOFLAGS           ?= -buildvcs=auto -trimpath
LDFLAGS           ?= -s -w
GOWORK            ?= off

STATIC_DIR        := internal/assets
LEAFLET_VERSION   := 1.9.4
LEAFLET_URL       := https://cdn.jsdelivr.net/npm/leaflet@$(LEAFLET_VERSION)

export GOWORK CGO_ENABLED

MODULE_PATH      ?= $(shell GOWORK=off $(GO) list -m -f '{{.Path}}')
RELEASE_MATRIX   ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64
NATIVE_GOOS      := $(shell GOWORK=$(GOWORK) $(GO) env GOOS)
NATIVE_GOARCH    := $(shell GOWORK=$(GOWORK) $(GO) env GOARCH)
NATIVE_EXTENSION := $(if $(filter $(NATIVE_GOOS),windows),.exe,)
VERSION          := $(shell git describe --tags --dirty 2>/dev/null || echo v0.0.0)
COMMIT           := $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
DATE             := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
URL              ?= https://$(MODULE_PATH)
VARS_PATH        ?= $(MODULE_PATH)/internal/version
LDFLAGS_X        := \
	-X '$(VARS_PATH).Version=$(VERSION)' \
	-X '$(VARS_PATH).Commit=$(COMMIT)' \
	-X '$(VARS_PATH).BuildTime=$(DATE)' \
	-X '$(VARS_PATH).URL=$(URL)'
BUILD_FLAGS      := $(GOFLAGS) -tags precompressed -ldflags="$(LDFLAGS) $(LDFLAGS_X)"

RACE ?= 0
ifeq ($(RACE),1)
	CGO_ENABLED := 1
	BUILD_FLAGS += -race
endif

.NOTPARALLEL:
.DELETE_ON_ERROR:

.PHONY: clean clean-assets build release assets

clean:
	rm -rf $(OUTPUT_DIR)

clean-assets:
	git clean -fX -- "$(STATIC_DIR)/"

build: clean assets
	@mkdir -p $(OUTPUT_DIR)
	@echo ">> building native: $(BINARY)$(NATIVE_EXTENSION)"
	GOOS=$(NATIVE_GOOS) GOARCH=$(NATIVE_GOARCH) \
	GOWORK=$(GOWORK) CGO_ENABLED=$(CGO_ENABLED) \
	$(GO) build $(BUILD_FLAGS) -o $(OUTPUT_DIR)/$(BINARY)$(NATIVE_EXTENSION) $(CMD_PKG)

release: clean assets
	@mkdir -p $(OUTPUT_DIR)
	@set -e; for target in $(RELEASE_MATRIX); do \
		goos=$${target%%/*}; \
		goarch=$${target##*/}; \
		ext=$$( [ $$goos = "windows" ] && echo ".exe" || echo "" ); \
		out="$(OUTPUT_DIR)/$(BINARY)-$${goos}-$${goarch}$$ext"; \
		echo ">> building $$out"; \
		GOOS=$$goos GOARCH=$$goarch \
		GOWORK=$(GOWORK) CGO_ENABLED=$(CGO_ENABLED) \
		$(GO) build $(BUILD_FLAGS) -o "$$out" $(CMD_PKG); \
	done

$(STATIC_DIR)/static/leaflet.css:
	curl -fsSL "$(LEAFLET_URL)/dist/leaflet.css" -o "$@"

$(STATIC_DIR)/static/leaflet.js:
	curl -fsSL "$(LEAFLET_URL)/dist/leaflet.js" -o "$@"
	@printf '\n/*\n' >> "$@"
	@curl -fsSL "$(LEAFLET_URL)/LICENSE" >> "$@"
	@printf '\n*/\n' >> "$@"

assets: $(STATIC_DIR)/static/leaflet.css $(STATIC_DIR)/static/leaflet.js
	@set -eu; cd "$(STATIC_DIR)"; \
		for file in index.html manage.html favicon.ico static/*.css static/*.js; do \
			$(GZIP) -9 -n -c "$$file" > "$$file.gz"; \
		done

.PHONY: check-fast check ci ci-debian

check-fast: docs-cli markdown-lint verify tidy vet align-fix lint-fix test
check: check-fast test-386 test-race test-precompressed vulncheck
ci: download tools-ci verify tidy-check docs-check vulncheck vet align lint test-all

ci-debian:
	MSYS_NO_PATHCONV=1 docker run --rm -v "$(CURDIR):/ci" -w /ci docker.io/golang:1-trixie \
		sh -c 'make ci'

.PHONY: test-all test test-386 test-race test-precompressed test-compat

test-all: test test-386 test-race test-precompressed

test:
	$(GO) test ./...

test-386:
	CGO_ENABLED=0 GOARCH=386 $(GO) test -count=1 ./...

test-race:
	CGO_ENABLED=1 $(GO) test -race ./...

test-precompressed: assets
	$(GO) test $(BUILD_FLAGS) ./internal/server

test-compat: assets
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(BUILD_FLAGS) ./...
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build $(BUILD_FLAGS) ./...
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build $(BUILD_FLAGS) ./...
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 $(GO) build $(BUILD_FLAGS) ./...

.PHONY: bench bench-fast bench-reset

bench:
	@tmp=$$(mktemp); \
	$(GO) test ./... -run=^$$ -bench 'Benchmark' -benchmem -count=$(BENCH_COUNT) | tee "$$tmp"; \
	if [ -f "$(BENCH_REF)" ]; then \
		$(BENCHSTAT) "$(BENCH_REF)" "$$tmp"; \
	else \
		cp "$$tmp" "$(BENCH_REF)" && echo "Baseline saved to $(BENCH_REF)"; \
	fi; \
	rm -f "$$tmp"

bench-fast:
	$(GO) test ./... -run=^$$ -bench 'Benchmark' -benchmem

bench-reset:
	rm -f "$(BENCH_REF)"

.PHONY: download verify vet tidy tidy-check fmt fmt-check vulncheck lint lint-fix lint-names align align-fix

download:
	$(GO) mod download

verify:
	$(GO) mod verify

vet:
	$(GO) vet ./...

tidy:
	$(GO) mod tidy

tidy-check:
	$(GO) mod tidy -diff

fmt:
	$(LINTER) fmt ./...

fmt-check:
	$(LINTER) fmt --diff ./...

vulncheck:
	$(VULNCHECK) ./... $(if $(filter 1,$(VULNCHECK_SOFT)),|| test $$? -eq 3)

lint: lint-names
	$(LINTER) run ./...

lint-fix: fmt lint-names
	$(LINTER) run --fix --disable=goheader ./...
	@git grep --untracked --exclude-standard -nE '^//.*(\^20\[|\^\()' -- '*.go'; test $$? -eq 1
	$(LINTER) run --enable-only=goheader ./...

lint-names:
	@if out=$$(git grep -nP '^(?!.*//\s*nolint:fname\b)\s*func\s+\w{65,}\(' -- '*.go'); then \
		printf '%s\n' 'Function names exceed 64 characters. Shorten them:' "$$out"; \
		exit 1; \
	else test $$? -eq 1; fi

align:
	$(ALIGNER) ./...

align-fix:
	$(ALIGNER) -apply ./... || { test $$? -eq 3 && $(ALIGNER) ./...; }

.PHONY: tools tools-ci tool-golangci-lint tool-govulncheck tool-betteralign tool-benchstat

tools: tools-ci tool-benchstat
tools-ci: tool-golangci-lint tool-govulncheck tool-betteralign

tool-golangci-lint:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

tool-betteralign:
	$(GO) install github.com/dkorunic/betteralign/cmd/betteralign@latest

tool-govulncheck:
	$(GO) install golang.org/x/vuln/cmd/govulncheck@latest

tool-benchstat:
	$(GO) install golang.org/x/perf/cmd/benchstat@latest

.PHONY: markdown-lint markdown-fix

define run-rumdl
	@if command -v $(RUMDL) >/dev/null 2>&1; then \
		$(RUMDL) $(1); \
	else \
		echo "WARN: $(RUMDL) not found; skipping markdown lint."; \
		echo 'WARN: Install it https://github.com/rvben/rumdl'; \
	fi
endef

markdown-lint:
	$(call run-rumdl,check --exclude '**/testdata/**')

markdown-fix:
	$(call run-rumdl,check --fix --exclude '**/testdata/**')

.PHONY: docs-check docs-cli

docs-check: docs-cli
	@git diff --stat --exit-code -- $(CLI_DOCS) || ( \
	 echo "$(CLI_DOCS) are out of date; run 'make docs-cli' and commit changes"; \
	 exit 1; \
	)

docs-cli:
	GOWORK=$(GOWORK) $(GO) run $(GOFLAGS) -ldflags="$(LDFLAGS)" $(CMD_PKG) \
		docs md --program-name "$(BINARY)" --style posix --shell=bash --template=table \
		--toc --toc-nested --dash-lists --trim-descriptions $(CLI_DOCS)

.PHONY: release-notes

release-notes:
	@awk '\
	/^<!--/,/^-->/ { next } \
	/^## \[[0-9]+\.[0-9]+\.[0-9]+\]/ { if (found) exit; found=1; next } \
	found { \
		if (/^## \[/) { exit } \
		if (/^$$/) { flush(); print; next } \
		if (/^\* / || /^- /) { flush(); buf=$$0; next } \
		if (/^###/ || /^\[/) { flush(); print; next } \
		sub(/^[ \t]+/, ""); sub(/[ \t]+$$/, ""); \
		if (buf != "") { buf = buf " " $$0 } else { buf = $$0 } \
		next \
	} \
	function flush() { if (buf != "") { print buf; buf = "" } } \
	END { flush() } \
	' CHANGELOG.md
