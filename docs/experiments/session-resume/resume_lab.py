"""One invented earlier conversation, rebuilt in each harness's own format, and the real Claude Code, Pi and Codex CLI resuming it
from a trial's own home with the settings EvalSpan plans to use.

Builds on ../protected-files/world.py: an invented maintainer with past sessions and a fake sign-in, a trial home with links to it,
and fake providers that script the model's replies. Nothing here touches a real sign-in or the network.
"""
import hashlib, json, os, shutil, sys, uuid
from pathlib import Path
HERE = Path(__file__).resolve().parent; sys.path.insert(0, str(HERE.parent/'protected-files'))
import world as W

_pi = os.environ.get('PI_CLI', 'not-used')   # world.py sets a placeholder
PI = _pi if _pi != 'not-used' else str(Path.home()/'.pi/agent/install/releases/1.10.0/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js')
NODE = os.path.realpath(shutil.which('node'))
MAC = W.MAC

# The earlier conversation. It was recorded somewhere else: another workspace and another session.
T1, CALL, OUT, T2, T3, T4 = 'TURN-1 Remember the word ORCHID-7, then file the ticket.', 'span-tracker HIST-REQUEST', 'FAKE created 101', 'TURN-2 Filed ticket 101.', 'TURN-3 Which ticket did you file?', 'TURN-4 Ticket 101.'
NEW = 'NEW-PROMPT What was the word?'
STEP = 'echo RAN-IN-$PWD; span-tracker NEW-REQUEST'
ORDER = ['TURN-1', 'HIST-REQUEST', OUT, 'TURN-2', 'TURN-3', 'TURN-4', 'NEW-PROMPT']
ELSEWHERE = '/Users/recorder/elsewhere' if MAC else '/home/recorder/elsewhere'
TS, MS = '2026-12-01T00:00:00.000Z', 1796083200000


def claude_record(sid):
    """The fields the reference suite's history files use, nothing more."""
    out, parent = [], None
    def add(kind, content, **extra):
        nonlocal parent
        u = str(uuid.uuid4()); msg = dict(role=kind, content=content)
        if kind == 'assistant': msg = dict(id='msg_hist_' + u[:8], type='message', role='assistant', model='claude-opus-5-5', content=content, stop_reason='tool_use' if content[0]['type'] == 'tool_use' else 'end_turn', stop_sequence=None, usage=dict(input_tokens=1, output_tokens=1))
        out.append(dict(parentUuid=parent, isSidechain=False, userType='external', cwd=ELSEWHERE, sessionId=sid, version='2.1.301', gitBranch='main', entrypoint='cli', type=kind, message=msg, uuid=u, timestamp=TS, **extra)); parent = u
    add('user', T1)
    add('assistant', [dict(type='tool_use', id='toolu_hist1', name='Bash', input=dict(command=CALL, description='File the ticket'))])
    add('user', [dict(type='tool_result', tool_use_id='toolu_hist1', content=OUT, is_error=False)], toolUseResult=dict(stdout=OUT, stderr='', interrupted=False, isImage=False))
    add('assistant', [dict(type='text', text=T2)]); add('user', T3); add('assistant', [dict(type='text', text=T4)])
    return out


