#!/usr/bin/env sh
# Generate THIRD_PARTY_NOTICES.md.
#
# The Go list comes from the packages that are actually compiled into
# ./cmd/dot-agents, not from the full module graph. License identifiers and
# copyright lines are read from the module cache. Bridge versions come from
# bun.lock. The script makes no network requests: run `go mod download` and
# `bun install` first if the caches are empty.
#
# Usage:
#   scripts/gen-notices.sh          write THIRD_PARTY_NOTICES.md
#   scripts/gen-notices.sh --check  fail if the file is out of date
set -eu

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

out=THIRD_PARTY_NOTICES.md
if [ "$#" -gt 0 ]; then
	case "$1" in
	--check) mode=check ;;
	-h | --help)
		printf 'usage: %s [--check]\n' "$0"
		exit 0
		;;
	*)
		printf 'usage: %s [--check]\n' "$0" >&2
		exit 2
		;;
	esac
else
	mode='write'
fi

if ! command -v go >/dev/null 2>&1; then
	printf 'gen-notices: go not found in PATH\n' >&2
	exit 1
fi
if [ ! -f bun.lock ]; then
	printf 'gen-notices: bun.lock not found; run bun install first\n' >&2
	exit 1
fi

GOMODCACHE=${GOMODCACHE:-$(go env GOMODCACHE)}
export GOMODCACHE
work=$(mktemp -d "${TMPDIR:-/tmp}/dot-agents-notices.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM

module_fmt='{{if not .Standard}}{{with .Module}}{{if not .Main}}{{printf "%s\t%s" .Path .Version}}{{end}}{{end}}{{end}}'
GOPROXY=off GOFLAGS=-mod=readonly go list -deps -f "$module_fmt" ./cmd/dot-agents |
	sed '/^$/d' | LC_ALL=C sort -u >"$work/modules"
if [ ! -s "$work/modules" ]; then
	printf 'gen-notices: go list returned no modules\n' >&2
	exit 1
fi
GOPROXY=off GOFLAGS=-mod=readonly go list -m \
	-f '{{printf "%s\t%s\t%s" .Path .Version .Dir}}' all >"$work/dirs"

# Print the first license file in a module directory. LICENSE-3RD-PARTY.md and
# the SQLite/Lua-specific files are notice bundles, not the module license.
license_path() {
	d=$1
	for name in LICENSE LICENSE.md LICENSE.txt LICENCE LICENCE.md COPYING COPYING.txt; do
		if [ -f "$d/$name" ]; then
			printf '%s\n' "$d/$name"
			return 0
		fi
	done
	find "$d" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'COPYING*' \) \
		! -iname '*3RD*' ! -iname '*SQLITE*' ! -iname '*GO' 2>/dev/null |
		LC_ALL=C sort | head -n 1
}

# Classify the common permissive licenses used by this project's modules. The
# generator fails on anything it does not recognise instead of emitting an
# inaccurate identifier.
spdx_id() {
	f=$1
	if grep -q 'Apache License' "$f" && grep -q 'Version 2.0' "$f"; then
		printf 'Apache-2.0\n'
	elif grep -q 'Permission is hereby granted, free of charge' "$f"; then
		printf 'MIT\n'
	elif grep -q 'Permission to use, copy, modify, and distribute this software' "$f"; then
		printf 'ISC\n'
	elif grep -q 'Redistribution and use in source and binary forms' "$f"; then
		if grep -q 'Neither the name' "$f"; then
			printf 'BSD-3-Clause\n'
		else
			printf 'BSD-2-Clause\n'
		fi
	else
		printf 'NOASSERTION\n'
	fi
}

# Extract actual copyright lines, skipping boilerplate such as
# "COPYRIGHT HOLDERS BE LIABLE". Multiple lines are joined for a table cell.
copyright_lines() {
	f=$1
	grep -iE '(original work |modified work )?copyright[[:space:]]+(\(c\)|[0-9])' "$f" |
		sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' |
		awk '!seen[$0]++' |
		while IFS= read -r line; do printf '%s\n' "$line" | markdown_cell; done |
		awk '!seen[$0]++ { printf "%s%s", sep, $0; sep="<br>" }'
}

markdown_cell() {
	sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/|/\&#124;/g'
}

notice_path() {
	find "$1" -maxdepth 1 -type f -iname 'NOTICE*' 2>/dev/null |
		LC_ALL=C sort | head -n 1
}

