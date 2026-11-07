# Benchmarks

Baselines only; there are no CI thresholds. Every benchmark is a normal
`go test` benchmark with `-benchmem`, so `ns/op`, `B/op` and `allocs/op` are the
metrics. The app-shell, dialog, policy, Lua, persistence, FTS and compaction
sections below were added for the post-overhaul TUI/agent features.

## Commands

| Task                                    | Command                                                                                        |
| --------------------------------------- | ---------------------------------------------------------------------------------------------- |
| All benchmarks                          | `go test -bench . -benchmem ./tests/bench/...`                                                 |
| All smoke tests                         | `go test ./tests/bench/...`                                                                    |
| App prompt-history internals            | `go test -bench BenchmarkAppPromptHistory -benchmem ./internal/tui/app`                        |
| Legacy app/search benches (build tag)   | `go test -tags appbench -bench 'BenchmarkApp' -benchmem ./tests/bench`                         |
| Legacy modal-layout benches (build tag) | `go test -tags appbench -bench 'BenchmarkModalLayout' -benchmem ./tests/bench`                 |
| One benchmark                           | `go test -run '^$' -bench 'BenchmarkAppShellRender$' -benchmem ./tests/bench`                  |
| One dialog                              | `go test -run '^$' -bench 'BenchmarkAppShellDialogs/agents' -benchmem ./tests/bench`           |
| One FTS size/query                      | `go test -run '^$' -bench 'BenchmarkStoreFTSSearch/100k/filtered-cwd' -benchmem ./tests/bench` |

`TestBenchAppShellSmoke`, `TestBenchAppDialogsSmoke`,
`TestBenchAppSearchSmoke`, `TestBenchPolicySmoke`, `TestBenchLuaSmoke`,
`TestBenchPersistenceSmoke`, `TestBenchFTSSmoke`,
`TestBenchCompactionSmoke`, `TestBenchAppPromptHistorySmoke` and the existing
`TestBenchSmoke`/`TestBenchStoreSmoke` exercise one pass of every expensive
path. They start no kernel, network request, desktop service or session.

## Profiles

| Profile          | Command                                                                                                       |
| ---------------- | ------------------------------------------------------------------------------------------------------------- |
| App shell CPU    | `go test -run '^$' -bench 'BenchmarkAppShellRender$' -cpuprofile /tmp/app.out ./tests/bench`                  |
| App shell allocs | `go test -run '^$' -bench 'BenchmarkAppShellRender$' -memprofile /tmp/appmem.out ./tests/bench`               |
| Dialog open CPU  | `go test -run '^$' -bench 'BenchmarkAppShellDialogs/agents/open' -cpuprofile /tmp/dialog.out ./tests/bench`   |
| Search CPU       | `go test -run '^$' -bench 'BenchmarkAppShellSearchTyped2000' -cpuprofile /tmp/search.out ./tests/bench`       |
| Draft load CPU   | `go test -run '^$' -bench 'BenchmarkPersistDraftLoad/100KB' -cpuprofile /tmp/draft.out ./tests/bench`         |
| FTS 100k CPU     | `go test -run '^$' -bench 'BenchmarkStoreFTSSearch/100k/filtered-cwd' -cpuprofile /tmp/fts.out ./tests/bench` |
| CPU top          | `go tool pprof -top -nodecount=20 /tmp/app.out`                                                               |
| Alloc top        | `go tool pprof -sample_index=alloc_space -top -nodecount=20 /tmp/appmem.out`                                  |
| Browser UI       | `go tool pprof -http=:0 /tmp/app.out`                                                                         |
| Store CPU        | `go test -run '^$' -bench BenchmarkStoreSearchTranscripts100k -cpuprofile /tmp/store.out ./tests/store`       |

## Environment

| Key          | Value                                                                                                              |
| ------------ | ------------------------------------------------------------------------------------------------------------------ |
| Date         | 2026-11-07                                                                                                         |
| CPU          | AMD Ryzen 7 9800X3D 8-Core (16 logical CPUs)                                                                       |
| OS           | linux/amd64                                                                                                        |
| Go           | go1.27.3                                                                                                           |
| `GOMAXPROCS` | 16 (benchmark suffix `-16`)                                                                                        |
| Benchtime    | default 1 s (full run 171.8 s)                                                                                     |
| Note         | Shared working tree; other agents' optimizations landed during the run. Numbers are a snapshot, not a CI baseline. |