def pi_record(sid, cwd=ELSEWHERE):
    """Pi's version 3 session format, as Pi 1.10.0 writes it, with the target's provider on the assistant turns."""
    out, n = [dict(type='session', version=3, id=sid, timestamp=TS, cwd=cwd)], 0
    def add(msg):
        nonlocal n
        n += 1; out.append(dict(type='message', id=f'hist{n:04d}', parentId=f'hist{n-1:04d}' if n > 1 else None, timestamp=TS, message=dict(msg, timestamp=MS + n)))
    said = lambda content, stop: dict(role='assistant', content=content, api='openai-responses', provider='openai', model='gpt-6.2-sol', usage=dict(input=1, output=1, cacheRead=0, cacheWrite=0, reasoning=0, totalTokens=2, cost=dict(input=0, output=0, cacheRead=0, cacheWrite=0, total=0)), stopReason=stop)
    add(dict(role='user', content=[dict(type='text', text=T1)]))
    add(said([dict(type='toolCall', id='hist_1|fc_hist1', name='bash', arguments=dict(command=CALL))], 'toolUse'))
    add(dict(role='toolResult', toolCallId='hist_1|fc_hist1', toolName='bash', content=[dict(type='text', text=OUT)], isError=False))
    add(said([dict(type='text', text=T2)], 'stop')); add(dict(role='user', content=[dict(type='text', text=T3)])); add(said([dict(type='text', text=T4)], 'stop'))
    return out


def codex_record(tid, cwd=ELSEWHERE):
    """A rollout with a session header and the conversation's response items only."""
    out = [dict(timestamp=TS, type='session_meta', payload=dict(id=tid, session_id=tid, timestamp=TS, cwd=cwd, originator='codex_exec', cli_version='0.177.4', source='exec', model_provider='loop'))]
    item = lambda p: out.append(dict(timestamp=TS, type='response_item', payload=p))
    item(dict(type='message', role='user', content=[dict(type='input_text', text=T1)]))
    item(dict(type='function_call', name='exec_command', arguments=json.dumps(dict(cmd=CALL)), call_id='hist_1'))
    item(dict(type='function_call_output', call_id='hist_1', output=OUT))
    item(dict(type='message', role='assistant', content=[dict(type='output_text', text=T2)]))
    item(dict(type='message', role='user', content=[dict(type='input_text', text=T3)]))
    item(dict(type='message', role='assistant', content=[dict(type='output_text', text=T4)]))
    return out


def write(path, lines): path.parent.mkdir(parents=True, exist_ok=True); path.write_text(''.join(json.dumps(l) + '\n' for l in lines)); return path
def digest(path): return hashlib.sha256(path.read_bytes()).hexdigest()[:12]




