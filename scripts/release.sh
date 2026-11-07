#!/usr/bin/env bash
# Build release archives, checksums and build-info SBOMs locally.
#
# Usage: scripts/release.sh <version> [outdir]
#   version   tag or plain version, with or without a leading "v"
#   outdir    output directory (default: dist)
#
# TARGETS overrides the default GOOS/GOARCH list:
#   TARGETS="linux/amd64 darwin/arm64" scripts/release.sh v1.0.0
#
# Built with -trimpath -buildvcs=true and stripped (-s -w). Archives and
# checksums are deterministic for a given commit; run from a git checkout.
# The .buildinfo.txt files are `go version -m` output (module versions and
# sums) and serve as a minimal SBOM.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

usage() {
	sed -n '2,14p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

if [ "$#" -lt 1 ]; then
	usage
	exit 1
fi

case "$1" in
-h | --help)
	usage
	exit 0
	;;
esac

VERSION="${1#v}"
OUT="${2:-dist}"
TARGETS="${TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}"

if [ -z "$VERSION" ]; then
	echo "release.sh: empty version" >&2
	exit 1
fi

for command in go tar zip git; do
	if ! command -v "$command" >/dev/null 2>&1; then
		echo "release.sh: required command not found: $command" >&2
		exit 1
	fi
done

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$@"; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$@"; }
else
	echo "release.sh: neither sha256sum nor shasum is available" >&2
	exit 1
fi

rm -rf "$OUT"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

archive_extras=()
for extra in NOTICE LICENSE LICENSE.md COPYING THIRD_PARTY_NOTICES THIRD_PARTY_NOTICES.md; do
	if [ -f "$extra" ]; then
		cp "$extra" "$OUT/"
		archive_extras+=("$extra")
	fi
done

for target in $TARGETS; do
	goos="${target%/*}"
	goarch="${target#*/}"
	ext=""
	if [ "$goos" = "windows" ]; then
		ext=".exe"
	fi
	name="dot-agents_${VERSION}_${goos}_${goarch}"
	stage="$work/$name"
	mkdir -p "$stage"

	echo "==> building $name"
	CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
		go build -trimpath -buildvcs=true -ldflags="-s -w" \
		-o "$stage/dot-agents${ext}" ./cmd/dot-agents

	go version -m "$stage/dot-agents${ext}" | tail -n +2 >"$OUT/${name}.buildinfo.txt"
	cp "$OUT/${name}.buildinfo.txt" "$stage/dot-agents.buildinfo.txt"
	for extra in "${archive_extras[@]}"; do
		cp "$extra" "$stage/"
	done

	# Normalize timestamps so archive bytes do not depend on build time.
	find "$stage" -exec touch -t 198001010000.00 {} +

	if [ "$goos" = "windows" ]; then
		zip -q -X -j "$OUT/${name}.zip" "$stage"/*
	else
		(cd "$stage" && tar --sort=name --mtime='@0' --owner=0 --group=0 --numeric-owner -cf - . | gzip -n >"$OUT/${name}.tar.gz")
	fi
done

files=()
for file in "$OUT"/*; do
	if [ -f "$file" ] && [[ "$file" != *SHA256SUMS ]]; then
		files+=("$(basename "$file")")
	fi
done

if [ "${#files[@]}" -eq 0 ]; then
	echo "release.sh: no artifacts were produced" >&2
	exit 1
fi

(
	cd "$OUT"
	LC_ALL=C sha256 "${files[@]}" >"dot-agents_${VERSION}_SHA256SUMS"
)

echo "==> verifying checksums"
(cd "$OUT" && sha256 -c "dot-agents_${VERSION}_SHA256SUMS")

echo "==> artifacts in $OUT"
ls -1 "$OUT"