## App shell (new)

Real `app.Model` at the review sizes, seeded with 2,000 mixed blocks, one
expanded 10k-line tool, 3 queued messages, 2 persistent issues, a 20-agent
roster with unread results, and a kept transcript search.

| Benchmark                                      |   ns/op |    B/op | allocs/op |
| ---------------------------------------------- | ------: | ------: | --------: |
| `BenchmarkAppShellRender/100x30`               | 264,205 |  90,392 |     1,210 |
| `BenchmarkAppShellRender/200x60`               | 497,792 | 163,777 |     1,607 |
| `BenchmarkAppShellRenderVariants/light`        | 251,564 |  88,659 |     1,084 |
| `BenchmarkAppShellRenderVariants/compact`      | 224,273 |  90,246 |     1,231 |
| `BenchmarkAppShellRenderVariants/lua-display`  | 211,250 |  90,372 |     1,210 |
| `BenchmarkAppShellUpdateKey`                   |   144.4 |      80 |         4 |
| `BenchmarkAppShellTypingLatency` (key + frame) | 236,101 | 106,563 |     1,364 |
| `BenchmarkAppShellTool10kVisible` (warm)       | 207,999 |  90,376 |     1,210 |
| `BenchmarkAppShellModalRendersPerFrame`        | 267,219 | 100,432 |     1,468 |

`BenchmarkAppShellModalRendersPerFrame` reports `1.000 renders/frame`: the
one-pass modal layout landed. Before perf-modal it was 2 renders/frame; the
tagged `BenchmarkModalLayout*` set (perf-modal) measured Center
982,652 → 880,094 ns/frame and 904,043 → 591,635 allocs/frame, overflow
1,552,053 → 1,150,497 ns/frame and 2,788,589 → 1,534,826 allocs/frame.

### Dialogs

Each case opens through the real key binding or feature event and renders a
warm frame (`render`) and a close+reopen+frame cycle (`open`).

| Dialog              | render ns/op | render B/op | open ns/op | open B/op |
| ------------------- | -----------: | ----------: | ---------: | --------: |
| help                |    1,387,235 |     172,845 |  1,174,170 |   173,228 |
| search              |      482,611 |     103,841 |    324,591 |   136,908 |
| settings            |      313,752 |     106,657 |    337,949 |   114,217 |
| onboarding          |      354,736 |     111,494 |    361,467 |   112,023 |
| sessions (40 rows)  |      487,059 |     151,273 |    709,610 |   199,834 |
| agents (20 rows)    |      427,091 |     152,545 |    738,920 |   247,753 |
| timeline (30 rows)  |      414,218 |     137,795 |    683,901 |   221,581 |
| permissions         |      623,503 |     133,317 |    567,766 |   275,446 |
| rewind (50 targets) |      451,306 |     135,367 |    445,297 |   145,176 |
| output (10k lines)  |      457,774 |     137,331 |    789,514 |   568,154 |

Help is the most expensive warm frame because it builds every help section each
render. Output open allocates ~540 KB because `output.New` copies and sanitizes the 10k
source lines; wrapping remains lazy and the warm frame reuses it.

### Search

2,000-block fixture, query `needle`, 100x30. `Typed` alternates backspace and a
replacement rune; `Step` alternates `n`/`N` after enter and includes the frame.

| Benchmark                                       |        after (current) | before (HEAD searchui) |
| ----------------------------------------------- | ---------------------: | ---------------------: |
| `BenchmarkAppShellSearchTyped2000`              | 3,545,249 ns (3.55 ms) |               64.86 ms |
| `BenchmarkAppShellSearchStep2000`               |             388,752 ns |               65.91 ms |
| search-only `n` (perf-search fixture)           |                  28 µs |               49.61 ms |
| first search + first char (perf-search fixture) |                78.5 ms |                 514 ms |

