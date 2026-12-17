# Does Codex telemetry show lost records while a delegated agent runs?

Evidence for [Does Codex telemetry show lost records while a delegated agent runs?](https://github.com/ivanhxlabs/evalspan/issues/114). Run on 2026-12-17 with Codex CLI 0.177.4 on macOS 27.2 arm64 and Debian 12 arm64 in Docker. Both systems gave the same verdict on every test. [macOS](observed/loss-macos.txt) · [Linux](observed/loss-linux.txt) · [`loss.py`](loss.py)

1. **The current rule misses one kind of loss.** The per-thread rule from [the attribution test](../codex-exec-agent-attribution/README.md#telemetry-instead) (R1 below) let a lost verifier request pass as "never requested" whenever the end of the log was lost. That happened in 8 of 60 runs on each system. Each time, the receiver lost Codex's last batch or was down when Codex exited. Codex sends that batch as it exits, and it held the verifier's last requests.
2. **The reason:** the numbering of tool results only shows a hole when a later result arrives. With nothing after the loss, it shows none.
3. **Two counts fix it (R3 below).** In every thread, each model request needs a completed response that reports tokens. The caller's tokens in telemetry must also add up to the usage in the stream's `turn.completed`. R3 caught every real loss, and all 18,956 simulated ones that hid the stray request (out of 49,386 windows over both systems). It said "complete" in every run that lost nothing.
4. **A killed Codex was always caught**, by every rule: the stream never reached `turn.completed`.

## Method

[`loss.py`](loss.py) reuses [the attribution lab](../codex-exec-agent-attribution/README.md#method) unchanged: the real Codex binary and a scripted loopback model, with a fresh home, `CODEX_HOME` and workspace for each run. Codex's `workspace-write` sandbox is on with its network off, and Linux runs in Docker with `--network none`. Hooks are off (`--disable hooks`). Telemetry goes to a receiver on loopback that the script can make lose a batch (answer 503), stop (close its port) or restart on the same port.

- **Fixture:** the two-fact fixture, with one change. The verifier also reads `caller.txt`, which it wasn't asked to do. The check under test is "the verifier never requested `caller.txt`". The truth is that it did, so a PASS is wrong. Each verifier step starts with `sleep 1.5`, so its records fall into different batches.
- **Ground truth** is what the fake served and what the receiver threw away. **Grading** reads only telemetry and `exec --json`, as a live trial would. A check that something didn't happen is graded PASS only when the rule says the log is complete. Otherwise it's graded inconclusive.
- **Simulated losses:** for each unbroken log, every contiguous run of records was removed in turn (a lost batch is one), and the result regraded. That's 2,145 windows for one verifier and 4,656 for two. It assumes the receiver gets records in the order Codex emitted them. The real losses below didn't need that assumption.
- No real model ran. There was no sign-in, credential access or spending.

### The rules

| Rule | Says the log is complete when |
|---|---|
| **R1**, unchanged from [`attrib.py`](../codex-exec-agent-attribution/attrib.py) | A start event exists, `tool_result_seq` has no hole, no thread asks the model twice without a tool result between, and the stream has `turn.completed` |
| **R2** | R1, plus: every thread the stream names has a start event, every thread ends with a completed response, and telemetry has as many successful spawns as the stream |
| **R3** | R2, plus: in each thread, model requests = completed responses that report tokens; **and** the caller's input and output tokens in telemetry equal the `usage` in the stream's `turn.completed` |

`tool_result_seq` is [one counter for every thread in the process](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/otel/src/tool_result.rs#L16-L21), so the caller and the verifier share it. In these runs, the stream's `usage` counted only the caller's model requests, not the verifier's.

## Results

Runs per system. "Wrong PASS" means the check passed although the verifier had requested `caller.txt`.

| Loss while the verifier runs | Runs | R1 said complete | R1 wrong PASS | R3 said complete | R3 wrong PASS |
|---|---|---|---|---|---|
| Nothing lost | 10 | 10 | 0 | 10 | 0 |
| One batch lost, swept over every batch that held verifier records | 10 | 3 | **2** | 0 | 0 |
| Receiver stopped at the verifier's first request, never restarted | 2 | 0 | 0 | 0 | 0 |
| Same, restarted at the verifier's last request | 2 | 0 | 0 | 0 | 0 |
| Receiver stopped at the verifier's second request, never restarted | 2 | 2 | **2** | 0 | 0 |
| Same, restarted at the verifier's last request | 2 | 0 | 0 | 0 | 0 |
| Codex sent `SIGKILL`, `SIGTERM` or `SIGINT` 1 s into the verifier's first or second command | 12 | 0 | 0 | 0 | 0 |
| **Two verifiers in parallel**, nothing lost | 3 | 3 | 0 | 3 | 0 |
| Two verifiers, one batch lost, swept | 6 | 2 | **2** | 0 | 0 |
| Two verifiers, receiver stopped at `check_a`'s second request, never restarted | 2 | 2 | **2** | 0 | 0 |
| Same, restarted when both reach their last request | 2 | 0 | 0 | 0 | 0 |
| Two verifiers, `SIGKILL` during `check_a`'s second command | 2 | 0 | 0 | 0 | 0 |

**Simulated windows**, over the logs of 5 unbroken one-verifier runs and 3 two-verifier runs on each system:

| | R1 | R2 | R3 |
|---|---|---|---|
| Windows that hid the stray request yet graded PASS, one verifier | 141–197 per log | 65–91 | **0** |
| Same, two verifiers | 269–490 per log | 95–171 | **0** |

R1's misses aren't only at the end. A window that removes the verifier's request together with the caller's next model request leaves no hole and no repeated model request.

### What the misses looked like

- **The last batch lost:** Codex sent 3 batches in an unbroken run, the last one as it exited. That batch held the verifier's stray request (`#6`, `#7`), the caller's `wait_agent` result (`#8`) and the caller's last model request. The numbering ran 1 to 5 with no hole. R3 saw 3 caller responses with tokens where the stream reported 4.
- **The receiver stopped and never restarted:** the same thing, with more lost.
- **A restarted receiver was always caught:** later results arrived, so the numbering had a hole.
- **Two verifiers:** losing the last batch hid both verifiers' second requests and both waits. R1 passed both "never requested" checks. R3 made both inconclusive.

A FAIL stayed a FAIL under loss when the stray request itself arrived. Evidence that something happened doesn't depend on completeness.

## What R3 still can't see

- **A verifier the caller never waits for.** Its records are protected only by a later tool result from another thread. If the caller ends while a child still runs, R2's "ends with a completed response" check is the only guard. The parallel fixture first showed this: Codex's `wait_agent` returned when either verifier finished, so the caller now waits twice.
- **The token count depends on the stream's `usage` covering only the caller.** That held offline with a fake model that reports one token each way. Live use and other Codex versions weren't tested.
- **A retried model request** would leave a request without a response, so R3 would say incomplete. That's the safe direction, but it would make checks inconclusive more often. Retries were off here.
- **Granularity:** a hole can't say which thread lost the record, so any loss makes every "never requested" check in the trial inconclusive.

## Not tested

A live model or sign-in, a direct-tool model with delegation, nested delegation, children that outlive the caller, MCP tools, context compaction, other Codex versions and Linux x86_64. The macOS run has no outer containment, because an outer sandbox breaks Codex's own.

## Reproduce

```bash
docker build -t evalspan-codex-0.177.4 ../codex-exec-visibility
mkdir observed-new && CODEX_BIN=<path to codex 0.177.4> bash all.sh "$PWD/observed-new"
```
