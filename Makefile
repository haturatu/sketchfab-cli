APP := sf
MODULE := github.com/haturatu/sketchfab-cli
GO ?= go
GOFMT ?= gofmt
INSTALL ?= install

PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
DATADIR ?= $(PREFIX)/share
MANDIR ?= $(DATADIR)/man
BASHCOMPDIR ?= $(DATADIR)/bash-completion/completions
ZSHCOMPDIR ?= $(DATADIR)/zsh/site-functions
FISHCOMPDIR ?= $(DATADIR)/fish/vendor_completions.d
DESTDIR ?=

BUILD_DIR := build
BIN := $(BUILD_DIR)/$(APP)
DIST_DIR := dist
PLATFORMS ?= linux/amd64 linux/arm64 freebsd/amd64 freebsd/arm64 \
	darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION)
GOBUILD = CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

.PHONY: all build test race vet fmt fmt-check lint check completions docs \
	install uninstall dist clean

all: build

build:
	@mkdir -p "$(BUILD_DIR)"
	$(GOBUILD) -o "$(BIN)" ./cmd/sf

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	$(GOFMT) -w cmd internal

fmt-check:
	@files="$$($(GOFMT) -l cmd internal)"; \
	if [ -n "$$files" ]; then echo "gofmt needed:" >&2; echo "$$files" >&2; exit 1; fi

lint: fmt-check vet

check: lint test

completions: build
	@mkdir -p "$(BUILD_DIR)/completions"
	"$(BIN)" completion bash > "$(BUILD_DIR)/completions/$(APP)"
	"$(BIN)" completion zsh > "$(BUILD_DIR)/completions/_$(APP)"
	"$(BIN)" completion fish > "$(BUILD_DIR)/completions/$(APP).fish"

docs:
	@rm -rf "$(BUILD_DIR)/man"
	$(GO) run -ldflags "$(LDFLAGS)" ./cmd/genman "$(BUILD_DIR)/man"

install: build completions docs
	$(INSTALL) -d "$(DESTDIR)$(BINDIR)" "$(DESTDIR)$(MANDIR)/man1" \
		"$(DESTDIR)$(BASHCOMPDIR)" "$(DESTDIR)$(ZSHCOMPDIR)" "$(DESTDIR)$(FISHCOMPDIR)"
	$(INSTALL) -m 755 "$(BIN)" "$(DESTDIR)$(BINDIR)/$(APP)"
	$(INSTALL) -m 644 "$(BUILD_DIR)"/man/*.1 "$(DESTDIR)$(MANDIR)/man1/"
	$(INSTALL) -m 644 "$(BUILD_DIR)/completions/$(APP)" "$(DESTDIR)$(BASHCOMPDIR)/$(APP)"
	$(INSTALL) -m 644 "$(BUILD_DIR)/completions/_$(APP)" "$(DESTDIR)$(ZSHCOMPDIR)/_$(APP)"
	$(INSTALL) -m 644 "$(BUILD_DIR)/completions/$(APP).fish" "$(DESTDIR)$(FISHCOMPDIR)/$(APP).fish"
	@echo "Installed $(DESTDIR)$(BINDIR)/$(APP)"

# The man pages are generated first so that only our own files are removed.
uninstall: docs
	rm -f "$(DESTDIR)$(BINDIR)/$(APP)"
	@for page in "$(BUILD_DIR)"/man/*.1; do \
		rm -f "$(DESTDIR)$(MANDIR)/man1/$${page##*/}"; \
	done
	rm -f "$(DESTDIR)$(BASHCOMPDIR)/$(APP)" "$(DESTDIR)$(ZSHCOMPDIR)/_$(APP)" \
		"$(DESTDIR)$(FISHCOMPDIR)/$(APP).fish"

dist:
	@rm -rf "$(DIST_DIR)"; mkdir -p "$(DIST_DIR)"
	@set -e; for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; ext=; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		name="$(APP)_$(VERSION)_$${os}_$${arch}"; \
		echo "$$name"; \
		mkdir -p "$(DIST_DIR)/$$name"; \
		GOOS=$$os GOARCH=$$arch $(GOBUILD) -o "$(DIST_DIR)/$$name/$(APP)$$ext" ./cmd/sf; \
		cp LICENSE README.md "$(DIST_DIR)/$$name/"; \
		tar -C "$(DIST_DIR)" -czf "$(DIST_DIR)/$$name.tar.gz" "$$name"; \
		rm -r "$(DIST_DIR)/$$name"; \
	done
	cd "$(DIST_DIR)" && sha256sum *.tar.gz > SHA256SUMS

clean:
	rm -rf "$(BUILD_DIR)" "$(DIST_DIR)"
