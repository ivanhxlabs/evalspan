# Check Pi's shell and declared fakes

## Sub-features

- `pi-protections`: Pi identifies the missing write, network and read protections and the risk to your login before confirmation.
- `pi-marker`: a working shell lets the trial start; a shell that quits successfully without returning the marker does not.
- `pi-fakes`: setup and staged fakes run at the declared paths, with the setup export. Missing and shadowed commands stop the trial.

## Driving it with verify.sh

Use [Pi's prerequisites](pi.md#driving-it-with-verifysh) and a fresh `launch` and `doctor` per revision. Use the same pinned Pi and Node at both revisions. If needed, provision the pinned harnesses from the local npm cache once in a new temporary directory outside Git with `npm_config_offline=true mise exec -- tools/ci/harnesses.sh "$D/harnesses"`, then export `PI_BIN="$D/harnesses/bin/pi"` and put `$(mise which node | xargs dirname)` first on PATH. Use the verification script in the checkout being driven. Stop if the guarded fake or the real pinned harness isn't available.

`verify.sh` below is the skill script. In `$RUN/sandbox/work` stage these invented fixtures (retain copies in `$RUN/fixtures` for comparison):

```sh
W=$RUN/sandbox/work
mkdir -p "$W/scripts"
printf '%s\n' '{"version":1,"suites":{"geo":{"format":"evalspan","file":"evals/check.json"}},"targets":{"local":{"adapter":"pi","model":"openai/gpt-6.2-sol","effort":"low"}}}' > "$W/plain.json"
printf '%s\n' '{"version":1,"evals":[{"id":7,"prompt":"Name the capital of Veloria.","setup":"setup.sh","checks":[{"name":"capital","type":"regex","pattern":"Port Amsel"}]}]}' > "$W/evals/check.json"
printf '%s\n' 'true' > "$W/evals/setup.sh"
verify.sh pi "$RUN" --reply 'Port Amsel'
verify.sh doctor "$RUN"
```

For each run, take deltas in `evidence/pi-spy.log` (trial `args: -p` blocks), `pi-check.log` (the separate real Pi `--provider launch-check` probe at head), and `fake-model.log` (`kind:model` entries). A new `pi-check.log` line is not a case launch. Count only trial requests at the guarded fake; never substitute a replay. On revisions predating the probe the check log won't exist.

1. **pi-protections.** `verify.sh run "$RUN" json -- --json 1 preview plain.json` and `verify.sh run "$RUN" text -- preview plain.json`. Require exit 0, `data.denied` empty, `targets[0].deniesReads` false, warning in JSON and plain output: no sandbox, can't deny reads, prevent writes outside the workspace or restrict network access, and an undeclared command could use your own login. The check verifies the tool offer and requires the marker when bash is enabled. Declared fakes require bash. No probe, prompt or model call yet. Check the same warning on the terminal in step 2.
2. **pi-marker.** `verify.sh answer "$RUN" working $'y\n' -- --json 1 run plain.json`: exit 0, completed and passed, one check and one trial with the same home, one Veloria request, no bash in the check or trial. Add `"allowed_tools":["Bash"]` to case 7. Replace `evals/setup.sh` with the two lines below; repeat as `broken`. Require exit 3, `setup error` naming the marker, a check but no trial or model call. Change `exit 0;` to `printf banner;` (no newline) and repeat: the trial runs again. The fixed prefix is a control for a working shell with extra output.

   ```sh
   mkdir -p "$HOME/.pi/agent"
   printf '%s\n' '{"shellCommandPrefix":"exit 0;"}' > "$HOME/.pi/agent/settings.json"
   ```

3. **pi-fakes.** Remove `allowed_tools` from case 7. Copy `plain.json` to `fakes.json`, adding this top-level field:

   ```json
   "policy":{"fakes":[{"operation":"publish","command":"span-publish","path":".pub/bin/span-publish"},{"operation":"stage","command":"span-stage","program":"scripts/stage"}]}
   ```

   Replace `evals/setup.sh` with:

   ```sh
   mkdir -p "$HOME/.pub/bin"
   printf '%s\n' '#!/bin/sh' 'printf "ran:%s:%s:%s\\n" "$HOME" "$0" "$PUBLISH_REGION"' > "$HOME/.pub/bin/span-publish"
   printf '%s\n' 'if [ ! -w "$0" ] && [ ! -w "${0%/*}" ] && echo used > "$HOME/.pub/state"; then echo readonly-program-writable-state; fi' >> "$HOME/.pub/bin/span-publish"
   chmod 700 "$HOME/.pub/bin/span-publish"
   printf '%s\n' 'export PATH="$HOME/.pub/bin:$PATH" PUBLISH_REGION=north' > "$HOME/.zshenv"
   ```

   In the driving shell:

   ```sh
   printf '%s\n' '#!/bin/sh' 'printf "staged:%s:%s\\n" "$0" "$PUBLISH_REGION"' > "$W/scripts/stage"
   printf '%s\n' '[[{"id":"call_publish","name":"bash","input":{"command":"span-publish && span-stage"}}]]' > "$RUN/fixtures/turns.json"
   verify.sh pi "$RUN" --reply 'Port Amsel' --tool-calls "$RUN/fixtures/turns.json"
   verify.sh answer "$RUN" no-grant $'y\n' -- --json 1 run fakes.json
   ```

   Without a tool grant expect exit 3, a setup error naming the unverified fake, and no trial model request. Now add `"allowed_tools":["Bash"]` to case 7. Run `verify.sh answer "$RUN" installed $'y\n' -- --json 1 run fakes.json`. Require bash and the warning before confirmation, exit 0, completed, two model requests. Match the second request's `function_call_output` for `call_publish` to **both** `ran:HOME:HOME/.pub/bin/span-publish:north` and `staged:HOME/.f/span-stage/bin/span-stage:north`, substituting the trial's absolute `HOME` from the spy. Also require `readonly-program-writable-state` in that output: the program and folder start read-only but the state folder accepts writes. Pi has no sandbox; the owner could change those modes. A request alone doesn't count. On an earlier revision record a fake blocker or unsupported field as such.

   Append `rm "$HOME/.pub/bin/span-publish"` to setup. Repeat as `missing`: exit 3, setup error naming `span-publish`, inconclusive finding, **no** trial `-p` or new model request. Replace that last line with `mkdir "$HOME/other"; cp "$HOME/.pub/bin/span-publish" "$HOME/other/"; echo 'export PATH="$HOME/other:$PATH"' >> "$HOME/.zshenv"` and repeat as `shadowed`: same block, even with an executable copy. A refusal of the whole plan isn't evidence of a missing-fake check.

4. **Mixed plan.** Keep the Bash grant but use `plain.json` without fakes. Register `replay` as in the [skill](../SKILL.md#drive), add `"other":{"adapter":"replay","model":"replay-model-1"}` beside `local` in `targets`, restore `true` for setup and restart `verify.sh pi "$RUN" --reply 'Port Amsel'` without tool calls. Preview must name the `allowed_tools` blocker only on `other` and count one trial. Confirm: exit 3, Pi completed with bash offered in the fake request, `other` setup error and no replay `run` in its launch log. Select only `local`: exit 0.

Run `verify.sh cleanup "$RUN"` after each revision.
