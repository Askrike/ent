VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
RELEASE_PUBLIC_KEY ?=
LDFLAGS := -s -w -X github.com/Askrike/ent/internal/version.Version=$(VERSION) -X github.com/Askrike/ent/internal/release.PublicKey=$(RELEASE_PUBLIC_KEY)

.PHONY: build dist sign test vet web desktop desktop-windows desktop-macos desktop-bench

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

sign:
	go run -ldflags "$(LDFLAGS)" ./cmd/bat release sign $(filter-out %.sig,$(wildcard dist/bat-*))

test:
	go test ./...

vet:
	go vet ./...
	GOOS=linux go vet ./...
	GOOS=windows go vet ./cmd/bat

web:
	cd web && pnpm install --frozen-lockfile

desktop:
	apps/desktop/scripts/build.sh linux

desktop-windows:
	apps/desktop/scripts/build.sh windows

desktop-macos:
	apps/desktop/scripts/build.sh macos

desktop-bench:
	apps/desktop/scripts/build.sh bench --events $(EVENTS) --copies 5 --seconds 10
