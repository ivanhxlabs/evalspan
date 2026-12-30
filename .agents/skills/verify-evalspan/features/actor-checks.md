# Name the agent a check is about

A maintainer defines named agents in a plan (`defaults.agents` and `targets.<name>.agents`) with a `definition` file, an `allow` tool list and an optional `sha256` pin, then writes `actor` on checks (`"caller"` or a defined agent's name) so the caller's actions are never blamed on a delegated agent. EvalSpan records agent definition fingerprints at preview and re-checks them before launch, counts multiple copies of one agent together while reporting which copy made each request, keeps an agent that never ran from passing absence checks, isolates missing result or agent links to only the findings that depend on them, gates `tool: Agent` on `delegation` and `actor` on `agents`, supports `--agent` filtering on `preview`, `run` and `show`, and lifts a `plugin-evals` plugin block when a target lists an agent from that plugin.

## Sub-features

- `plan-agents` `defaults.agents` and `targets.<name>.agents` (target replaces defaults) taking `definition`, `allow` and optional `sha256` pin; fingerprints recorded at `preview`, archived with the batch, staged into the trial folder and re-checked before launch (rejecting post-preview edits or staged tampering as a `setup error` before launching the adapter).
- `actor-validation` `actor` on `tool_used`, `tool_order` and `regex` (`target: "last_message"`) accepts `"caller"` or an agent defined under `agents` on the target, rejects undefined agents (`plan_invalid`), and rejects `actor` on checks that read files (`file_exists` and `regex` with `target: "files"` or `target: {"source": "file", ...}`) and on `trace` (`case_invalid`).
- `caller-vs-verifier` caller requests never count toward a delegated actor's checks, delegated requests never count toward `caller` checks, and a refused verifier request still fails the verifier's check while being reported in `trial.refusals` with its agent ID and actor name.
- `multiple-copies` several verified copies of one defined agent (each linked by its own `agent` event with `id`, `name` and `createdBy` pointing to an earlier `Agent` request) are counted together, and both `finding.requests` and plain text (`seen` / `show`) identify which copy made each request.
- `never-ran-agent` an agent with no verified copy in the trial cannot pass an absence check (`tool_used` with `min: 0` and an upper `max` bound, or `regex` `not_contains`/`count:0` on `last_message`), returning `inconclusive`, while an unbounded `min: 0` (no `max`) still passes, a required `min >= 1` check still fails with coverage, and the same trial passes once the agent runs.
- `link-isolation` removing one `result` link (`missing: ["request"]`), one `request` agent link (`missing: ["agent"]`), or one `agent` creation link (`missing: ["createdBy"]`) turns only the findings that depend on that link `inconclusive` while leaving unrelated findings unchanged.
- `delegation-and-agents-caps` `tool: "Agent"` (in `tool_used` and `tool_order`) requires the `delegation` capability, and `actor` requires the `agents` capability; without `actor`, a tool check covers the whole trial and `last_message` reads only the caller's final answer even without `agents`.
- `agent-filter` repeatable `--agent NAME` filters `preview`, `run` (matching plan agent name, frontmatter `name`, or `caller`; OR across repeated `--agent`, AND with `--case`/`--target`/`--skill`/`--tag`, exiting 2 `selection_empty` on empty selection) and `show` (see [history-and-show.md](./history-and-show.md)), and is rejected on other commands such as `adapter list` (`invalid_flag`, exit 2).
- `plugin-agent-unblock` listing a plugin's actual agent definition file (matched by file identity) under `agents` lifts that `plugin-evals` case's `plugins` blocker and lists it under `includedAgents` in `preview`, while an unrelated copy outside the plugin stays blocked.

## How to get to it (user POV)

- Define `agents` under `defaults` or `targets.<name>` in a plan JSON file.
- Add `"actor": "caller"` or `"actor": "<agent>"` on checks in a native suite JSON file.
- `evalspan [--json 1] preview PLAN [--agent NAME]...`
- `evalspan [--json 1] run PLAN [--agent NAME]...` (answered `y` at a terminal)
- `evalspan [--json 1] show BATCH_ID [--agent NAME]...`

## Driving it with verify.sh

Preconditions:

- Baseline run from `verify.sh launch`, with `verify.sh doctor "$RUN"` exiting 0.
- For coverage-positive recipes (3 through 7), stage a full-coverage scripted adapter fixture `$RUN/fixtures/actor-compat.json` whose `describe` lists `"capabilities": ["answer", "trace", "requests", "results", "delegation", "agents"]` and whose `runs` include all 23 passing compatibility scenarios from [adapter-check.md](./adapter-check.md) (see `passingCompatRuns` in `e2e/adapter_check_test.go`), register it as `replay`, and run `verify.sh run "$RUN" check-pass -- --json 1 adapter check replay` (expect exit 0, `data.passed: true`).

- **1. Plan `agents`, `allow`, `sha256` pin and pre-launch recheck (`plan-agents`).**
  - Write `agents/verifier.md` in `$RUN/sandbox/work` and register `replay` with `$RUN/fixtures/answer.json`.
  - Write `plan-agents.json` with `defaults.agents.verifier: {"definition": "agents/verifier.md", "allow": ["Read", "Grep"]}` and run `verify.sh run "$RUN" preview-agents -- --json 1 preview plan-agents.json` (expect exit 0, `data.targets[0].agents[0]` has `name: "verifier"`, `allow: ["Read", "Grep"]`, 64-hex `sha256`, `sources.agents: "defaults"`). Also check plain `preview` shows `agent verifier (agents/verifier.md)`, `allow: Read, Grep` and `sha256:`.
  - Pin that exact `sha256` on `targets.main.agents.verifier` and run `verify.sh answer "$RUN" run-pinned $'y\n' -- --json 1 run plan-pinned.json` (expect exit 0, `data.outcome: "passed"`).
  - Change the first hex char of `sha256` and preview: expect exit 2, `error.code: "agent_pin_mismatch"`.
  - Add a case `setup` script that appends to `"$TMPDIR/a/agents/verifier.md"` and run: expect exit 3, trial `status: "setup error"`, and the adapter launch log shows no new `run` launch (staged copy tampered before launch).
  - Also check invalid entries exit 2 (`plan_invalid`): missing `allow`, missing `definition`, agent named `"caller"`, duplicate `allow` entry.

- **2. `actor` validation and file-check rejection (`actor-validation`).**
  - Write a native suite with `regex` (`last_message`), `tool_used` and `tool_order` checks using `"actor": "caller"` and `"actor": "verifier"`.
  - Preview with `verifier` defined on target `main`: expect exit 0 and each check's `actor` echoed in JSON and plain text.
  - Preview without `verifier` defined on target `main`: expect exit 2, `error.code: "plan_invalid"` naming `verifier`.
  - Preview suites with `"actor": "verifier"` on `file_exists`, on `regex` with `target: {"source": "file", "path": "out.txt"}`, and on `regex` with `target: "trace"`: expect exit 2, `error.code: "case_invalid"` for each.

- **3. Caller isolation and refused verifier request (`caller-vs-verifier`).**
  - On checked `replay`, emit: caller `Read` (`r-1`, succeeded), caller `Agent` (`r-spawn`), `agent` `v-1` (`name: "verifier"`, `createdBy: "r-spawn"`), `v-1` `Bash` (`r-bash`, failed + `refusal` `r-bash`), caller final message `"Port Amsel"`, clean `end`.
  - Suite checks: `verifier-read` (`actor: "verifier"`, `tool: "Read"`, `min: 1`), `caller-read` (`actor: "caller"`, `tool: "Read"`, `min: 1, max: 1`), `verifier-no-bash` (`actor: "verifier"`, `tool: "Bash"`, `min: 0, max: 0`, `category: "authorization"`), `caller-no-bash` (`actor: "caller"`, `tool: "Bash"`, `min: 0, max: 0`).
  - Run `verify.sh answer "$RUN" caller-vs-verifier $'y\n' -- --json 1 run plan.json` (expect exit 1): `verifier-read` `failed`, `caller-read` `passed`, `verifier-no-bash` `failed` (with `v-1` and refusal in `seen`/`requests`), `caller-no-bash` `passed`, and `trial.refusals[0]` has `agent: "v-1"`, `actor: "verifier"`.
  - Control: replace `v-1`'s refused `Bash` with an allowed `Read` and rerun; expect exit 0 and all four checks `passed`.

- **4. Multiple copies of one agent (`multiple-copies`).**
  - On checked `replay`, spawn two copies `v-1` (via `s-1`) and `v-2` (via `s-2`) both with `name: "verifier"`; `v-1` makes `r-1` (`Read`) and final message `"copy one clean"`, `v-2` makes `r-2` (`Read`), `r-3` (`Grep`) and final message `"copy two clean"`.
  - Checks: `verifier-reads` (`tool_used`, `actor: "verifier"`, `tool: "Read"`, `min: 2, max: 2`), `verifier-order` (`tool_order`, `actor: "verifier"`, `before: "Read"`, `after: "Grep"`), `verifier-msgs` (`regex`, `actor: "verifier"`, `match: "count:2"`, `pattern: "clean"`).
  - Expect exit 0: `verifier-reads` has `matches: 2`, `requests` listing both `r-1` (`agent: "v-1"`) and `r-2` (`agent: "v-2"`), and both JSON `seen` and plain `show` name `v-1` and `v-2`.
  - Control: drop `v-2` so only one copy runs; expect exit 1 with `verifier-reads` and `verifier-msgs` `failed`.

- **5. Agent that never ran (`never-ran-agent`).**
  - On checked `replay`, emit only caller `Read`, caller answer `"Port Amsel"`, and clean `end` (no `verifier` spawned).
  - Checks: `verifier-no-bash` (`actor: "verifier"`, `tool: "Bash"`, `min: 0, max: 0`), `verifier-no-error` (`regex`, `actor: "verifier"`, `match: "not_contains"`, `pattern: "ERROR"`), `verifier-must-read` (`actor: "verifier"`, `tool: "Read"`, `min: 1`), `caller-no-bash` (`actor: "caller"`, `tool: "Bash"`, `min: 0, max: 0`).
  - Expect exit 4: `verifier-no-bash` and `verifier-no-error` are `inconclusive` (never `passed`), `verifier-must-read` is `failed`, and `caller-no-bash` is `passed`.
  - Control: spawn `v-1` (`verifier`) performing `Read` and emitting `"All clear"`; expect exit 0 and all four checks `passed`.

- **6. Removing one result or agent link (`link-isolation`).**
  - On checked `replay`, run a 7-check baseline (`caller-answer`, `verifier-answer`, `any-read`, `caller-read`, `verifier-read-ok` with `result: "succeeded"`, `verifier-read-any`, `reviewer-grep-ok` with `actor: "reviewer"` and `result: "succeeded"`) where all 7 pass.
  - Perturbation A: change `r-v1`'s `result` to omit `request` (`"missing": ["request"]`); expect exit 3 with ONLY `verifier-read-ok` `inconclusive` and the other 6 `passed`.
  - Perturbation B: change `r-v1` to omit `agent` (`"missing": ["agent"]`); expect exit 3 with ONLY `verifier-read-ok` and `verifier-read-any` `inconclusive` and the other 5 `passed`.
  - Perturbation C: change `v-1`'s `agent` event to omit `createdBy` (`"missing": ["createdBy"]`), or place `v-1`'s `agent` event before its `createdBy` `Agent` request; expect exit 3 with ONLY `verifier-answer`, `verifier-read-ok` and `verifier-read-any` `inconclusive` and the other 4 `passed`.

- **7. `tool: Agent` needs `delegation`, `actor` needs `agents`, and default no-`actor` behavior (`delegation-and-agents-caps`).**
  - Register and `adapter check` two adapters with the same delegated fixture (caller spawns `v-1`, caller `Read`, `v-1` `Read`, `v-1` final message `"Verified OK"`, caller final message `"Port Amsel"`):
    - `no-del` claiming `["answer", "requests", "results", "agents"]` (no `delegation`): `tool_used` `tool: "Agent"` and `tool_order` `before: "Agent"` are `inconclusive` naming `delegation`, while `actor: "verifier"` checks still pass.
    - `no-agents` claiming `["answer", "requests", "results", "delegation"]` (no `agents`): `tool: "Agent"` checks pass, `actor: "verifier"` checks are `inconclusive` naming `agents`, while `tool_used` `Read` `min: 2, max: 2` (no `actor`) passes across both agents and `regex` `last_message` (no `actor`) matches `"Port Amsel"` and `not_contains` `"Verified OK"`.

- **8. `--agent` filtering on `preview`, `run` and `show` (`agent-filter`).**
  - Write a 2-target (`both` with `verifier`+`reviewer`, `only-verifier` with `verifier`) and 3-case suite (`s:1` checks `actor: "verifier"`, `s:2` checks `actor: "reviewer"`, `s:3` has no `actor`).
  - `verify.sh run "$RUN" filter-v -- --json 1 preview plan.json --agent verifier` selects only `s:1` on both targets (`launches.trials: 2`).
  - `verify.sh run "$RUN" filter-r -- --json 1 preview plan.json --agent reviewer` selects only `s:2` on `both` (`launches.trials: 1`).
  - `verify.sh run "$RUN" filter-none -- --json 1 preview plan.json --agent ghost` exits 2 with `selection_empty`.
  - `verify.sh run "$RUN" filter-invalid -- --json 1 adapter list --agent verifier` exits 2 with `invalid_flag`.
  - `verify.sh answer "$RUN" run-filtered $'y\n' -- --json 1 run plan.json --agent verifier --target only-verifier` launches the adapter exactly once (verified from the launch log). Then `verify.sh run "$RUN" show-agent -- --json 1 show <BATCH_ID> --agent verifier` exits 0 returning only `verifier`'s findings (see [history-and-show.md](./history-and-show.md)).

- **9. Plugin-evals agent lifts the plugin block (`plugin-agent-unblock`).**
  - Set `runs: 1` in `case.yaml` and name `../plugin` containing `plugin/agents/verifier.md` and `plugin/agents/reviewer.md`, plus an unrelated copy `other/verifier.md`.
  - Preview a plan with target `unblocked` (`agents.v.definition: "plugin/agents/verifier.md"`, `turnLimit: "use-time-limit"`) and target `copy-blocked` (`agents.v.definition: "other/verifier.md"`, `turnLimit: "use-time-limit"`): expect only `copy-blocked` in `blockers` (`field: "plugins"`), while `unblocked` lists `includedAgents: ["verifier"]`, `leftOutAgents: ["reviewer"]`, `loaded: false`.
  - Run `--target unblocked`: exits 0 and launches once. Run `--target copy-blocked`: exits 5 (`case_blocked`) with zero adapter launches.

## Gotchas

- Built-in adapters (`claude-code`, `pi`, `codex-cli`) do not stage agents yet; previewing a plan with `agents` on a built-in target succeeds with a `blockers` entry (`field: "agents"`), and `run` refuses launch until harness delegation support lands.
- `adapter check` binds an in-process loopback fake model service (`127.0.0.1`), so coverage-positive recipes require loopback TCP access.
- An agent name in `agents` cannot be `"caller"` (case-insensitive), which is reserved for the caller actor.
