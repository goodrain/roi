# ROI Build Configuration
VERSION ?= v2.2.1
# Default Rainbond version: single source is pkg/version/version.go (RainbondVersion).
RBD_VERSION ?= $(shell sed -n 's/^[[:space:]]*RainbondVersion = "\(.*\)"$$/\1/p' pkg/version/version.go | head -n 1)
GIT_COMMIT := $(shell git rev-parse HEAD 2>/dev/null || echo "unknown")
BUILD_TIME := $(shell TZ=Asia/Shanghai date +%Y-%m-%dT%H:%M:%S)
ARCH ?= $(shell go env GOARCH)
GO ?= go
PREPARE_PACKAGES := ./internal/check/preflight/... ./pkg/config/v1alpha1/... ./pkg/install/...

# Go build flags
LDFLAGS := -s -w \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.Version=$(VERSION) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.RainbondVersion=$(RBD_VERSION) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.GitCommit=$(GIT_COMMIT) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.BuildTime=$(BUILD_TIME)

.PHONY: check check-prepare test test-release test-prepare vet vet-prepare verify-build build-amd64 build-arm64 build-all-push dev clean help

check: test-release test vet verify-build

check-prepare: test-prepare vet-prepare

test:
	@echo "Running Go tests..."
	$(GO) test ./...

test-release:
	@echo "Running release upload tests..."
	PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p '*_test.py'

test-prepare:
	@echo "Running prepare-focused Go tests..."
	$(GO) test $(PREPARE_PACKAGES)

vet:
	@echo "Running go vet..."
	$(GO) vet ./...

vet-prepare:
	@echo "Running prepare-focused go vet..."
	$(GO) vet $(PREPARE_PACKAGES)

verify-build:
	@echo "Running Go build verification..."
	$(GO) build ./...

# Build for both architectures
build-amd64:
	@echo "Building for Linux amd64..."
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o roi-amd64 .

build-arm64:
	@echo "Building for Linux arm64..."
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o roi-arm64 .

# Build for both architectures and push to TOS
build-all-push:
	@echo "Building for Linux amd64..."
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o roi-amd64 .
	@echo "Building for Linux arm64..."
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o roi-arm64 .
	@echo "Push the built binaries to the TOS..."
	./tosutil cp roi-amd64 tos://rainbond-script/roi/roi-amd64
	./tosutil cp roi-arm64 tos://rainbond-script/roi/roi-arm64

# Development build (no version injection)
dev:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o roi .

clean:
	rm -f roi roi-*

help:
	@echo "ROI Build System"
	@echo ""
	@echo "Usage:"
	@echo "  make check                                   Run tests, go vet, and build verification"
	@echo "  make check-prepare                           Run prepare-related tests and vet checks"
	@echo "  make dev VERSION=v2.2.1                      Build local binary with specific ROI version"
	@echo "  make dev RBD_VERSION=vX.Y.Z-release           Build local binary for specific Rainbond version"
	@echo "  make build-amd64                             Build Linux amd64 binary"
	@echo "  make build-arm64                             Build Linux arm64 binary"
	@echo "  make build-all-push                          Build and push both architecture binaries"
	@echo "  make clean                                   Remove built binaries"
	@echo ""
	@echo "Examples:"
	@echo "  make check"
	@echo "  make check-prepare"
	@echo "  make dev VERSION=v2.2.1 RBD_VERSION=vX.Y.Z-release"
	@echo "  make build-all-push VERSION=v2.2.1 RBD_VERSION=vX.Y.Z-release"
