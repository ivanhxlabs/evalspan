# Can a supervisor stop the caller after a failed assignment?

**Not reliably in the tested configuration.** A supervisor watching Claude Code's output could interrupt it, but the client did not wait for the supervisor before dispatching again. The loopback server saw a new caller request even after the supervisor had observed the assignment error. This rules out relying on the tested observer for [the delegated subscription demonstration](https://github.com/ivanhxlabs/evalspan/issues/38). It does not rule out other client controls.

[Redacted observations](observations.csv) · [Decision question](https://github.com/ivanhxlabs/evalspan/issues/67) · [Earlier fixture and setup](https://github.com/ivanhxlabs/evalspan/blob/d5695e6d4b4b8e0f62f140dbf4ed8cf433d9b89d/docs/experiments/delegated-subscription/README.md)

## Did the fake receive a caller request after the Agent error?

Each cell counts **new requests**, one at most in each of four distinct fixtures: persistent verifier 401 or simulated quota 429, delegation first or after a caller Read. One recorded run per combination; not a reliability estimate. A dash means not tested.

| Agent batch hook | Observer only | Immediate kill | Kill after 100 ms | Kill after 3.5 s |
|---|---:|---:|---:|---:|
| Healthy stop | 0/4 | — | — | — |
| Absent | — | 0/4 | 4/4 | — |
| HTTP 503 | 4/4 | 0/4 | 4/4 | — |
| No reply, 3 s timeout | 4/4 | 0/4 | 0/4 | 4/4 |

The immediate kills came before the fake saw an Agent hook invocation, not after a demonstrated HTTP failure. With a 100 ms delay the unresponsive hook was actually pending when the supervisor stopped the group. With 3.5 s it had already disconnected, the caller had dispatched again and the process had exited. The injected delays are counterexamples, not timing guarantees.

## Repeating and reading the controls

- Use the earlier fixture's **offline** isolation, exact prompt, synthetic facts, unmodified macOS arm64 Claude Code 2.1.346 (same verified SHA-256), foreground verifier, eight turns and dummy bearer alone. No account, renewal, provider connection or actual inference. Use only a disposable home and clean environment. Deny by default, permit outbound connections only to the loopback fake. Before each launch require successful probe and fork checks for fixture access, blocked outside reads/writes, denied security service lookups and only the permitted listener reachable. Stop if unavailable. The extra `deny` fixture also recorded two native denials of dummy client-file reads and no marker in Messages bodies.
- As before, identify verifier requests by its distinct system marker. Answer every Messages request immediately, including any later caller request. Reject every verifier request in error fixtures. `early` omits the initial caller Read. Vary only the Agent `PostToolBatch` response: stop, HTTP 503, or leave **that hook alone** unanswered until the client disconnects. Other batches receive `{}`. `absent` removes the hook entirely.
- Run in a fresh process group. Independently read `stream-json`, match the caller's Agent tool ID and exact verifier assignment to the top-level tool result. On `is_error`, observe only (`off`) or send SIGKILL to the group immediately (`0`) or after the stated delay. No decision uses the fake's request log. In the CSV, `caller` and `verifier` entries are fake request receipts with response codes, `Agent` results are stream observations, and hook entries are separate HTTP observations. `already exited` means no process group at the delayed kill attempt. `-9` denotes termination by signal, not a CLI verdict. Reap the client, drain both pipes and check for group absence after at least 500 ms with the fake still listening. All groups were absent. This does not cover detached processes or remote work.
- Check actual Read results by ID and parent: `C` is the caller fact and `V` the assigned verifier fact. All four clean `bearer` controls kept both. In every failed assignment, the caller fact survived if read first; there was no verifier fact, so that check is **inconclusive**. Every unsignalled failure case produced terminal success and exit 0. No success claim follows from that exit.
- Every 401 fixture produced two verifier requests with the same dummy bearer before the Agent error, despite `API_MAX_RETRIES=0`; every 429 produced one. A same-route retry is not proof of refresh. The later caller request is distinct from any authentication recovery. This test establishes neither the actual billing route nor permission to run live.
