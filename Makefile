VERSION ?= $(shell git describe --tags --always --dirty --exclude 'desktop*' --exclude edge 2>/dev/null || echo dev)
RELEASE_PUBLIC_KEY ?=
LDFLAGS := -s -w -X github.com/Askrike/ent/internal/version.Version=$(VERSION) -X github.com/Askrike/ent/internal/release.PublicKey=$(RELEASE_PUBLIC_KEY)

.PHONY: build dist sign manifest test vet web desktop desktop-windows desktop-macos desktop-bench

build:
	go build -ldflags "$(LDFLAGS)" -o bin/ent ./cmd/ent

dist:
	mkdir -p dist
	for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do \
		os=$${target%/*}; arch=$${target#*/}; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ent-$$os-$$arch ./cmd/ent || exit 1; \
	done
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ent-windows-$$arch.exe ./cmd/ent || exit 1; \
	done
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ent-agent-linux-$$arch ./cmd/ent-agent || exit 1; \
	done

sign:
	go run -ldflags "$(LDFLAGS)" ./cmd/ent release sign $(filter-out %.sig,$(wildcard dist/ent-*))

manifest:
	rm -f dist/manifest.json dist/manifest.json.sig dist/ent-web.tar.gz dist/ent-web.tar.gz.sig
	git archive --format=tar.gz -o dist/ent-web.tar.gz HEAD web
	go run -ldflags "$(LDFLAGS)" ./cmd/ent release manifest --commit "$$(git rev-parse HEAD)" --commit-time "$$(git log -1 --format=%ct HEAD)" --web dist/ent-web.tar.gz --out dist/manifest.json $(filter-out dist/ent-web.tar.gz,$(wildcard dist/ent-*))
	go run -ldflags "$(LDFLAGS)" ./cmd/ent release sign dist/manifest.json dist/ent-web.tar.gz

test:
	go test ./...

vet:
	go vet ./...
	GOOS=linux go vet ./...
	GOOS=windows go vet ./cmd/ent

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
