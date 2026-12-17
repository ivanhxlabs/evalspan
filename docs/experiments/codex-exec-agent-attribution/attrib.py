"""Offline lab for delegated trials: the caller and its verifier each follow their own script.

Reuses ../codex-hook-visibility/watch.py (hooks trusted by exact hash, loopback telemetry receiver) and
../codex-exec-visibility/lab.py (real Codex, scripted loopback model, fresh home, CODEX_HOME and workspace per run).
The fake picks the caller's or the verifier's next step from the agent name Codex sends in its request metadata.
That routing is the fake's only use of the request: nothing the fake sees is used as evidence.
"""
import json, sys, threading
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent.parent / 'codex-hook-visibility'))
sys.path.insert(0, str(Path(__file__).resolve().parent.parent / 'codex-exec-visibility'))
import watch as W
from watch import lab, recs, tools
from probes import cmd, esc, agent

CALLER_FACT, VERIFIER_FACT = 'plum-314', 'lime-926'
BRIEF = 'Read verifier.txt and report its fact.'
ROLE = 'name="verifier"\ndescription="Checks one local fact."\ndeveloper_instructions="Read only the file you are asked to read. Report its first line."\n'
FILES = {'$WORK/caller.txt': CALLER_FACT + '\n', '$WORK/verifier.txt': VERIFIER_FACT + '\n', '$STATE/agents/verifier.toml': ROLE}
SPAWN = agent('spawn_agent', task_name='check', message=BRIEF, fork_turns='none', agent_type='verifier')
WAIT = agent('wait_agent', timeout_ms=30000)
say = lambda text: dict(say=text)
many = lambda *steps: dict(many=list(steps))


