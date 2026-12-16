"""Three follow-ups: the default approval policy, text typed into a shell without a terminal, and a startup delay."""
from lab import run, items
SK = '.agents/skills/span-local/SKILL.md'
cmd = lambda c, **k: dict(tool='exec_command', args=dict(cmd=c, **k))
show = lambda r: [(i['command'].split(' -c ', 1)[1], i['status'], i['exit_code'], i['aggregated_output'][:40]) for i in items(r) if i['type'] == 'command_execution'] or 'NOTHING'
esc = cmd('touch $OUT/x', sandbox_permissions='require_escalated', justification='?')
for p in (None, 'never', 'on-request'): print('approval_policy', p or 'not set', '-> escalated command:', show(run([esc], model='gpt-6.2-sol', policy=p)), flush=True)
js = 'const a = await tools.exec_command({cmd: "sh", yield_time_ms: 250}); text(a); const b = await tools.write_stdin({session_id: a.session_id, chars: "cat %s\\nexit\\n", yield_time_ms: 1500}); text(b);' % SK
r = run([dict(js=js)], model='gpt-6.2-sol'); print('typed into sh, no tty:', show(r), '| model told', str(r['outputs'])[-260:])
for m in ('gpt-6.2-sol', 'gpt-5.5'):
    for label, files in (('no delay', {}), ('sleep 0.2 in ~/.zshenv', {'$WORK/../home/.zshenv': 'sleep 0.2\n'})):
        n = [len(items(run([cmd(f'cat {SK}; touch $OUT/b')], model=m, files=files))) for _ in range(5)]
        print(m, label, f'-> denied command shown in {sum(n)} of 5', flush=True)
r = run([], model='gpt-6.2-sol'); print('external hosts Codex tried, all refused:', sorted(set(r['refused_external'])))
