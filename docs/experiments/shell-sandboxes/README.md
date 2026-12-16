# Do the harness sandboxes block the network without breaking fake CLIs?

Evidence for [Do the Claude Code and Codex CLI sandboxes block the network without breaking fake CLIs?](https://github.com/ivanhxlabs/evalspan/issues/101) Run on 2026-12-16 with Claude Code 2.1.348 and Codex CLI 0.177.4, on macOS 27.2 arm64 and in Debian 12 arm64 containers. A decision-only experiment, not product code.

**Yes, with the settings below.** Both sandboxes blocked every network probe. With the sandbox alone, a fake runs and logs but can't save its state, and Codex CLI can't commit.

## Settings that worked

Both harnesses start from the trial's `~/.zshenv` environment ([why](https://github.com/ivanhxlabs/evalspan/blob/experiment/fake-cli-shells/docs/experiments/fake-cli-shells/README.md)). `~/.fake-tracker` is the invented fake's folder.

**Claude Code**: `claude -p --setting-sources '' --permission-mode dontAsk --allowedTools Bash --settings '…'`, with:

```json
{"sandbox": {
  "enabled": true,
  "failIfUnavailable": true,
  "allowUnsandboxedCommands": false,
  "network": {"strictAllowlist": true},
  "filesystem": {"allowWrite": ["<home>/.fake-tracker"], "denyWrite": ["<home>/.fake-tracker/bin"]}
}}
```

**Codex CLI**: `codex exec --json --ignore-user-config --disable hooks`, `approval_policy="on-request"`, `allow_login_shell=false`, no `-s` flag, and a permission profile passed with `-c`:

```toml
default_permissions = "trial"

[permissions.trial]
extends = ":workspace"
network = { enabled = false }

[permissions.trial.filesystem]
":tmpdir" = "read"
":slash_tmp" = "read"
"<home>/.fake-tracker" = "write"
"<home>/.fake-tracker/bin" = "read"

[permissions.trial.filesystem.":workspace_roots"]
"." = "write"
".git" = "write"
".git/hooks" = "read"
".git/config" = "read"
```

## Method

[`sandbox.py`](sandbox.py) runs the real binaries against a scripted loopback model, with a dummy key and a new home, workspace and harness state folder per run. It judges each command by its effect: what a listener received and which files changed. Every group has a control with the sandbox off. There was no sign-in, quota or external network. On macOS a stub answered Claude Code's keychain lookups, and proxy variables pointed at a local server that refuses, which is a guard and not containment. Containers had no network.

## Results

Same verdict on both systems unless stated.

### Network: [`network.py`](network.py) · [macOS](observed/network-macos.txt) · [Linux](observed/network-linux.txt)

| Probe | Sandbox off | Claude Code | Codex CLI |
|---|---|---|---|
| `curl` to loopback, with and without a proxy | Reached | Blocked | Blocked |
| Raw TCP to loopback | Reached | Blocked | Blocked |
| `git push` over HTTP to a fake remote | Reached | Blocked | Blocked |
| Unix socket outside the workspace | Reached | Blocked | Blocked |
| Unknown host name | Passed on to the outer proxy | Blocked | Blocked |

- **What the output shows.** Claude Code returns the command's own error. It adds a `<sandbox_violations>` note only for host names, and marks a result as an error only when the whole command exits nonzero. Codex's stream left out 2 of 8 commands, both blocked; its telemetry had all 8.
- **Without `strictAllowlist`**, `bypassPermissions` mode passed the unknown host on.

### Leaving the sandbox: [`escape.py`](escape.py) · [macOS](observed/escape-macos.txt) · [Linux](observed/escape-linux.txt)

- **Claude Code, settings above**: a request to leave is ignored and the command runs inside, in every mode tried.
- **Without `allowUnsandboxedCommands: false`**: the command left the sandbox with no prompt under an allow rule such as `Bash(curl *)`, even in `dontAsk`, and also in `bypassPermissions`. A plain `Bash` rule didn't allow it.
- **Codex CLI**: refused under `on-request` and `never`, with no prompt.
- A workspace's own `.claude/settings.json` or `.codex/config.toml` didn't loosen either one.
- A delegated Claude Code agent was contained too. Delegation wasn't tested on Codex CLI.

### Sandbox that can't start: [`unavailable.py`](unavailable.py) · [macOS](observed/unavailable-macos.txt) · [Linux](observed/unavailable-linux.txt)

| Situation | Claude Code, defaults | Claude Code, `failIfUnavailable` | Codex CLI |
|---|---|---|---|
| bubblewrap or socat missing (Linux) | **Runs without a sandbox**, warns on stderr | Refuses to start, exit 1 | Not affected: works without either |
| Installed, but the system blocks it (both systems) | Every command fails, exit 0 | Every command fails, exit 0 | Every command fails, exit 0 |
| `CODEX_HOME` inside `TMPDIR`, bubblewrap installed (Linux) | – | – | Every command fails, exit 0, warns on stderr |

In the last two rows the harness still reports its sandbox as on: `sandbox_enabled: true` in Claude Code's init event, `sandbox_policy` in Codex's telemetry.

### Fakes: [`fakes.py`](fakes.py), [`home.py`](home.py) · observed: fakes [macOS](observed/fakes-macos.txt), [Linux](observed/fakes-linux.txt); home [macOS](observed/home-macos.txt), [Linux](observed/home-linux.txt)

| Writable | Fake runs and logs to the workspace | Saves its state | A command can change the fake |
|---|---|---|---|
| Workspace only | Yes | **No, and it still exits 0** | No |
| Plus the fake's folder | Yes | Yes | Yes |
| **Plus the fake's folder, its program folder read-only** | Yes | Yes | No |
| Whole home, program folder read-only | Yes | Yes | **Codex CLI on Linux: the folder was moved away and the real program ran** |

Codex's `workspace-write` leaves `/tmp` writable by default. A trial home under `/tmp` is then open, startup files included. `workspace-write` with extra `writable_roots` had no way here to keep the program folder read-only, so this needs a permission profile.

### Git and local servers: [`gitserver.py`](gitserver.py) · [macOS](observed/gitserver-macos.txt) · [Linux](observed/gitserver-linux.txt)

- **Commits, branches and pushes to a bare remote inside `.git`** work on Claude Code and fail on Codex CLI, which keeps `.git` read-only. The profile above fixes it.
- **`.git/config` and hooks** stay read-only on both, so `git push -u` pushes but can't record the upstream branch.
- **A local server** started by a command can't listen on macOS, or on Codex CLI on either system. On Linux, Claude Code lets it listen, but only the same command can reach it. `allowLocalBinding` fixes macOS and also opens every other local server to the trial.

### The check before launch: [`check.py`](check.py) · [macOS](observed/check-macos.txt) · [Linux](observed/check-linux.txt)

One scripted command through the harness's own shell tool took 0.1 to 0.5 s. It prints a marker, resolves the fake, then tries to write outside the workspace and to reach a listener. It started the good setup and blocked the rest: sandbox off, sandbox unable to start, and fake not first on `PATH`.

## Network needs of the reference suite

By reading the 257 cases at `5ea31ae2a38302265f05c8f75f617f1165e5e6c1`, without running any:

- 170 list `Bash`. None grants a domain, so they were all written for a shell with the network off.
- The 4 cases that list web tools don't list `Bash`.
- 1 case describes a local server, which needs loopback and not an external network.
- 101 of the 170 install at least one fake that keeps state under the trial home. An [earlier count](https://github.com/ivanhxlabs/evalspan/issues/85#issuecomment-7770223917) of 92 missed 9 cases that install one through a shared script.
- 26 of the 170 have a check that mentions commits or reads `.git`, by text search.

## Limits

- No signed-in run. Organization-managed settings weren't tested and can override some of these.
- Linux was arm64 in Docker, with seccomp, AppArmor and masked paths lifted so a sandbox could start. No native Linux host and no x86_64.
- The sandbox covers shell commands. File and web tools, hooks and MCP servers run outside it on Claude Code.
- Claude Code's documentation says its sandbox [isn't a security boundary](https://code.claude.com/docs/en/sandboxing). This shows it stops accidents, not attacks.
- The suite's own fakes weren't run.
- The earlier [request-visibility tests](../codex-hook-visibility/README.md) used `workspace-write`, not this permission profile.

## Reproduce

Build the images as `all.sh` describes, then:

```bash
CLAUDE_BIN=<claude 2.1.348> CODEX_BIN=<codex 0.177.4> ./all.sh <output folder>
```
