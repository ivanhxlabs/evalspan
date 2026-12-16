# Which JavaScript-compatible regex engine can a Go bundle use for the reference suite?

Evidence for [the ticket of the same name](https://github.com/ivanhxlabs/evalspan/issues/87). A decision-only experiment, not product code.

**Answer: `github.com/dlclark/regexp2/v2` v2.14.0 in ECMAScript mode.** It compiles all 965 regex checks and all 297 tool-input patterns in the suite, matches Node on all 79 invented inputs, and stops a runaway search. It is pure Go, MIT licensed and has no dependencies of its own. Go can stay the implementation language.

## Results

Go 1.27.5, `CGO_ENABLED=0`, Node 24.14.1 as the reference. macOS arm64 with network access denied; compile and sample checks repeated for the two finalists in an Ubuntu 26.04 arm64 container with no network.

| Engine | Regex checks compiled | Invented inputs matching Node | Runaway search, 500 ms limit | Added modules |
|---|---:|---:|---|---:|
| Go `regexp` | 506 / 965 | 34 / 79 | cannot run away; rejects lookaround | 0 |
| regexp2 v1.12.0 | 965 / 965 | 68 / 79 | stopped at about 610 ms | 1 |
| **regexp2 v2.14.0** | **965 / 965** | **79 / 79** | **stopped at about 610 ms** | **1** |
| goja `9017140e7b25` | 965 / 965 | 79 / 79 | **not stopped** by its interrupt; uses regexp2 v2 internally | 5 |
| regonaut v0.0.1 | 4 or 5 patterns never finished, even on empty input | 79 / 79 | no time limit in its API | 1 |
| modernc QuickJS v0.28.0 | 965 / 965 | 79 / 79 | stopped at 500 ms | 9 |

- Compiling is not matching. regexp2 v1 compiles everything, then gets line ends, `\b` beside accented letters, `/i` folding and repeated captures wrong.
- The sample covers lookahead, lookbehind, multiline, separate flags, exact counts, empty matches, emoji, U+FFFF, backreferences and legacy escapes.

## regexp2 v2 against QuickJS on the suite's patterns

Every distinct pattern and flag pair (786) ran on one invented trace. The two engines were compared with each other, **not with Node**. 2 s limit unless noted.

| Trace | regexp2 backtracking limit | Same matches | Different | Either engine hit a limit |
|---|---|---:|---:|---:|
| 200 KB | none | 764 | 0 | 22 |
| 2 MB (5 s limit) | default, 100,000 | 736 | 0 | 50 |

- The default backtracking limit made 28 patterns fail on 2 MB. 1,000,000 did not help; 10,000,000 cleared all 28, with a process peak near 470 MB across the whole run.
- With that limit, 20 patterns still timed out on 2 MB. Only one of them targets trace text; the rest are written for answers and files, which are far smaller.
- Slow rescanning patterns are not specific to these engines: an invented one takes Node about 4 s on 50 KB ([`quadratic.mjs`](quadratic.mjs)).

## Why not QuickJS

It is a real JavaScript engine and the fallback if regexp2 proves wrong. It adds about 3.5 MB to the binary instead of 1.2 MB, and it pins `modernc.org/libc` v1.83.0 while the chosen SQLite driver, v1.64.0, pins v1.80.1 and its docs ask for that exact version.

## How it must be called

- Convert input to UTF-16 code units and pass them as runes. Rewrite any character above U+FFFF in a pattern as its two `\u` escapes. Otherwise counts and `.` differ from JavaScript on emoji.
- Do not add the `u` flag. Three suite patterns are invalid with it.
- Set both a time limit and an explicit backtracking limit.

## The U+FFFF case is a YAML problem

All the engines that compile the suite accept the literal character. The YAML parser is what rejects it:

| Go YAML parser | Cases giving the same regex patterns as Node's `yaml` (of 240 with regex checks) |
|---|---:|
| `go.yaml.in/yaml` v3.0.6 and v4.0.0 | 239; both refuse the U+FFFF file |
| `github.com/goccy/go-yaml` v1.19.2 | 240 |

This checks parsed patterns only, not alias limits, duplicate keys or other safety rules.

## Limits

- Match positions were compared with Node only on the invented sample. For the suite's own patterns the evidence is compilation plus agreement between two independent engines on one invented trace.
- The suite's checks were not run on real answers, files or traces.
- x86-64 builds succeeded on both systems and were not run.
- regexp2 v2.14.0 was released on 2026-11-29 and describes ECMAScript support as a target, not full conformance.

## Reproduce

Modules came from `proxy.golang.org`, verified against `sum.golang.org`; all runs used `GOPROXY=off`.

    node extract.mjs <suite-repo> patterns.json     # private output, prints counts only
    node sample.mjs sample.json
    go build -o probe . && ./probe compile patterns.json && ./probe sample sample.json && ./probe slow
    KB=200 STACK=-1 ./probe big patterns.json
    ./probe yaml <suite-repo> patterns.json
