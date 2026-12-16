# Can a trial have its own home and stay signed in?

Evidence for [Can Claude Code and Pi stay signed in when a trial has its own home folder?](https://github.com/ivanhxlabs/evalspan/issues/102) Run on 2026-12-16 with Claude Code 2.1.348 and Pi 1.10.0, on macOS 27.2 arm64 and in a Debian 12 arm64 container. A decision-only experiment, not product code.

**Yes, by linking a few paths into the trial's home.** EvalSpan never opens them. Choosing the wrong link can sign the user out of their own session.

## Setup that worked

| | Links in the trial's home | Turn the user's settings off with |
|---|---|---|
| Claude Code, macOS | `.claude` and `Library/Keychains`, to the real ones | `--setting-sources '' --strict-mcp-config --no-session-persistence` and `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` |
| Claude Code, Linux | `.claude`, to the real one | Same |
| Pi, both | `.pi/agent/auth.json`, to the real one | Nothing needed |

Leave `CLAUDE_CONFIG_DIR` and `PI_CODING_AGENT_DIR` unset. Create the links after the case's setup script has run, and don't start the trial if the script already created one of those paths.

## Method

[`lab.py`](lab.py) runs the real binaries with an invented user home, a fresh trial home and a fake provider. The provider issues short-lived tokens and accepts each refresh token once, which is how Claude Code's docs [describe theirs](https://code.claude.com/docs/en/env-vars). The fake sign-in was a throwaway login keychain on macOS and the harness's own file on Linux. On macOS an outer sandbox denied the network and the real sign-in files. The container had no network.

## Results

### Sign-in and refresh: [`signin.py`](signin.py) · [macOS](observed/signin-macos.txt) · [Linux](observed/signin-linux.txt)

Each setup ran with a valid and an expired token. Then the user's own session ran again.

| Setup | macOS | Linux |
|---|---|---|
| Claude Code: trial home only | Signed out | Signed out |
| Claude Code: real `CLAUDE_CONFIG_DIR` | **Signed out**, even with the keychain linked | Works |
| Claude Code: `Library/Keychains` linked | Works alone, but see the next test | – |
| Claude Code: `.credentials.json` linked | – | **The trial's refresh signs the user out** |
| Claude Code: undocumented `CLAUDE_SECURESTORAGE_CONFIG_DIR` | Signed out | Works |
| Pi: trial home only | Signed out | Signed out |
| Pi: real `PI_CODING_AGENT_DIR` | Works | Works |
| Pi: `auth.json` linked | Works | Works |

- **macOS.** `security` finds the login keychain through `HOME`. Setting `CLAUDE_CONFIG_DIR`, even to the default folder, [makes Claude Code look for a different entry](https://code.claude.com/docs/en/authentication#credential-management).
- **Linux.** Claude Code replaces the linked credentials file instead of writing through it. The new token stays in the trial and the user keeps a used one. Pi writes through the link.

### Refreshing at the same moment: [`race.py`](race.py) · [macOS](observed/race-macos.txt) · [Linux](observed/race-linux.txt)

A trial and the user's own session started together with an expired token, five times per setup.

| Setup | User still signed in afterwards |
|---|---|
| Claude Code, macOS: only `Library/Keychains` linked | **2 of 5** |
| Claude Code, macOS: the same plus real `CLAUDE_CONFIG_DIR` and empty `CLAUDE_SECURESTORAGE_CONFIG_DIR` | **2 of 5** |
| Claude Code, both: `.claude` linked too | 5 of 5 |
| Claude Code, Linux: either config variable | 5 of 5 |
| Pi, both: either setup | 5 of 5 |
| Two sessions in the user's own home (control) | 5 of 5 |

Claude Code's refresh lock is a file in its config folder. A trial with its own config folder doesn't see the user's lock, so both spend the same token.

### What comes along: [`leaks.py`](leaks.py) · [macOS](observed/leaks-macos.txt) · [Linux](observed/leaks-linux.txt)

The user home held marked instructions, rules, skills, agents, commands, hooks, MCP servers, extensions and settings. Same on both systems.

| Setup | Reached the trial |
|---|---|
| Claude Code, real config folder, no flags | Instructions, rules, skill, agent, command, hook, output style, auto memory |
| Same, with the three flags | Auto memory for that workspace path only |
| **`.claude` linked, flags and `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1`** | Nothing |
| Pi, real agent folder, no flags | Instructions, skill, extra system prompt, MCP server, extension, default tools, shell prefix |
| Same, with every `--no-…` flag, `--append-system-prompt` and `--tools` | **The shell prefix still ran before each command** |
| **Pi, `auth.json` linked, no flags** | Nothing |

Claude Code still writes a backup of its state file and one plugin cache file into the real `.claude`.

### Long-lived token: [`longlived.py`](longlived.py) · [macOS](observed/longlived-macos.txt) · [Linux](observed/longlived-linux.txt)

A token from the documented `claude setup-token`, exported by the user as `CLAUDE_CODE_OAUTH_TOKEN`, worked in a trial home with no links. It is never refreshed, so it can't sign anyone out. A shell command didn't see it in its environment.

### Checking before launch: [`status.py`](status.py) · [macOS](observed/status-macos.txt) · [Linux](observed/status-linux.txt) · real sign-in [macOS](observed/real-status-macos.txt)

`claude auth status` and `pi auth check --provider <name> --json --no-refresh` exit 0 when the links work and 1 when they don't. They don't prove the provider will accept the token. On Linux, Claude Code's command refreshed an expired token.

With the owner's approval, [`real-status.sh`](real-status.sh) ran both once against the real sign-ins on macOS: signed out in an empty trial home, signed in with the links. No prompt was sent.

## Limits

- No real request or real refresh from a trial home. The real providers may treat a reused refresh token differently.
- No real sign-in on Linux, no native Linux host and no x86_64.
- Pi was tested with its `openai` ChatGPT sign-in only. Its other providers use the same file.
- Claude Code must have been signed in without `CLAUDE_CONFIG_DIR`. Organization-managed settings weren't tested.
- The links give a trial no access it lacked: its commands run as the same user. Whether the harness sandbox should also deny reading the sign-in files wasn't tested.
- Pi's launcher looks for an installer-provided Node under `HOME`. In a trial home it needs Node on `PATH`, or `XDG_DATA_HOME` pointed at the real folder. Read in the script, not tested.
- By text search, no case in the reference suite touches `.claude` or `.pi` in the home folder.
