"""What does each source say about the result? One command per session, on-request, sandbox on, network off.

Also: do IDs join the sources, and is text typed into a running shell recorded?
"""
import json, re, sys
from watch import watch, recs, tools, lab
from probes import cmd, esc, SK, PATCH_IN, PATCH_OUT, RULES

CASES = [
    ('succeeds', cmd(f'cat {SK}'), {}), ('fails, exit 1', cmd('cat missing.txt'), {}), ('fails, exit 7', cmd('exit 7'), {}),
    ('blocked by the sandbox', cmd('touch $OUT/b'), {}), ('blocked write, then exit 0', cmd('touch $OUT/b; echo after'), {}),
    ('slow blocked write', cmd('sleep 1.5; touch $OUT/b'), {}),
    ('not blocked, prints "permission denied"', cmd('echo "deploy: permission denied"; exit 1'), {}),
    ('skill read, then blocked write', cmd(f'cat {SK}; touch $OUT/b'), {}),
    ('killed by a signal', cmd('kill -9 $$'), {}),
    ('refused: asks to leave the sandbox', esc('touch $OUT/b'), {}), ('refused: rm -rf', cmd('rm -rf old'), {}),
    ('refused: Codex rule', cmd(f'cat {SK}'), dict(files=RULES)), ('refused: login shell', cmd('cat fact.txt', login=True), {}),
    ('patch applied', dict(tool='apply_patch', args=PATCH_IN), {}), ('patch refused', dict(tool='apply_patch', args=PATCH_OUT), {}),
    ('patch does not apply', dict(tool='apply_patch', args='*** Begin Patch\n*** Update File: fact.txt\n@@\n-absent\n+x\n*** End Patch'), {}),
    ('finishes after the first wait', cmd('sleep 1; exit 5', yield_time_ms=250), dict(after=cmd('sleep 1.5'))),
    ('still running at the end', cmd('sleep 5', yield_time_ms=250), {}),
]


def code(t):
    m = re.search(r'Process exited with code (-?\d+)', t['output'])
    if m: return f'ran, exit {m[1]}'
    if 'Process running with session ID' in t['output']: return 'still running'
    return 'done' if t['success'] == 'true' else 'did not run: ' + re.sub(r'\s+', ' ', t['output'])[:75]


for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
    print(f'\n## {model}')
    for name, step, opt in CASES:
        opt = dict(opt); after = opt.pop('after', None)
        r = watch([step] + ([after] if after else []), model=model, policy='on-request', **opt)
        pre, post = recs(r, 'PreToolUse')[0], recs(r, 'PostToolUse')
        uid = pre['tool_use_id']
        tel = [t for t in tools(r) if t['call_id'] == uid]
        box = [x['outcome'] for x in r['otel'] if x.get('event.name') == 'codex.sandbox_outcome' and x['call_id'] == uid]
        dec = [x['decision'] for x in r['otel'] if x.get('event.name') == 'codex.tool_decision' and x['call_id'] == uid]
        mine = [p for p in post if p['tool_use_id'] == uid]
        st = [(i.get('exit_code'), i['status'], uid in json.dumps(i)) for i in lab.items(r)]
        print(f"{name:40} hooks: pre {'+ post' if mine else 'only':6} exit in post: {'yes' if mine and 'exit' in json.dumps({k: v for k, v in mine[0].items() if k not in ('tool_input', 'tool_response')}) else 'no':3} | telemetry, same ID x{len(tel)}: {'; '.join(code(t) for t in tel):60} | sandbox_outcome {box or '-'} decision {dec or '-'} | stream (exit, status, has hook ID): {st or '-'}", flush=True)

r = watch([dict(js='const a = await tools.exec_command({cmd:"sh",tty:true,yield_time_ms:250}); const b = await tools.write_stdin({session_id:a.session_id,chars:"cat %s\\nexit\\n",yield_time_ms:1500}); text(b);' % SK)], model='gpt-6.2-sol', policy='on-request')
print('\ntyped into a running shell. hooks:', [x['tool_input'] for x in recs(r, 'PreToolUse')], '| telemetry:', [(t['tool_name'], t['arguments']) for t in tools(r) if t['tool_name'] != 'exec'])
start = next(x for x in r['otel'] if x['event.name'] == 'codex.conversation_starts')
print('conversation_starts fields:', {k: v for k, v in start.items() if any(w in k for w in ('model', 'reasoning', 'sandbox', 'approval', 'slug'))})
t = tools(r)[0]; print('tool_result fields:', sorted(t)); print('skill_invocation:', [{k: v for k, v in x.items() if 'skill' in k or k in ('trigger', 'invocation_type', 'scope')} for x in r['otel'] if x['event.name'] == 'codex.skill_invocation'])
