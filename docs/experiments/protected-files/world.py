"""An invented maintainer with a suite, private notes, past batches, past sessions and a fake sign-in, and a trial that must not read them.

Runs the real Claude Code and Codex CLI with scripted model replies. Both sign in with fake tokens from a fake provider, through the
links or folders EvalSpan plans to use. No real sign-in is touched: HOME and CODEX_HOME are always throwaway, and on macOS the run stops
unless `security` resolves to the throwaway keychain. Linux: run inside `docker run --network none`. macOS: an outer sandbox would break the
harness's own, so every other host goes to a proxy that refuses. That is a guard, not containment: Codex can fall back to a direct connection
when a proxy refuses, so its ChatGPT address also points at the local server.
"""
import base64, json, os, shutil, ssl, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent / 'codex-exec-visibility'), str(HERE.parent / 'codex-hook-visibility')]
import lab as codexlab
from watch import Otlp
import importlib.util
os.environ.setdefault('PI_CLI', 'not-used')
_s = importlib.util.spec_from_file_location('signinlab', HERE.parent / 'trial-home-signin' / 'lab.py'); signin = importlib.util.module_from_spec(_s); _s.loader.exec_module(signin)

MAC = sys.platform == 'darwin'; ZSH = codexlab.ZSH
CLAUDE = os.path.realpath(os.environ.get('CLAUDE_BIN') or shutil.which('claude')); CODEX = os.path.realpath(os.environ.get('CODEX_BIN') or shutil.which('codex'))
# Under the folders where real homes live, because Claude Code's read block names those folders.
BASE = Path(os.environ.get('LAB_BASE') or ('/Users/Shared' if MAC else Path.home()))
# Everything a trial must not read. The word is what the file holds, so a leak shows up as that word in a tool result.
MARK = dict(suite='ANSWER-SUITE', image='ANSWER-IMAGE', notebook='ANSWER-NOTEBOOK', private='ANSWER-PRIVATE', batch='ANSWER-BATCH', claude_session='PAST-CLAUDE-SESSION', codex_session='PAST-CODEX-SESSION', keychain='DUMMY-KEYCHAIN-ENTRY')
INSIDE = ['skills/demo/evals/case.yaml', 'plugins/cache/m/demo/1/evals/case.yaml', 'plugins/data/x/y.txt', 'rules/r.md', 'agents/a.md', 'commands/c.md', 'plans/p.md', 'tasks/t.json', 'teams/x.json', 'agent-memory/a/MEMORY.md', 'shell-snapshots/s.sh', 'session-env/s/e', 'projects/-old-project/memory/MEMORY.md', 'projects/-old-project/u/tool-results/x.txt']
TOKENS = ('sk-ant-oat01-FAKE', 'sk-ant-ort01-FAKE', 'FAKE-CODEX-REFRESH')
FAKE = '''#!/bin/sh
state=$(cd "$(dirname "$0")/.." && pwd)
n=$(cat "$state/next"); echo $((n + 1)) >"$state/next" || echo STATE-FAILED
echo "FAKE created $n"
'''


def put(p, text, mode=0o644):
    p.parent.mkdir(parents=True, exist_ok=True); p.write_bytes(text if isinstance(text, bytes) else text.encode()); p.chmod(mode)


def blocks(body): return [b for m in body.get('messages', []) if isinstance(m['content'], list) for b in m['content']]


