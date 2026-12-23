# cappi 的 Make 构建入口
# 用法：make [build|test|install|snapshot|clean]
GO      ?= go
BIN     ?= cappi
PKG     := ./cmd/cappi

# 版本取 git describe --tags --always --dirty（去掉前缀 v）：在 tag 上为 x.y.z，偏离 tag 带提交数与短哈希，未提交带 -dirty；取不到回退 main.go 的 dev
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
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
