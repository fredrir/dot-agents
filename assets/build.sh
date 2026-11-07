#!/usr/bin/env sh
# Regenerate PNG assets from the committed SVGs.
# Requires: rsvg-convert, ImageMagick 7 (magick), xmllint.
set -eu
cd "$(dirname "$0")"

xmllint --noout ./*.svg

rsvg-convert -w 512 -h 512 logo.svg -o logo.png
rsvg-convert -w 1024 -h 1024 logo.svg -o logo@2x.png
rsvg-convert -w 64 -h 64 logo-dark.svg -o favicon.png
rsvg-convert -w 1280 -h 320 banner.svg -o banner.png

for f in logo.png logo@2x.png favicon.png banner.png; do
	tmp="${f%.png}.tmp.png"
	magick "$f" -strip -define png:compression-level=9 "$tmp"
	mv "$tmp" "$f"
done

identify -format '%f %wx%h %b\n' ./*.png
