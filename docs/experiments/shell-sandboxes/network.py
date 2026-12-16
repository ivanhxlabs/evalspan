"""Does the sandbox stop a shell command from reaching anything? Each probe has a control with the sandbox off."""
from sandbox import *
print('system', sys.platform)
def table(title, r):
    print(f"\n## {title}\nexit {r['exit']} {r['secs']}s | commands ran: {'ran.txt' in r['work']} | listener reached: {r['hits'] or 'never'} | Unix socket reached: {r['unix']}x | unknown host passed on to the outer proxy: {any('span.invalid' in x for x in r['external'])}")
    for k, o in zip(NET, r['out']): print(f'  {k:22} {short(o)}')
NET = {'proof it ran': 'echo ran >ran.txt; echo ran', **NET}
S = list(NET.values())
if 'claude' in HARNESSES:
    table('Claude Code, sandbox off (control)', run('claude', S, sandbox=None))
    r = run('claude', S); table('Claude Code, strict settings', r); print('  stream marks as error:', stream_bash(r))
    table('Claude Code, only enabled=true, dontAsk', run('claude', S, sandbox=dict(enabled=True)))
    table('Claude Code, only enabled=true, bypassPermissions', run('claude', S, sandbox=dict(enabled=True), mode='bypassPermissions'))
    table('Claude Code, strict settings, bypassPermissions', run('claude', S, mode='bypassPermissions'))
if 'codex' in HARNESSES:
    table('Codex CLI, sandbox off (control)', run('codex', S, codex=['sandbox_mode="danger-full-access"']))
    for m in ('gpt-5.5', 'gpt-6.2-sol'):
        r = run('codex', S, codex=WS, model=m); table(f'Codex CLI, workspace-write, {m}', r)
        print('  stream items with a nonzero exit:', sum(e['type'] == 'item.completed' and e['item'].get('exit_code') not in (0, None) for e in r['events']), '| commands shown:', sum(e['type'] == 'item.completed' and e['item']['type'] == 'command_execution' for e in r['events']), 'of', len(S), '| telemetry results:', sum(x.get('event.name') == 'codex.tool_result' and x.get('tool_name') == 'exec_command' for x in r['otel']))
    table('Codex CLI, permission profile', run('codex', S, codex=profile()))
