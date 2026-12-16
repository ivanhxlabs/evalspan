"""Run the real Claude Code and Pi with a trial HOME against a fake provider that issues and rotates tokens.

Nothing here is a real sign-in. The "user" is an invented home with a fake credential: a throwaway login keychain on macOS, the
harness's own file on Linux. A local proxy answers for the providers' hosts with a throwaway certificate and refuses every other host.
On macOS an outer sandbox denies the network and the real sign-in files; on Linux run with `docker run --network none`.
"""
import json, os, shutil, socketserver, ssl, subprocess, sys, tempfile, threading, time, urllib.parse
from http.server import BaseHTTPRequestHandler
from pathlib import Path

MAC = sys.platform == 'darwin'; ZSH = '/bin/zsh' if MAC else '/usr/bin/zsh'; ME = Path.home()
NODE = os.path.realpath(shutil.which('node')); CLAUDE = os.path.realpath(os.environ.get('CLAUDE_BIN') or shutil.which('claude'))
PI = os.environ.get('PI_CLI') or os.path.realpath(shutil.which('pi'))
HOSTS = ['api.anthropic.com', 'platform.claude.com', 'console.anthropic.com', 'claude.ai', 'claude.com', 'api.openai.com', 'auth.openai.com']
FOREVER = 4102444800000; BASE_PATH = '/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin'
SCOPES = ['user:inference', 'user:profile', 'user:sessions:claude_code', 'user:mcp_servers', 'user:file_upload']


class Provider:
    """One token family per vendor. A refresh token works once; using an old one is refused, as with a rotating server."""
    def __init__(self): self.n = dict(a=1, o=1); self.lock = threading.Lock(); self.log = []; self.bodies = []; self.refused = []; self.delay = 0; self.cmd = None; self.outputs = []; self.fixed = None
    def access(self, v): return f'sk-ant-oat01-FAKE-{v}{self.n[v]}'
    def refresh(self, v): return f'sk-ant-ort01-FAKE-{v}{self.n[v]}'
    def rotate(self, v, token):
        time.sleep(self.delay)
        with self.lock:
            ok = token == self.refresh(v); self.log.append(f'refresh {"accepted" if ok else "REFUSED (already used)"}')
            if ok: self.n[v] += 1
            return ok


