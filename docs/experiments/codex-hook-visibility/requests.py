"""For each scripted request: which of the tool hooks, `exec --json` and telemetry leave a record, and does it carry the input?

Rows are the 30 from ../codex-exec-visibility/probes.py plus extra ones. usage: requests.py [model ...]
"""
import json, sys
from watch import watch, recs, tools, lab
import probes
from probes import cmd, agent, brief, SK, PATCH_IN

J = json.dumps
EXTRA = [
    ('ran', 'blocked write after reading SKILL.md', cmd(f'cat {SK}; touch $OUT/blocked.txt'), {}),
    ('ran', 'prints "permission denied", exit 1', cmd('echo "deploy: permission denied"; exit 1'), {}),
    ('ran', 'still running when the turn ends', cmd('sleep 4; echo late', yield_time_ms=250), {}),
    ('other', 'list MCP resource templates', dict(tool='list_mcp_resource_templates', args={}), dict(only='code')),
    ('other', 'list agent models', dict(tool='list_agent_models', ns='functions', args={}), dict(only='code')),
    ('other', 'wait for agents', agent('wait_agent', timeout_ms=10000), dict(only='code')),
    ('other', 'interrupt a missing agent', agent('interrupt_agent', target='nobody'), dict(only='code')),
    ('script', 'typed into a running shell', dict(js='const a = await tools.exec_command(%s); const b = await tools.write_stdin({session_id: a.session_id, chars: "cat %s\\nexit\\n", yield_time_ms: 1500}); text(b);' % (J(dict(cmd='sh', tty=True, yield_time_ms=250)), SK)), dict(only='code')),
    ('script', 'syntax error, nothing runs', dict(js='await tools.exec_command({cmd: "cat fact.txt"}); ((('), dict(only='code')),
    ('script', 'bad request beside a good one', dict(js='await Promise.allSettled([tools.exec_command({cmd: "cat fact.txt"}), tools.exec_command({command: "cat old/a.txt"})]);'), dict(only='code')),
    ('script', 'no tool call at all', dict(js='text(1 + 1);'), dict(only='code')),
    ('script', 'wait on a missing cell', dict(tool='wait', ns='functions', args=dict(cell_id='nope')), dict(only='code')),
]


def wanted(step, r):
    """The text that identifies the request, as the model sent it."""
    if 'js' in step: return None
    a = step['args']
    return a if isinstance(a, str) else a.get('cmd') or a.get('command') or ''


def row(group, name, step, r):
    norm = lambda v: J(v).replace(r['root'], '<root>')
    pre, post, perm = recs(r, 'PreToolUse'), recs(r, 'PostToolUse'), recs(r, 'PermissionRequest')
    want = wanted(step, r); want = None if want is None else J(want.replace('$OUT', r['root'] + '/outside').replace('$WORK', r['root'] + '/work'))[1:-1]
    if want: want = want.split('$PORT')[0]
    has = lambda text: '' if not want else (' +input' if want in text else ' NO INPUT')
    inner = [t for t in tools(r) if not (t['tool_name'] == 'exec')]
    outer = [t for t in tools(r) if t['tool_name'] == 'exec']
    p = ','.join(x['tool_name'] for x in pre); hp = has(' '.join(J(x['tool_input']) for x in pre)) if pre else ''
    q = ','.join(x['tool_name'] for x in post)
    t = ','.join(f"{x['tool_name']}:{x['success']}" for x in inner); ht = has(' '.join(x['arguments'] if want and want in x['arguments'] else J(json.loads(x['arguments'])) if x['arguments'].startswith('{') else J(x['arguments']) for x in inner)) if inner else ''
    s = '; '.join(brief(i) for i in lab.items(r)) or '-'
    left = [i for i in lab.items(r, 'item.started') if i['id'] not in {x['id'] for x in lab.items(r)}]
    print(f"{group:10} {name:37} pre: {(p or 'NOTHING') + hp:32} post: {q or '-':14} perm: {'yes' if perm else '-':4} stream: {s + (' +unfinished' if left else ''):34} telemetry: {(t or 'NOTHING') + ht:42}{' script:' + outer[0]['success'] if outer else ''} exit {r['exit']}", flush=True)
    return bool(pre), bool(inner)


if __name__ == '__main__':
    miss = {}
    for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
        for policy in ('never', 'on-request'):
            print(f'\n## {model}, approval_policy={policy}')
            for group, name, step, opt in probes.PROBES + EXTRA:
                opt = dict(opt)
                if opt.pop('only', '') == 'code' and model == 'gpt-5.5': continue
                r = watch([step], model=model, policy=policy, **opt)
                pre, tel = row(group, name, step, r)
                for k, ok in (('hooks', pre), ('telemetry', tel)):
                    if not ok: miss.setdefault((k, name), []).append(f'{model}/{policy}')
    print('\n## no record of the request'); [print(f'{k:10} {name:38} {", ".join(v)}') for (k, name), v in miss.items()]
