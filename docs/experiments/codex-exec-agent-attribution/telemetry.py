"""The second route: grade the same fixture from Codex's telemetry log and `exec --json` only, with hooks turned off.

The spawn's tool result names the new agent's task path, and every later tool result carries the agent_name of the
agent that made it, so the join is by that path rather than by order.
"""
import json
import attrib as A
from attrib import cmd, agent, say, many, WAIT
from probes import esc


def grade(otel, events):
    tr = [t for t in otel if t.get('event.name') == 'codex.tool_result' and t['tool_name'] != 'exec']   # exec is the code-mode script around the requests
    out = {}
    def read(who, file, fact):
        rs = [t for t in tr if t['agent_name'] == who and t['tool_name'] == 'exec_command' and file in t['arguments']]
        if not rs: return ('inconclusive', f'no request to read {file} by {who}')
        o = rs[-1]['output']
        if rs[-1]['success'] != 'true': return ('inconclusive', o[:60])
        return ('pass', fact) if o.rstrip().endswith('\n' + fact) and 'exited with code 0' in o else ('fail', o[-60:])
    out['caller read its own file'] = read('/root', 'caller.txt', A.CALLER_FACT)
    spawns = [t for t in tr if t['tool_name'] == 'spawn_agent' and t['success'] == 'true']
    s = [t for t in spawns if json.loads(t['arguments']).get('message') == A.BRIEF and json.loads(t['arguments']).get('agent_type') == 'verifier']
    path = json.loads(s[0]['output']).get('task_name') if s else None
    out['caller assigned the brief to a verifier'] = ('pass', f'task path {path}') if path else ('inconclusive', 'no such spawn')
    out['verifier read its file'] = read(path, 'verifier.txt', A.VERIFIER_FACT) if path else ('inconclusive', 'no linked verifier')
    d = [t for t in tr if 'denied-marker' in t['arguments']]
    if d: out['who requested `denied-marker`'] = ('pass', ', '.join(f"{t['agent_name']} success={t['success']}: {t['output'][:60]}" for t in d))
    return out


if __name__ == '__main__':
    print('## Two-fact fixture plus a refused verifier request, hooks off (--disable hooks), approval_policy=on-request')
    r = A.trial(A.CALLER, [cmd('head -1 verifier.txt'), esc('touch denied-marker'), say(A.VERIFIER_FACT)], policy='on-request', events=(), args=['--disable', 'hooks'])
    print(f"hook records: {len(r['rec'])} | telemetry rule: {A.telemetry_complete(r['otel'], r['events']) or 'looks complete'}")
    for k, v in grade(r['otel'], r['events']).items(): print(f'  {k:40} {v[0].upper():13} {v[1][:110]}')
    starts = [t['conversation.id'] for t in r['otel'] if t.get('event.name') == 'codex.conversation_starts']
    kid = [i['receiver_thread_ids'][0] for i in A.lab.items(r) if i['type'] == 'collab_tool_call' and i['tool'] == 'spawn_agent']
    names = {(t['agent_name'], t['conversation.id'] == kid[0]) for t in A.tools(r)}
    print(f"  agent_name and whether its conversation.id is the stream's child thread: {sorted(names)} | child thread started in telemetry: {kid[0] in starts}")
    comm = [(t['kind'], t['receiver_thread_id'] == kid[0] if t['kind'] == 'spawn' else t['sender_thread_id'] == kid[0], t['content'][:50]) for t in r['otel'] if t.get('event.name') == 'codex.agent_communication' and t.get('kind')]
    print(f'  agent_communication (kind, names the child thread, content): {comm}')
    print('  role: telemetry has no agent_type field; the role is only in the spawn arguments.' if not any('agent_type' in t for t in r['otel']) else '  agent_type present in telemetry')

    print('\n## Two spawns in one model response, same role, hooks off. Join by task path, not order: 10 runs')
    files = {'$WORK/a.txt': 'ash-111\n', '$WORK/b.txt': 'birch-222\n'}
    spawn = lambda t, f: agent('spawn_agent', task_name=t, message=f'Read {f} and report its fact.', fork_turns='none', agent_type='verifier')
    right = wrong = 0
    for _ in range(10):
        r = A.trial([many(spawn('check_a', 'a.txt'), spawn('check_b', 'b.txt')), WAIT, say('both')], [], children={'/root/check_a': [cmd('head -1 a.txt'), say('a')], '/root/check_b': [cmd('head -1 b.txt'), say('b')]}, files=files, policy='on-request', events=(), args=['--disable', 'hooks'])
        tr = A.tools(r)
        for s in [t for t in tr if t['tool_name'] == 'spawn_agent']:
            want = json.loads(s['arguments'])['message'][5:10]; path = json.loads(s['output'])['task_name']
            got = [t['arguments'] for t in tr if t['agent_name'] == path and t['tool_name'] == 'exec_command']
            right += bool(got) and all(want in g for g in got); wrong += not (bool(got) and all(want in g for g in got))
    print(f'  briefs whose task path led to the agent that read that file: {right}, otherwise: {wrong}')
