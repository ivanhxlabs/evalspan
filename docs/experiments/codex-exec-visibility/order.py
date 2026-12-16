"""Does every command the caller runs appear in `exec --json`, in order, with its exit code? No delegation.

usage: order.py [model ...]
"""
import json, sys
from lab import run, items

SK = '.agents/skills/span-local/SKILL.md'
LIST = [(f'cat {SK}', 0), ('cat missing.txt', 1), ('echo one > made.txt', 0), ('exit 7', 7), ('cat fact.txt', 0), ('cat fact.txt', 0),
        ('span-nothing', 127), ('sleep 0.3; exit 3', 3), ('grep absent fact.txt', 1), ('cat made.txt', 0)]
step = lambda c, **k: dict(tool='exec_command', args=dict(cmd=c, **k))
call = lambda c, **k: f'tools.exec_command({json.dumps(dict(cmd=c, **k))})'


def got(r): return [(i['command'].split(" -c ", 1)[1].strip("'"), i['exit_code']) for i in items(r) if i['type'] == 'command_execution']
def unfinished(r):
    done = {i['id'] for i in items(r)}
    return [i['command'].split(" -c ", 1)[1] for i in items(r, 'item.started') if i['id'] not in done]
def say(label, r, want=None):
    g = got(r); verdict = '' if want is None else ('ALL SHOWN, IN ORDER' if g == want else f'MISMATCH, missing {[w for w in want if w not in g]}')
    err = [l.split('error=')[-1][:110] for l in r['stderr'].splitlines() if ' ERROR ' in l]
    print(f"  {label:46} {verdict or g}{' | unfinished: ' + str(unfinished(r)) if unfinished(r) else ''}{' | stderr: ' + str(err) if err else ''} | exit {r['exit']} | files {[f for f in r['work'] if f.startswith('made')]}", flush=True)


for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
    print(f'\n## {model}')
    for n in range(3): say(f'{len(LIST)} requests, one command each, run {n + 1}', run([step(c) for c, _ in LIST], model=model), LIST)
    many = [(f'echo n{i}; exit {i % 3}', i % 3) for i in range(60)]
    say('60 quick commands', run([step(c) for c, _ in many], model=model, timeout=200), many)
    say('still running when the turn ends', run([step('sleep 4; echo late > made-late.txt', yield_time_ms=250)], model=model))
    if model == 'gpt-5.5': continue
    r = run([dict(js=f'const a = await {call("sh", tty=True, yield_time_ms=250)}; const b = await tools.write_stdin({{session_id: a.session_id, chars: "cat {SK}\\nexit\\n", yield_time_ms: 1500}}); text(b);')], model=model)
    say('typed into a running shell', r); print('      items:', [(i['command'], i['aggregated_output'][:90]) for i in items(r) if i['type'] == 'command_execution'])
    js = lambda code: run([dict(js=code)], model=model)
    say('one script, commands in sequence', js(''.join(f'await {call(c)};' for c, _ in LIST)), LIST)
    say('one script, four commands in parallel', js('await Promise.all([' + ','.join(call(f'sleep 0.{4 - i}; echo p{i}') for i in range(4)) + '])'))
    say('script ignores the result', js(f'await {call("cat fact.txt")};'))
    say('script throws after the command', js(f'await {call("cat fact.txt")}; throw new Error("x");'))
    say('script ends without awaiting (quick)', js(f'{call("echo x > made-quick.txt")}; text("ok");'))
    say('script ends without awaiting (1 s)', js(f'{call("sleep 1; echo x > made-slow.txt")}; text("ok");'))
    say('syntax error, nothing runs', js(f'await {call("cat fact.txt")}; ((('))
