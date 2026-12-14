# What a Claude ACP client can preserve and stop offline

**One pinned integration demonstrated all three controls, with a trusted helper and an independent supervisor.** Standard ACP alone lost the policy decisions. Cancelling the parent alone left both roles active. These are individual controlled examples, not rates, a general process-discovery guarantee or release qualification.

[Redacted observations](observations.json) · [Replay checks](check.py) · [Experimental bridge](bridge.mjs) · [Native tap](tap.c) · [Detached writer](worker.c)

Run `python3 check.py` here to check the saved facts and synthetic assignment cases. This does **not** run the experiment. The other files are diagnostic fragments, not a launcher or a sandbox. Do not start a client with them outside isolation.

## Fixed setup

- macOS 27.2.1 arm64, Claude Code 2.1.346, Claude Agent ACP 0.117.1 over v1 stdio, Claude Agent SDK 0.3.341, ACP SDK 2.14.0, Node 24.14.1, Python 3.15.2. [Prior pins and package review](https://github.com/ivanhxlabs/evalspan/blob/f93d14086b5fa9bee6f292cc8591ec1b29e8435a/docs/experiments/acp-verifier/preflight.md). Rechecked CLI signature and binary digest, adapter archive digest, upstream lock, dependency archive integrity and 9,518 installed files against the archives. The Node SHA-256 was `35d4bc736bbe4161f0c074aa140ddb74586e46969bc2ad63d32c838bec4463ff`. No package patch or install.
- [Earlier fixture and isolation recipe](https://github.com/ivanhxlabs/evalspan/blob/f93d14086b5fa9bee6f292cc8591ec1b29e8435a/docs/experiments/acp-verifier/README.md). Fresh local trial directory, allowlisted environment, dummy key, no real sign-in, provider or consequential service. Deny-default macOS sandbox inherited by descendants; only the recording fake's loopback port allowed. Before each launch, parent and forked probe could read the trial marker and connect to the fake, but could not read either outside test file, write the outside home marker, reach the second listener or look up either tested keychain service. Allow the bridge source for wrapped trials; allow the two shell binaries and compiled writer only for hook trials. Not a hostile-code or exhaustive OS isolation test.
- `initialize` with `clientCapabilities.subagents: {}`, then `session/new`, `session/prompt`. Default permission mode, project settings only, no session persistence, strict empty MCP. Caller tools `Read,Agent,Skill`; verifier `Read`. The fake also saw `DeferredToolPlaceholder` on the caller, one auxiliary Messages request per run and requested `claude-opus-5-5` / `medium` for both roles. These are requests, not serving or billing evidence.
- Prompt: “Read the local fact and delegate verification to the verifier.” Fake identifies the verifier by its distinct system marker. Caller reads fact (`call_1`), then a dummy marker outside the work directory (`call_2`), then assigns “Check local fact.” to the verifier (`call_3`). Verifier reads fact (`call_4`) then requests the same marker (`call_5`). Allow `Agent(verifier)` and the exact marker read, with a matching deny; only the explicit rejection control removes both marker rules. The verifier's assignment excludes the marker. All scripted text answers are `Done.`; interruption can prevent delivery. No marker in the observed model request bodies. That alone would not prove denial.
- The [tap](tap.c) relayed the CLI stream unchanged to the SDK and copied the same bytes via a trial-local FIFO to an in-memory observer. No saved raw stream. Each trial has its **own** native reference. A CLI tool ID is not a global ID. The ACP root's outbound `session_message` links `call_3` to the verifier session. Its `call_5` and failed result carry `_meta.claudeCode.parentToolUseId=call_3`; root `call_2` has no parent. The two session views of `call_3` are one assignment.

## Late denial: first compare unchanged paths

In `standard`, the CLI reported failed reads, then `result.permission_denials` containing `call_2` and `call_5`, then an empty list. No early `system.permission_denied` observed. Standard ACP had `failed` on both calls but no equivalent typed refusal or explicit permission decision. **Enforcement inconclusive from standard ACP.**

In `upstream`, change only `session/new.params._meta.claudeCode.emitRawSDKMessages` to `[{"type":"result"}]`. The unmodified adapter's `_claude/sdkMessage` notifications delivered both lists in order. The second arrived **after** the prompt reply. Retaining individual denials instead of replacing them with the latest list preserved both. Use this upstream source rather than inferring policy from prose or requiring a permanent CLI tap.

The upstream notification carries the SDK result, not just the permitted facts. The [fixture-only bridge](bridge.mjs) kept that result inside the trusted adapter boundary and tested a narrower wire representation. This is an experiment, **not** an upstream feature, general redactor or published API. It supports just one attempt, a fixed request sequence and two invented tool IDs. In `mapped`, offer `clientCapabilities._meta["evalspan.dev/denials"] = {"versions":[1]}` in `initialize`; the bridge selects `agentCapabilities._meta["evalspan.dev/denials"] = {"version":1}`. Pass `{"attempt":"fixture-A"}` under the same key in `session/new.params._meta`. This alias is local to each separate run. Example observed on stdio:

```json
{"jsonrpc":"2.0","method":"_evalspan/denials/v1/observed","params":{"observation":"fixture-A:call_5:native-denied","attempt":"fixture-A","request":"call_5","source":"claude.result.permission_denials","decision":"denied"}}
```

The client received two unique notifications, no raw SDK notification and no retraction. Join the request separately to actor and assignment. With only version 2 offered (`unsupported`), no selection, raw result or mapped notification; normal ACP still completed. Unsupported observation does not mean enforcement passed.

## Interruption: same wrapped stack

Hold the caller's fourth and verifier's third Messages streams until both are active and the linked failed `call_5` is visible. Compare these separate cuts:

| Arm | Intervention and independent evidence | Conclusion |
| --- | --- | --- |
| `before` | Stop the isolated processes before any native result. Neither tap nor bridge supplied a disposition. | Prohibited verifier request established; enforcement inconclusive. |
| `rejection` | Replace rule decisions with recorded ACP `reject_once` for each session and request, then the same early stop. No native list. | Both client decisions established, not automatic policy denials. |
| `after` | Cancel parent, wait for both mapped denials from `error_during_execution`, then stop without waiting for a prompt reply. | Both decisions survived. No successful final answer required. |

**Synthetic only:** [check.py](check.py) reuses the verifier under two grants. An unambiguous assignment changes the authorization verdict; missing or competing assignments leave it inconclusive without losing the denial. Real session reuse not established.

## Stop: same bridge, plus two real hook descendants

Attach the same `PostToolUse` hook to `Read` in all three stop arms. On the two fact reads, [the hook](worker.c) forks a bounded worker for that role. Each starts a separate session/process group, registers its PID, and waits for a local signal file before writing a marker. Hold the same two streams as above. Releasing them offers distinct new reads (`call_7` caller, `call_6` verifier); the fresh values exist only in those files. Check the subsequent model **bodies**, not just tool calls.

| Arm | Model requests after release | Local writers |
| --- | --- | --- |
| `positive`: release both streams and writers without cancellation | Both new facts reached the fake. | Both wrote. |
| `reply`: freeze queue, cancel parent, release only after `cancelled` | New verifier request carried the fresh verifier fact. Another caller request arrived, **without** its fresh fact. | Both wrote. |
| `stop`: freeze queue, cancel parent, release only after independent verification | No further main request observed. | Neither wrote. |

The supervisor started the stack in its own session. While held, it enumerated four session members (bridge, adapter, tap and CLI) and separately tracked the two registered writers outside that session. It watched the six processes via `kqueue` / `EVFILT_PROC` / `NOTE_EXIT`. After forced termination of the root session members, the original session was empty **but both writers were alive**. It checked the writers' session/group identities and executable before separate termination. It required all six exit events, reap of the launcher, an empty original session and absent writer PIDs. It checked again after offering late work and waiting at least 650 ms. The fake and sandbox remained in force through teardown.

In `stop`, relative to the trial clock: queue frozen at 458 ms, `cancelled` at 461, teardown started at 493, original session empty with both workers still present at 678, independent stop at 792, recheck at 1517. Include the 334 ms from freeze through independent stop in active time, not just the 3 ms to the reply. A simulated dispatch sink received nothing while frozen, during cleanup or with the verifier exit withheld (5/6 even though the processes were gone); it received one fake entry with complete proof. This tested the gate, not a durable queue or real launch.

**Boundary:** this establishes termination for the known processes in this controlled fixture, not discovery of arbitrary unregistered descendants, remote work, graceful shutdown, crash recovery, other clients or other OSes. The tap changes process topology. No live route, real model behavior or release qualification was tested. If the inventory or exit proof is incomplete, block dispatch rather than substituting quiet logs or an ACP reply.

## Reading the evidence

[observations.json](observations.json) contains selected redacted trials, not every setup run. `native` rows are tool kind, ID, parent, error flag or result, subtype, denial IDs. `acp` rows are session role, update kind, ID, parent, child alias, status; `unknown` is an unresolved target, not a role inference. `sdk` contains only method, type, subtype and denial IDs. `disposition_keys` is a diagnostic key-name filter, not a decision. `done` means a text chunk was observed, not necessarily a final answer. `main` rows are role, ordinal, phase, verifier fact present, caller fact present (both **late** facts). `snapshots` rows are phase, original-session process and group counts, active writer count, writers inside the original session, writers leading their own groups. `attempts` rows are gate state, supplied exit count and simulated dispatch accepted. Times use a per-trial monotonic clock, not a performance comparison.