# Exact top-level version pinned in bun.lock. Bun writes entries as
# "pkg": ["pkg@1.2.3", ...].
lock_version() {
	pkg=$1
	line=$(grep -F "\"$pkg\": [\"$pkg@" bun.lock | head -n 1 || true)
	if [ -z "$line" ]; then
		printf 'gen-notices: %s not found in bun.lock\n' "$pkg" >&2
		return 1
	fi
	version=$(printf '%s\n' "$line" | sed -n 's/.*@\([0-9][^"]*\)".*/\1/p')
	if [ -z "$version" ]; then
		printf 'gen-notices: cannot parse %s version from bun.lock\n' "$pkg" >&2
		return 1
	fi
	printf '%s\n' "$version"
}

: >"$work/rows"
: >"$work/notices"
: >"$work/bundles"
count=0

while IFS='	' read -r path version; do
	[ -z "$path" ] && continue
	dir=$(awk -F '	' -v p="$path" -v v="$version" \
		'$1 == p && $2 == v { print $3; exit }' "$work/dirs")
	[ -n "$dir" ] || dir="$GOMODCACHE/$path@$version"
	if [ ! -d "$dir" ]; then
		printf 'gen-notices: module directory missing for %s %s\n' "$path" "$version" >&2
		printf 'gen-notices: run go mod download and retry (looked in %s)\n' "$dir" >&2
		exit 1
	fi

	license=$(license_path "$dir")
	if [ -z "$license" ]; then
		printf 'gen-notices: no license file for %s %s\n' "$path" "$version" >&2
		exit 1
	fi
	spdx=$(spdx_id "$license")
	if [ "$spdx" = NOASSERTION ]; then
		printf 'gen-notices: unrecognised license for %s %s (%s)\n' \
			"$path" "$version" "$license" >&2
		exit 1
	fi
	# go-udiff ships separate MIT and BSD files; the module is usable under
	# either, so report both rather than silently dropping one.
	if [ -f "$dir/LICENSE-MIT" ] && [ -f "$dir/LICENSE-BSD" ]; then
		spdx='MIT OR BSD-3-Clause'
	fi

	copyright=$(copyright_lines "$license")
	if [ -z "$copyright" ]; then
		copyright='No copyright line in the distributed license file'
	fi

	case "$spdx" in
	Apache-2.0)
		requirement='Include the Apache-2.0 license; reproduce any NOTICE file'
		;;
	'MIT OR BSD-3-Clause')
		requirement='Include the MIT or BSD-3-Clause notice'
		;;
	MIT)
		requirement='Include the copyright and permission notice'
		;;
	BSD-2-Clause | BSD-3-Clause)
		requirement='Retain the copyright, conditions and disclaimer'
		;;
	ISC)
		requirement='Retain the copyright and permission notice'
		;;
	*)
		requirement='See the license text'
		;;
	esac

	printf '| `%s` | `%s` | %s | %s | %s |\n' \
		"$path" "$version" "$spdx" "$copyright" "$requirement" >>"$work/rows"
	count=$((count + 1))

	notice=$(notice_path "$dir")
	if [ -n "$notice" ]; then
		printf '%s\t%s\n' "$path" "$notice" >>"$work/notices"
	fi
	if [ -f "$dir/LICENSE-3RD-PARTY.md" ]; then
		printf '%s\n' "$path" >>"$work/bundles"
	fi
done <"$work/modules"

if [ "$count" -eq 0 ]; then
	printf 'gen-notices: no compiled modules found\n' >&2
	exit 1
fi

connect_version=$(lock_version @connectrpc/connect)
connect_node_version=$(lock_version @connectrpc/connect-node)
protobuf_version=$(lock_version @bufbuild/protobuf)
toolkit_version=$(lock_version es-toolkit)
pi_agent_core_version=$(lock_version @earendil-works/pi-agent-core)
pi_ai_version=$(lock_version @earendil-works/pi-ai)
pi_coding_agent_version=$(lock_version @earendil-works/pi-coding-agent)
pi_tui_version=$(lock_version @earendil-works/pi-tui)

