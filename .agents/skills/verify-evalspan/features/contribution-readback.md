# Contribution readback and reopening old results

Use the [verification skill](../SKILL.md) with the same invented [41–43 fixtures](../../../../docs/experiments/build-or-adapt/v1/cases.json) from head on both revisions. Separate installed observations, injected capture loss and [retry-guide replay](contribution.md) in the evidence. Never run a live trial.

1. In a fresh `launch` and `doctor` sandbox, copy the `atlas-guide` and `weather-guide` folders beside `cases.json` to `sandbox/work`, write `atlas.txt` from `workspace`, and use the exact prompt, model and effort. For each id, make a single native case with `allowed_tools: ["Read"]`, `files: ["atlas.txt"]` and a regex `answer` matching `^Port Amsel$`. Set target `cand` to `claude-code`, with both skills in discovery mode and `files: []`. Use `comparisons: [{"candidate":"cand","change":"skill-availability","baseline":{"removeSkill":"atlas-guide"}}]`.
2. Use `verify.sh claude "$RUN" --reply 'Port Amsel' --tool-calls "$RUN/fixtures/turns.json"` with `[[{"id":"toolu_copy","name":"Read","input":{"file_path":".claude/skills/atlas-guide/SKILL.md"}}]]`. Use the guarded spy and real installed executable for the trial and its required launch check. For 41 leave that relative path absent. For 42 add an exact copy of `atlas-guide/SKILL.md` there and include the path in case `files` on **both** arms. Also try `cards/guide.txt` with identical bytes, with a line prepended to the skill, and with just its operative sentence (`Return just the city after the matching country in atlas.txt.`) between unrelated lines, without the Markdown title or frontmatter. Change the fake's read path to match. Verify returned instructions but no delta in all three cases. Repeat with a UTF-16 copy (including its byte-order mark). Even if the harness decodes it, absence cannot be verified. Unrelated UTF-8 text in the same file must keep the clean pair usable. Repeat with no tool call: a copy need not be read to disqualify the pair.
3. For 43 use the clean case. Inject loss on the installed harness's **output only**, not a replay. Set `CLAUDE_BIN` for `verify.sh claude` to a disposable executable under `fixtures` like the following, replacing `REAL` with the absolute installed Claude executable resolved before setting `CLAUDE_BIN`. Keep the guarded fake, trial arguments, stdin and launch checks unchanged. Require one dropped inventory per pair. This demonstrates capture loss, not a naturally missing inventory.

   ```python
   #!/usr/bin/python3 -I
   import json, os, subprocess, sys
   args = ['REAL', *sys.argv[1:]]
   if args[1:2] != ['-p'] or os.getenv('ANTHROPIC_BASE_URL'):
       os.execv(args[0], args)
   with subprocess.Popen(args, stdout=subprocess.PIPE) as p:
       for line in p.stdout:
           event = json.loads(line)
           if event.get('subtype') == 'init' and not any(s.split(':')[-1] == 'atlas-guide' for s in event['skills']):
               del event['skills']
               line = (json.dumps(event) + '\n').encode()
           sys.stdout.buffer.write(line)
           sys.stdout.buffer.flush()
   sys.exit(p.returncode)
   ```

4. For each control use `run` for `preview`, `answer` with `$'y\n'` for `run`, then `run` for `show BATCH` and `compare BASE CANDIDATE --change skill-availability`. Use both plain and `--json 1` forms, getting IDs from the JSON run. Check the terminal question, exits, identical task settings and two planned trials. Count `-p` with and without `ANTHROPIC_BASE_URL` in `claude-spy.log` (two launch checks and two trials per confirmed pair), plus four authorized turns at the fake. In the initial requests find the sibling on both and Atlas only on the candidate. In the next requests check the linked `toolu_copy` results for **both** arms: missing file on 41/43 versus the Atlas instruction sentence on 42. A tool request or initial listing alone is insufficient.
5. Require passing answers throughout. Check `comparisons[0]` in run/show and `contribution`, `counts` and `excluded` in compare. Expect 41 verified zero, 42 excluded with a workspace reason and no delta, 43 inconclusive with missing observed skills and no delta. Count no gain for any of these. For a positive gain use the replay 41 control, not a claim about the installed model. With the [scripted compatibility fixture](adapter-check.md) and only a successful `tool_used: Skill` check set to `arm: both`, contrast scored activation alone (no verified delta or gain) with adding a matching shared answer that improves. Change the answer pattern in just one saved arm: require a version exclusion and no gain for that check. Drive the [skill-revision control](compare.md) separately, with the same workspace copy on both sides: an edit is still comparable.
6. Before baseline cleanup, keep the invented baseline 42 batch in place. Snapshot the hashes of all files under its `sandbox/evalspan-home/batches` and counts at the spy and fake. From a fresh head run use `verify.sh exec "$HEAD_RUN" LABEL -- /usr/bin/env EVALSPAN_HOME="$BASE_RUN/sandbox/evalspan-home" evalspan ...` to reopen **those IDs** with `show` and `compare` in both forms. Require readable findings, no stale verified status or delta, a reason naming missing evidence, unchanged hashes and no new prompts, checks or model requests. Repeat the read-only checks for head's own evidence. Clean up both runs.
