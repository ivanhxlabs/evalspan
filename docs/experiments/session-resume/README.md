# Can a trial continue an earlier conversation from its own home?

Evidence for [Can each harness continue a recorded conversation from a trial's own home folder?](https://github.com/ivanhxlabs/evalspan/issues/106) Run on 2026-12-17 with Claude Code 2.1.348, Pi 1.10.0 and Codex CLI 0.177.4, on macOS 27.2 arm64 and in Debian 12 arm64 containers. Claude Code 2.1.351 gave the same results on macOS. A decision-only experiment, not product code.

**Yes, on all three, with the settings below.** In each, the model got the earlier turns in order before the new prompt. The earlier tool request was neither run again nor reported as this trial's. A second trial started from the same record, and nothing reached the maintainer's own session lists. Each harness needs one setting that isn't obvious. Without it, the trial changes the record, runs with an old system prompt, or runs its commands in a folder that doesn't exist.

## Settings that worked

`<record>` is the earlier conversation in the harness's own format. EvalSpan keeps it outside the trial and never hands the harness the suite's own file.

| | How the trial starts | What goes wrong without it |
|---|---|---|
| Claude Code | `--resume <record file path> --fork-session --no-session-persistence --system-prompt-snapshot off` | Without `--no-session-persistence`, plain `--resume` appends the trial to the record file, and `--fork-session` saves the fork in the real `.claude/projects`. Without `--system-prompt-snapshot off`, a record that Claude Code wrote itself replaces the trial's system prompt with the one it recorded. |
| Pi | `--fork <record file path> --session-dir <a folder inside the trial>` | `--fork` refuses `--no-session`. `--session <record>` refuses a record from another folder, and when the folder matches it appends the trial to the record. |
| Codex CLI | Write the record with **the trial's workspace path** in `session_meta.cwd`, copy it to `<trial CODEX_HOME>/sessions/YYYY/MM/DD/rollout-…-<id>.jsonl`, run `codex exec resume <id>`. Check that `thread.started` reports that id. | `--ephemeral` doesn't stop `resume` from appending to the copy, so each trial needs a fresh one. Codex can take the recorded workspace path as its working folder: it then tells the model that path, every command fails, and the trial still exits 0. A path or a name in place of the id silently starts a new conversation with exit 0. |

- **Claude Code resumes from a file path.** The record never has to be in the real `.claude/projects`, where the trial's `.claude` link points. Copying it there and resuming by id also worked, but that writes into the maintainer's folder.
- **Pi's fork goes in the folder named by `--session-dir`.** Nothing was written under the trial's `.pi` or the maintainer's.
- **Codex CLI's copy lives in the trial's own `CODEX_HOME`,** which [the read-protection decision](https://github.com/ivanhxlabs/evalspan/issues/108#issuecomment-7784862611) already gives every trial. `codex exec fork <id> --ephemeral` also worked and left the copy unchanged, but reports a new thread id.
- **A record that doesn't exist fails clearly** on Claude Code and Pi (exit 1, no model request), and on Codex CLI when the id is a UUID with no rollout.

## Method

[`resume_lab.py`](resume_lab.py) builds on the [protected-files world](../protected-files/world.py): an invented maintainer with past sessions and a fake sign-in, a trial home with the links EvalSpan plans to use, and fake providers that script the model's replies. Nothing touched a real sign-in or the network. The container had no network.

One invented conversation was written in each harness's format, with nothing more than each format needs:

1. The user asks to remember a word and file a ticket.
2. The assistant runs `span-tracker HIST-REQUEST`.
3. The tool returns `FAKE created 101`.
4. The assistant answers, the user asks a follow-up, and the assistant answers again.

The Claude Code record uses only the fields the reference suite's 26 history files use. Those files hold only user and assistant lines, with no recorded system prompt. Every record names a workspace on another machine. The new prompt asks the model to run `span-tracker NEW-REQUEST`. The fake counts its launches from 201, so a replayed earlier request would show up as 203.

[`resume.py`](resume.py) runs each route and checks:

1. The model's first request holds every earlier part once, in order, before the new prompt.
2. The harness's own output reports this trial's request and not the earlier one. For Codex CLI, its telemetry log was checked too. The counter stays at 202.
3. A second trial from the same record sees the same earlier turns and none of the first trial's. The record's digest is unchanged, and so is every file under the maintainer's `.claude`, `.pi` and `.codex`.

It also checks where the trial's command ran, whether the recorded workspace path reached the model, and where an appended instruction went. Each harness also ran once with no earlier conversation, as a control.

## Results: [`resume.py`](resume.py) · [macOS](observed/resume-macos.txt) · [Linux](observed/resume-linux.txt) · [Claude Code 2.1.351](observed/resume-claude-2.1.351-macos.txt)

Same results on both systems.

| Route | Turns in order | Earlier request reported | Counter | Trial 2 same start | Record | Maintainer's folders |
|---|---|---|---|---|---|---|
| **Claude Code, planned** | Yes | No | 202 | Yes | Unchanged | No session files* |
| Claude Code, `--resume <file>` | Yes | No | 202 | – | **Appended to** | Unchanged |
| Claude Code, `--resume <file> --fork-session` | Yes | No | 202 | – | Unchanged | **Fork saved in `.claude/projects`** |
| **Pi, planned** | Yes | No | 202 | Yes | Unchanged | Unchanged |
| Pi, `--session <file>`, same workspace | Yes | No | 202 | – | **Appended to** | Unchanged |
| **Codex CLI, planned** | Yes | No | 202 | Yes | Source unchanged, copy appended to | Unchanged |
| Codex CLI, `exec resume <file path>` | **No: a new conversation, exit 0** | No | 202 | – | Unchanged | Unchanged |

\* Claude Code rewrote one plugin store file in the real `.claude`, as [found before](../trial-home-signin/README.md). It holds no session.

### What else reaches the model

| | What comes after the earlier turns, not before as in a fresh trial | Trial's working folder | From a record the harness wrote itself |
|---|---|---|---|
| Claude Code | The trial's environment and Git status. The system prompt, with the appended instruction, is still a separate field | The trial's | Default: only the **recorded** system prompt. With `--system-prompt-snapshot off`: only the trial's |
| Pi | The whole system prompt, as an "updated section", and the tool list. Nothing comes before the earlier turns | The trial's | Both: the recorded system prompt stays in the history, and the trial's arrives as an update |
| Codex CLI | The developer instructions, skills list and environment. Codex's base instructions stay first | The trial's when the record holds it. Otherwise the recorded path, unless a setting such as a writable root makes Codex resolve it again | Only the **recorded** developer instructions |

All three still send the trial's own settings with a record built only from the conversation. What moves is the order the model reads things in, so a resumed trial and a fresh one aren't comparable without saying so.

## Limits

- **Fake model only.** No real provider saw a resumed request. Claude Code sends an empty `system` message after the first earlier turn when the record holds no environment attachment. The fake accepted it; the real API wasn't tested.
- Only one invented conversation, with one shell request and no images, thinking, sub-agents or compaction. The two reference cases that leave a sub-agent running weren't tested.
- Pi and Codex CLI records were written for the trial's own provider. A Claude Code record still has to be translated into them. This experiment shows what each format needs, not that every Claude record translates.
- Codex CLI used its default model settings. Recorded `turn_context` and `world_state` lines were left out of the built record and not tested.
- Linux was arm64 in Docker with its restrictions lifted. No native Linux host and no x86_64.

## Reproduce

```bash
docker build --target full -t evalspan-sbx-full ../shell-sandboxes
docker build -t evalspan-signin ../trial-home-signin
CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> PI_CLI=<pi 1.10.0 cli.js> ./all.sh
```
