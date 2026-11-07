# Benchmarks

Baselines only; there are no thresholds. Each benchmark is a normal `go test`
benchmark with `-benchmem`, so `ns/op`, `B/op` and `allocs/op` are the metrics.

## Commands

| Task | Command |
| --- | --- |
| All new benchmarks | `go test -bench . -benchmem ./tests/bench ./tests/store` |
| Full test tree (when the tree builds) | `go test -bench . -benchmem ./tests/...` |
| UI smoke | `go test -run TestBenchSmoke ./tests/bench` |
| Store smoke | `go test -run TestBenchStoreSmoke ./tests/store` |
| App composition (build tag) | `go test -tags appbench -bench BenchmarkApp -benchmem ./tests/bench` |
| One benchmark | `go test -bench BenchmarkMarkdownRender10KB -benchmem -run '^$' ./tests/bench` |

`TestBenchSmoke` runs one pass of every expensive render/search/export path
(≈1.1 s) and `TestBenchStoreSmoke` seeds 1,000 conversations (≈0.04 s).

## Profiles

| Profile | Command |
| --- | --- |
| CPU | `go test -bench BenchmarkMarkdownRender100KB -benchmem -run '^$' -cpuprofile /tmp/cpu.out ./tests/bench` |
| Memory | `go test -bench BenchmarkTimeline10kRender -benchmem -run '^$' -memprofile /tmp/mem.out ./tests/bench` |
| CPU top | `go tool pprof -top -nodecount=20 /tmp/cpu.out` |
| Alloc top | `go tool pprof -sample_index=alloc_space -top -nodecount=20 /tmp/mem.out` |
| Browser UI | `go tool pprof -http=:0 /tmp/cpu.out` |
| Store CPU | `go test -bench BenchmarkStoreListConversationsPageSearch -benchmem -run '^$' -cpuprofile /tmp/store.out ./tests/store` |

## Environment

| Key | Value |
| --- | --- |
| Date | 2026-11-07 |
| CPU | AMD Ryzen 7 9800X3D 8-Core (16 logical CPUs) |
| OS | linux/amd64 |
| Go | go1.27.3 |
| `GOMAXPROCS` | 16 (benchmark suffix `-16`) |
| Benchtime | default 1 s |

## Baseline

### Transcript viewport

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `ViewportUser2000` | 76,404 | 35,312 | 120 |
| `ViewportUser2000Cold` | 127,513 | 55,004 | 627 |
| `ViewportMixed500` | 230,463 | 23,436 | 1,398 |
| `ViewportTool10kCold` | 24,478,687 | 5,442,555 | 120,132 |
| `ViewportTool10kCached` | 88,113 | 9,495 | 82 |
| `ViewportAnchored` | 67,462 | 7,167 | 81 |
| `ViewportResize` | 960,887 | 474,790 | 43,621 |
| `ViewportSelectionReveal` | 69,766 | 7,143 | 81 |
| `ViewportHighlightActive` | 100,805 | 55,430 | 288 |
| `StreamingTool` | 123,410 | 35,339 | 688 |
| `AppendBlock` | 397,434 | 126,534 | 9,933 |

### Markdown

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `Render1KB` | 2,498,493 | 1,516,115 | 123,811 |
| `Render10KB` | 22,180,788 | 12,908,246 | 1,119,754 |
| `Render100KB` | 200,363,070 | 129,464,312 | 10,828,331 |
| `Streaming/Append32B` | 17,578,947 | 11,237,148 | 918,804 |
| `Streaming/Append512B` | 17,782,696 | 11,264,172 | 923,930 |
| `Streaming/Append4096B` | 18,096,136 | 11,408,478 | 943,387 |

### Find

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `Search10k` | 7,151,073 | 1,611,559 | 30,635 |
| `Search10kLongQuery` | 7,134,539 | 1,680,429 | 22,457 |
| `Search10kNoMatch` | 6,558,562 | 812,192 | 16,993 |
| `SearchAndHighlight10k` | 11,030,966 | 7,588,264 | 71,878 |
| `Next` | 5.838 | 0 | 0 |
| `Spans` | 23.34 | 3 | 0 |

### Output viewer

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `New10k` | 15,992,962 | 20,844,895 | 163,204 |
| `New100k` | 158,834,377 | 215,499,424 | 1,631,646 |
| `Open10k` | 28,141,541 | 30,629,210 | 296,318 |
| `Render10k` | 161,880 | 30,954 | 1,000 |
| `Render100k` | 163,089 | 30,961 | 1,000 |
| `Page10k` | 162,183 | 30,938 | 999 |
| `SearchTyped10k` | 57,798,138 | 20,553,373 | 220,716 |

### Agents view

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `Overview50SetRender` | 1,145,508 | 267,883 | 7,620 |
| `Overview50Render` | 1,120,255 | 224,759 | 7,433 |
| `Timeline10kSetEntries` | 1,722,615 | 966,840 | 4 |
| `Timeline10kRender` | 117,557,588 | 25,367,078 | 698,029 |

### Diff

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `Parse5k` | 166,815 | 1,065,946 | 121 |
| `Render5k` | 19,780,636 | 3,984,133 | 167,643 |
| `Preview5k` | 183,070 | 370,384 | 7,935 |

