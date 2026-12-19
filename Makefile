# cappi 的 Make 构建入口
# 用法：make [build|test|install|snapshot|clean]
GO      ?= go
BIN     ?= cappi
PKG     := ./cmd/cappi

# 优先取最近的 git tag（去掉前缀 v）；没有 tag 时留空，退回 main.go 里的默认版本号
VERSION ?= $(shell git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//')
LDFLAGS := -s -w $(if $(VERSION),-X main.version=$(VERSION))

.PHONY: all build test install snapshot clean

all: build

build:
	CGO_ENABLED=0 $(GO) build -ldflags '$(LDFLAGS)' -o $(BIN) $(PKG)

test:
	$(GO) test ./...

install:
	CGO_ENABLED=0 $(GO) install -ldflags '$(LDFLAGS)' $(PKG)

snapshot:
	goreleaser release --snapshot --clean

clean:
	rm -rf $(BIN) dist build
