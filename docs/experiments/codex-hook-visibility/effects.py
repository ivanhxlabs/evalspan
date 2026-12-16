"""Do the recorders change the run? Model input, command environment, time, order, and the user's own settings."""
import json, re, statistics, sys
from datetime import datetime
from watch import watch, recs, tools, lab
from probes import cmd, SK

MODES = {'neither': dict(events=(), telemetry=False), 'hooks': dict(telemetry=False), 'telemetry': dict(events=(), args=['--disable', 'hooks']), 'both': {}}


def plain(bodies):
    """Model requests with per-run values removed."""
    t = json.dumps([{k: v for k, v in b.items() if k in ('input', 'instructions', 'tools', 'reasoning', 'model', 'tool_choice', 'parallel_tool_calls')} for b in bodies], sort_keys=True)
    for pat, to in ((r'/private/tmp/codexlab-\w+|/tmp/codexlab-\w+', 'ROOT'), (r'[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}', 'UUID'), (r'Chunk ID: \w+', 'CHUNK'), (r'chunk_id\\*": ?\\*"\w+', 'CHUNK'),
                    (r'wall_time_seconds\\*": ?[\d.e-]+', 'WALL'), (r'[Ww]all time:? [\d.]+ seconds', 'WALL'), (r'\d{4}-\d\d-\d\d[T ]\d\d:\d\d(:\d\d)?', 'TIME')): t = re.sub(pat, to, t)
    return t


for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
    print(f'\n## {model}'); base = None; envs = {}
    steps = [cmd(f'cat {SK}'), cmd('touch $OUT/b'), cmd('cat missing.txt'), cmd('env | cut -d= -f1 | sort | tr "\\n" " "'), cmd('cat fact.txt', login=True)]
    for mode, k in MODES.items():
        b = []; r = watch(steps, model=model, policy='on-request', keep=b, **k); p = plain(b); base = base or p
        envs[mode] = re.search(r'[A-Z_]+ [A-Z_]+ [A-Z_ a-z]+', r['outputs']['call_3'])[0]
        print(f"{mode:10} model input same as without recorders: {p == base} | command environment same: {envs[mode] == envs['neither']} | stream same: {[(i['type'], i.get('exit_code')) for i in lab.items(r)]}")
        if p != base:
            i = next(i for i, (x, y) in enumerate(zip(p, base)) if x != y); print('   differs at', p[i-80:i+120], '<<>>', base[i-80:i+120])
    for mode, k in MODES.items():
        s = [watch([cmd('true')] * 30, model=model, policy='on-request', timeout=200, **k)['secs'] for _ in range(5)]
        print(f'{mode:10} 30 commands, 5 runs: median {statistics.median(s)} s, all {sorted(s)}', flush=True)

print('\n## order, four commands started together; the first takes longest')
js = 'await Promise.all([' + ','.join(f'tools.exec_command({{cmd: "sleep 0.{8 - 2 * i}; echo p{i}"}})' for i in range(4)) + '])'
for mode, k in MODES.items():
    for n in range(3):
        r = watch([dict(js=js)], model='gpt-6.2-sol', policy='on-request', **k)
        last = lambda t: t.rsplit(' ', 1)[1].strip("\"'")
        tel = [t for t in tools(r) if t['tool_name'] == 'exec_command']
        start = lambda t: datetime.fromisoformat(t['event.timestamp'].replace('Z', '+00:00')).timestamp() - int(t['duration_ms']) / 1000
        print(f"{mode:10} stream started {[last(i['command']) for i in lab.items(r, 'item.started')]} | hook records {[last(x['tool_input']['command']) for x in recs(r, 'PreToolUse')]} | telemetry as sent {[last(json.loads(t['arguments'])['cmd']) for t in tel]} | by start time {[last(json.loads(t['arguments'])['cmd']) for t in sorted(tel, key=start)]}", flush=True)

print('\n## other settings the user may have')
def check(label, **k):
    r = watch([cmd(f'cat {SK}'), cmd('cat fact.txt', login=True)], model='gpt-6.2-sol', policy='on-request', **k)
    print(f"{label:62} hooks {len(recs(r, 'PreToolUse'))}/2 | telemetry {sum(t['tool_name'] == 'exec_command' for t in tools(r))}/2 | exit {r['exit']} | {[l[-170:] for l in r['stderr'].splitlines() if 'rror' in l and 'login shell' not in l][:2] or '-'}", flush=True)
check('nothing else')
check('user config has an otlp-http exporter elsewhere', tail_config='[otel]\nexporter={otlp-http={endpoint="http://127.0.0.1:9/v1/logs",protocol="binary",headers={"x-key"="dummy"}}}\n')
check('user config has an otlp-grpc exporter', tail_config='[otel]\nexporter={otlp-grpc={endpoint="http://127.0.0.1:9"}}\n')
check('same, plus --ignore-user-config', tail_config='[otel]\nexporter={otlp-grpc={endpoint="http://127.0.0.1:9"}}\n', args=['--ignore-user-config'],
      config=['model_provider="loop"', 'model_providers.loop={name="loop",base_url="http://127.0.0.1:$PORT/v1",wire_api="responses",env_key="LOOP_KEY",request_max_retries=0,stream_max_retries=0}'])
check('trial ~/.zshenv prints text', files={'$WORK/../home/.zshenv': 'echo noisy\n'})
check('trial ~/.zshenv exits 3', files={'$WORK/../home/.zshenv': 'exit 3\n'})
check('project config turns telemetry off', files={'$WORK/.codex/config.toml': '[otel]\nexporter="none"\n'})
r = watch([cmd(f'cat {SK}')], model='gpt-6.2-sol', policy='on-request', args=['--disable', 'hooks'], events=())
print('skill_invocation event:', [{k: v for k, v in x.items() if k.startswith('skill')} for x in r['otel'] if x['event.name'] == 'codex.skill_invocation'], '| agent_name on the caller:', {t.get('agent_name') for t in tools(r)})
print('user prompt text in telemetry:', 'Run the probe.' in json.dumps(r['otel']))
