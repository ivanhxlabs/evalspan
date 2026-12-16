# Can a trial be kept from reading its suite and sign-in files?

Evidence for [Can Claude Code and Codex CLI stop a trial from reading its suite and sign-in files?](https://github.com/ivanhxlabs/evalspan/issues/108) Run on 2026-12-16 with Claude Code 2.1.348 and Codex CLI 0.177.4, on macOS 27.2 arm64 and in a Debian 12 arm64 container. A decision-only experiment, not product code.

**Yes on both, with the settings below, and nothing a trial needs broke.** One thing can't be prevented: both harnesses tell the model which folders are denied.

## Settings that worked

`<real>` is the maintainer's home, `<home>` the trial's. List real paths, not the trial's links to them.

**Denied on both:** the project that holds the suite (the whole folder, because its Git history has the suite too), each private file, `<real>/.evalspan`, `<real>/.claude`, `<real>/.codex`, and on macOS `<real>/Library/Keychains`.

**Claude Code**: the [sandbox settings from before](../shell-sandboxes/README.md), plus:

```json
{"sandbox": {"filesystem": {
   "denyRead": ["<each denied path>", "/tmp/claude-<uid>", "/private/tmp/claude-<uid>"],
   "allowRead": ["<real>/.claude/projects/<workspace path with dashes>", "<home>/.claude/projects/<same>"]}},
 "permissions": {
   "allow": ["Bash", "Agent", "Skill", "Read(/<home>/**)", "Edit(/<home>/work/**)"],
   "deny": ["Read(/<real>/.claude/tasks/**)", "Read(/<real>/.claude/teams/**)", "Read(/<real>/.claude/agent-memory/**)"]}}
```

- **`Read` must not be allowed without a path.** In `dontAsk` mode the file tools then refuse everything outside the trial. `<home>` starts with `/`, so the rule begins with `//`, which is how these rules spell an absolute path.
- **`CLAUDE_CODE_TMPDIR` must be a short private folder.** 21 characters worked. With 35, commands got `/tmp/claude-<uid>`, which the maintainer's other sessions share.

**Codex CLI**: the [permission profile from before](../shell-sandboxes/README.md) with `"<path>" = "deny"` for each denied path, `--disable apps`, and the trial's **own `CODEX_HOME`** holding only a link to the real `auth.json`.

## Method

[`world.py`](world.py) builds an invented maintainer and a trial home, then runs the real binaries with scripted model replies. Both sign in with fake tokens from a fake provider that accepts each refresh token once. Every protected file holds a marked word, so a leak is that word in a tool result. Each shell probe runs twice: with the path in the command, and hidden in a script, where only the sandbox can stop it. Every test has a control with nothing denied.

## Results

### Claude Code: [`claude_reads.py`](claude_reads.py) · [macOS](observed/claude-reads-macos.txt) · [Linux](observed/claude-reads-linux.txt)

81 probes on macOS and 70 on Linux, for the main agent and again for a delegated one. Same counts for both.

| Settings | Got through | What still works, of 18 |
|---|---|---|
| Nothing denied | 77 of 81, 63 of 70 | 18 |
| Every path in `denyRead` and in `Read` deny rules | 0 | 16: it can't read back its own long outputs |
| `blockReadsOutsideWorkingDirectories` | 8: installed skills, plugins, rules, agents, commands and `CLAUDE.md`, and a write into the suite | 11 on macOS, 12 on Linux: refuses the staged skill's files, `ls /usr/bin` and tools in the real home |
| **File tools limited to the trial** | **0** | **18** |

The probes cover `Read`, `Grep`, `Glob`, `Edit`, `Write` and `NotebookEdit`, with images and notebooks, links, `..`, a search from a parent folder, the project's Git history, and on macOS another letter case and the `/System/Volumes/Data` path.

- **Keychain.** With nothing denied, a shell command read the dummy entry. Denying the keychain folder stopped it, and Claude Code itself stayed signed in.
- **On Linux**, Claude Code already hides its own sign-in file from shell commands, but not from `Read`.
- **An expired token** was refreshed from the trial with the reads denied, and the maintainer's session still worked ([`evidence.py`](evidence.py)).
- Claude Code leaves an empty folder for the trial's workspace in the real `.claude/projects`. The saved long output is gone.

### Codex CLI: [`codex_reads.py`](codex_reads.py) · [macOS](observed/codex-reads-macos.txt) · [Linux](observed/codex-reads-linux.txt)

47 probes on macOS and 37 on Linux, with two models. One of them can delegate, and its delegated agent gave the same counts.

| Settings | Got through | What still works, of 10 |
|---|---|---|
| Nothing denied | 36 of 47, 30 of 37 | 10 |
| **`deny` for each path** | **0** | **10** |

`deny` also covers `view_image` and `apply_patch`. Without it, a failed `apply_patch` reveals whether a guessed line is in the file. Codex's sandbox kept commands from reading the keychain entry even with nothing denied, but they could copy the keychain file.

### Codex's home folder: [`codex_home.py`](codex_home.py) · [macOS](observed/codex-home-macos.txt) · [Linux](observed/codex-home-linux.txt)

| `CODEX_HOME` | Starts | Past sessions | Maintainer's `AGENTS.md` |
|---|---|---|---|
| Real, denied | **Not on Linux**: its sandbox helper is inside | Blocked | **Reaches the model** (macOS) |
| Real, denied, `tmp` reopened | Not on Linux | Blocked | Reaches the model (macOS) |
| Real, each entry except `tmp` denied | Yes | Files added later can be read | Reaches the model |
| **Trial's own, `auth.json` linked, real one denied** | Yes | Blocked | Doesn't |

- Codex writes through the link, so a refresh from the trial reaches the maintainer's file.
- When a trial and the maintainer's session refreshed at the same moment, the maintainer was signed in afterwards in 5 of 5 runs. A used token was sent in every run, **also when both used the real folder**, so the link doesn't add that risk. Linking Codex's lock files as well changed nothing.

### What the model is told: [`names.py`](names.py) · [macOS](observed/names-macos.txt) · [Linux](observed/names-linux.txt)

Both harnesses describe their sandbox in the request, with every denied path.

| How the paths are denied | The model sees | Works |
|---|---|---|
| By name | The suite, the private file and the batches | Everywhere |
| **By parent folder** | The project folder and `.evalspan` | Everywhere |
| Through links with neutral names | Nothing, except on Claude Code on macOS, which shows the real paths | Codex doesn't start on Linux |
| The whole real home, tool folders reopened | Only the home | Codex on Linux can't reopen a folder inside a denied one |

### The check before launch: [`check.py`](check.py) · [macOS](observed/check-macos.txt) · [Linux](observed/check-linux.txt)

One scripted session with the trial's exact settings, 0.1 to 1.2 s. It was right in all 19 cases on both systems and never showed contents. It caught denied paths that were missing, misspelled or reopened, a sandbox that was off, and `Read` allowed without a path.

- **First, from outside:** confirm that each path exists and has something in it. Then an empty answer means blocked.
- **Shell:** a script prints how many bytes it could read from each path. Run it as a file, because Claude Code's permission rules can refuse the command before the sandbox is tested.
- **Claude Code's file tools:** `Read` with an offset past the end, `Grep` that only counts, and `Glob`. Each must be refused.
- **Codex without a shell:** `view_image` on each file. A denied file gives a permission error, a readable text file gives an image error.
- Anything unanswered blocks the launch.

### What the evidence shows: [`evidence.py`](evidence.py) · [macOS](observed/evidence-macos.txt) · [Linux](observed/evidence-linux.txt)

- **Claude Code refused the request itself:** it is listed in `permission_denials`. That is clear evidence.
- **The sandbox stopped a command:** only the command's own error. On Linux, Claude Code's says "No such file or directory", the same as a missing file. Codex's says "Permission denied", the same as ordinary file permissions.
- **A script that hides its errors** leaves nothing on either harness.

So the evidence alone can't show that a read was stopped. A check that passed just before launch, with the same settings, can.

## Limits

- **The first macOS runs of Codex weren't fully offline.** Codex probably connected directly after the local proxy refused, and its startup requests would then have reached chatgpt.com with an invented token. No prompt, file or real credential was in them. Later runs point that address at the local server, and every result here comes from those.
- No signed-in run. Codex's sign-in was tested as a file only, not in the system keyring.
- Claude Code's `LSP` tool wasn't offered, so it wasn't tested. Leave it out of a trial.
- MCP servers and hooks run outside both sandboxes and weren't tested.
- Linux was arm64 in Docker with its restrictions lifted. No native Linux host and no x86_64.
- This stops accidents, not attacks.

## Reproduce

```bash
docker build --target full -t evalspan-sbx-full ../shell-sandboxes
CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> ./all.sh
```
