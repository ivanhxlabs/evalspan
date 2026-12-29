# Output and exit codes

Every command writes plain text for a person, or with `--json 1` exactly one versioned JSON object on stdout for a script. Exit codes are shared: 0 ok, 2 invalid request, 5 refused, 6 EvalSpan failed. `run` also uses 1, 3 (including `batch_paused`) and 4 for its outcome (see run.md), and `adapter check` uses 1 when a scenario fails (see adapter-check.md).

## Sub-features

- `json-envelope` writes `{"version":1,"action":...,"ok":...}` with `data` (plus optional top-level `page` and `warnings`) or `error{code,message,details,nextAction}`. `action` is `null` on parse or command-flag validation errors (including when a command name was given) as well as when no command was recognised.
- `json-version` refuses any `--json` version but `1` before doing anything (`json_version_unsupported`, `details.supported` `[1]`).
- `help` prints usage with exit 0, also as JSON (`action` `help`).
- `usage-errors` gives exit 2 for no command, unknown command or flag, and wrong arguments.
- `plain-errors` writes `evalspan: <message>` and the next action to stderr, nothing to stdout.

## How to get to it (user POV)

- `evalspan --help`, `evalspan --json 1 --help`
- `--json 1` (or `--json=1`) anywhere before a passed-through program.

## Driving it with verify.sh

Preconditions:

- Baseline run, `doctor` passes.

- **Help.** `verify.sh run "$RUN" help -- --help`. Exit 0, usage lists `preview`, `run`, `history`, `show`, `compare`, `adapter list`, `adapter register`, `adapter remove` and `adapter check` (and omits hidden `adapter-exec`). `verify.sh run "$RUN" help-json -- --json 1 --help`: one object, `"action":"help","ok":true`, `data.usage` holds the same text.
- **No command.** `verify.sh run "$RUN" none -- --json 1`. Exit 2 `missing_command`, `"action"` is `null`. Usage also goes to stderr.
- **Unknown command and flag.** `... --json 1 rehearse` gives exit 2 `unknown_command`; `... --json 1 adapter list --shade` gives exit 2 `unknown_flag`. Both have `nextAction` `Run evalspan --help for the commands.`
- **Bad JSON version.** `verify.sh run "$RUN" json2 -- --json 2 adapter list`. Exit 2 `json_version_unsupported`, `details.supported` `[1]`. `--json` with no value (`... adapter list --json`) gives exit 2, empty stdout and `--json needs a version` on stderr.
- **Refused (5).** Register `replay` twice; the second is exit 5 `adapter_already_registered` (see adapter-register.md).
- **Failed (6).** Register with `EVALSPAN_HOME` under a regular file (see evalspan-home.md). Exit 6 `home_unavailable`; the plain form's stderr starts with `evalspan:` and a space.
- **Proof.** For each JSON step, `stdout` holds one line that parses as one object (`verify.sh exec "$RUN" parse -- /usr/bin/python3 -I -c 'import json,sys; json.load(open(sys.argv[1]))' "$RUN/evidence/NN-label/stdout"` exits 0).

## Gotchas

- With an unsupported `--json` version, EvalSpan still answers in JSON (version 1) so a script can read the refusal.
- The hidden `adapter-exec` plumbing subcommand never accepts `--json` (see [builtin-adapter-exec.md](./builtin-adapter-exec.md)).
- Messages may change wording; `error.code` and exit codes are the stable contract.
