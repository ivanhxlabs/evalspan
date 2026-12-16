# Which command runs when a case installs a fake CLI?

Evidence for [Do the reference suite's fake CLIs load in a Pi trial's shell?](https://github.com/ivanhxlabs/evalspan/issues/97) Run on 2026-12-16 with Pi 1.10.0, Codex CLI 0.177.4 and Claude Code 2.1.348, on macOS 27.2 arm64 and Debian 12 arm64.

**With default settings, none of the three harnesses reliably runs the fake.** Starting the harness from the environment that the trial's `~/.zshenv` produces fixes all three. Codex CLI also needs `allow_login_shell=false`.

## Method

The cases install a fake by adding its folder to `PATH` in the trial home's `~/.zshenv`. [`harness.py`](harness.py) does the same with invented fakes, then has each real harness binary run one scripted shell command that reports which copy it finds.

- `span-tracker` is invented. Its "real" copy sits in an ordinary folder on `PATH`.
- `uuidgen`, `jq` and `md5sum` are harmless commands that also exist in a system folder, and in Homebrew for `jq`. They stand in for real tools installed there.
- `token` shows whether a variable exported by `~/.zshenv` arrived.
- The model is a scripted loopback server. There was no sign-in, quota or external network. On macOS a process sandbox allowed only that server and blocked the credential folders; on Linux the container had no network.

[`shells.sh`](shells.sh) repeats the lookup with plain shells. Full output: [macOS](observed-macos.txt), [Linux](observed-linux.txt).

## Results

| Harness, default settings | What runs a command | macOS | Linux |
|---|---|---|---|
| Pi | `/bin/bash -c` | Real tool | Real tool |
| Codex CLI | The account's login shell with `-lc`, whatever `$SHELL` says | Real tool if it is in `/usr/bin` or Homebrew | Real tool if the account uses bash; fake if zsh |
| Claude Code, `claude -p` | `zsh -c` after loading its own shell snapshot | Real tool | Real tool |

- **Pi** never reads `~/.zshenv`.
- **Codex CLI** reads it, then macOS's `/etc/zprofile` runs `path_helper`, which moves the system and Homebrew folders ahead of the fake. `allow_login_shell=false` stops that.
- **Claude Code** reads it, then its snapshot resets `PATH` to the one Claude Code was started with. Variables such as `token` survive, so the setup looks half right.

### Ways to make Pi find the fake

| Setting | Fake found | Drawback |
|---|---|---|
| `shellPath` set to zsh | Yes | The real tool runs if `ZDOTDIR` points elsewhere. Pi documents the setting for Bash |
| `shellCommandPrefix` that sources `~/.zshenv` | Yes | Runs a zsh file in bash |
| `BASH_ENV=~/.zshenv` | Yes | macOS's bash 3.2 skipped it when stdin was a socket |
| Fake folder first in `PATH` | Yes | Other variables from `~/.zshenv` are lost |
| **Start Pi from the `~/.zshenv` environment** | Yes | None seen; needs no Pi setting |

A workspace's own `.pi/settings.json` can undo any of these when Pi runs with `--approve`. Without `--approve` it was ignored.

### The launch recipe

```bash
HOME=<trial home> zsh -c 'exec "$@"' launch <harness> <args>
```

The fake ran and the variable arrived on all three harnesses and both systems, with `allow_login_shell=false` on Codex CLI.

If the harness then runs under a different home, that home's startup files matter again. An alias in its `~/.zshrc` beat the fake on Claude Code, and a `PATH` edit in its `~/.zshenv` beat it on Codex CLI on macOS. Pi was unaffected.

### A check that can pass wrongly

Pi's RPC `bash` command needs no model and uses the same settings as its `bash` tool. But when an extension replaced the `bash` tool, RPC reported the fake while the tool ran the real command. Asking the harness's own shell tool through the scripted model caught every case here, in about one second per harness.

## Limits

- The lookup ran once, at the start. Nothing here stops a command that uses a full path, changes `PATH`, or opens another login shell. `shells.sh` shows `bash -lc` and `zsh -lc` finding the real system tool on macOS even when the fake folder was first in `PATH`.
- Codex CLI was driven with `gpt-5.4`, which its metadata did not recognise, because the default model was offered no plain shell tool here. Its code-mode tool was not tested.
- The harnesses' own sandboxes were off. No real sign-in was used, so whether one works under a trial home is unknown.
- The suite's own cases and fakes were not run.

## Reproduce

```bash
BREW_DIR=/opt/homebrew/bin BREW_TOOL=jq bash shells.sh
python3 harness.py pi=<path to pi's dist/cli.js> codex=<codex binary> claude=<claude binary>
```

For Linux, build the [`Dockerfile`](Dockerfile) and run both scripts with `docker run --network none`.
