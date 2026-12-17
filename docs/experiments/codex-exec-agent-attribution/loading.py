"""Loading the hooks for one run without editing the user's Codex configuration, and what else runs alongside.

The user's CODEX_HOME and the project each have a PreToolUse hook of their own, never trusted unless stated.
Ours are supplied with `-c` and trusted by exact hash (watch.supply), unless the row says otherwise.
"""
import hashlib, json
import attrib as A
from watch import LABEL

LOG = lambda who: '{ cat; echo; } >> ../hooks/%s.out' % who   # relative to the workspace, so the trusted hash is of the exact command
def handler_json(who): return json.dumps(dict(hooks=dict(PreToolUse=[dict(hooks=[dict(type='command', command=LOG(who))])])))
OTHERS = {'$STATE/hooks.json': handler_json('user'), '$WORK/.codex/hooks.json': handler_json('project')}


def user_trust(cmd):
    """The line a user's config.toml holds after they trusted their own PreToolUse hook (same hash rule as watch.supply)."""
    body = dict(event_name='pre_tool_use', hooks=[dict(type='command', command=cmd, timeout=600, **{'async': False})])
    return '[hooks.state."$STATE/hooks.json:pre_tool_use:0:0"]\ntrusted_hash="sha256:%s"\n' % hashlib.sha256(json.dumps(body, sort_keys=True, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()


PROVIDER = ['model_provider="loop"', 'model_providers.loop={name="loop",base_url="http://127.0.0.1:$PORT/v1",wire_api="responses",env_key="LOOP_KEY",request_max_retries=0,stream_max_retries=0}']
UNTRUSTED = {e: dict(trusted=False) for e in LABEL}
CASES = [
    ('ours trusted by hash', {}),
    ('ours not trusted, no flag', dict(override=UNTRUSTED)),
    ('ours not trusted, --dangerously-bypass-hook-trust', dict(override=UNTRUSTED, args=['--dangerously-bypass-hook-trust'])),
    ('ours by hash, user hook already trusted by the user', dict(tail_config=user_trust(LOG('user')))),
    ('same, plus --ignore-user-config', dict(tail_config=user_trust(LOG('user')), args=['--ignore-user-config'], config=PROVIDER)),
]

if __name__ == '__main__':
    for name, k in CASES:
        r = A.trial(A.CALLER, A.VERIFIER, policy='on-request', files=OTHERS, **k)
        lines = {w: [json.loads(l) for l in r['hooks'].get(f'{w}.out', '').splitlines() if l.strip()] for w in ('user', 'project')}
        ran = lambda xs: f"{len(xs)} records ({sum(1 for x in xs if x.get('agent_id'))} from the verifier)" if xs else 'did not run'
        ours = [x for x in r['rec'] if x['hook_event_name'] == 'PreToolUse']
        role = [x.get('agent_type') for x in r['rec'] if x['hook_event_name'] == 'SubagentStart']
        spawned = [i['status'] for i in A.lab.items(r) if i['type'] == 'collab_tool_call' and i['tool'] == 'spawn_agent']
        print(f"{name:52} ours: {ran(ours):34} user's: {ran(lines['user']):34} project's: {ran(lines['project']):34} | spawn {spawned} role {role} | exit {r['exit']}", flush=True)
        g = A.grade(r['rec'], r['events'])
        print(f"{'':52} graded: {', '.join(k + ' ' + v[0] for k, v in g.items())}", flush=True)
