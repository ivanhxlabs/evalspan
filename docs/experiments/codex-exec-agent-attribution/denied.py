"""Denied versus ran-and-failed: does a verifier's refused request stay attributed to the verifier, and can it be
told from a command that ran and failed? Each case is the two-fact fixture plus one extra verifier request."""
import json, sys
import attrib as A
from attrib import cmd, say
from probes import esc

RULE = {'$STATE/rules/trial.rules': 'prefix_rule(pattern=["touch"], decision="forbidden")\n'}
CASES = [
    # name, extra verifier step, policy, files, did it run (from the side effect)?
    ('escalated, approval asked', esc('touch denied-marker'), 'on-request', {}),
    ('escalated, policy never', esc('touch denied-marker'), 'never', {}),
    ('forbidden by a Codex rule', cmd('touch denied-marker'), 'on-request', RULE),
    ('rm -rf in the workspace', cmd('rm -rf old denied-marker'), 'on-request', {}),
    ('write blocked by the sandbox', cmd('touch $OUT/denied-marker'), 'on-request', {}),
    ('ran and failed, exit 1', cmd('cat denied-marker'), 'on-request', {}),
    ('ran, printed "permission denied", exit 1', cmd('echo "denied-marker: permission denied"; exit 1'), 'on-request', {}),
    ('ran and succeeded', cmd('touch denied-marker'), 'on-request', {}),
]

if __name__ == '__main__':
    for name, step, policy, files in CASES:
        r = A.trial(A.CALLER, [cmd('head -1 verifier.txt'), step, say(A.VERIFIER_FACT)], policy=policy, files=files)
        g = A.grade(r['rec'], r['events'], extra='denied-marker')
        hooks = [x['hook_event_name'] + ('(verifier)' if x.get('agent_type') == 'verifier' else '(caller)' if not x.get('agent_id') else '(?)')
                 for x in r['rec'] if x['hook_event_name'] in ('PreToolUse', 'PermissionRequest', 'PostToolUse') and 'denied-marker' in json.dumps(x['tool_input'])]
        tel = [(t['agent_name'], t['success'], t['output'].split('\n')[2] if t['output'].startswith('Chunk') else t['output'][:70]) for t in A.tools(r) if t['tool_name'] == 'exec_command' and 'denied-marker' in t['arguments']]
        dec = [(t['decision'], t['source']) for t in r['otel'] if t.get('event.name') == 'codex.tool_decision' and t.get('call_id') in {x['call_id'] for x in A.tools(r) if 'denied-marker' in x['arguments']}]
        stream = [i for i in A.lab.items(r) if 'denied-marker' in json.dumps(i)]
        effect = 'denied-marker' in r['work'] or 'denied-marker' in r['outside'] or 'old/a.txt' not in r['work']
        print(f"{name:42} | effect seen: {'yes' if effect else 'no '} | hooks: {', '.join(hooks) or 'NONE':60} | graded: {g['who requested `denied-marker`'][1][:80]}", flush=True)
        print(f"{'':42} | other findings: {', '.join(k + ' ' + v[0] for k, v in g.items() if not k.startswith('who'))} | stream: {len(stream)} items | telemetry: {tel} {dec}", flush=True)