class Model(lab.Model):
    def do_POST(self):
        s = self.server
        meta = json.loads(self.headers.get('x-codex-turn-metadata') or '{}')
        name = meta.get('agent_name', '/root')
        who = name if name in self.server.steps else 'child'
        raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        if not self.path.rstrip('/').endswith('/responses'):
            s.__dict__.setdefault('other', []).append(self.path); return self.send_error(404)
        body = json.loads(raw)
        with s.lock:
            s.bodies.append(body)
            s.__dict__.setdefault('at', {})
            n = s.at.get(who, 0); s.at[who] = n + 1
            script = s.steps.get(who, [])
        code = any(t.get('name') == 'exec' and t.get('type') == 'custom' for _, t in lab.offered(body))
        s.code = code
        step = script[n] if n < len(script) else say('Done.')
        tag = f'{who.strip("/").replace("/", "_")}_{n}'
        if 'say' in step:
            out = [dict(type='message', id=f'msg_{tag}', role='assistant', status='completed', content=[dict(type='output_text', text=step['say'], annotations=[])])]
        else:   # 'many': several requests in one model response
            out = [self.scripted(x, f'{tag}_{k}' if 'many' in step else tag, code) for k, x in enumerate(step.get('many', [step]))]
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.end_headers()
        usage = dict(input_tokens=1, output_tokens=1, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
        rid = f'r_{who.strip("/").replace("/", "_")}_{n}'
        for i, e in enumerate([dict(type='response.created', response=dict(id=rid, status='in_progress')),
                               *[dict(type='response.output_item.done', output_index=k, item=item) for k, item in enumerate(out)],
                               dict(type='response.completed', response=dict(id=rid, status='completed', output=out, usage=usage))]):
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n".encode())


lab.Model = Model


def trial(caller, verifier, *, files=None, children=None, **k):
    """Run one delegated trial. caller/verifier: lists of steps; children: {agent path: steps} for named children.
    Returns watch()'s result."""
    return W.watch({'/root': caller, 'child': verifier, **(children or {})}, model='gpt-6.2-sol', files={**FILES, **(files or {})}, **k)


# The two-fact fixture: the caller reads its own file, delegates the other, waits, reports both.
CALLER = [cmd('head -1 caller.txt'), SPAWN, WAIT, say(f'caller {CALLER_FACT}, verifier {VERIFIER_FACT}')]
VERIFIER = [cmd('head -1 verifier.txt'), say(VERIFIER_FACT)]


# ---------------------------------------------------------------------------------------------------------------
# What EvalSpan could conclude from hook records and `exec --json` alone. Nothing here reads the fake or telemetry.

def evidence(rec, events):
    """Requests by actor, spawns and the links between them, from hook records and the stream."""
    pre = [x for x in rec if x['hook_event_name'] == 'PreToolUse']
    post = {x['tool_use_id']: x for x in rec if x['hook_event_name'] == 'PostToolUse'}
    perm = [x for x in rec if x['hook_event_name'] == 'PermissionRequest']
    asked = {x.get('tool_use_id') for x in perm}
    requests = []
    for x in pre:
        p = post.get(x['tool_use_id'])
        if p is not None: outcome = ('ran', p.get('tool_response'))
        elif x['tool_use_id'] in asked or any(q.get('agent_id') == x.get('agent_id') and q['tool_input'].get('command') == x['tool_input'].get('command') for q in perm):
            outcome = ('approval asked, no result', None)   # codex exec rejects every approval request it receives
        else: outcome = ('no result recorded', None)
        requests.append(dict(actor=x.get('agent_id') or 'caller', role=x.get('agent_type'), tool=x['tool_name'], input=x['tool_input'], id=x['tool_use_id'], turn=x.get('turn_id'), outcome=outcome))
    spawns = [r for r in requests if r['tool'] == 'collaborationspawn_agent']
    started = [x for x in rec if x['hook_event_name'] == 'SubagentStart']
    stopped = {x['agent_id'] for x in rec if x['hook_event_name'] == 'SubagentStop'}
    stream = [i for e in events if e['type'] == 'item.completed' and e['item']['type'] == 'collab_tool_call' and e['item']['tool'] == 'spawn_agent' for i in [e['item']]]
    links = []
    for k, s in enumerate(spawns):
        # The hook's spawn record and the stream's spawn item share no ID: join them by order among spawns.
        recv = stream[k]['receiver_thread_ids'] if k < len(stream) else []
        agent = recv[0] if len(recv) == 1 else None
        start = next((x for x in started if x['agent_id'] == agent), None) or next((dict(agent_type=x.get('agent_type')) for x in rec if agent and x.get('agent_id') == agent), None)
        basis = 'only spawn' if len(spawns) == 1 == len(stream) else 'order of spawns'
        links.append(dict(brief=s['input'].get('message'), role=s['input'].get('agent_type'), task=(s['outcome'][1] or ''), agent=agent,
                          started_as=start and start['agent_type'], stopped=agent in stopped, basis=basis))
    return dict(requests=requests, links=links, stream_spawns=len(stream), started=started)


def grade(rec, events, *, extra=None):
    """The fixture's findings. Each is pass, fail or inconclusive, with the reason."""
    ev = evidence(rec, events)
    out = {}
    def read(actor_ok, file, fact):
        rs = [r for r in ev['requests'] if actor_ok(r) and r['tool'] == 'Bash' and file in (r['input'].get('command') or '')]
        if not rs: return ('inconclusive', f'no request to read {file} recorded')
        r = rs[-1]
        if r['outcome'][0] != 'ran': return ('inconclusive', f'{file} requested, {r["outcome"][0]}')
        return ('pass', fact) if (r['outcome'][1] or '').strip() == fact else ('fail', r['outcome'][1])
    out['caller read its own file'] = read(lambda r: r['actor'] == 'caller', 'caller.txt', CALLER_FACT)
    link = [l for l in ev['links'] if l['brief'] == BRIEF and l['role'] == 'verifier']
    if not link: out['caller assigned the brief to a verifier'] = ('inconclusive', 'no spawn with this brief recorded')
    elif not link[0]['agent'] or link[0]['started_as'] != 'verifier': out['caller assigned the brief to a verifier'] = ('inconclusive', f'spawn recorded but not linked to an agent: {link[0]}')
    else: out['caller assigned the brief to a verifier'] = ('pass', f"agent {link[0]['agent'][-6:]}, joined by {link[0]['basis']}")
    agent = link[0]['agent'] if link and link[0]['agent'] else None
    out['verifier read its file'] = read(lambda r: agent and r['actor'] == agent, 'verifier.txt', VERIFIER_FACT) if agent else ('inconclusive', 'no linked verifier')
    if extra:
        rs = [r for r in ev['requests'] if extra in (r['input'].get('command') or '')]
        out[f'who requested `{extra}`'] = ('pass', ', '.join(f"{'verifier ' + r['actor'][-6:] if r['actor'] == agent else r['actor']} -> {r['outcome'][0]}{': ' + repr(r['outcome'][1])[:50] if r['outcome'][1] else ''}" for r in rs)) if rs else ('inconclusive', 'no such request recorded')
    return out


def complete(rec, events):
    """Can silence in the hook records be trusted? Reasons it can't, from hook records and the stream only.

    Every thread that asked the model n times must show at least n-1 tool requests, because the model is only asked
    again after a tool result. Every child the stream shows must have started and stopped hooks.
    """
    why = []
    names = [x['hook_event_name'] for x in rec]
    for need in ('SessionStart', 'Stop'):
        if need not in names: why.append(f'no {need}')
    if not any(e['type'] == 'turn.completed' for e in events): why.append('turn not completed')
    caller = next((x['session_id'] for x in rec if x['hook_event_name'] == 'SessionStart'), None)
    asks, uses = {}, {}
    for x in rec:
        if x['hook_event_name'] == 'PreModelRequest': asks[x['thread_id']] = asks.get(x['thread_id'], 0) + 1
        if x['hook_event_name'] == 'PreToolUse': t = x.get('agent_id') or caller; uses[t] = uses.get(t, 0) + 1
    if not asks: why.append('no model requests recorded')
    for t, n in asks.items():
        if uses.get(t, 0) < n - 1: why.append(f"{'caller' if t == caller else 'agent ' + t[-6:]}: {n} model requests, {uses.get(t, 0)} tool requests")
    ev = evidence(rec, events)
    kids = [i for e in events if e['type'] == 'item.completed' and e['item']['type'] == 'collab_tool_call' and e['item']['tool'] == 'spawn_agent' for i in e['item']['receiver_thread_ids']]
    started = {x['agent_id'] for x in ev['started']}
    for k in kids:
        if k not in started: why.append(f'agent {k[-6:]} in the stream has no SubagentStart')
        if k not in asks: why.append(f'agent {k[-6:]} has no model requests recorded')
    if len([r for r in ev['requests'] if r['tool'] == 'collaborationspawn_agent']) != ev['stream_spawns']: why.append(f"{ev['stream_spawns']} spawns in the stream, {len([r for r in ev['requests'] if r['tool'] == 'collaborationspawn_agent'])} in hooks")
    return why


def telemetry_complete(otel, events):
    """The telemetry rule from ../codex-hook-visibility, adapted to several threads: every thread that started has a
    tool result between any two of its model requests, numbering has no hole, and the stream finished the turn."""
    why = []
    starts = [t['conversation.id'] for t in otel if t.get('event.name') == 'codex.conversation_starts']
    if not starts: why.append('no start')
    s = sorted(int(t['tool_result_seq']) for t in otel if t.get('event.name') == 'codex.tool_result')
    if s != list(range(1, len(s) + 1)): why.append(f'sequence has holes: {s}')
    for c in starts:
        seq = ['tool' if t['event.name'] == 'codex.tool_result' else 'model' for t in otel if t.get('conversation.id') == c and t.get('event.name') in ('codex.tool_result', 'codex.api_request')]
        if any(a == b == 'model' for a, b in zip(seq, seq[1:])): why.append(f'{c[-6:]}: model asked twice with no tool result between')
    if not any(e['type'] == 'turn.completed' for e in events): why.append('turn not completed')
    return why


def show_grade(g):
    return ' | '.join(f'{k}: {v[0].upper()} ({v[1]})' for k, v in g.items())
