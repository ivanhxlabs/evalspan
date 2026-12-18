# Case files, setup scripts and file checks

A maintainer lists a native case's input files under `files` and its setup script under `setup`. The plan can move one input with `destinations`. Each trial gets a fresh workspace with the inputs at their relative paths. The setup script runs there before the harness starts. Then `file_exists` and `regex` with a file target judge what the trial created or wrote.

## Sub-features

- `inputs` `"files": ["fixtures/notes.txt", "fixtures/deep"]` are paths relative to the suite's folder, files or folders. Each lands in the workspace at the same relative path. The preview's JSON lists them under `data.cases[].inputs[]` (`entry`, `source`, `destination`), and the plain preview prints `input X: copied to Y in the workspace`.
- `destinations` `"suites": {"geo": {..., "destinations": {"fixtures/notes.txt": "docs/brief.txt"}}}` moves that one input. The prompt sent to the adapter is never changed.
- `input-errors` (exit 2, nothing launched): a missing input, an absolute one, one with `..`, one reached through a link out of the suite's folder, one that holds the suite file (such as `"."`), and two inputs at the same or nested paths give `case_invalid`. A destination that collides, escapes or names no input gives `plan_invalid`. Each message names the path.
- `setup` `"setup": "setup.sh"` runs with `/bin/bash`, in the workspace (inputs already copied), as the maintainer, with a 120-second limit. It gets only `PATH`, `HOME` (the trial's own home), `TMPDIR` and `TERM=dumb`. It runs before the adapter. If it exits non-zero or times out, the trial `status` is `setup error`, the harness never starts, every finding is `inconclusive` (never `failed`) and the exit is 3. Its output is saved as `attempts/N/setup-output`.
- `preview-setup` the preview lists each case's setup script (`data.cases[].setup`: `script`, `path`, `runs`, `timeoutSeconds` 120) and says it runs as you, outside any sandbox. The plain preview and the confirmation print `Setup scripts: N. Each runs as you, outside any sandbox ... Only run suites you trust.` A suite without one prints `Setup scripts: none`.
- `file-exists` `{"type": "file_exists", "path": GLOB, "exists": true|false}` passes only for a regular file that didn't exist when the harness started. Inputs, files the setup made, files the trial only rewrote and links don't count. `*` stays in one folder and `**` crosses folders. With `exists: false`, it passes only when no created file matches. If the workspace can't be compared afterwards, the trial's `created` is `null` and both file checks are a `grader error`.
- `relaunch-check` inputs and the setup script are resolved again against the suite's folder when each trial starts. One swapped for a link out of the folder after the preview makes that trial a `setup error`, and nothing outside the folder is copied or run.
- `regex-file` `"target": {"source": "file", "path": "out/report.md"}` searches the file's contents after the trial. `not_contains` on a missing file is `inconclusive`, and `contains` on a missing file is `failed`.
- `case-errors` duplicate case IDs, duplicate check names, unsafe check paths (absolute or `..`) and a case without checks are exit 2 `case_invalid`, naming the ID, check or path.
- `people-fields` `name`, `description`, `expected_outcome` and `tags` are accepted on a native case. The adapter's request is the same with or without them, apart from the batch ID, workspace path and output path.

## How to get to it (user POV)

- Write `files`, `setup` and checks into a native suite, and `destinations` into the plan's suite entry.
- `evalspan [--json 1] preview PLAN`, then `evalspan [--json 1] run PLAN` at a terminal.

## Driving it with verify.sh

Preconditions:

- A baseline run with `doctor` passing (see [run.md](./run.md)).
- Write a fixture `$RUN/fixtures/files.json` that copies `answer.json` but adds two keys to `run`: `"recordWorkspaceTo": "<RUN>/evidence/workspace-seen.json"` (the scripted adapter writes `{"workspace": DIR, "files": {relpath: contents}}` there as it starts, which shows what the harness was given) and `"writeFiles": {"out/report.md": "Capital: Port Amsel\n"}` (files it then creates in the workspace, as a harness would). Register it with `verify.sh run "$RUN" register-files -- adapter register files scripted-adapter --fixture "$RUN/fixtures/files.json" --log "$RUN/evidence/files-launches.log" --requests "$RUN/evidence/files-requests.jsonl"`. `--requests` saves each JSON request the adapter got.
- Under `$RUN/sandbox/work/evals/` write `fixtures/notes.txt`, `fixtures/deep/map.txt` and `setup.sh` (for example `printf 'ran in %s\n' "$(pwd -P)" > made-by-setup.txt`). Write a suite `evals/files.json` with case 7 listing `"files": ["fixtures/notes.txt", "fixtures/deep"]`, `"setup": "setup.sh"`, and checks of each kind. Write a plan `files-plan.json` pointing at it with target adapter `files`. Use `verify.sh exec "$RUN" LABEL -- /bin/sh -c '...'` to write files inside the sandbox.

- **Inputs keep their paths.** Run the plan answered `y`. `workspace-seen.json` lists `fixtures/notes.txt` and `fixtures/deep/map.txt` with the same contents, plus `made-by-setup.txt`. Its `workspace` path is outside `sandbox/work` and has no `evalspan`, `trial` or `eval` in it.
- **Destinations.** Add `"destinations": {"fixtures/notes.txt": "docs/brief.txt"}` to the plan's suite entry and run it again. The workspace has `docs/brief.txt` and no `fixtures/notes.txt`. The last line of `files-requests.jsonl` still has the case's prompt unchanged. The preview shows `destination` `docs/brief.txt`.
- **Input errors.** For each bad input above, edit the suite or plan, then run `preview` and `run` answered `y`. Each is exit 2 with the code and path named, and `files-launches.log` gains no `run` line.
- **Setup environment.** A `setup.sh` of `env | cut -d= -f1 | sort > env-names.txt`, run through `verify.sh exec "$RUN" LABEL -- /usr/bin/env LC_ALL=C TZ=UTC EVAL_TOKEN=x <the answer step>` or with `ANSWER_ENV='LC_ALL=C TZ=UTC'` on the `answer` step, leaves `env-names.txt` holding only `PATH`, `HOME`, `TMPDIR`, `TERM` and the shell's own `PWD`, `SHLVL` and `_`.
- **Swapped after the preview.** Give case 7 a `setup.sh` that replaces `evals/fixtures/notes.txt` with a link to a file outside `sandbox/work/evals` (`rm` then `ln -s`), and give case 8 `"files": ["fixtures/notes.txt"]`. Run it answered `y`. Case 8's trial is `setup error`, and `workspace-seen.json` never holds the outside file's text. Without the swap, case 8 completes.
- **Setup order and failure.** With a working `setup.sh`, the workspace the adapter saw holds `made-by-setup.txt`, and its first line is `ran in <workspace>`. Change `setup.sh` to `exit 4` and run: exit 3, trial `status` `setup error`, `problem` naming `setup.sh` and status 4, findings `inconclusive`, `counts.failed` 0, and no new `run` line in the launch log. For the timeout, use `sleep 125` and wait about two minutes: the same result, with `problem` saying it didn't finish within 120 seconds. Restoring the script gives exit 0.
- **Preview lists setup scripts.** Give two cases different scripts and leave a third with none. `--json 1 preview` lists `setup` on the first two and `null` on the third, with `runs` saying "as you, outside any sandbox". Plain `preview` prints both scripts and `Setup scripts: 2`. The `terminal` file of a `run` answered `n` shows the same lines. A suite with no scripts prints `Setup scripts: none`.
- **file_exists.** A `writeFiles` key `"link:out/report.md"` makes a link instead of a file, and the link doesn't count as created. A key `"unreadable:locked"` makes a folder nobody can read, which makes `created` `null` and file checks `grader error`. With `writeFiles` `{"out/report.md": ...}`, `{"path": "out/*.md"}` passes, and a check on an input path (`fixtures/notes.txt`) or on `made-by-setup.txt` fails. So does one on an input the fixture rewrites, for example by adding `"fixtures/notes.txt": "rewritten"` to `writeFiles`. `{"path": "out/*.md", "exists": false}` fails, and passes once `writeFiles` makes no match.
- **regex on a file.** `{"type": "regex", "pattern": "Port Amsel", "target": {"source": "file", "path": "out/report.md"}}` passes, and fails when `writeFiles` gives that file other text. With `"match": "not_contains"` and no such file (drop it from `writeFiles`), the finding is `inconclusive` and the exit is 3.
- **Case errors.** Two cases with `"id": 7`, two checks named alike, `"path": "../x"` or `"/etc/passwd"`, or `"checks": []` each give exit 2 `case_invalid` with the ID, name or path in the message.
- **Fields for people.** Add `"name"`, `"description"`, `"expected_outcome"` and `"tags": ["a"]` to the case and run it, then remove them and run again. The two request lines are equal once `batch`, `workspace` and `harnessOutput` are removed, and both results have the same outcome. `"tags": "a"` is exit 2 naming `tags`.

## Gotchas

- `recordWorkspaceTo` and `writeFiles` are fixture keys of the scripted adapter, not EvalSpan settings. `writeFiles` writes through the workspace only, and a `link:` or `unreadable:` prefix on a key plants a link or an unreadable folder.
- The workspace is deleted after the trial, so `workspace-seen.json` is the only view of it. A trial's created files are listed in the result as `created`.
- The 120-second setup limit is fixed. Nothing in a plan shortens it, so the timeout step takes about two minutes.
- `setup.sh` runs with `/bin/bash` and needs no execute bit.