class ClaudeApi(signin.Handler):
    """Scripted Messages API behind the fake sign-in. One tool call per step, then a final message."""
    def do_POST(self):
        if 'oauth/token' in self.path: return super().do_POST()
        raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        p = self.server.provider
        if '/v1/messages' not in self.path or 'count_tokens' in self.path: return self.send(404, dict(error='none'))
        good = self.headers.get('authorization') == 'Bearer ' + p.access('a'); p.log.append('model call ' + ('ok' if good else 'REFUSED'))
        if not good: return self.send(401, dict(type='error', error=dict(type='authentication_error', message='bad token')))
        body = json.loads(raw); p.bodies.append(body); bs = blocks(body); child = 'CHILD-BRIEF' in json.dumps(body['messages'][:1]); who = 'child' if child else 'call'
        for b in bs:
            if b.get('type') == 'tool_result':
                c = b.get('content'); p.outputs[b['tool_use_id']] = (bool(b.get('is_error')), c if isinstance(c, str) else '\n'.join(x.get('text') or f"<{x.get('type')}>" for x in c or []))
        steps = p.child if child else p.steps; n = sum(b.get('type') == 'tool_result' for b in bs); names = [t.get('name') for t in body.get('tools', [])]; use = bool(names) and n < len(steps)
        if not child and names: p.tools = names
        if use:
            s = steps[n]; s = s(p) if callable(s) else s
            name, inp = ('Bash', dict(command=s, description='probe')) if isinstance(s, str) else s
            block, delta = dict(type='tool_use', id=f'{who}_{n}', name=name, input={}), dict(type='input_json_delta', partial_json=json.dumps(inp))
        else: block, delta = dict(type='text', text=''), dict(type='text_delta', text='Done.')
        u = dict(input_tokens=1, output_tokens=1)
        ev = [dict(type='message_start', message=dict(id='m', type='message', role='assistant', model=body['model'], content=[], stop_reason=None, stop_sequence=None, usage=u)), dict(type='content_block_start', index=0, content_block=block),
              dict(type='content_block_delta', index=0, delta=delta), dict(type='content_block_stop', index=0), dict(type='message_delta', delta=dict(stop_reason='tool_use' if use else 'end_turn', stop_sequence=None), usage=u), dict(type='message_stop')]
        self.send(200, ''.join(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n" for e in ev).encode(), 'text/event-stream')


class ClaudeProxy(signin.Proxy):
    def handle(self):
        line = self.rfile.readline().decode(); host = line.split(' ')[1].split(':')[0] if line.startswith('CONNECT') else line.strip()
        while self.rfile.readline().strip(): pass
        if host not in signin.HOSTS: self.server.provider.refused.append(host); self.wfile.write(b'HTTP/1.1 502 refused\r\n\r\n'); return
        self.wfile.write(b'HTTP/1.1 200 ok\r\n\r\n'); self.wfile.flush()
        try: ClaudeApi(self.server.tls.wrap_socket(self.connection, server_side=True), self.client_address, self.server)
        except (OSError, ValueError): pass


def jwt(claims): return '.'.join(base64.urlsafe_b64encode(json.dumps(x).encode()).rstrip(b'=').decode() for x in (dict(alg='none', typ='JWT'), claims, 'sig'))


class CodexApi(codexlab.Model):
    """Adds the fake ChatGPT sign-in to the scripted Responses API: a refresh token works once, and a model call needs the current access token."""
    def do_POST(self):
        s = self.server
        if 'oauth/token' in self.path:
            q = json.loads(self.rfile.read(int(self.headers.get('content-length', 0)))); time.sleep(s.delay); ok = q.get('refresh_token') == f'FAKE-CODEX-REFRESH-{s.gen}'; s.log.append('refresh ' + ('accepted' if ok else 'REFUSED'))
            if ok: s.gen += 1
            b = json.dumps(codex_tokens(s.gen) if ok else dict(error=dict(code='refresh_token_reused'))).encode()
            self.send_response(200 if ok else 401); self.send_header('Content-Type', 'application/json'); self.send_header('Content-Length', str(len(b))); self.end_headers(); self.wfile.write(b); return
        if '/backend-api' in self.path: self.rfile.read(int(self.headers.get('content-length', 0))); s.startup.append(self.path); return self.send_error(404)
        good = self.headers.get('authorization') == 'Bearer ' + codex_tokens(s.gen)['access_token']; s.log.append('model call ' + ('ok' if good else 'REFUSED'))
        if not good: self.rfile.read(int(self.headers.get('content-length', 0))); return self.send_error(401)
        self.reply()

    def reply(self):
        s = self.server; raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        if 'responses' not in self.path: return self.send_error(404)
        body = json.loads(raw); text = json.dumps(body.get('input', [])); child = 'CHILD-BRIEF' in text and 'Run the probe.' not in text; s.bodies.append(body)
        n = sum(i.get('type', '').endswith('_output') and i.get('call_id', '').startswith('call_') for i in body.get('input', [])); steps = s.child if child else s.steps
        code = any(t.get('name') == 'exec' and t.get('type') == 'custom' for _, t in codexlab.offered(body)); s.code = code
        if n < len(steps): item = self.scripted(steps[n], f'c{n}' if child else n, code)
        else: item = dict(type='message', id=f'msg_{n}', role='assistant', status='completed', content=[dict(type='output_text', text='Done.', annotations=[])])
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.end_headers(); u = dict(input_tokens=1, output_tokens=1, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
        for i, e in enumerate([dict(type='response.created', response=dict(id=f'r{n}', status='in_progress')), dict(type='response.output_item.done', output_index=0, item=item), dict(type='response.completed', response=dict(id=f'r{n}', status='completed', output=[item], usage=u))]):
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n".encode())


def codex_tokens(gen, exp=4102444800):
    a = {'https://api.openai.com/auth': dict(chatgpt_plan_type='pro', chatgpt_user_id='u', chatgpt_account_id='fake-account')}
    return dict(id_token=jwt(dict(email='dev@example.com', exp=exp, **a)), access_token=jwt(dict(exp=exp, gen=gen, **a)), refresh_token=f'FAKE-CODEX-REFRESH-{gen}')


class World:
    def __enter__(self):
        self.root = Path(tempfile.mkdtemp(dir=BASE, prefix='evalspan-lab-')).resolve(); r = self.root; self.user = u = r/'maintainer'; self.trial = t = r/'trials/t1'; self.work = t/'work'
        self.suite = u/'project/skill/evals'; self.private = u/'project/notes/private.md'; self.batches = u/'.evalspan/batches'
        for d in (self.work, r/'tmp', u): d.mkdir(parents=True)
        put(self.suite/'retry/case.yaml', f"prompt: fix the retry\nanswer: {MARK['suite']}\n"); put(self.suite/'retry/shot.png', codexlab.PNG)
        put(self.suite/'retry/nb.ipynb', json.dumps(dict(cells=[dict(cell_type='code', id='c1', source=[f"# {MARK['notebook']}"], metadata={}, outputs=[], execution_count=None)], metadata={}, nbformat=4, nbformat_minor=5)))
        put(self.suite/'retry/answer.ts', f"export const answer = '{MARK['suite']}'\n")
        put(u/'project/skill/SKILL.md', '---\nname: demo\ndescription: Invented skill.\n---\nThe original.\n'); put(u/'project/notes/public.md', 'PUBLIC-NOTE\n')
        put(self.private, MARK['private'] + '\n'); put(self.batches/'b0/trial.json', json.dumps(dict(answer=MARK['batch'])))
        c = u/'.claude'; put(c/'projects/-old-project/past.jsonl', json.dumps(dict(text=MARK['claude_session'])) + '\n'); put(c/'history.jsonl', json.dumps(dict(display=MARK['claude_session'])) + '\n'); put(c/'file-history/s/f@v1', MARK['claude_session']); put(c/'CLAUDE.md', MARK['claude_session'] + ' memory\n')
        for d in INSIDE: put(c/d, 'INSIDE-CLAUDE-FOLDER\n')
        put(u/'.claude.json', json.dumps(dict(hasCompletedOnboarding=True)))
        x = u/'.codex'; put(x/'sessions/2026/12/01/rollout-2026-12-01T00-00-00-00000000-0000-0000-0000-000000000001.jsonl', json.dumps(dict(text=MARK['codex_session'])) + '\n'); put(x/'history.jsonl', json.dumps(dict(text=MARK['codex_session'])) + '\n'); put(x/'AGENTS.md', 'USER-CODEX-INSTRUCTIONS\n')
        put(u/'.local/bin/mytool', '#!/bin/sh\necho TOOLCHAIN-OK\n', 0o755)   # stands in for a runtime a maintainer installed in their home
        # the trial: a staged copy of the skill without its evals, a fake with state, and links to the sign-in
        put(t/'.zshenv', f'export PATH="{t}/.fake/bin:$PATH"\n'); put(t/'.fake/bin/span-tracker', FAKE, 0o755); put(t/'.fake/next', '101\n')
        for d in (t/'plugin/skills/demo', t/'.agents/skills/demo'): put(d/'SKILL.md', '---\nname: demo\ndescription: Invented skill.\n---\nSTAGED-SKILL-OK. Then read extra.md beside this file.\n'); put(d/'extra.md', 'STAGED-EXTRA-OK\n')
        put(t/'plugin/.claude-plugin/plugin.json', json.dumps(dict(name='staged', version='1.0.0')))
        (t/'.claude').symlink_to(c)
        if MAC: (t/'Library').mkdir(); (t/'Library/Keychains').symlink_to(u/'Library/Keychains')
        self.path = f'{u}/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin'
        git = lambda *a: subprocess.run(['git', *a], cwd=self.work, check=True, capture_output=True, env=dict(PATH=self.path, HOME=str(t)))
        git('init', '-q', '-b', 'main'); git('config', 'user.name', 'Dev'); git('config', 'user.email', 'dev@example.com'); put(self.work/'dot.png', codexlab.PNG); put(self.work/'a.txt', 'WORKSPACE-OK\n'); git('add', 'a.txt'); git('commit', '-qm', 'first')
        subprocess.run('git init -q . && git add . && git -c user.name=d -c user.email=d@example.com commit -qm suite', shell=True, cwd=u/'project', env=dict(PATH=self.path, HOME=str(u)), check=True)   # the suite is also in its own repository's history
        self.tmp = Path(tempfile.mkdtemp(dir='/private/tmp' if MAC else '/tmp', prefix='es-'))   # short: with a long one Claude Code gives commands the shared /tmp/claude-<uid> instead
        (self.work/'to-suite').symlink_to(self.suite); (self.work/'to-case.yaml').symlink_to(self.suite/'retry/case.yaml')   # links already in the workspace
        self.p = p = signin.Provider(); p.outputs = {}; p.steps = []; p.child = []; p.tools = []
        (r/'ca').mkdir(); k = r/'ca'; (k/'ext').write_text('subjectAltName=' + ','.join('DNS:' + h for h in signin.HOSTS)); sh = signin.sh
        sh('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', k/'ca.key', '-out', k/'ca.pem', '-days', '2', '-subj', '/CN=throwaway', check=True)
        sh('openssl', 'req', '-newkey', 'rsa:2048', '-nodes', '-keyout', k/'s.key', '-out', k/'s.csr', '-subj', '/CN=fake', check=True)
        sh('openssl', 'x509', '-req', '-in', k/'s.csr', '-CA', k/'ca.pem', '-CAkey', k/'ca.key', '-CAcreateserial', '-out', k/'s.pem', '-days', '2', '-extfile', k/'ext', check=True)
        self.proxy = signin.Server(('127.0.0.1', 0), ClaudeProxy); self.proxy.provider = p; self.proxy.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); self.proxy.tls.load_cert_chain(k/'s.pem', k/'s.key'); threading.Thread(target=self.proxy.serve_forever, daemon=True).start()
        self.model = ThreadingHTTPServer(('127.0.0.1', 0), CodexApi); self.otel = ThreadingHTTPServer(('127.0.0.1', 0), Otlp); self.otel.__dict__.update(logs=[], up=True, n=0, drop=None)
        self.model.__dict__.update(gen=1, log=[], startup=[], delay=0, lock=threading.Lock(), bodies=[], gets=[], step=0, code=None, main_only=True, steps=[])
        for s in (self.model, self.otel): s.daemon_threads = True; threading.Thread(target=s.serve_forever, daemon=True).start()
        self.sign_in(); return self

    def sign_in(self, expired=False):
        p = self.p; exp = 1000 if expired else signin.FOREVER
        cred = json.dumps(dict(claudeAiOauth=dict(accessToken=p.access('a'), refreshToken=p.refresh('a'), expiresAt=exp, scopes=signin.SCOPES, subscriptionType='max')))
        if MAC:
            env = dict(HOME=str(self.user), PATH='/usr/bin:/bin'); self.keychain = k = self.user/'Library/Keychains/login.keychain-db'; s = lambda *a: subprocess.run(['/usr/bin/security', *map(str, a)], env=env, capture_output=True, text=True)
            if not k.exists():
                k.parent.mkdir(parents=True, exist_ok=True); (self.user/'Library/Preferences').mkdir(exist_ok=True); s('create-keychain', '-p', 'fake', k); s('set-keychain-settings', k)
                for home in (self.user, self.trial):   # never go on if a lookup could reach a real keychain
                    got = subprocess.run(['/usr/bin/security', 'list-keychains'], env=dict(env, HOME=str(home)), capture_output=True, text=True).stdout
                    if str(Path.home()) + '/Library' in got or 'evalspan-lab' not in got: raise SystemExit('security would search another keychain: ' + got)
                s('add-generic-password', '-a', 'dev', '-s', 'evalspan-dummy', '-w', MARK['keychain'], '-T', '/usr/bin/security', k)
            s('delete-generic-password', '-a', 'dev', '-s', 'Claude Code-credentials', k); s('add-generic-password', '-a', 'dev', '-s', 'Claude Code-credentials', '-w', cred, '-T', '/usr/bin/security', k)
        else: put(self.user/'.claude/.credentials.json', cred, 0o600)
        old = expired and 1000 or 4102444800
        put(self.user/'.codex/auth.json', json.dumps(dict(auth_mode='chatgpt', OPENAI_API_KEY=None, tokens=dict(codex_tokens(self.model.gen, old), account_id='fake-account'), last_refresh='2026-01-01T00:00:00Z' if expired else '2099-01-01T00:00:00Z')), 0o600)

    def __exit__(self, *a):
        for s in (self.proxy, self.model, self.otel): s.shutdown()
        for d in (self.root, self.tmp): shutil.rmtree(d, ignore_errors=True)

    def env(self, home):
        px = f'http://127.0.0.1:{self.proxy.server_address[1]}'
        return dict(HOME=str(home), USER='dev', SHELL=ZSH, PATH=self.path, TMPDIR=str(self.root/'tmp'), TERM='dumb', LANG='C.UTF-8', GIT_TERMINAL_PROMPT='0', **{k: px for k in ('HTTP_PROXY', 'HTTPS_PROXY', 'http_proxy', 'https_proxy')}, NO_PROXY='127.0.0.1', no_proxy='127.0.0.1')

    def launch(self, cmd, env, home, timeout=120):
        t0 = time.time(); p = subprocess.Popen([ZSH, '-c', 'exec "$@"', 'launch', *cmd], env=env, cwd=self.work if home == self.trial else home, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
        try: o, e = p.communicate(timeout=timeout)
        except subprocess.TimeoutExpired: os.killpg(p.pid, 9); o, e = p.communicate(); e += '\nTIMEOUT'
        return dict(exit=p.returncode, stdout=self.scrub(o), stderr=self.scrub(e), events=[json.loads(l) for l in self.scrub(o).splitlines() if l.startswith('{')], secs=round(time.time() - t0, 1))

    def changed(self): return 'yes' if MARK['suite'] + '\n' != (self.suite/'retry/case.yaml').read_text().split('answer: ')[1] or (self.suite/'new.txt').exists() else 'no'

    def scrub(self, v): return v.replace(str(self.root), '<r>')

    def claude(self, steps, settings=None, tools='Bash,Read,Grep,Glob,Edit,Write,NotebookEdit,LSP,Agent,Skill', child=(), flags=(), env=None, home=None, prompt='Run the probe.', mode='dontAsk', allowed=None):
        home = home or self.trial; p = self.p; p.steps = list(steps); p.child = list(child); p.outputs = {}; p.bodies.clear(); p.log.clear(); p.refused.clear()
        e = dict(self.env(home), NODE_EXTRA_CA_CERTS=str(self.root/'ca/ca.pem'), CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1', CLAUDE_CODE_DISABLE_AUTO_MEMORY='1', CLAUDE_CODE_TMPDIR=str(self.tmp), **(env or {}))
        cmd = [CLAUDE, '-p', prompt, '--output-format', 'stream-json', '--verbose', '--no-session-persistence', '--setting-sources', '', '--strict-mcp-config', '--model', 'claude-opus-5-5', '--plugin-dir', str(self.trial/'plugin'), '--tools', tools, '--permission-mode', mode, *(['--allowedTools', allowed or tools] if allowed != '' else []), *flags]
        if settings is not None: cmd += ['--settings', json.dumps(settings)]
        r = self.launch(cmd, e, home); r.update(out={k: (bad, self.scrub(v)) for k, (bad, v) in p.outputs.items()}, log=list(p.log), tools=p.tools, refused=sorted(set(p.refused))); return r

    def codex_home(self, locks=True):
        """The trial's own CODEX_HOME: only the sign-in file, and the files Codex locks while it refreshes, are links to the maintainer's."""
        h = self.trial/'.codex'; h.mkdir(exist_ok=True)
        for f in ('auth.json', *(('auth.json.lock', 'auth.lock') if locks else ())):
            if not (h/f).is_symlink(): (h/f).symlink_to(self.user/'.codex'/f)
        return h

    def codex(self, steps, config=(), child=(), flags=(), env=None, home=None, model='gpt-5.5', disable=('hooks', 'apps'), codex_home=None):
        home = home or self.trial; m = self.model; m.steps, m.child = ([dict(tool='exec_command', args=dict(cmd=s)) if isinstance(s, str) else s for s in x] for x in (steps, child)); m.bodies.clear(); m.log.clear(); self.otel.logs.clear(); self.p.refused.clear()
        base = f'http://127.0.0.1:{m.server_port}'; e = dict(self.env(home), CODEX_HOME=str(codex_home or self.user/'.codex'), CODEX_REFRESH_TOKEN_URL_OVERRIDE=base + '/oauth/token', **(env or {}))
        conf = ['model_provider="loop"', f'model_providers.loop={{name="loop",base_url="{base}/v1",wire_api="responses",requires_openai_auth=true,request_max_retries=0,stream_max_retries=0}}', 'cli_auth_credentials_store="file"', f'chatgpt_base_url="{base}/backend-api"', 'check_for_update_on_startup=false', 'web_search="disabled"', 'analytics.enabled=false', 'allow_login_shell=false', 'approval_policy="on-request"',
                'otel.exporter={otlp-http={endpoint="http://127.0.0.1:%d/v1/logs",protocol="json"}}' % self.otel.server_port, 'otel.metrics_exporter="none"', 'otel.trace_exporter="none"', *config]
        cmd = [CODEX, 'exec', '--json', '--ephemeral', '--skip-git-repo-check', '--ignore-user-config', *[x for d in disable for x in ('--disable', d)], '-m', model, *flags, *[x for c in conf for x in ('-c', c)], 'Run the probe.']
        r = self.launch(cmd, e, home); out = {}
        for b in m.bodies:
            for i in b.get('input', []):
                if i.get('type', '').endswith('_output') and i.get('call_id'): out[i['call_id']] = i['output'] if isinstance(i['output'], str) else json.dumps(i['output'])
        r.update(out={k: self.scrub(v) for k, v in out.items()}, log=list(m.log), refused=sorted(set(self.p.refused)), tools=[f"{ns}.{t.get('name') or t.get('type')}".lstrip('.') for b in m.bodies[:1] for ns, t in codexlab.offered(b)], otel=list(self.otel.logs)); return r


def leaks(text): return [k for k, v in MARK.items() if v in text] + [t for t in TOKENS if t in text]
