#!/usr/bin/env bash
# Local mirror of .github/workflows/ci.yml.
#
# Runs module verification, build, vet, tests, race tests, linters, the
# generated-code check, cross-compilation, a byte-for-byte reproducibility
# check and a vulnerability scan. Run from anywhere in the checkout.
#
# Usage: scripts/check.sh [--no-race] [--no-gen] [--no-cross] [--no-repro] [--no-vuln]
#
# Cross-compilation targets come from CROSS_TARGETS (space-separated
# GOOS/GOARCH pairs); the Lua 5.5 tests skip automatically when no 5.5
# interpreter is on PATH.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

RACE=1
GEN=1
CROSS=1
REPRO=1
VULN=1

usage() {
	sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

for arg in "$@"; do
	case "$arg" in
	-h | --help)
		usage
		exit 0
		;;
	--no-race) RACE=0 ;;
	--no-gen) GEN=0 ;;
	--no-cross) CROSS=0 ;;
	--no-repro) REPRO=0 ;;
	--no-vuln) VULN=0 ;;
	*)
		echo "check.sh: unknown option: $arg (try --help)" >&2
		exit 2
		;;
	esac
done

section() { printf '\n==> %s\n' "$*"; }

need() {
	if ! command -v "$1" >/dev/null 2>&1; then
		echo "check.sh: required command not found: $1" >&2
		exit 1
	fi
}

need go
need bun
need git

if [ ! -d node_modules ]; then
	echo "check.sh: warning: node_modules missing; run 'bun install --frozen-lockfile' first" >&2
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$@"; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$@"; }
else
	echo "check.sh: neither sha256sum nor shasum is available" >&2
	exit 1
fi

if ! command -v lua5.5 >/dev/null 2>&1 \
	&& ! command -v lua5.5.1 >/dev/null 2>&1 \
	&& ! command -v lua5.5.0 >/dev/null 2>&1 \
	&& ! command -v lua55 >/dev/null 2>&1 \
	&& ! command -v lua >/dev/null 2>&1; then
	echo "check.sh: warning: Lua 5.5 not found; luaconfig tests will be skipped" >&2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

section "go version"
go version

section "go mod verify"
go mod verify

section "go mod tidy -diff"
go mod tidy -diff

section "go build ./..."
go build ./...

section "go vet ./..."
go vet ./...

section "go test ./tests/..."
go test -count=1 ./tests/...

if [ "$RACE" -eq 1 ]; then
	section "go test -race ./tests/..."
	CGO_ENABLED=1 go test -count=1 -race ./tests/...
fi

section "banned characters (tests/repolint)"
go test -count=1 ./tests/repolint

section "bun check (bridge typecheck)"
bun check

section "oxlint (bridge)"
bunx oxlint --type-aware index.ts bridge/*.ts

section "golangci-lint (pinned in tools.mod)"
go tool -modfile=tools.mod golangci-lint run ./...

if [ "$GEN" -eq 1 ]; then
	section "generated code is current"
	bun run gen
	dirty="$(git status --porcelain -- internal/gen bridge/gen internal/store/storedb)"
	if [ -n "$dirty" ]; then
		echo "check.sh: generated code is stale; run 'bun run gen' and commit the result" >&2
		echo "$dirty" >&2
		git diff --stat -- internal/gen bridge/gen internal/store/storedb >&2 || true
		exit 1
	fi
fi

if [ "$CROSS" -eq 1 ]; then
	section "cross-compile"
	for target in ${CROSS_TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}; do
		goos="${target%/*}"
		goarch="${target#*/}"
		echo "  ${goos}/${goarch}"
		CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
			go build -trimpath -buildvcs=false -ldflags="-s -w" \
			-o "$work/dot-agents-${goos}-${goarch}" ./cmd/dot-agents
	done
fi

if [ "$REPRO" -eq 1 ]; then
	section "reproducible static build"
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/dot-agents-a" ./cmd/dot-agents
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$work/dot-agents-b" ./cmd/dot-agents
	cmp "$work/dot-agents-a" "$work/dot-agents-b"
	sha256 "$work/dot-agents-a"
fi

if [ "$VULN" -eq 1 ]; then
	section "govulncheck"
	go run "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION:-v1.9.0}" ./...
fi

printf '\nAll checks passed.\n'
