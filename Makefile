# ROI Build Configuration
VERSION ?= v1.0.0
RBD_VERSION ?= v6.5.2-release
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_TIME := $(shell TZ=Asia/Shanghai date +%Y-%m-%dT%H:%M:%S)
ARCH ?= $(shell go env GOARCH)

# Go build flags
LDFLAGS := -s -w \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.Version=$(VERSION) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.RainbondVersion=$(RBD_VERSION) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.GitCommit=$(GIT_COMMIT) \
	-X github.com/rainbond/rainbond-offline-installer/pkg/version.BuildTime=$(BUILD_TIME)

.PHONY: build-amd64 build-arm64 build-all-push clean help

# Build for both architectures
build-amd64:
	@echo "Building for Linux amd64..."
	GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o roi-amd64 main.go

build-arm64:
	@echo "Building for Linux arm64..."
	GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o roi-arm64 main.go

# Build for both architectures
build-all-push:
	@echo "Building for Linux amd64..."
	GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o roi-amd64 main.go
	@echo "Building for Linux arm64..."
	GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o roi-arm64 main.go
	@echo "Push the built binaries to the TOS..."
	./tosutil config -i "$TOS_ACCESS_KEY" -k "$TOS_SECRET_KEY" -e tos-cn-beijing.volces.com -re cn-beijing
  ./tosutil cp roi-amd64 tos://rainbond-script/roi/roi-amd64
	./tosutil cp roi-arm64 tos://rainbond-script/roi/roi-arm64

# Development build (no version injection)
dev:
	go build -ldflags "$(LDFLAGS)" -o roi main.go

clean:
	rm -f roi roi-*

help:
	@echo "ROI Build System"
	@echo ""
	@echo "Usage:"
	@echo "  make build VERSION=v1.0.0     					Build with specific ROI version"
	@echo "  make build RBD_VERSION=v6.5.2-release  Build for specific Rainbond version"
	@echo "  make build-all-push                		Build and push for both amd64 and arm64"
	@echo "  make dev                      					Quick development build"
	@echo "  make clean                    					Remove built binaries"
	@echo ""
	@echo "Examples:"
	@echo "  make build VERSION=v1.0.0 RBD_VERSION=v6.5.2-release"
	@echo "  make build-all VERSION=v1.1.0 RBD_VERSION=v6.6.0-release"
