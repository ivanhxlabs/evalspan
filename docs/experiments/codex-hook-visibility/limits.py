"""Edges of the telemetry route: large requests and results, a receiver that hangs, hosted web search, and delegation."""
import json, sys, time
import watch as W
from watch import watch, recs, tools, lab
from probes import cmd, agent, brief
from gaps import telemetry_ok

OFF = dict(events=(), args=['--disable', 'hooks'], policy='on-request')
scripted = lab.Model.scripted
lab.Model.scripted = lambda self, step, n, code: dict(step['raw'], id=f'raw_{n}') if 'raw' in step else scripted(self, step, n, code)
say = lambda label, r, *x: print(f"{label:52} exit {r['exit']} {r['secs']}s | rule: {telemetry_ok(r) or 'looks complete'} |", *x, flush=True)

for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
    print(f'\n## {model}')
    big = '*** Begin Patch\n*** Add File: big.txt\n' + '+0123456789abcdef\n' * 12000 + '*** End Patch'
    r = watch([dict(tool='apply_patch', args=big)], model=model, **OFF)
    say('200 KB patch', r, 'whole patch in telemetry:', [t['arguments'] == big for t in tools(r) if t['tool_name'] == 'apply_patch'])
    for limit in (None, 1000000):
        r = watch([cmd('head -c 100000 /dev/zero | tr "\\0" x', max_output_tokens=200000)], model=model, config=[f'otel.tool_result={{max_bytes={limit}}}'] if limit else [], **OFF)
        t = [t for t in tools(r) if t['tool_name'] == 'exec_command'][0]
        say(f'100 KB result, max_bytes {limit or "default"}', r, 'kept', len(t['output']), 'truncated flag', t['output_truncated'])
    real = W.Otlp.do_POST
    W.Otlp.do_POST = lambda self: time.sleep(40)
    r = watch([cmd('cat fact.txt')], model=model, timeout=60, **OFF); W.Otlp.do_POST = real
    say('receiver accepts and never answers', r, 'timed out:', r['timed_out'])
    for setting in ('disabled', 'live'):
        r = watch([dict(raw=dict(type='web_search_call', status='completed', action=dict(type='search', query='span')))], model=model, config=[f'web_search="{setting}"'], **OFF)
        say(f'model service reports a hosted search, {setting}', r, 'stream:', [i['type'] for i in lab.items(r)], 'telemetry tools:', [t['tool_name'] for t in tools(r)], 'offered:', any('web_search' in t for t in r['tools']))
    if model == 'gpt-5.5': continue
    r = watch([agent('spawn_agent', task_name='check', message='CHILD-BRIEF', fork_turns='none'), agent('wait_agent', timeout_ms=10000), cmd('cat fact.txt')], model=model, main_only=False, **OFF)
    say('delegation that works', r, [(t['agent_name'], t['tool_name']) for t in tools(r)], 'arguments:', [t['arguments'][:60] for t in tools(r) if t['tool_name'] == 'spawn_agent'])