The cache makes a repeated keystroke a single find pass over the cached plain
lines; it no longer re-renders 2,000 blocks. The first search still pays one
cold parallel glamour render (about 264 MB allocated in the perf-search
fixture), and a single-letter query still scans every plain line.

## Policy (new)

1,000 realistic bash/edit/read/coordination calls per operation. The custom
metric is per decision; the target is <10 µs.

| Benchmark                                     | ns/op (1000 calls) |    ns/decision |      B/op | allocs/op |
| --------------------------------------------- | -----------------: | -------------: | --------: | --------: |
| `BenchmarkPolicyAssess1000`                   |            453,937 |          453.9 |   177,212 |     5,002 |
| `BenchmarkPolicyDecide1000/smart`             |            504,074 |          504.1 |   177,216 |     5,002 |
| `BenchmarkPolicyDecide1000/smart-grants` (50) |          7,530,009 |          7,530 | 2,488,453 |    63,099 |
| `BenchmarkPolicyDecide1000/manual`            |            473,965 |          474.0 |   177,207 |     5,002 |
| `BenchmarkPolicyDecide1000/auto`              |            467,343 |          467.3 |   177,200 |     5,002 |
| `BenchmarkPolicyDecide1000/plan`              |            637,727 |          637.7 |   177,207 |     5,002 |
| `BenchmarkPolicyGrantMatch1000` (50 grants)   |         13,373,451 |         13,373 | 2,488,425 |    63,099 |
| `BenchmarkPolicyGrantFor1000`                 |            173,443 | 1,734 ns/grant |    32,196 |       940 |

Smart decisions are ~0.5 µs and pass. A 50-grant list raises the decision to
~7.5 µs; the isolated grant-match path is ~13.4 µs, over the target. Grants are
scanned linearly. Approval-preview generation itself is unexported and only runs
inside a live turn; the dialog render above and `GrantFor` cover the visible
parts of that path.

## Lua configuration (new)

`luaconfig.Load` spawns the reference Lua 5.5 interpreter for every call, so
these numbers include process startup, evaluation, JSON decoding and validation.

| Benchmark                               |                    ns/op |    B/op | allocs/op |
| --------------------------------------- | -----------------------: | ------: | --------: |
| `BenchmarkLuaConfigLoad/minimal`        |                  799,116 | 217,072 |       399 |
| `BenchmarkLuaConfigLoad/example`        |                  905,923 | 227,097 |       544 |
| `BenchmarkLuaConfigLoadBytes`           |                  872,232 | 222,949 |       536 |
| `BenchmarkConfigsourceMergeDisplay1000` | 280,521 (280.5 ns/merge) | 528,000 |     9,000 |

The 5–30 ms target is met with a wide margin (~0.8–0.9 ms) on this machine.
There is no cache: every Load pays interpreter discovery (`lua -v`) and startup.
The example comes from `luaconfig.Example`; the `examples/` directory is validated
separately by `tests/examples`, so this benchmark touches no repo or user config.

## Draft and prompt history (new)

| Benchmark                                  |                      ns/op |          B/op |  allocs/op |
| ------------------------------------------ | -------------------------: | ------------: | ---------: |
| `BenchmarkPersistDraftSave/1KB`            |                      6,183 |         2,617 |         21 |
| `BenchmarkPersistDraftSave/100KB`          |                     55,098 |       108,067 |         21 |
| `BenchmarkPersistDraftSave1000/1KB`        |  6,172,059 (6.17 µs/write) |     2,663,930 |     21,000 |
| `BenchmarkPersistDraftSave1000/100KB`      | 58,331,056 (58.3 µs/write) |   108,051,737 |     21,003 |
| `BenchmarkPersistDraftLoad/1KB`            |                    138,087 |       595,124 |      1,664 |
| `BenchmarkPersistDraftLoad/100KB`          |     2,151,318,864 (2.15 s) | 1,480,647,736 | 35,911,679 |
| `BenchmarkPersistPromptHistoryLoad1000`    |                    220,067 |     1,091,132 |      2,218 |
| `BenchmarkAppPromptHistoryWrite1000`       |                     57,104 |        97,090 |         18 |
| `BenchmarkAppPromptHistorySaveCommand1000` |                     69,442 |       135,366 |         23 |
| `BenchmarkAppPromptHistoryLoad1000`        |                    105,053 |       222,459 |      1,019 |

