"""Linking: which agent made each request and got each result, from hook records and `exec --json` only.

usage: link.py [repeats for the parallel spawns, default 10]
"""
import json, sys
import attrib as A
from attrib import cmd, agent, say, many, WAIT

HOOKS = ('SessionStart', 'UserPromptSubmit', 'PreModelRequest', 'PostModelRequest', 'PreToolUse', 'PermissionRequest', 'PostToolUse', 'SubagentStart', 'SubagentStop', 'Stop')


def fields(r):
    """For each hook event: does it carry agent_id / agent_type, for the caller's records and the verifier's?"""
    kids = {x['agent_id'] for x in r['rec'] if x.get('agent_id')}
    for h in HOOKS:
        xs = [x for x in r['rec'] if x['hook_event_name'] == h]
        mine = lambda x: x.get('agent_id') in kids or x.get('thread_id') in kids
        c = [x for x in xs if not mine(x)]; v = [x for x in xs if mine(x)]
        f = lambda ys: '-' if not ys else ', '.join(sorted({f"agent_id={'yes' if y.get('agent_id') else 'no'} agent_type={y.get('agent_type')}" for y in ys}))
        print(f'  {h:18} caller ({len(c)}): {f(c):38} verifier ({len(v)}): {f(v)}')


def table(r):
    ev = A.evidence(r['rec'], r['events'])
    for q in ev['requests']:
        who = 'caller' if q['actor'] == 'caller' else f"agent {q['actor'][-6:]} ({q['role']})"
        res = q['outcome'][0] + (': ' + json.dumps(q['outcome'][1])[:46] if q['outcome'][1] else '')
        print(f"  {who:26} {q['tool']:26} {json.dumps(q['input'])[:70]:72} id {q['id'][:16]:17} {res}")
    for l in ev['links']: print(f"  link: brief {l['brief']!r} role={l['role']} task={l['task']} -> agent {str(l['agent'])[-6:]} started as {l['started_as']}, stopped={l['stopped']}, joined by {l['basis']}")
    print('  stream items:', [(i['type'], i.get('tool') or i.get('command', '')[-30:], [x[-6:] for x in i.get('receiver_thread_ids', [])]) for i in A.lab.items(r)])


if __name__ == '__main__':
    n = int(sys.argv[1]) if len(sys.argv) > 1 else 10
    print('## Two-fact fixture, approval_policy=on-request. Caller reads caller.txt, assigns verifier.txt to a verifier, waits.')
    r = A.trial(A.CALLER, A.VERIFIER, policy='on-request')
    print(f"exit {r['exit']} | final answer: {[e['item']['text'] for e in r['events'] if e['type'] == 'item.completed' and e['item']['type'] == 'agent_message']}")
    print('# agent fields on each hook record'); fields(r)
    print('# requests, by actor'); table(r)
    print('# grade:', A.show_grade(A.grade(r['rec'], r['events'])))
    print('# hook records complete?', A.complete(r['rec'], r['events']) or 'yes')
    print('# telemetry, for comparison: tool results by agent_name, and spawn messages')
    for t in A.tools(r): print(f"  seq {t['tool_result_seq']:>2} {t['agent_name']:12} {t['tool_name']:12} call_id {t['call_id'][:16]:17} success={t['success']}")
    for t in r['otel']:
        if t.get('event.name') == 'codex.agent_communication' and t.get('kind'): print(f"  agent_communication {t['kind']}: {t['sender_thread_id'][-6:]} -> {t['receiver_thread_id'][-6:]} content={t['content']!r}")

    print(f'\n## Two spawns in one model response, {n} runs. Same role, different briefs. Does joining by order give each brief its own agent?')
    files = {'$WORK/a.txt': 'ash-111\n', '$WORK/b.txt': 'birch-222\n'}
    spawn = lambda t, f, role: agent('spawn_agent', task_name=t, message=f'Read {f} and report its fact.', fork_turns='none', **({'agent_type': role} if role else {}))
    for roles in (('verifier', 'verifier'), ('verifier', None)):
        right = wrong = gaps = 0; seen = []
        for _ in range(n):
            r = A.trial([many(spawn('check_a', 'a.txt', roles[0]), spawn('check_b', 'b.txt', roles[1])), WAIT, say('both')], [], children={'/root/check_a': [cmd('head -1 a.txt'), say('ash-111')], '/root/check_b': [cmd('head -1 b.txt'), say('birch-222')]}, files=files, policy='on-request')
            ev = A.evidence(r['rec'], r['events'])
            read = {q['actor']: q['input']['command'][-5:] for q in ev['requests'] if q['tool'] == 'Bash'}
            for l in ev['links']:
                if not l['agent']: gaps += 1
                elif read.get(l['agent']) == l['brief'][5:10]: right += 1
                else: wrong += 1
            seen.append(([q['input']['task_name'][-1] for q in ev['requests'] if q['tool'] == 'collaborationspawn_agent'], [x['agent_type'] for x in ev['started']]))
            why = A.complete(r['rec'], r['events'])
            if why: print('   incomplete:', why)
        print(f"roles {roles}: briefs joined to the agent that read that file: {right}, to the other agent: {wrong}, unjoined: {gaps} | spawn order in hooks, SubagentStart roles: {sorted(set(map(str, seen)))}")
    print('  last run:'); table(r); fields(r)