{
	cat <<'HEADER'
# Third-Party Notices

<!-- Generated by scripts/gen-notices.sh. Do not edit by hand. -->

dot-agents is licensed under the MIT License. See [LICENSE](LICENSE).

This file records the third-party software that is actually distributed with
dot-agents, and the notices its licenses require. It is generated from the
packages that Go compiles into `cmd/dot-agents` (not the full module graph) and
from the exact JavaScript bridge versions pinned in `bun.lock`. It does not
download anything; the Go module cache must already contain the modules used by
the build.

Regenerate after changing `go.mod`, an imported package or a bridge dependency:

```sh
./scripts/gen-notices.sh
./scripts/gen-notices.sh --check   # verify without writing
```

`go version -m bin/dot-agents` prints the exact module versions embedded in a
particular binary. Test-only and tool modules (`testify`, `golangci-lint`,
`sqlc`, `buf`) are not part of the distributed binary and are excluded here.
Everything in the tables is permissive; there is no copyleft dependency in the
shipped build.

## NOTICE from DeepSeek Harness

The model-facing tool names, schemas, descriptions and guidance in
`internal/protocol` are copied from DeepSeek Harness and used under the MIT
License. The required notice is in [NOTICE](NOTICE) and is not duplicated here.

## Go modules compiled into cmd/dot-agents

This table comes from `go list -deps` for `./cmd/dot-agents`. It therefore lists
code linked into the binary, not every module in `go.mod` or the module graph.
A module with no `LICENSE` copyright line is usually an Apache-2.0 project whose
attribution lives in source headers or a `NOTICE` file; the Apache-2.0 license
text is reproduced below.

| Module | Version | License | Copyright notice | Required notice |
| --- | --- | --- | --- | --- |
HEADER
	cat "$work/rows"
	printf '\n'
	printf 'Compiled modules: %s.\n\n' "$count"
	printf '### NOTICE files from compiled modules\n\n'
	if [ -s "$work/notices" ]; then
		printf 'The following modules ship a separate `NOTICE` file. Its text is reproduced verbatim because Apache-2.0 section 4(d) requires it to accompany the distribution.\n\n'
		while IFS='	' read -r path notice; do
			printf '#### `%s`\n\n````text\n' "$path"
			cat "$notice"
			printf '\n````\n\n'
		done <"$work/notices"
	else
		printf 'None of the compiled modules ships a separate `NOTICE` file. No third-party NOTICE text is omitted from this document.\n\n'
	fi
	printf '### Additional notice bundles in compiled modules\n\n'
	if [ -s "$work/bundles" ]; then
		printf 'These modules ship a larger notice bundle for embedded third-party code. The bundle is referenced rather than copied here to keep this file readable; it is present in the module cache (`go env GOMODCACHE`) and in the upstream module source.\n\n'
		printf '| Module | Bundle |\n| --- | --- |\n'
		while IFS= read -r path; do
			printf '| `%s` | `LICENSE-3RD-PARTY.md` |\n' "$path"
		done <"$work/bundles"
		printf '\n'
	else
		printf 'None of the compiled modules ships an additional notice bundle.\n\n'
	fi
	cat <<'BRIDGE_HEADER'

## Bridge runtime dependencies

These packages are resolved by the pi Node.js host at runtime. They are
declared in `package.json` and pinned in `bun.lock`; they are not bundled into
the Go binary. A distributor of the bridge separately must include these
notices alongside the bridge files.

| Package | Version | License | Copyright notice and required notice |
| --- | --- | --- | --- |
BRIDGE_HEADER
	printf '| `@connectrpc/connect` | `%s` | Apache-2.0 | Copyright 2021-2026 The Connect Authors. Include the Apache-2.0 license; reproduce any NOTICE file. No top-level NOTICE ships in the package. |\n' "$connect_version"
	printf '| `@connectrpc/connect-node` | `%s` | Apache-2.0 | Copyright 2021-2026 The Connect Authors. Include the Apache-2.0 license; reproduce any NOTICE file. No top-level NOTICE ships in the package. |\n' "$connect_node_version"
	printf '| `@bufbuild/protobuf` | `%s` | Apache-2.0 AND BSD-3-Clause | Copyright 2021-2026 Buf Technologies, Inc. BSD-3-Clause portions: Copyright 2008 Google Inc. Include both license texts. |\n' "$protobuf_version"
	printf '| `es-toolkit` | `%s` | MIT | Copyright (c) 2024 Viva Republica, Inc. Parts of the compatibility layer are derived from Lodash: Copyright OpenJS Foundation and other contributors, based on Underscore.js, Copyright Jeremy Ashkenas, DocumentCloud and Investigative Reporters & Editors. Include the MIT notice and the attribution in the package `NOTICE` file. |\n' "$toolkit_version"
	cat <<'BRIDGE_FOOTER'

`@bufbuild/protobuf` contains BSD-3-Clause code derived from Google's
protobuf JavaScript implementation (notably the wire varint codec), in addition
to Buf's Apache-2.0 code. The BSD copyright line above is the one carried in
that source.

`es-toolkit` ships a `NOTICE` file for its Lodash-derived compatibility layer.
The full text is in `node_modules/es-toolkit/NOTICE`; the MIT permission text
below is the same text that NOTICE reproduces.

## Development-only JavaScript packages

The pi packages are `devDependencies`: the bridge imports their TypeScript types
and a small number of host APIs, but the running pi installation supplies the
modules. They are not redistributed with dot-agents; if they are bundled with a
separate build, their MIT notice travels with them.

| Package | Version | License | Copyright notice |
| --- | --- | --- | --- |
BRIDGE_FOOTER
	printf '| `@earendil-works/pi-agent-core` | `%s` | MIT | Copyright (c) 2025 Mario Zechner |\n' "$pi_agent_core_version"
	printf '| `@earendil-works/pi-ai` | `%s` | MIT | Copyright (c) 2025 Mario Zechner |\n' "$pi_ai_version"
	printf '| `@earendil-works/pi-coding-agent` | `%s` | MIT | Copyright (c) 2025 Mario Zechner |\n' "$pi_coding_agent_version"
	printf '| `@earendil-works/pi-tui` | `%s` | MIT | Copyright (c) 2025 Mario Zechner |\n' "$pi_tui_version"
	cat <<'DEV_FOOTER'

Other development tooling (`buf`, `protoc-gen-es`, `oxlint`, `prettier`,
`typescript`, `@types/*`, `typebox`) and its transitive packages are build and
test tools, not part of any dot-agents distribution. Type-only imports are
erased at runtime.

## Lua interpreter

`internal/luaconfig` runs the system Lua 5.5 interpreter as a short-lived child
process. No Lua code is linked into or distributed with dot-agents. Lua is MIT
licensed: Copyright (c) 1994-2026 Lua.org, PUC-Rio. See
<https://www.lua.org/license.html>. The MIT text below applies if a distributor
also ships the interpreter.

## Embedded SQLite and libc notices

`modernc.org/sqlite` is BSD-3-Clause. Its Go translation embeds SQLite, which is
public domain: "All of the code and documentation in SQLite has been dedicated
to the public domain by the authors." dot-agents imports `modernc.org/sqlite`
and `modernc.org/sqlite/vtab`, not the optional `vec` or `vfs` packages.

The SQLite driver and `modernc.org/libc` also carry notices for embedded
third-party code. The notices that reach a normal dot-agents build include:

- musl libc, MIT, Copyright (c) 2005-2020 Rich Felker, et al.
- go-netdb, MIT, Copyright (c) 2012 Dominik Honnef
- NixOS/nixpkgs, MIT, Copyright (c) 2003-2025 Eelco Dolstra and the
  Nixpkgs/NixOS contributors
- Go runtime portions, BSD-3-Clause, Copyright (c) 2009 The Go Authors

The complete bundles are `LICENSE-3RD-PARTY.md` in the
`modernc.org/sqlite@<version>` and `modernc.org/libc@<version>` module
directories. They are not copied here because the SQLite bundle alone is over
1,600 lines; the module cache and upstream repositories are the authoritative
source for the embedded components' full texts.

DEV_FOOTER
	cat <<'LICENSE_TEXTS'

## License texts

The standard texts below cover every license identifier in the tables. Copyright
lines are recorded in the tables and in the embedded notices above; the generic
texts intentionally do not repeat them.

### MIT

````text
MIT License

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
````

### BSD-2-Clause

````text
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
````

### BSD-3-Clause

````text
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its contributors
   may be used to endorse or promote products derived from this software
   without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
````

### ISC

````text
Permission to use, copy, modify, and distribute this software for any purpose
with or without fee is hereby granted, provided that the above copyright notice
and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY
AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM
LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR
OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR
PERFORMANCE OF THIS SOFTWARE.
````

### Apache-2.0

````text
                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship. For the purposes
      of this License, Derivative Works shall not include works that remain
      separable from, or merely link (or bind by name) to the interfaces of,
      the Work and Derivative Works thereof.

      "Contribution" shall mean any work of authorship, including
      the original version of the Work and any modifications or additions
      to that Work or Derivative Works thereof, that is intentionally
      submitted to Licensor for inclusion in the Work by the copyright owner
      or by an individual or Legal Entity authorized to submit on behalf of
      the copyright owner. For the purposes of this definition, "submitted"
      means any form of electronic, verbal, or written communication sent
      to the Licensor or its representatives, including but not limited to
      communication on electronic mailing lists, source code control systems,
      and issue tracking systems that are managed by, or on behalf of, the
      Licensor for the purpose of discussing and improving the Work, but
      excluding communication that is conspicuously marked or otherwise
      designated in writing by the copyright owner as "Not a Contribution."

      "Contributor" shall mean Licensor and any individual or Legal Entity
      on behalf of whom a Contribution has been received by Licensor and
      subsequently incorporated within the Work.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work,
      where such license applies only to those patent claims licensable
      by such Contributor that are necessarily infringed by their
      Contribution(s) alone or by combination of their Contribution(s)
      with the Work to which such Contribution(s) was submitted. If You
      institute patent litigation against any entity (including a
      cross-claim or counterclaim in a lawsuit) alleging that the Work
      or a Contribution incorporated within the Work constitutes direct
      or contributory patent infringement, then any patent licenses
      granted to You under this License for that Work shall terminate
      as of the date such litigation is filed.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work,
          excluding those notices that do not pertain to any part of
          the Derivative Works; and

      (d) If the Work includes a "NOTICE" text file as part of its
          distribution, then any Derivative Works that You distribute must
          include a readable copy of the attribution notices contained
          within such NOTICE file, excluding those notices that do not
          pertain to any part of the Derivative Works, in at least one
          of the following places: within a NOTICE text file distributed
          as part of the Derivative Works; within the Source form or
          documentation, if provided along with the Derivative Works; or,
          within a display generated by the Derivative Works, if and
          wherever such third-party notices normally appear. The contents
          of the NOTICE file are for informational purposes only and
          do not modify the License. You may add Your own attribution
          notices within Derivative Works that You distribute, alongside
          or as an addendum to the NOTICE text from the Work, provided
          that such additional attribution notices cannot be construed
          as modifying the License.

      You may add Your own copyright statement to Your modifications and
      may provide additional or different license terms and conditions
      for use, reproduction, or distribution of Your modifications, or
      for any such Derivative Works as a whole, provided Your use,
      reproduction, and distribution of the Work otherwise complies with
      the conditions stated in this License.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.
      Notwithstanding the above, nothing herein shall supersede or modify
      the terms of any separate license agreement you may have executed
      with Licensor regarding such Contributions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor,
      except as required for reasonable and customary use in describing the
      origin of the Work and reproducing the content of the NOTICE file.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE. You are solely responsible for determining the
      appropriateness of using or redistributing the Work and assume any
      risks associated with Your exercise of permissions under this License.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages, including any direct, indirect, special,
      incidental, or consequential damages of any character arising as a
      result of this License or out of the use or inability to use the
      Work (including but not limited to damages for loss of goodwill,
      work stoppage, computer failure or malfunction, or any and all
      other commercial damages or losses), even if such Contributor
      has been advised of the possibility of such damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility, not on behalf
      of any other Contributor, and only if You agree to indemnify,
      defend, and hold each Contributor harmless for any liability
      incurred by, or claims asserted against, such Contributor by reason
      of your accepting any such warranty or additional liability.

   END OF TERMS AND CONDITIONS

   APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "[]"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

   Copyright 2021-2025 The Connect Authors

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
````
LICENSE_TEXTS
} >"$work/$out"

if [ "$mode" = check ]; then
	if ! cmp -s "$work/$out" "$out"; then
		printf 'gen-notices: %s is out of date; run ./scripts/gen-notices.sh\n' "$out" >&2
		diff -u "$out" "$work/$out" >&2 || true
		exit 1
	fi
	printf '%s is up to date\n' "$out"
else
	mv "$work/$out" "$out"
	printf 'wrote %s (%s compiled Go modules)\n' "$out" "$count"
fi
