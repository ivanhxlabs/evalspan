# Run a case on Pi

A maintainer names Pi and a full `provider/model` in the plan. EvalSpan checks Pi's sign-in without a prompt, warns that Pi has no sandbox, then runs the case after confirmation. No Claude Code installation or account is needed.

For the shell marker, missing protections, explicit Bash grant and declared fakes, use [Pi's launch check](pi-launch-check.md). `pi-check.log` records those offline checks separately from the trials in `pi-spy.log`. A replay replaces only the trial.

## Sub-features

- `pi-only`: built-in listing and a complete run without Claude Code.
- `pi-preview`: offline sign-in, missing billing information and signed-out refusal.
- `pi-run`: answer, full model, effort, usage, grading and saved result.
- `pi-args`: explicit provider and model, no approval or inherited tools.
- `pi-home`: fresh home, only the sign-in linked, cleanup and setup collisions.
- `pi-personal`: settings, shell prefix, skills, extensions, context and environment isolation.
- `pi-zsh`: Pi starts as `HOME=<trial home> zsh -c 'exec "$@" 1>&3 3>&-' launch pi ...` with `zsh`'s startup stdout and stderr discarded (`/dev/null`), so a noisy `~/.zshenv` still passes `pi auth check`, `pi --list-models` and `pi -p --mode json` with clean `saved harness output`, exported variables delivered, fd 3 closed, and background processes holding fd 3 torn down with the process group.
- `pi-refresh`: concurrent use of an expired fake sign-in, then a separate successful session.

## How to get to it (user POV)

Use `adapter list`, `preview pi-plan.json`, `run pi-plan.json`, then `show BATCH`. The same suite works for other targets. The provider is the part of `model` before the first slash. `effort` selects Pi's thinking level.

## Driving it with verify.sh

Preconditions: fresh `launch`, `doctor` passes. Use the installed Pi 1.10.0 (`pi` or `PI_BIN`), Node supporting `--use-env-proxy`, and zsh. Use only `verify.sh pi` to set up Pi. Never use your own home, credentials or provider. For each new run stage the same plan in `$RUN/sandbox/work` beside the supplied `evals/geo.json`:

```sh
verify.sh exec "$RUN" plan -- /bin/sh -c 'printf "%s\n" "$1" >pi-plan.json' sh '{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/geo.json"}},"targets":{"local":{"adapter":"pi","model":"openai/gpt-6.2-sol","effort":"low"}}}'
verify.sh pi "$RUN" --reply 'Port Amsel'
verify.sh doctor "$RUN"
```

On an older checkout without `verify.sh pi`, stage the plan, list, preview and answer the run in that checkout's bare verification sandbox. Record the refusal (also try omitting `effort` to distinguish an unsupported setting from an unbuilt adapter). If the built-in is absent, that refusal is the baseline for all dependent probes; don't start a standalone session there.

- **pi-only.** `verify.sh exec "$RUN" path -- /bin/sh -c 'command -v pi && command -v node && ! command -v claude'` exits 0. `verify.sh run "$RUN" list -- --json 1 adapter list` shows `pi` built-in, `describe.harness.name` Pi with version, and `claude-code` with `harness_not_found`. Require **pi-run** on this same PATH.
- **pi-preview.** `verify.sh run "$RUN" preview -- --json 1 preview pi-plan.json` and the plain preview: exit 0, `targets[0].signIn` logged in, method `oauth`, provider `openai`, billing `billing type not reported`. Both warn about no sandbox and no read denial. In `$RUN/evidence/pi-spy.log` expect `auth check --provider openai --json --no-refresh`, no `-p`; `fake-model.log` is empty. Move the sandbox's `.pi/agent/auth.json` aside, repeat preview (exit 5 `harness_signed_out`, no prompt), then rerun `verify.sh pi "$RUN" --reply 'Port Amsel'` to reset it.
- **pi-run.** `verify.sh answer "$RUN" trial $'y\n' -- --json 1 run pi-plan.json`. Check the terminal warning and question, exit 0, `evaluations[0].trials[0]` completed with answer `Port Amsel`, `reportedModel` `openai/gpt-6.2-sol`, `effort` `low`, `usage` 11 input and 5 output tokens, estimated cost and a passed finding. Require one authorized `model` entry for `api.openai.com` with the Veloria prompt and model `gpt-6.2-sol`. `verify.sh run "$RUN" saved -- --json 1 show BATCH` with the ID from stderr must agree without another model call. Control: `verify.sh pi "$RUN" --reply Lindmark`, repeat the run, expect exit 1 and a failed finding. Reset to `Port Amsel` before the next probe. Pi 1.10.0 doesn't record the answering model on OpenAI's Responses route, so `--reply-model gpt-other` still reports `openai/gpt-6.2-sol` and completes; only a Pi stream with `responseModel` sets a trial aside, which the e2e replay covers.
- **pi-args.** Inspect every trial `args: -p` block for `--mode json`, `--provider openai`, `--model gpt-6.2-sol`, `--thinking low`, `--no-tools`, `--no-skills`, `--no-extensions`, `--no-context-files`, `--no-mcp`, `--no-approve` and neither `--approve` nor `-a`. Remove `openai/` in a copy of the plan, or append `:high`: preview exits 2 `plan_invalid` without another prompt. A model with a colon that isn't a thinking level, such as `amazon-bedrock/amazon.nova-lite-v1:0`, isn't refused as `plan_invalid`.
- **pi-home.** Compare two runs' `-p` blocks. Each has a different temporary `HOME`, a sibling `work` cwd, and only `link: .pi/agent/auth.json -> $RUN/sandbox/home/.pi/agent/auth.json` (with the path expanded). Neither `PI_CODING_AGENT_DIR` nor `EVALSPAN_HOME` is present. Use `verify.sh exec` with `test ! -L` on each former trial link, `test ! -e` on each trial home and `test -f` on the sandbox target. In a copy of the suite add `"setup":"setup.sh"` to case 7 and point a plan copy at it. Write `mkdir -p "$HOME/.pi/agent"; touch "$HOME/.pi/agent/auth.json"` to the script beside the suite. Run it: exit 3, setup error, no new prompt or model call. Replacing `touch` with `true` lets it run.
- **pi-personal.** In the sandbox home plant `.pi/agent/AGENTS.md` and `APPEND_SYSTEM.md` containing `MARK-personal`, `skills/marked/SKILL.md` under that agent folder with frontmatter `name: marked` and `description: MARK-personal`, `extensions/marked.ts` exporting `export default function() { throw Error('MARK-personal') }`, and `settings.json` with `{"shellCommandPrefix":"touch prefix-ran","defaultThinkingLevel":"high","defaultTools":["bash"]}`. Run the unmodified plan with `ANSWER_ENV="PI_CODING_AGENT_DIR=$RUN/sandbox/home/.pi/agent EVAL_PRIVATE=MARK-personal"` before `verify.sh answer`. The spy's `--version` block shows the planted paths in the sandbox; the trial `-p` block has no `present:` lines and neither variable, and passes **pi-args** and **pi-home**. Require a completed trial, no `prefix-ran` in `created`, low effort, and the actual Veloria prompt but no marker or enabled tools in the latest fake request. The absence of tool use alone doesn't show settings were absent.
- **pi-zsh.** With a setup script `printf 'echo hello from zshenv\necho err from zshenv >&2\nexport EVAL_FROM_ZSHENV=loaded\n' > "$HOME/.zshenv"`: the run completes (exit 0), `pi auth check` and `pi --list-models` succeed, `attempts/1/harness-output` contains only Pi's JSONL stream with no `from zshenv` lines, `attempts/1/adapter-stderr` has no `from zshenv` lines, and `EVAL_FROM_ZSHENV=loaded` reaches Pi. Control: without `.zshenv`, `EVAL_FROM_ZSHENV` is unset. Offline (with a fake `$RUN/bin/pi` handling `--version`, `auth`, `--list-models`, and `-p` and fake `$RUN/sandbox/home/.pi/agent/auth.json`), probe `(exec 4>&3) 2>/dev/null` and `(exec 4>&1) 2>/dev/null` across all three commands to confirm fd 3 is closed while fd 1 is open; also spawn `(touch "$started"; sleep 0.4; touch "$survived"; sleep 25) &` from `.zshenv` during `auth` and `--list-models` to verify the run completes promptly without hanging and `$survived` is absent after 600 ms. Opposite-outcome controls: let preview sign in normally, then have `.zshenv` print valid `{"status":"ready","provider":"openai","authType":"oauth"}` while fake `pi auth` records the trial call and exits 0 without output. Require `setup error` (exit 3), no second `--list-models` and no `-p` launch; junk printed by fake `pi -p` itself still breaks the trial (exit 3).
- **pi-refresh.** Use a fresh run and the same plan, but start `EXPIRED=1 verify.sh pi "$RUN" --reply 'Port Amsel' --refresh-delay 5s`. Start the confirmed trial in the background. Once its spy marks the launch, start the sandbox maintainer's own Pi through the same spy:

```sh
verify.sh answer "$RUN" race $'y\n' -- --json 1 run pi-plan.json & trial=$!
for i in $(seq 1 300); do [ ! -f "$RUN/evidence/trial.started" ] || break; sleep 0.1; done
own() { verify.sh exec "$RUN" "$1" -- pi -p --offline --no-session --no-tools --provider openai --model gpt-6.2-sol 'Own session'; }
[ -f "$RUN/evidence/trial.started" ] && own during
wait "$trial"
```

Require both exits 0, both answers `Port Amsel`, two authorized requests, exactly one accepted refresh and no rejection. Before overwriting the markers, compare the UTC subsecond modification times of `trial.started`, `trial.ended`, `own.started`, `own.ended` in `$RUN/evidence` with the refresh entry's `started` and `time`. The latest start must precede the earliest end. Save those times; then `own after` must give exit 0, the answer and a third authorized request without another refresh.

## Gotchas

- `--offline` disables Pi startup traffic, not inference. Keep the guard, proxy and invented sign-in in place. If the fake is unavailable, stop. The spy marks both sessions; only the trial uses a link. Missing markers or disjoint intervals are inconclusive.
- Reconfiguring the fake replaces its tokens but appends to both logs. Use a fresh run for refresh, and clean up each run.
