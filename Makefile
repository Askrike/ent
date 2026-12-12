VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/anforsm/bat.dev/internal/version.Version=$(VERSION)

.PHONY: build dist test vet web

build:
	go build -ldflags "$(LDFLAGS)" -o bin/bat ./cmd/bat

dist:
	mkdir -p dist
	for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
		os=$${target%/*}; arch=$${target#*/}; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/bat-$$os-$$arch ./cmd/bat || exit 1; \
	done
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/bat-windows-$$arch.exe ./cmd/bat || exit 1; \
	done
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/bat-agent-linux-$$arch ./cmd/bat-agent || exit 1; \
	done

test:
	go test ./...

vet:
	go vet ./...
	GOOS=linux go vet ./...
	GOOS=windows go vet ./cmd/bat

web:
	cd web && pnpm install --frozen-lockfile
