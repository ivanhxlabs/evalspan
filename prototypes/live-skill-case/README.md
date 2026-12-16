# PROTOTYPE: one live skill case on three signed-in harnesses

Throwaway code for [Can one real skill case run on a signed-in Pi, Codex CLI and Claude Code?](https://github.com/ivanhxlabs/evalspan/issues/84). It is not product code and proposes no public command or schema.

**Answer: yes.** On 2026-12-16, one skill case from the reference suite ran once on each harness on the maintainer's Mac (macOS, arm64), through the installed CLI and its existing sign-in. All three trials passed all four checks. One trial each says nothing about reliability, and the three models differ, so this is three independent results, not a comparison.

## What ran

The case seeds a small Node repository with a scaffold script, gives a bug-fix prompt, and has four deterministic checks: the skill was used, a new file exists, that file matches one pattern, and it does not match another. No judge. The case, prompt and skill come from a private repository and are not in this branch. `run-trial.sh` expects them in a stage directory:

```text
stage/
├── prompt.txt        the case prompt, verbatim
├── scaffold.sh       the case scaffold, unchanged
├── checks.json       { "skill": "<name>", "graders": [...] } copied from the case
├── skills/<name>/    the one skill under test
└── plugin/           the same skill wrapped as a Claude Code plugin
```

```sh
./run-trial.sh claude stage runs/claude   # sends one live prompt; refuses to reuse an output directory
node grade.mjs claude stage runs/claude   # offline; reads the saved events and workspace
```

Each trial starts in a fresh temporary workspace. The child process gets a minimal environment (`env -i` with `PATH`, `HOME` and a few basics), so no API key variable reaches the CLI.

## Results

| | Claude Code | Codex CLI | Pi |
|---|---|---|---|
| Version | 2.1.347 | 0.177.4 | 1.10.0 |
| Skills visible by default | 92 | 33 | not measured |
| Skills visible in the trial | 22: the staged skill and 21 built-ins | 5: the staged skill and 4 system skills | 1: the staged skill |
| How the set was restricted | `--setting-sources ""`, `--strict-mcp-config`, `--plugin-dir` | `HOME` pointed at a temporary directory holding only the skill; `CODEX_HOME` left at the real one for sign-in | `--no-skills --no-extensions --no-context-files --skill` |
| Skill observed loading | `Skill` request with a linked successful result | shell command that read `SKILL.md`, exit 0 | `read` request on `SKILL.md` with a linked successful result |
| Effective model the CLI reported | `claude-opus-5-5`, in the event stream | none in the event stream; the saved session file records `gpt-5.6-sol`, medium effort | `openai/gpt-6.2-sol`, on every assistant message |
| Checks passed | 4 of 4 | 4 of 4 | 4 of 4 |
| Usage the CLI reported | 30 input, 20,309 cache-write, 366,679 cache-read, 5,682 output tokens; $0.35 at list price | 386,537 input (372,917 cached), 5,026 output tokens; no cost | 9,330 input, 144,496 cache-read, 2,753 output tokens; $0.06 estimate |
| Wall time, exit code | 49 s, 0 | 130 s, 0 | 110 s, 0 |
| Sign-in the CLI reported | claude.ai login, no API key source, overage not in use | "Logged in using ChatGPT" | stored credential of type `oauth` for `openai` |

A control with an empty workspace and no events scored 0 of 4, with both pattern checks inconclusive.

## What needed a workaround

- **Only Pi could be reduced to exactly one skill.** Claude Code kept 21 built-in skills and Codex CLI kept four system skills. `claude --safe-mode` removed the staged skill as well, and `claude --bare` refuses subscription sign-in, so neither is usable here.
- **Codex CLI started on the host Mac.** Earlier attempts isolated its whole home. Overriding only `HOME` and keeping the real `CODEX_HOME` kept sign-in working and still replaced the user's skill directory.
- **"Skill was used" is not one observation.** Only Claude Code has a `Skill` tool, and it reports the skill under a plugin-prefixed name. On Codex CLI the load is an ordinary shell command and on Pi an ordinary file read, so `grade.mjs` maps the check to "a successful read of that skill's `SKILL.md`". The three file checks ran unchanged.
- **Neither Pi nor Codex CLI has a turn-limit option.** The case sets a turn limit. It was enforced only on Claude Code (27 turns used of 40). The other two were bounded by the case's wall-time limit alone.
- **Pi's effective model was not its configured default.** The configured default lives in an extension-provided provider. With extensions off, Pi chose another signed-in provider's model without an error.
- **Codex CLI's `exec --json` stream does not name the model.** It came from the session file that Codex wrote under its own home, which `--ephemeral` would not write.
- **Codex CLI warned that it rejects approval requests in non-interactive mode.** None occurred in this trial.

## What this does not show

- **Billing route.** Each CLI reported a subscription sign-in and no API key was in the environment. Nothing here proves which allowance was charged. The dollar figures are the CLIs' own list-price estimates.
- **Containment.** The trials ran as the maintainer on the host, with no sandbox added by the prototype. Claude Code and Pi ran with the real home directory.
- **Hooks off in Codex CLI.** `--disable hooks` was passed and no hook event appeared; that is not proof none ran.
- **Skill benefit.** There was no run without the skill.
- **Linux, cancellation, recovery, delegated agents and judges.**