### Export

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `Write1000Blocks/markdown` | 2,151,142 | 4,162,236 | 10,838 |
| `Write1000Blocks/html` | 2,220,160 | 4,858,222 | 12,945 |
| `Write1000Blocks/text` | 178,802,760 | 110,712,889 | 10,436,538 |

### App composition

Measured from a clean `git archive HEAD` copy because the working tree's
`internal/tui/app` was mid-refactor. Re-measure with the tagged command when the
tree builds.

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `AppCompositionRender` | 583,155 | 149,840 | 3,104 |
| `AppCompositionRender100` | 57,707,836 (577,078 ns/frame) | 14,900,413 | 311,351 |

### Store / session queries

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `ListConversationsPage` | 245,822 | 40,176 | 674 |
| `ListConversationsPageSearch` | 363,910 | 41,584 | 713 |
| `CountConversations` | 237,015 | 656 | 21 |
| `TranscriptAppend` | 10,195 | 879 | 24 |
| `TranscriptRead` (1,000 rows) | 397,738 | 170,098 | 3,780 |
| `LastTranscriptSeq` | 4,754 | 592 | 20 |

## Hotspots

| # | Observation | Evidence |
| ---: | --- | --- |
| 1 | `Timeline.Render` builds every entry line before slicing the window. | 10k entries: 117.6 ms, 25.4 MB, 698k allocs/frame |
| 2 | Glamour markdown cost scales linearly and allocates heavily. | 1 KB: 2.5 ms; 10 KB: 22 ms; 100 KB: 200 ms, 129 MB |
| 3 | Streaming prose re-renders the whole document per append; delta size barely matters. | 8 KB base + 32 B: 17.6 ms, 11.2 MB |
| 4 | Text export renders every block through the viewport path and keeps ANSI temporarily. | 1,000 blocks: 178.8 ms, 110.7 MB, 10.4M allocs |
| 5 | Output viewer lays out all lines eagerly, then lays out again for the real width. | 100k lines: 158.8 ms, 215.5 MB; open adds 28 ms at 10k |
| 6 | Output search reindexes the whole buffer on every keystroke. | six characters over 10k lines: 57.8 ms, 20.6 MB |
| 7 | Expanded tool rendering styles all 10k body lines although ~40 are visible. | cold 24.5 ms, 120k allocs; cached frame 88 µs |
| 8 | Diff rendering styles and truncates every line on every call; preview still copies the body slice. | 5k lines: 19.8 ms, 167k allocs; preview: 183 µs, 370 KB |
| 9 | Transcript cache pruning allocates/sorts stale entries once the cache is over its limit. | `AppendBlock`: 397 µs, 9.9k allocs/frame in a long session |
| 10 | Overview renders all 50 rows each frame, not just the visible window. | 1.12 ms, 7.4k allocs/frame |
| 11 | Warm output frames allocate ~25 objects per visible row (styles/gutter/truncate). | 40 rows: 1,000 allocs, 31 KB |
| 12 | SQLite page query is ~0.25 ms; LIKE search adds ~0.12 ms at 4k transcript rows. | 245.8 µs page, 363.9 µs search |

## Optimization candidates (ranked)

| Rank | Change | Expected win |
| ---: | --- | --- |
| 1 | Virtualize `Timeline.Render`: render only entries intersecting the visible window. | 117.6 ms → sub-ms per frame at 10k |
| 2 | Stop re-rendering full prose on every streaming delta; cache stable markdown segments or throttle harder. | 17.6 ms per 8 KB append → partial render |
| 3 | Make the output viewer windowed/lazy: wrap only visible lines and re-layout only on width change. | 100k open: 158.8 ms/215 MB → visible slice |
| 4 | Render only the visible slice of an expanded tool body (split/cache body lines by width). | 24.5 ms cold 10k tool → ~0.1 ms |
| 5 | Incremental/debounced output search with a stripped-line cache; prefilter before regex. | 57.8 ms per six keystrokes → one pass |
| 6 | Cache diff hunks/rendered lines; avoid copying the full body for preview. | 19.8 ms 5k render → visible/preview slice |
| 7 | Export text from source text, not ANSI viewport renders. | 178.8 ms/110 MB → markdown-like cost |
| 8 | Replace transcript cache prune sort-per-frame with an O(1) LRU/ring or prune every N frames. | 9.9k allocs/frame in long sessions |
| 9 | Render only visible overview rows and reuse gutter/name styles. | 1.1 ms/7.4k allocs → visible rows |
| 10 | Reduce warm output-frame style allocations by caching gutters and number strings. | 1,000 allocs per 40-row frame |
| 11 | Add FTS or an indexed prefix for conversation search if transcript history grows. | 364 µs search at 4k rows |

## Notes

| Item | Note |
| --- | --- |
| App build tag | `app_bench_test.go` and `TestBenchAppSmoke` use `//go:build appbench` because `internal/tui/app` was being edited concurrently. They are excluded from the default suite. |
| App baseline source | Clean `git archive HEAD` (`3a10179`) plus `tests/bench/`; the working tree package did not compile at measurement time. |
| Smoke scope | `TestBenchSmoke` covers transcript, markdown, find, output, agentsview, diff and export. Store and app have their own smoke tests. |
| Streaming pump | Not benchmarked: `newPump` is unexported and production files were out of scope. |
| No thresholds | CI should not fail on these numbers; use them for before/after comparisons. |
