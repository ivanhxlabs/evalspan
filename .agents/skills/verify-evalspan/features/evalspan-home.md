# EvalSpan's folder

EvalSpan keeps everything it saves, adapter registrations included, in `~/.evalspan` or the absolute path in `EVALSPAN_HOME`. It refuses a folder inside a Git repository, a relative `EVALSPAN_HOME` and a folder it can't use, and keeps what it writes private: folders 0700, files 0600, whatever the umask.

## Sub-features

- `home-env` puts registrations in `EVALSPAN_HOME` and never creates `~/.evalspan` while it is set.
- `home-default` falls back to `$HOME/.evalspan` when `EVALSPAN_HOME` is unset.
- `home-relative` refuses a relative `EVALSPAN_HOME` (exit 2 `invalid_home`).
- `home-in-repo` refuses a folder inside a Git repository, also through a symlink (exit 2 `home_in_repository`).
- `home-unusable` refuses a folder under a regular file (exit 6 `home_unavailable`) without launching the adapter.
- `home-private` makes the folder 0700 and `adapters.json` 0600 under `umask 000`. A folder or file that is group- or world-writable or owned by someone else is refused before any adapter launch (exit 2 `home_writable_by_others`). A folder that was loosened by hand is read as long as only its owner can write it (e.g. `0755`), and the next mutating command (`adapter register`, `adapter remove`, `adapter check` or `run`) sets it back to 0700.

## How to get to it (user POV)

- Set or unset `EVALSPAN_HOME` before any stateful `evalspan` command (`adapter ...`, `preview`, `run`, `history`, `show`, `compare`).

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes. Change the environment for one step with `verify.sh exec "$RUN" LABEL -- /usr/bin/env VAR=value evalspan ...` (or `/usr/bin/env -u EVALSPAN_HOME evalspan ...`).

- **Moved folder.** Register `replay` normally. `adapters.json.after` exists and `evalspan-home.ls` shows `drwx------` on `.` and `-rw-------` on `adapters.json`. `verify.sh exec "$RUN" no-default -- /bin/ls -a "$RUN/sandbox/home"` shows no `.evalspan`.
- **Default folder.** `verify.sh exec "$RUN" default -- /usr/bin/env -u EVALSPAN_HOME evalspan --json 1 adapter register other scripted-adapter --fixture "$F"`. Exit 0; `$RUN/sandbox/home/.evalspan/adapters.json` holds only `other`, and the moved folder still holds only `replay`.
- **Relative.** `verify.sh exec "$RUN" relative -- /usr/bin/env EVALSPAN_HOME=rel evalspan --json 1 adapter list`. Exit 2 `invalid_home`.
- **In a repository.** `verify.sh exec "$RUN" git-init -- /usr/bin/git init -q "$RUN/sandbox/work/repo"`, then `verify.sh exec "$RUN" in-repo -- /usr/bin/env EVALSPAN_HOME="$RUN/sandbox/work/repo/es" evalspan --json 1 adapter list`. Exit 2 `home_in_repository`, `nextAction` says to choose a folder outside any Git repository.
- **Unusable.** `verify.sh exec "$RUN" blocker -- /usr/bin/touch "$RUN/sandbox/work/blocker"`, then register with `EVALSPAN_HOME="$RUN/sandbox/work/blocker/es"` and `--log "$L"`. Exit 6 `home_unavailable`; `$L` gains no line.
- **Private under an open umask.** In a fresh run (a new `launch`), make this the first register, so the folder is created under `umask 000` rather than reused: `verify.sh exec "$RUN" umask -- /bin/sh -c 'umask 000; exec evalspan adapter register priv scripted-adapter --fixture "$0"' "$F"`. `evalspan-home.ls` shows `drwx------` and `-rw-------`.
- **A run restores privacy.** With `replay` registered from `answer.json` (see run.md), `verify.sh exec "$RUN" loosen -- /bin/chmod 755 "$RUN/sandbox/evalspan-home"`, then `verify.sh answer "$RUN" run-loose $'y\n' -- --json 1 run plan.json`. Exit 0, and `ls -ld` on the folder shows `drwx------` again.

## Gotchas

- `/tmp` on macOS is `/private/tmp`; EvalSpan prints resolved paths, so compare against `/private/tmp/...`.
- Running `git init` directly in `$RUN/sandbox/work` (or an ancestor) makes `doctor` report the sandbox as a repository afterwards; initializing a subfolder such as `$RUN/sandbox/work/repo` leaves `doctor` green because `doctor` checks `git -C "$run/sandbox/work" rev-parse --git-dir`.
- `EVALSPAN_VERIFY_ROOT` must itself be outside any Git repository, or every command fails with `home_in_repository`.