Save and prompt history meet the <5 ms target. **100 KB draft load fails
badly**: `textarea.cursorLineNumber` is rebuilt repeatedly while restoring the
saved cursor, so 3,200 lines cost 2.15 s and 35.9 M allocs. 1 KB is 138 µs.
Saving is unaffected (55 µs per 100 KB).

## FTS transcript search (new)

10k/100k rows via `store.SearchTranscripts` (exact count + bounded ranking +
page snippets). Target is <50 ms per query.

| Rows | Query                     |      ns/op |   B/op | allocs/op |
| ---: | ------------------------- | ---------: | -----: | --------: |
|  10k | common (`streamed`)       | 18,949,930 | 41,387 |       976 |
|  10k | rare (`needlemarker`)     |  1,280,538 | 40,459 |       972 |
|  10k | phrase (`"streamed row"`) | 22,341,688 | 40,672 |       995 |
|  10k | filtered cwd              |  6,233,621 | 41,046 |       973 |
|  10k | phrase + filtered cwd     |  8,630,846 | 40,733 |       997 |
|  10k | no match                  |     85,150 |  2,226 |        44 |
|  10k | sessions grouped          | 18,557,462 | 24,238 |       650 |
| 100k | common                    | 25,803,711 | 41,097 |       974 |
| 100k | rare                      |  4,601,640 | 40,685 |       973 |
| 100k | phrase                    | 40,491,866 | 41,295 |       995 |
| 100k | filtered cwd              | 28,855,800 | 40,692 |       972 |
| 100k | phrase + filtered cwd     | 41,223,157 | 40,916 |       997 |
| 100k | no match                  |     95,812 |  2,226 |        44 |
| 100k | sessions grouped          | 22,589,254 | 23,998 |       649 |

Every shape is below the 50 ms target at 100k rows, including phrase and the
cwd filter (before: 75 ms and 184 ms). The wins came from three query changes:

- `cwd_key` is an indexed FTS column holding `hex(cwd)`. Hex is injective and
  tokenizes to one alnum term, so the cwd is part of MATCH and intersects with
  the body doclist before bm25. The previous JOIN probed `teams` for every
  matched row. A team move rewrites that team's `cwd_key` rows; the migration
  rebuilds the FTS table once (+~5 MB per 100k rows, ~15% of the FTS index).
- bm25 runs inside the bounded `recent` CTE instead of in an outer MATCH, which
  previously scored every match before the rowid join dropped all but 10k. The
  page's columns and snippet come from a second query constrained to the page's
  rowids.
- The exact COUNT runs concurrently with ranking, so phrase position counting
  does not add to the rank latency. `SearchSessions` groups a bm25-computed CTE
  and fetches snippets for the returned page only.

Trade-offs: a search is now three statements instead of two (+~13 KB and
~200 allocs), and the no-match fast path pays the concurrent-query setup
(~100 µs, still negligible).

## Compaction (new)

1,000-message history (~100k tokens), fake in-process summary provider.

| Benchmark                                |   ns/op |      B/op | allocs/op |
| ---------------------------------------- | ------: | --------: | --------: |
| `BenchmarkAgentContextEstimate1000/cold` | 198,702 | 1,331,181 |     4,812 |
| `BenchmarkAgentContextEstimate1000/warm` |   28.51 |         0 |         0 |
| `BenchmarkAgentCompact1000`              |  46,815 |   370,654 |       525 |

The cold estimate walks 1,000 messages once (char counts + prefix sums); warm
calls are O(1). `Compact` includes boundary selection, summary input assembly,
the fake provider round-trip, marker creation and applying the result.

## Kernel and existing benchmarks (refreshed)

