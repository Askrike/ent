#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

step() { printf '\n== %s\n' "$*"; }

step go vet
make vet
step govulncheck
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
step go test
go test ./...
step firewall namespace test
sudo -E env "PATH=$PATH" ENT_REQUIRE_NETNS_TEST=1 go test -count=1 -run 'TestFirewallNetns' ./internal/worker/
step nix flake
nix --extra-experimental-features 'nix-command flakes' flake check --print-build-logs
step dashboard
(cd web && pnpm install --frozen-lockfile && pnpm audit --prod --audit-level=high && pnpm typecheck)
step desktop app
cargo test --release --manifest-path apps/desktop/Cargo.toml
