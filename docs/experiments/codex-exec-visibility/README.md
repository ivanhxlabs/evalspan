# What does `codex exec --json` leave out?

Evidence for [Can codex exec show every request the caller makes, including refused ones?](https://github.com/ivanhxlabs/evalspan/issues/100) Run on 2026-12-16 with Codex CLI 0.177.4 on macOS 27.2 arm64 and Debian 12 arm64. Both systems gave the same verdict on every test.

1. **Refused requests: no.** Some never appear, under either approval policy.
2. **Every command that runs: no.** A command that fails within about 150 ms can be missing, even if it changed files first. Every command that exited 0 appeared, in order.
3. **Model name from a session-start hook: yes.** It can be supplied and trusted for one run without editing the user's files.

## Method

[`lab.py`](lab.py) runs the real Codex binary against a scripted loopback model. The script is the reference for what was requested. There was no sign-in, credential or quota, and home, `CODEX_HOME` and workspace were new for each run.

- **Settings:** `workspace-write` sandbox on, its network off, `allow_login_shell=false`.
- **Two tool paths:** `gpt-6.2-sol` calls tools from JavaScript ("code mode"), as do all but one of the models bundled with this version. `gpt-5.5` calls them directly. These are names sent to the fake; no real model ran.
- **Isolation:** the Linux container had no network. On macOS an outer sandbox breaks Codex's own, so proxy variables pointed at a local server that refuses everything. It recorded attempts to reach `github.com`, `api.github.com` and `chatgpt.com`. That is a guard, not proof that nothing bypassed it.

## Requests, one per session

[`probes.py`](probes.py) · [macOS](observed/probes-macos.txt) · [Linux](observed/probes-linux.txt)

| Request | `never` | `on-request` | Line on stderr |
|---|---|---|---|
| Command that succeeds, or fails in an ordinary way | Shown | Shown | No |
| Patch inside the workspace | Shown | Shown | No |
| Command asking to leave the sandbox, including a read of `SKILL.md` | **Hidden** | Shown, `failed`, `exit_code: null` | Yes |
| `rm -rf` inside the workspace (Codex refuses it) | **Hidden** | Shown, `failed`, `exit_code: null` | Yes |
| Patch outside the workspace | **Hidden** | Shown, `failed` | Yes |
| Command asking for a login shell | **Hidden** | **Hidden** | Yes |
| Command forbidden by a Codex rule | **Hidden** | **Hidden** | Yes |
| Patch that doesn't apply, or malformed arguments | **Hidden** | **Hidden** | Yes |
| Write blocked by the sandbox | **Hidden** | **Hidden** | **No** |
| Network call blocked by the sandbox (`curl`) | Shown, exit 7 | Shown, exit 7 | No |
| Delegation that fails before a child starts | **Hidden** | **Hidden** | Yes |
| Image view, sleep, time, list agents, message to the user | **Hidden** | **Hidden** | **No** |

- The exit code was 0 in every row.
- With no policy set, `codex exec` behaved as `on-request` for the one refusal tested.
- The stderr line is a log message. It often gives the reason without naming the command.
- A refused patch and one that failed while writing would both read `failed`.
- `gpt-5.5` was not offered the delegation, clock and messaging tools directly, so those rows are code mode only.

[`toggles.py`](toggles.py): image view, sleep, delegation and questions to the user can each be switched off for a run. No switch was found for the time tool or messages to the user.

## Commands that ran

[`order.py`](order.py) · [macOS](observed/order-macos.txt) · [Linux](observed/order-linux.txt)

Ten mixed commands, including a read of `SKILL.md` and five ordinary failures, appeared in order with the right exit codes in every run. So did 60 quick ones, and ten inside one script. A command still running when the turn ended was shown as started and never completed. Text typed into a running shell appeared only inside that shell's output.

[`denied.py`](denied.py) · [macOS](observed/denied-macos.txt) · [Linux](observed/denied-linux.txt)

**The exception.** With the sandbox on, Codex leaves a command out when it exits non-zero within about 150 ms and its output contains one of these: `operation not permitted`, `permission denied`, `read-only file system`, `seccomp`, `sandbox`, `landlock`, `failed to write file`. The first three and `sandbox` were tested. stdout and stderr carry no sign of it. Three runs each:

| Command | In the stream |
|---|---|
| Creates a workspace file, then a blocked write | Nothing, though the file exists |
| Reads `SKILL.md`, then a blocked write | Nothing, though the model received the skill text |
| Prints `deploy: permission denied`, exits 1 | Nothing |
| Prints `1 test failed in sandbox.test.js`, exits 1 | Nothing |
| A blocked write, then exits 0 | Shown |
| Waits 1.5 s, then a blocked write | Shown, exit 1 |

The cause is in the source: a [150 ms early-exit check](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/core/src/unified_exec/process.rs#L41) applies a [word list](https://github.com/openai/codex/blob/rust-v0.177.4/codex-rs/sandboxing/src/denial.rs#L50-L58) and returns before the start event is sent. OpenAI's guide says ["Every command execution appears as an `item.*` event, in order"](https://developers.openai.com/blog/eval-skills). That did not hold here.

[`extra.py`](extra.py): `sleep 0.2` in the trial's `~/.zshenv` made the hidden command appear in 5 of 5 runs, against 0 of 5 without it. It depends on an internal timer, needs zsh and slows every command.

## Session-start hook

[`hook.py`](hook.py) · [macOS](observed/hook-macos.txt) · [Linux](observed/hook-linux.txt)

The hook's `model` matched the model the fake received for two models and for a made-up name. Its `session_id` matched the stream's `thread_id`. Reasoning effort is not in the hook's input. The hook gives the model Codex selected, not proof of which one answered.

| How the hook is trusted | Which hooks ran |
|---|---|
| Not trusted | None |
| `--dangerously-bypass-hook-trust` | Ours, **and untrusted hooks from the user and the project** |
| `-c 'hooks.state={…}'` with our hook's exact hash | Ours only |
| Same, when the user had already trusted their own hook | Ours and the user's |
| Same, with `--ignore-user-config` | Ours only |

An untrusted, failing, missing or slow hook gave exit 0, no message and no record. A missing record must read as "model not reported". The hash calculation is copied from the source, not documented.

## Limits

- A scripted model shows what the CLI reports, not how often a real model does these things.
- One CLI version. The time limit and word list are internal and can change.
- No Linux x86_64, sign-in or live model. The container ran with Docker's seccomp, AppArmor and masked-path restrictions lifted, so that Codex could start its own sandbox.
- Pre-tool and post-tool hooks were read about, not tested.

## Reproduce

```bash
docker build -t evalspan-codex-0.177.4 .
mkdir observed-new && CODEX_BIN=<path to codex 0.177.4> bash all.sh "$PWD/observed-new"
```
