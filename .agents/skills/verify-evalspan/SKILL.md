---
name: verify-evalspan
description: Drive the real `evalspan` CLI (Go executable from cmd/evalspan) in a disposable sandbox and capture stdout, stderr, exit codes, what the terminal showed, the saved registry and batch folders, and what the fake model service received as proof. Use when you need to show that an EvalSpan command behaves as the spec says (adapter register, list, remove, preview, run with its confirmation, show, the built-in claude-code, pi and codex-cli adapters and their trial homes, --json 1 output, EVALSPAN_HOME handling), before claiming a CLI change works, or when reproducing a reported CLI bug.
---

# Verify EvalSpan

Before launching, select only criteria about observable EvalSpan behavior. If none apply, stop here. Follow [Verification scope](../../../AGENTS.md#verification-scope) for other work; running an unrelated command through `verify.sh exec` does not make it product evidence.

EvalSpan is a Go command-line tool. Its only user surface today is the `evalspan` executable: `adapter list`, `adapter register NAME PROGRAM [ARG...]`, `adapter remove NAME`, `adapter check NAME`, `preview PLAN`, `run PLAN` (asks on the terminal), `history`, `show ID`, `compare BASE CANDIDATE --change KIND`, `--json 1` and `--help`. A plan target can name the built-in `claude-code`, `pi` or `codex-cli` adapter. No server, dashboard or TUI exists yet. `resume`, `stop`, `delete` and the dashboard are in [the spec](../../../docs/first-release-spec.md) but aren't built; don't try to verify them.

A second executable, `scripted-adapter` (cmd/scripted-adapter), replays a JSON fixture in place of a harness: `describe` prints the fixture's reply, and `run` reads EvalSpan's request on stdin and prints the fixture's events. It is the fake for every registered-adapter path. A third, `fake-model` (cmd/fake-model), is the fake model service EvalSpan ships: run the installed harness offline against it through `verify.sh claude` ([Claude Code](features/claude-code.md)), `verify.sh pi` ([Pi](features/pi.md)) or `verify.sh codex` ([Codex CLI](features/codex-cli.md)). Never register a real harness (pi, Codex CLI, Claude Code), sign one in for real, or run anything that reaches a real model; AGENTS.md requires explicit permission for that.

Everything goes through [`scripts/verify.sh`](scripts/verify.sh) (executable, run it from the repo root). Each run lives in its own directory under `/tmp/evalspan-verify/<id>/` (override with `EVALSPAN_VERIFY_ROOT`, which must be outside any Git repository), so parallel runs never share state and the maintainer's `~/.evalspan` is never touched.

## Launch

```sh
.agents/skills/verify-evalspan/scripts/verify.sh launch
# verify: building into /private/tmp/evalspan-verify/20261217-175733-93202/bin
# verify: ready
# RUN=/private/tmp/evalspan-verify/20261217-175733-93202
```

Keep the `RUN=` path; every other command takes it. Launch builds all three executables (`evalspan`, `scripted-adapter` and `fake-model`) from the current checkout with `CGO_ENABLED=0 go build -trimpath ./cmd/...` (same as CI). If `go` doesn't run (for example a mise shim with no global version set), it falls back to `mise exec go@<version from go.mod>`. It creates:

| Path | What it is |
| --- | --- |
| `$RUN/bin/` | `evalspan`, `scripted-adapter` and `fake-model`, first on the sandbox PATH |
| `$RUN/fixtures/replay.json` | a valid `describe` reply (adapter `scripted 0.3.1`, harness `Replay Harness 7.2.0`), same as `validDescribe` in e2e/helpers_test.go |
| `$RUN/sandbox/home` | `HOME` |
| `$RUN/sandbox/evalspan-home` | `EVALSPAN_HOME`, not created until a command needs it |
| `$RUN/sandbox/work` | working directory for every command; not a Git repository |
| `$RUN/evidence/` | one numbered folder per recorded step |
| `$RUN/run.env` | the source revision the binaries were built from |

Ready means `verify: ready` was printed and `doctor` passes. Rebuild (a new `launch`) after any change to Go code: the binaries are a snapshot.

## Doctor

```sh
.agents/skills/verify-evalspan/scripts/verify.sh doctor "$RUN"
```

Read-only. It checks that all three binaries exist, that they were built from the checkout as it is now (HEAD plus a hash of uncommitted Go changes; a `FAIL binaries match the checkout` means launch again), that the working folder isn't in a repository, that `EVALSPAN_HOME` points at the sandbox, that `evalspan --json 1 --help` returns `"ok":true` and that the scripted adapter replays its fixture. It also says whether registrations exist and how many evidence steps were recorded. Exit 0 means the run is worth driving. Run it first, and again whenever a result looks wrong.

## Drive

```sh
.agents/skills/verify-evalspan/scripts/verify.sh run  "$RUN" LABEL -- [evalspan args...]
.agents/skills/verify-evalspan/scripts/verify.sh exec "$RUN" LABEL -- PROGRAM [args...]
```

`run` starts `$RUN/bin/evalspan` with the arguments; `exec` runs any program (to stage a broken adapter, inspect files, use a different binary). Both run from `$RUN/sandbox/work` with an environment built from scratch (`env -i`): `PATH=$RUN/bin:/usr/bin:/bin`, `LANG=C`, `HOME`, `EVALSPAN_HOME`, `TMPDIR`. Nothing from your shell leaks in, including `CLAUDECODE` or a real `EVALSPAN_HOME`. To change the environment for one step, use `exec` with `/usr/bin/env VAR=value evalspan ...`. stdin is `/dev/null`, so the commands see no terminal.

`evalspan run` asks on the terminal before it launches anything. To answer it, use `answer`, which gives the command a fresh pseudo-terminal as stdin and controlling terminal and types TEXT into it. Pass a real newline with `$'y\n'`; a literal `'y\n'` never ends the line and the step hangs until its 150-second limit (longer than the real 120-second setup deadline):

```sh
.agents/skills/verify-evalspan/scripts/verify.sh answer "$RUN" LABEL $'y\n' -- [evalspan args...]
```

stdout and stderr stay separate files, and what the terminal showed is saved as `terminal` in the step folder, so you can show the question never reached stdout. To add a variable such as `CLAUDECODE` for one `answer` step, prefix the step with it: `ANSWER_ENV='CLAUDECODE=1' verify.sh answer ...` (space-separated `NAME=value` words).

Prefer `--json 1` for assertions: stdout is exactly one object `{"version":1,"action":...,"ok":...,"data"|"error":{code,message,nextAction}}`. Assert on `error.code` and the exit code, never on message wording. Exit codes: 0 ok, 2 invalid request, 5 refused, 6 EvalSpan failed; `run` adds 1 (a check failed), 3 (incomplete) and 4 (both). Check the plain-text form once per feature too, because that is what a maintainer reads.

A typical register, using the fixture (`scripted-adapter` resolves through the sandbox PATH; `--log` makes the adapter append each launch, so you can count launches):

```sh
F=$RUN/fixtures/replay.json; L=$RUN/evidence/replay-launches.log
verify.sh run "$RUN" register -- --json 1 adapter register replay scripted-adapter --fixture "$F" --log "$L"
```

To make a fixture that breaks the contract, write a new file under `$RUN/fixtures/` (shape `{"describe": <reply>}`). The reply is printed unchanged, so it can be any JSON value that breaks the contract (wrong types, missing fields, a string or an array), but the whole file must be valid JSON or the adapter can't read the fixture. For a reply that isn't JSON at all, register a different program instead, for example `/bin/sh -c 'echo {bad'`.

The feature map is in [`features/README.md`](features/README.md). Read it before driving, and follow the matching feature file. It lists every entry point; driving only one of them is a partial proof.

## Evidence

Each `run`/`exec` writes `$RUN/evidence/NN-LABEL/`:

- `cmd.txt`: the exact command, shell-quoted
- `stdout`, `stderr`, `exit`
- `adapters.json.after`: the saved registry after the step, or `(no adapters.json)`
- `terminal` and `answer.txt`, for an `answer` step: what the terminal showed and what was typed
- `evalspan-home.ls`: `ls -la` of `EVALSPAN_HOME` (permissions: folder `drwx------`, files `-rw-------`)

It also echoes all of this so you can read it at once. Proof standards:

- Drive the built executable the way a maintainer does. Don't call internal packages or `go test` and call it verification; the e2e tests are a separate check.
- Record the action and the resulting state: for a mutation, show the command's reply, the saved `adapters.json` and a read-only second view (`adapter list`).
- Check side effects: the registry file, its permissions, the adapter's launch log (how often `describe` ran), that a refused command left the registry unchanged, and that `~/.evalspan` wasn't created.
- The scripted adapter is the only fake, and it sits where production already isolates the harness: behind the adapter process boundary.
- A missing artifact is inconclusive, not a pass.

When reporting, name the run directory, the step folders that prove each claim and the source revision from `$RUN/run.env`.

## Claude Code

```sh
.agents/skills/verify-evalspan/scripts/verify.sh claude "$RUN" --reply "The capital of Veloria is Port Amsel."
```

Starts the fake model service in the background, gives `$RUN/sandbox/home` a fake Claude Code sign-in for it (a throwaway keychain on macOS), and puts a spy in front of the installed `claude` (or `CLAUDE_BIN`) on the sandbox PATH. From then on every step's environment also has `USER=maintainer`, `HTTPS_PROXY` and `NODE_EXTRA_CA_CERTS` pointing at the fake service, which refuses every other host. It records requests in `$RUN/evidence/fake-model.log`, and the spy records each launch in `$RUN/evidence/claude-spy.log`. Recipes are in [features/claude-code.md](features/claude-code.md), and for the launch check, denied paths and private files in [features/claude-code-launch-check.md](features/claude-code-launch-check.md).

## Pi

`verify.sh pi "$RUN" --reply "Port Amsel"` starts the guarded fake service in a fresh run, installs only Pi and Node on the sandbox harness PATH and creates an invented OpenAI sign-in. Follow [features/pi.md](features/pi.md) for the plan, isolation probes, fake request log and concurrent refresh.

## Codex CLI

```sh
.agents/skills/verify-evalspan/scripts/verify.sh codex "$RUN" --reply "The capital of Veloria is Port Amsel."
```

Starts the fake model service in the background, writes a fake ChatGPT sign-in for it to `$RUN/sandbox/home/.codex/auth.json`, and puts a spy in front of the installed `codex` (or `CODEX_BIN`) on the sandbox PATH, with no `claude` there. From then on every step's environment also has `USER=maintainer`, `HTTPS_PROXY` and `CODEX_CA_CERTIFICATE` pointing at the fake service. It records requests in `$RUN/evidence/fake-model.log`, and the spy records each launch in `$RUN/evidence/codex-spy.log`. To replace a harness's prompt launch with invented output, write a shell script to `$RUN/fixtures/claude-replay.sh`, `pi-replay.sh` or `codex-replay.sh`: the spy still logs the launch, then runs the script instead of the harness ([usage recipes](features/usage.md)). Each harness needs its own run: start a new one with `verify.sh launch` before switching between Claude Code, Pi and Codex CLI. Recipes are in [features/codex-cli.md](features/codex-cli.md).

## Cleanup

```sh
.agents/skills/verify-evalspan/scripts/verify.sh cleanup "$RUN"
```

It stops the fake model service and removes only `$RUN/sandbox`, `$RUN/bin` and `$RUN/harness-bin`, and refuses any directory outside `/tmp/evalspan-verify` or without the `run.env` that launch wrote. `$RUN/evidence`, `$RUN/fixtures` and `$RUN/run.env` stay as the proof. Only the fake model service outlives a command, and cleanup stops it. After cleanup, `doctor` reports the run as cleaned up and `run` refuses it. Delete old evidence by hand with `rm -rf /tmp/evalspan-verify/<id>` once nobody needs it. Run cleanup after a failed attempt too.

To verify the harness script and proxy guard themselves after editing `scripts/verify.sh` or `scripts/guard.py`, run the self-test:

```sh
.agents/skills/verify-evalspan/scripts/verify_test.sh
```