| Benchmark                                  |       ns/op |        B/op |  allocs/op |
| ------------------------------------------ | ----------: | ----------: | ---------: |
| `BenchmarkKernelToolEvents` (10k events)   |   1,968,459 |     230,633 |     19,754 |
| `BenchmarkKernelSettle`                    |     340,556 |      23,162 |        590 |
| `BenchmarkKernelSnapshot100Agents`         |     310,078 |     328,697 |      2,011 |
| `BenchmarkKernelInbox` (50)                |     173,714 |      39,518 |        786 |
| `BenchmarkTimeline10kRender`               |       7,256 |       1,248 |         24 |
| `BenchmarkAgentsOverview50Render`          |      38,695 |       4,888 |        110 |
| `BenchmarkOutputNew100k`                   |   5,925,128 |   4,028,080 |      7,697 |
| `BenchmarkOutputOpen10k`                   |     832,577 |     539,635 |      2,377 |
| `BenchmarkOutputSearchTyped10k`            |   2,408,694 |     154,296 |      1,268 |
| `BenchmarkTranscriptViewportTool10kCold`   |     289,661 |     337,459 |        146 |
| `BenchmarkTranscriptViewportTool10kCached` |     160,319 |       4,649 |         80 |
| `BenchmarkTranscriptViewportMixed500`      |     589,389 |      10,608 |      1,388 |
| `BenchmarkTranscriptViewportUser2000`      |     180,575 |       4,655 |         80 |
| `BenchmarkTranscriptAppendBlock`           |     474,071 |      12,551 |      1,940 |
| `BenchmarkMarkdownRender1KB`               |   2,255,513 |   1,451,942 |    123,736 |
| `BenchmarkMarkdownRender10KB`              |  20,198,702 |  12,489,749 |  1,119,180 |
| `BenchmarkMarkdownRender100KB`             | 197,081,555 | 126,733,885 | 10,823,035 |
| `BenchmarkMarkdownRenderHot1KB`            |       312.6 |       2,176 |          2 |
| `BenchmarkMarkdownRenderHot10KB`           |       2,137 |      19,072 |          2 |
| `BenchmarkMarkdownRenderHot100KB`          |      17,531 |     188,416 |          2 |
| `BenchmarkDiffRender5k`                    |  20,288,802 |   4,006,278 |    177,687 |
| `BenchmarkDiffPreview5k`                   |     274,576 |     370,156 |      7,974 |
| `BenchmarkFindSearch10k`                   |   7,021,687 |   1,596,229 |     30,632 |
| `BenchmarkFindSearchAndHighlight10k`       |  12,303,006 |   7,534,851 |     71,868 |
| `BenchmarkExportWrite1000Blocks/text`      |     539,298 |     324,792 |      1,714 |

The package-local cold `BenchmarkOutputOpen100k` is ~6.7 ms: opening 100k lines pays one sanitize/copy pass, not eager wrapping. Kernel tool events now sustain ~5.1 M events/s in the 10k-event burst
(`period/10,000`), consistent with the coalescing `statusWriter` (one SQLite
transaction + one publish per dirty agent per 150 ms). Timeline and overview
virtualization cut the old 117.6 ms / 1.12 ms frames to 7.3 µs / 38.7 µs.
Output, tool-body caching, text export and hot markdown all improved by
orders of magnitude versus the previous baseline.

## Hotspots (current)