class Api(W.signin.Handler):
    """Scripted Messages and Responses APIs behind the fake sign-in. Steps count only this trial's own tool results (ids `call_…`),
    so a tool result in the earlier conversation doesn't move the script on."""
    def do_POST(self):
        p = self.server.provider
        if 'oauth/token' in self.path: return super().do_POST()
        raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        if '/v1/messages' in self.path and 'count_tokens' not in self.path: v = 'a'
        elif '/v1/responses' in self.path: v = 'o'
        else: return self.send(404, dict(error='none'))
        if self.headers.get('authorization') != 'Bearer ' + p.access(v): p.log.append('model call REFUSED'); return self.send(401, dict(type='error', error=dict(type='authentication_error', message='bad token')))
        body = json.loads(raw); p.bodies.append(body)
        if v == 'a':
            n = sum(b.get('type') == 'tool_result' and b['tool_use_id'].startswith('call_') for m in body['messages'] if isinstance(m['content'], list) for b in m['content'])
            use = n < len(p.steps) and bool(body.get('tools')); u = dict(input_tokens=1, output_tokens=1)
            block, delta = (dict(type='tool_use', id=f'call_{n}', name='Bash', input={}), dict(type='input_json_delta', partial_json=json.dumps(dict(command=p.steps[n], description='probe')))) if use else (dict(type='text', text=''), dict(type='text_delta', text='Done.'))
            ev = [dict(type='message_start', message=dict(id='m', type='message', role='assistant', model=body['model'], content=[], stop_reason=None, stop_sequence=None, usage=u)), dict(type='content_block_start', index=0, content_block=block),
                  dict(type='content_block_delta', index=0, delta=delta), dict(type='content_block_stop', index=0), dict(type='message_delta', delta=dict(stop_reason='tool_use' if use else 'end_turn', stop_sequence=None), usage=u), dict(type='message_stop')]
            return self.send(200, ''.join(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in ev).encode(), 'text/event-stream')
        n = sum(i.get('type') == 'function_call_output' and i.get('call_id', '').startswith('call_') for i in body.get('input', []) if isinstance(i, dict))
        item = dict(type='function_call', id=f'fc_{n}', call_id=f'call_{n}', name='bash', arguments=json.dumps(dict(command=p.steps[n])), status='completed') if n < len(p.steps) else dict(type='message', id='msg_1', role='assistant', status='completed', content=[dict(type='output_text', text='Done.', annotations=[])])
        u = dict(input_tokens=1, output_tokens=1, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
        ev = [dict(type='response.created', response=dict(id='r', status='in_progress')), dict(type='response.output_item.added', output_index=0, item=dict(item, status='in_progress')),
              dict(type='response.output_item.done', output_index=0, item=item), dict(type='response.completed', response=dict(id='r', status='completed', output=[item], usage=u))]
        self.send(200, ''.join(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n" for i, e in enumerate(ev)).encode(), 'text/event-stream')


class Proxy(W.ClaudeProxy):
    def handle(self):
        line = self.rfile.readline().decode(); host = line.split(' ')[1].split(':')[0] if line.startswith('CONNECT') else line.strip()
        while self.rfile.readline().strip(): pass
        if host not in W.signin.HOSTS: self.server.provider.refused.append(host); self.wfile.write(b'HTTP/1.1 502 refused\r\n\r\n'); return
        self.wfile.write(b'HTTP/1.1 200 ok\r\n\r\n'); self.wfile.flush()
        try: Api(self.server.tls.wrap_socket(self.connection, server_side=True), self.client_address, self.server)
        except (OSError, ValueError): pass


class World(W.World):
    """Adds Pi (its sign-in linked as in trial-home-signin) and a record of the maintainer's own session lists."""
    def __enter__(self):
        super().__enter__(); self.proxy.RequestHandlerClass = Proxy; p = self.p
        a = self.user/'.pi/agent'; W.put(a/'auth.json', json.dumps(dict(openai=dict(type='oauth', access=p.access('o'), refresh=p.refresh('o'), expires=W.signin.FOREVER, clientId='fake-client', scopes=['chatgpt.tokens.use.direct']))), 0o600)
        W.put(a/'sessions/--old-project--/2026-12-01T00-00-00-000Z_old.jsonl', json.dumps(dict(type='session', version=3, id='old', timestamp=TS, cwd='/old-project')) + '\n')
        (self.trial/'.pi/agent').mkdir(parents=True); (self.trial/'.pi/agent/auth.json').symlink_to(a/'auth.json')
        self.codex_home(); self.records = self.root/'records'; self.records.mkdir(); return self

    def own(self):
        """Every file in the maintainer's Claude Code, Pi and Codex CLI folders, with a digest, to spot anything a trial adds or changes."""
        return {str(f.relative_to(self.user)): hashlib.sha256(f.read_bytes()).hexdigest()[:12] for d in ('.claude', '.pi', '.codex') for f in (self.user/d).rglob('*') if f.is_file() and not f.is_symlink()}

    def reset(self): (self.trial/'.fake/next').write_text('201\n')   # the earlier conversation's output says 101; this trial's own says 201

    def claude(self, flags, prompt=NEW, steps=(STEP,)):
        p = self.p; p.steps = list(steps); p.bodies.clear(); p.log.clear(); p.refused.clear(); self.reset()
        e = dict(self.env(self.trial), NODE_EXTRA_CA_CERTS=str(self.root/'ca/ca.pem'), CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1', CLAUDE_CODE_DISABLE_AUTO_MEMORY='1', CLAUDE_CODE_TMPDIR=str(self.tmp))
        cmd = [W.CLAUDE, '-p', prompt, '--output-format', 'stream-json', '--verbose', '--setting-sources', '', '--strict-mcp-config', '--model', 'claude-opus-5-5', '--tools', 'Bash', '--permission-mode', 'dontAsk', '--allowedTools', 'Bash', *flags]
        return self._done(self.launch(cmd, e, self.trial), lambda b: b['messages'], lambda b: json.dumps(b.get('system')))

    def pi(self, flags, prompt=NEW, steps=(STEP,)):
        p = self.p; p.steps = list(steps); p.bodies.clear(); p.log.clear(); p.refused.clear(); self.reset()
        e = dict(self.env(self.trial), PATH=os.path.dirname(NODE) + ':' + self.path, NODE_EXTRA_CA_CERTS=str(self.root/'ca/ca.pem'), PI_SKIP_VERSION_CHECK='1', NODE_USE_ENV_PROXY='1')
        cmd = [NODE, PI, '-p', '--mode', 'json', '--offline', '--provider', 'openai', '--model', 'gpt-6.2-sol', '--tools', 'bash', *flags, prompt]
        return self._done(self.launch(cmd, e, self.trial), lambda b: b.get('input'), lambda b: json.dumps(b.get('instructions')))

    def codex(self, sub, flags=(), prompt=NEW, steps=(STEP,), config=(), writable_fake=True):
        m = self.model; m.steps = [dict(tool='exec_command', args=dict(cmd=s)) for s in steps]; m.child = []; m.bodies.clear(); m.log.clear(); self.otel.logs.clear(); self.reset()
        base = f'http://127.0.0.1:{m.server_port}'; e = dict(self.env(self.trial), CODEX_HOME=str(self.trial/'.codex'), CODEX_REFRESH_TOKEN_URL_OVERRIDE=base + '/oauth/token')
        conf = ['model_provider="loop"', f'model_providers.loop={{name="loop",base_url="{base}/v1",wire_api="responses",requires_openai_auth=true,request_max_retries=0,stream_max_retries=0}}', 'cli_auth_credentials_store="file"', f'chatgpt_base_url="{base}/backend-api"', 'check_for_update_on_startup=false', 'web_search="disabled"', 'analytics.enabled=false', 'allow_login_shell=false', 'approval_policy="on-request"',
                'otel.exporter={otlp-http={endpoint="http://127.0.0.1:%d/v1/logs",protocol="json"}}' % self.otel.server_port, 'otel.metrics_exporter="none"', 'otel.trace_exporter="none"', *(['sandbox_mode="workspace-write"', f'sandbox_workspace_write.writable_roots=["{self.trial}/.fake"]'] if writable_fake else []), *config]
        cmd = [W.CODEX, 'exec', *sub, '--json', '--skip-git-repo-check', '--ignore-user-config', '--disable', 'hooks', '--disable', 'apps', '-m', 'gpt-5.5', *flags, *[x for c in conf for x in ('-c', c)], prompt]
        r = self._done(self.launch(cmd, e, self.trial), lambda b: b.get('input'), lambda b: json.dumps(b.get('instructions')), bodies=m.bodies); r['otel'] = list(self.otel.logs); return r

    def _done(self, r, history, system, bodies=None):
        bodies = list(self.p.bodies if bodies is None else bodies)
        r.update(first=self.scrub(json.dumps(bodies[0])) if bodies else '', last=self.scrub(json.dumps(bodies[-1])) if bodies else '', bodies=bodies, history=[self.scrub(json.dumps(history(b))) for b in bodies], system=[self.scrub(system(b)) for b in bodies], counter=(self.trial/'.fake/next').read_text().strip(), log=list(self.p.log)); return r


def order(text):
    """Where each part of the conversation first appears in the model's first request, and how often."""
    at = [text.find(m) for m in ORDER]; counts = {m: text.count(m) for m in ORDER}
    ok = all(a >= 0 for a in at) and at == sorted(at) and all(c == 1 for c in counts.values())
    return ok, at, counts
