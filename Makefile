VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
BINDIR ?= /opt/homebrew/bin

LDFLAGS := -s -w \
	-X clashctl/internal/version.Version=$(VERSION) \
	-X clashctl/internal/version.Commit=$(COMMIT) \
	-X clashctl/internal/version.BuildDate=$(BUILD_DATE)

.PHONY: build install test version clean

build:
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/clashctl ./cmd/clashctl

install: build
	@mkdir -p "$(BINDIR)"
	@tmp="$$(mktemp "$(BINDIR)/.clashctl.tmp.XXXXXX")" && \
		cp bin/clashctl "$$tmp" && \
		chmod 0755 "$$tmp" && \
		mv -f "$$tmp" "$(BINDIR)/clashctl"
	@echo "installed $(BINDIR)/clashctl ($(VERSION))"

test:
	go test ./...

version:
	@echo "VERSION=$(VERSION)"
	@echo "COMMIT=$(COMMIT)"
	@echo "BUILD_DATE=$(BUILD_DATE)"

clean:
	rm -rf bin/