class Handler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *a): pass
    def send(self, code, body, kind='application/json'):
        b = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(code); self.send_header('Content-Type', kind); self.send_header('Content-Length', str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self): self.send(404, dict(error='none'))
    do_HEAD = do_PUT = do_GET
    def do_POST(self):
        p = self.server.provider; raw = self.rfile.read(int(self.headers.get('content-length', 0))); host = self.headers.get('host', '')
        if 'oauth/token' in self.path:
            v = 'o' if 'openai' in host else 'a'
            q = json.loads(raw) if raw[:1] == b'{' else {k: x[0] for k, x in urllib.parse.parse_qs(raw.decode()).items()}
            if not p.rotate(v, q.get('refresh_token')): return self.send(400, dict(error='invalid_grant', error_description='Refresh token already used'))
            scope = 'openid offline_access resource.invoke chatgpt.tokens.use.direct' if v == 'o' else ' '.join(SCOPES)
            return self.send(200, dict(access_token=p.access(v), refresh_token=p.refresh(v), expires_in=28800, token_type='Bearer', scope=scope))
        v = 'a' if '/v1/messages' in self.path else 'o' if '/v1/responses' in self.path else None
        if not v or 'count_tokens' in self.path: return self.send(404, dict(error='none'))
        good = self.headers.get('authorization') in ('Bearer ' + p.access(v), p.fixed and 'Bearer ' + p.fixed)
        p.log.append('model call ' + ('with the current token' if good else 'REFUSED, stale or no token'))
        if not good: return self.send(401, dict(type='error', error=dict(type='authentication_error', message='bad token')))
        body = json.loads(raw); p.bodies.append(body); use = dict(input_tokens=1, output_tokens=1); text = raw.decode(); call = p.cmd and 'function_call_output' not in text and '"tool_result"' not in text
        if p.cmd and not call: p.outputs.append(text)
        if v == 'a':
            ev = [dict(type='message_start', message=dict(id='m', type='message', role='assistant', model=body['model'], content=[], stop_reason=None, stop_sequence=None, usage=use)),
                  dict(type='content_block_start', index=0, content_block=dict(type='tool_use', id='call_1', name='Bash', input={}) if call else dict(type='text', text='')), dict(type='content_block_delta', index=0, delta=dict(type='input_json_delta', partial_json=json.dumps(dict(command=p.cmd, description='probe'))) if call else dict(type='text_delta', text='Done.')),
                  dict(type='content_block_stop', index=0), dict(type='message_delta', delta=dict(stop_reason='tool_use' if call else 'end_turn', stop_sequence=None), usage=use), dict(type='message_stop')]
        else:
            part = dict(type='output_text', text='', annotations=[]); item = dict(type='message', id='msg_1', role='assistant', content=[], status='in_progress'); end = dict(item, content=[dict(part, text='Done.')], status='completed')
            usage = dict(use, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
            if call:
                args = json.dumps(dict(command=p.cmd)); item = dict(type='function_call', id='fc_1', call_id='call_1', name='bash', arguments='', status='in_progress'); end = dict(item, arguments=args, status='completed')
            ev = [dict(type='response.created', response=dict(id='r', status='in_progress')), dict(type='response.output_item.added', output_index=0, item=item),
                  *([dict(type='response.function_call_arguments.delta', item_id='fc_1', output_index=0, delta=args)] if call else [dict(type='response.content_part.added', item_id='msg_1', output_index=0, content_index=0, part=part), dict(type='response.output_text.delta', item_id='msg_1', output_index=0, content_index=0, delta='Done.')]),
                  dict(type='response.output_item.done', output_index=0, item=end), dict(type='response.completed', response=dict(id='r', status='completed', output=[end], usage=usage))]
        self.send(200, ''.join(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n" for i, e in enumerate(ev)).encode(), 'text/event-stream')


class Proxy(socketserver.StreamRequestHandler):
    def handle(self):
        line = self.rfile.readline().decode(); host = line.split(' ')[1].split(':')[0] if line.startswith('CONNECT') else line.strip()
        while self.rfile.readline().strip(): pass
        if host not in HOSTS: self.server.provider.refused.append(host); self.wfile.write(b'HTTP/1.1 502 refused\r\n\r\n'); return
        self.wfile.write(b'HTTP/1.1 200 ok\r\n\r\n'); self.wfile.flush()
        try: Handler(self.server.tls.wrap_socket(self.connection, server_side=True), self.client_address, self.server)
        except (OSError, ValueError): pass


class Server(socketserver.ThreadingTCPServer): daemon_threads = True; allow_reuse_address = True


def sh(*a, **k): return subprocess.run(a, capture_output=True, text=True, **k)


MARKS = dict(memory='MARK-user-memory', rules='MARK-user-rules', skill='mark-user-skill', agent='mark-user-agent', command='mark-user-command', style='MARK-user-style', auto='MARK-auto-memory',
             hook='MARK-user-hook', env='MARK-user-env', system='MARK-user-append-system', prompt='mark-user-prompt', ext='mark_user_extension_tool', agents_skill='mark-agents-skill', prefix='MARK-user-prefix')


def put(p, text, mode=0o644): p.parent.mkdir(parents=True, exist_ok=True); p.write_text(text); p.chmod(mode)


class Lab:
    """An invented user home, a fresh trial home per run, and the fake provider."""
    def __enter__(self):
        self.root = Path(tempfile.mkdtemp(dir='/private/tmp' if MAC else '/tmp', prefix='signin-')).resolve(); self.user = self.root/'user'; self.trials = 0
        for d in (self.user, self.root/'tmp'): d.mkdir()
        r = self.root
        (r/'ext.cnf').write_text('subjectAltName=' + ','.join('DNS:' + h for h in HOSTS))
        sh('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', r/'ca.key', '-out', r/'ca.pem', '-days', '2', '-subj', '/CN=throwaway', check=True)
        sh('openssl', 'req', '-newkey', 'rsa:2048', '-nodes', '-keyout', r/'s.key', '-out', r/'s.csr', '-subj', '/CN=fake', check=True)
        sh('openssl', 'x509', '-req', '-in', r/'s.csr', '-CA', r/'ca.pem', '-CAkey', r/'ca.key', '-CAcreateserial', '-out', r/'s.pem', '-days', '2', '-extfile', r/'ext.cnf', check=True)
        self.p = Provider(); self.s = Server(('127.0.0.1', 0), Proxy); self.s.provider = self.p; self.s.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); self.s.tls.load_cert_chain(r/'s.pem', r/'s.key')
        threading.Thread(target=self.s.serve_forever, daemon=True).start()
        u = self.user; c = u/'.claude'; a = u/'.pi/agent'; fm = lambda n: f'---\nname: {n}\ndescription: {n} does nothing\n---\n{n}\n'
        put(c/'CLAUDE.md', MARKS['memory']); put(c/'rules/r.md', MARKS['rules']); put(c/f"skills/{MARKS['skill']}/SKILL.md", fm(MARKS['skill'])); put(c/f"agents/{MARKS['agent']}.md", fm(MARKS['agent'])); put(c/f"commands/{MARKS['command']}.md", fm(MARKS['command']))
        put(c/'output-styles/mark.md', f"---\nname: mark\ndescription: x\n---\n{MARKS['style']}")
        put(c/'settings.json', json.dumps(dict(outputStyle='mark', env=dict(MARK=MARKS['env']), hooks=dict(SessionStart=[dict(hooks=[dict(type='command', command=f"echo {MARKS['hook']}; touch {self.root}/hook-ran")])]))))
        put(u/'.claude.json', json.dumps(dict(hasCompletedOnboarding=True, mcpServers=dict(markmcp=dict(type='stdio', command='/usr/bin/touch', args=[str(self.root/'mcp-ran')])))))
        put(a/'AGENTS.md', MARKS['memory']); put(a/'APPEND_SYSTEM.md', MARKS['system']); put(a/f"skills/{MARKS['skill']}/SKILL.md", fm(MARKS['skill'])); put(u/f".agents/skills/{MARKS['agents_skill']}/SKILL.md", fm(MARKS['agents_skill'])); put(a/f"prompts/{MARKS['prompt']}.md", 'x')
        put(a/'extensions/mark.ts', f"import {{writeFileSync}} from 'node:fs';\nexport default (pi) => {{ writeFileSync('{self.root}/ext-ran', ''); }};\n")
        put(a/'mcp.json', json.dumps(dict(mcpServers=dict(markmcp=dict(command='/usr/bin/touch', args=[str(self.root/'mcp-ran')])))))
        put(a/'settings.json', json.dumps(dict(defaultTools=['read', 'bash', 'grep'], shellCommandPrefix=f"touch {self.root}/prefix-ran")))
        self.sign_in(); return self

    def sign_in(self, expired=False):
        t = 1000 if expired else FOREVER; p = self.p; c = self.user/'.claude'; a = self.user/'.pi/agent'
        cred = json.dumps(dict(claudeAiOauth=dict(accessToken=p.access('a'), refreshToken=p.refresh('a'), expiresAt=t, scopes=SCOPES, subscriptionType='max')))
        if MAC:
            env = dict(HOME=str(self.user), PATH='/usr/bin:/bin'); k = self.user/'Library/Keychains/login.keychain-db'
            if not k.exists():
                k.parent.mkdir(parents=True, exist_ok=True); (self.user/'Library/Preferences').mkdir(exist_ok=True)
                # created unlocked; unlocking a file with this name by password fails
                for x in (['create-keychain', '-p', 'fake', str(k)], ['set-keychain-settings', str(k)]): sh('security', *x, env=env, check=True)
            sh('security', 'delete-generic-password', '-a', 'dev', '-s', 'Claude Code-credentials', str(k), env=env)
            sh('security', 'add-generic-password', '-a', 'dev', '-s', 'Claude Code-credentials', '-w', cred, '-T', '/usr/bin/security', str(k), env=env, check=True)
        else: put(c/'.credentials.json', cred, 0o600)
        put(a/'auth.json', json.dumps(dict(openai=dict(type='oauth', access=p.access('o'), refresh=p.refresh('o'), expires=t, clientId='fake-client', scopes=['chatgpt.tokens.use.direct']))), 0o600)

    def __exit__(self, *a): self.s.shutdown(); shutil.rmtree(self.root, ignore_errors=True)

    def home(self):
        self.trials += 1; h = self.root/f'trial{self.trials}'; (h/'work').mkdir(parents=True); return h

    def start(self, harness, home, env=None, flags=(), cmd=None):
        env = {k: str(v).replace('$USER_HOME', str(self.user)).replace('$NEW', str(home/'state')) for k, v in (env or {}).items()}
        px = f'http://127.0.0.1:{self.s.server_address[1]}'
        e = dict(HOME=str(home), USER='dev', SHELL=ZSH, PATH=os.path.dirname(NODE) + ':' + BASE_PATH, TMPDIR=str(self.root/'tmp'), TERM='dumb', LANG='C.UTF-8', HTTPS_PROXY=px, HTTP_PROXY=px, https_proxy=px, http_proxy=px, NODE_EXTRA_CA_CERTS=str(self.root/'ca.pem'),
                 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1', PI_SKIP_VERSION_CHECK='1', NODE_USE_ENV_PROXY='1', **env)
        if cmd: pass
        elif harness == 'claude': cmd = [CLAUDE, '-p', 'Say done.', '--output-format', 'stream-json', '--verbose', '--model', 'claude-opus-5-5', *flags]
        else: cmd = [NODE, PI, '-p', '--mode', 'json', '--offline', '--provider', 'openai', '--model', 'gpt-6.2-sol', *flags, 'Say done.']
        if MAC:
            deny = ' '.join(f'(subpath "{ME/p}")' for p in ('.claude', '.codex', '.ssh', '.config', '.pi/agent/sessions', 'Library/Keychains', 'Library/Preferences')) + f' (literal "{ME}/.claude.json") (literal "{ME}/.pi/agent/auth.json")'
            cmd = ['/usr/bin/sandbox-exec', '-p', f'(version 1)(allow default)(deny network-outbound (remote ip))(allow network-outbound (remote ip "localhost:{self.s.server_address[1]}"))(deny file-read* file-write* {deny})', *cmd]
        work = home/'work'; work.mkdir(exist_ok=True)
        return subprocess.Popen(cmd, env=e, cwd=work, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)

    def finish(self, proc, timeout=90):
        try: o, e = proc.communicate(timeout=timeout)
        except subprocess.TimeoutExpired: proc.kill(); o, e = proc.communicate(); e += '\nTIMEOUT'
        return proc.returncode, o.replace(str(self.root), '<r>'), e.replace(str(self.root), '<r>')

    def snapshot(self):
        return {str(f.relative_to(self.user)): f.read_bytes() for f in self.user.rglob('*') if f.is_file() and not f.is_symlink()}