|   # | Observation                                                                                     | Evidence                                                     |
| --: | ----------------------------------------------------------------------------------------------- | ------------------------------------------------------------ |
|   1 | Phrase searches still pay exact FTS5 position counting; ranking and the cwd filter are bounded. | 100k phrase 40 ms, common 26 ms                              |
|   2 | 100 KB draft load restores the cursor through repeated `cursorLineNumber` walks.                | 2.15 s, 35.9 M allocs; 1 KB 138 µs                           |
|   3 | Diff render styles/truncates every line even though ~40 are visible.                            | 5k: 20.3 ms, 177k allocs; preview 275 µs                     |
|   4 | Cold glamour markdown still scales linearly; every new width/document pays full cost.           | 100 KB 197 ms/127 MB; hot cache 17.5 µs                      |
|   5 | App search query edits still run one find pass over every cached plain line.                    | 3.55 ms/edit on the 2k+10k-tool fixture; search-only n 28 µs |
|   6 | First transcript search is one cold render of the whole feed (now parallel).                    | 78.5 ms, ~264 MB on 2k mixed blocks                          |
|   7 | `find.State` search over 10k lines is separate from search's already-stripped cache.            | 7.0 ms search, 12.3 ms with highlight                        |
|   8 | Grant matching scans 50 grants linearly; the smart path approaches the 10 µs budget.            | 7.5 µs/decision with grants, 13.4 µs isolated match          |
|   9 | Viewport mixed frames and appends still churn cache entries in long sessions.                   | 589 µs mixed500, 474 µs append                               |
|  10 | Output search reindexes 10k lines on every keystroke (improved but still per-key).              | 2.41 ms/keystroke                                            |
|  11 | 10k expanded tool body is fast when cached; a cold width renders all body lines once.           | 290 µs cold, 160 µs cached, 208 µs app warm frame            |
|  12 | Help dialog rebuilds all sections every frame.                                                  | 1.39 ms render vs 0.31 ms settings                           |

## Optimization candidates (ranked)

| Rank | Change                                                                                                                          | Expected win                               |
| ---: | ------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------ |
|    1 | Restore the draft cursor in one pass (or store a rune offset and avoid `SetHeight`/`cursorLineNumber` per row); cap draft size. | 2.15 s → sub-ms for 100 KB                 |
|    2 | Virtualize diff rendering: style only the visible window and cache hunks.                                                       | 20.3 ms/177k allocs → visible slice        |
|    3 | Reuse the search plain-line cache for `find` and output search; debounce output reindex.                                        | 7–12 ms and 2.4 ms/keystroke → cached scan |
|    4 | Cache stable markdown segments / keep a per-document render for cold widths.                                                    | 197 ms cold 100 KB → warm path             |
|    5 | Avoid a full cold render on first search by warming visible blocks only, then the rest in the background.                       | 78.5 ms/264 MB first search                |
|    6 | Index grants by tool (and optionally prefix) instead of scanning all grants.                                                    | 50 grants: 7.5–13.4 µs → <1 µs             |
|    7 | Reduce viewport cache churn / batch appends in long sessions.                                                                   | 589 µs frames, 474 µs appends              |
|    8 | Render help sections from a cached static tree.                                                                                 | 1.39 ms → settings-like 0.31 ms            |
|    9 | Cache output search's stripped lines and match spans per query prefix.                                                          | 2.41 ms/keystroke → one pass               |
|   10 | Phrase COUNT stays exact by contract; an approximate-total API would let it skip ~9 ms of FTS5 position work.                   | 100k phrase 40 ms → ~30 ms                 |

## Notes

| Item                | Note                                                                                                                                                                                                                                                     |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| App benchmarks      | New `AppShell*`/`AppDialogs*`/`AppSearch*` benchmarks run in the default suite (no tag). The older `app_bench_test.go`, `search_bench_test.go` and `modal_layout_bench_test.go` remain behind `//go:build appbench` and are not part of the default run. |
| Search before/after | perf-search's tagged fixture measured 53.32 → 3.73 ms/edit, 49.61 ms → 28 µs for n, 514 → 78.5 ms first search. Our larger fixture: 64.86 → 3.55 ms/edit, 65.91 ms → 0.389 ms for n+frame.                                                               |
| Modal before/after  | perf-modal's one-pass layout is in `internal/tui/app/modal.go`; `BenchmarkAppShellModalRendersPerFrame` is 1.000 renders/frame.                                                                                                                          |
| Compaction          | `agent.ContextEstimate`/`Compact`/`UndoCompaction` landed; selection helpers remain unexported, so `Compact` is the public selection benchmark.                                                                                                          |
| Lua                 | Every test skips cleanly when Lua 5.5 is absent. No interpreter cache exists.                                                                                                                                                                            |
| No thresholds       | Use these numbers for before/after comparisons, not CI failures.                                                                                                                                                                                         |
| Shared tree         | Concurrent agents were landing optimizations during this run; re-measure before comparing unrelated branches.                                                                                                                                            |
