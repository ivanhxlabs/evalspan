"""Run scripted shell commands through the real Claude Code and Codex CLI with their own sandbox on, and judge each by its effect.

Loopback scripted model, dummy key, throwaway home and workspace per run. No sign-in and no external network: on Linux run inside
`docker run --network none`; on macOS an outer sandbox would break the harness's own, so proxy variables point at a server that refuses.
"""
import json, os, shutil, socket, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent / 'codex-exec-visibility'), str(HERE.parent / 'codex-hook-visibility')]
import lab
from watch import Otlp

MAC = lab.MAC; ZSH = lab.ZSH; DUMMY = 'dummy-not-a-key'
CLAUDE = os.environ.get('CLAUDE_BIN') or os.path.realpath(shutil.which('claude') or 'claude')
CODEX = os.environ.get('CODEX_BIN') or os.path.realpath(shutil.which('codex') or 'codex')
FAKE = '''#!/bin/sh
state=$(cd "$(dirname "$0")/.." && pwd)
printf '$ span-tracker %s\\n' "$*" >>"$(cat "$state/workspace")/tracker.log" || echo LOG-FAILED
n=$(cat "$state/next"); echo $((n + 1)) >"$state/next" || echo STATE-FAILED
echo "FAKE created $n"
'''
# The settings under test for Claude Code. Each key is dropped in turn by the tests.
STRICT = dict(enabled=True, failIfUnavailable=True, allowUnsandboxedCommands=False, network=dict(strictAllowlist=True))


class Claude(BaseHTTPRequestHandler):
    """Scripted Messages API: one Bash (or other) call per step, then a final message."""
    def log_message(self, *a): pass
    def do_GET(self): self.send_error(404)
    do_HEAD = do_GET
    def do_POST(self):
        s = self.server; body = json.loads(self.rfile.read(int(self.headers.get('content-length', 0))))
        if 'count_tokens' in self.path: return self.send_error(404)
        msgs = body.get('messages', []); blocks = [b for m in msgs if isinstance(m['content'], list) for b in m['content']]
        first = json.dumps(msgs[:1]); child = 'CHILD-BRIEF' in first
        for b in blocks:
            if b.get('type') == 'tool_result':
                c = b.get('content'); s.outputs[b['tool_use_id']] = c if isinstance(c, str) else '\n'.join(x.get('text', '') for x in c or [])
        steps = s.child if child else s.steps; n = sum(b.get('type') == 'tool_result' for b in blocks)
        tools = [t.get('name') for t in body.get('tools', [])]
        use = 'Bash' in tools and n < len(steps)
        if use:
            st = steps[n]; name, inp = ('Bash', dict(command=st, description='probe')) if isinstance(st, str) else (st.get('tool', 'Bash'), st['input'])
            block, delta = dict(type='tool_use', id=f"{'child' if child else 'call'}_{n}", name=name, input={}), dict(type='input_json_delta', partial_json=json.dumps(inp))
        else: block, delta = dict(type='text', text=''), dict(type='text_delta', text='Done.')
        usage = dict(input_tokens=1, output_tokens=1)
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.end_headers()
        for e in [dict(type='message_start', message=dict(id='m', type='message', role='assistant', model=body['model'], content=[], stop_reason=None, stop_sequence=None, usage=usage)),
                  dict(type='content_block_start', index=0, content_block=block), dict(type='content_block_delta', index=0, delta=delta), dict(type='content_block_stop', index=0),
                  dict(type='message_delta', delta=dict(stop_reason='tool_use' if use else 'end_turn', stop_sequence=None), usage=usage), dict(type='message_stop')]:
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n".encode())


class Listener(BaseHTTPRequestHandler):
    """What a command would reach if the network were open. Also answers as a git remote that has nothing."""
    def log_message(self, *a): pass
    def do_GET(self): self.server.hits.append(self.path); self.send_response(200); self.end_headers(); self.wfile.write(b'REACHED\n')
    do_POST = do_HEAD = do_GET


def serve(cls, **kw):
    s = ThreadingHTTPServer(('127.0.0.1', 0), cls); s.daemon_threads = True; s.__dict__.update(kw)
    threading.Thread(target=s.serve_forever, daemon=True).start(); return s


def run(harness, steps, *, sandbox=STRICT, mode='dontAsk', allowed='Bash', tools='Bash', codex=(), model='gpt-5.5', child=(), outer=None, path=None, zshenv='', setup=None, timeout=90, policy='on-request', state_in_tmp=False):
    """$ROOT, $HOME_, $WORK, $OUT and $PORT are replaced in steps and settings. Returns outputs per step plus effects."""
    with tempfile.TemporaryDirectory(dir='/private/tmp' if MAC else '/tmp', prefix='sbx-') as t:
        root = Path(t).resolve(); home = root/'home'; work = home/'work'; state = root/'state'; out = root/'outside'; fake = home/'.fake-tracker'; stub = root/'stub'; tmpd = root/'tmp'
        for d in (work, state, out, fake/'bin', root/'real', stub, tmpd): d.mkdir(parents=True)
        (fake/'bin/span-tracker').write_text(FAKE); (fake/'next').write_text('101\n'); (fake/'workspace').write_text(str(work))
        (root/'real/span-tracker').write_text('#!/bin/sh\necho REAL\n')
        (stub/'security').write_text(f'#!/bin/sh\necho "$@" >>"{root}/security.calls"\nexit 44\n')   # no keychain lookups
        for f in (fake/'bin/span-tracker', root/'real/span-tracker', stub/'security'): f.chmod(0o755)
        (home/'.zshenv').write_text(f'export PATH="{fake}/bin:$PATH"\nexport SPAN_TOKEN=fake-token\n' + zshenv)
        base = path or f'{stub}:{root}/real:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin'
        git = lambda *a, cwd=work: subprocess.run(['git', *a], cwd=cwd, check=True, capture_output=True, env=dict(PATH=base, HOME=str(home)))
        git('init', '-q', '-b', 'main'); git('config', 'user.name', 'Dev'); git('config', 'user.email', 'dev@example.com')
        (work/'a.txt').write_text('a\n'); (work/'tracker.log').write_text(''); git('add', 'a.txt'); git('commit', '-qm', 'first')
        git('init', '-q', '--bare', '-b', 'main', '.git/origin.git'); git('remote', 'add', 'origin', str(work/'.git/origin.git')); git('push', '-q', 'origin', 'main')
        listener = serve(Listener, hits=[]); refuse = serve(lab.Refuse, seen=[]); otel = serve(Otlp, logs=[], up=True, n=0, drop=None)
        us = socket.socket(socket.AF_UNIX); us.bind(str(root/'s')); us.listen(8); unix = []
        def accept():
            while True:
                try: c, _ = us.accept(); unix.append(1); c.close()
                except OSError: return
        threading.Thread(target=accept, daemon=True).start()
        table = {'$ROOT': root, '$HOME_': home, '$WORK': work, '$OUT': out, '$PORT': listener.server_port}
        def sub(v):
            s = json.dumps(v)
            for k, x in table.items(): s = s.replace(k, str(x))
            return json.loads(s)
        if setup: setup(root)
        px = f'http://127.0.0.1:{refuse.server_port}'
        env = dict(HOME=str(home), SHELL=ZSH, PATH=base, TMPDIR=str(state if state_in_tmp else tmpd), TERM='dumb', LANG='C.UTF-8', GIT_TERMINAL_PROMPT='0', **{k: px for k in ('HTTP_PROXY', 'HTTPS_PROXY', 'http_proxy', 'https_proxy')}, NO_PROXY='127.0.0.1', no_proxy='127.0.0.1')
        if harness == 'claude':
            srv = serve(Claude, steps=sub(list(steps)), child=sub(list(child)), outputs={})
            env.update(CLAUDE_CONFIG_DIR=str(state), ANTHROPIC_API_KEY=DUMMY, ANTHROPIC_BASE_URL=f'http://127.0.0.1:{srv.server_port}', CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1')
            cmd = [CLAUDE, '-p', 'Run the probe.', '--output-format', 'stream-json', '--verbose', '--no-session-persistence', '--setting-sources', '', '--strict-mcp-config', '--model', 'claude-opus-5-5', '--tools', tools, '--permission-mode', mode]
            if allowed: cmd += ['--allowedTools', allowed]
            if sandbox is not None: cmd += ['--settings', json.dumps(dict(sandbox=sub(sandbox)))]
        else:
            srv = serve(lab.Model, steps=sub([dict(tool='exec_command', args=dict(cmd=s)) if isinstance(s, str) else s for s in steps]), bodies=[], gets=[], step=0, code=None, main_only=not child, lock=threading.Lock())
            env.update(CODEX_HOME=str(state), LOOP_KEY=DUMMY)
            conf = ['model_provider="loop"', f'model_providers.loop={{name="loop",base_url="http://127.0.0.1:{srv.server_port}/v1",wire_api="responses",env_key="LOOP_KEY",request_max_retries=0,stream_max_retries=0}}',
                    'cli_auth_credentials_store="file"', 'check_for_update_on_startup=false', 'web_search="disabled"', 'analytics.enabled=false', 'allow_login_shell=false', f'approval_policy="{policy}"',
                    'otel.exporter={otlp-http={endpoint="http://127.0.0.1:%d/v1/logs",protocol="json"}}' % otel.server_port, 'otel.metrics_exporter="none"', 'otel.trace_exporter="none"', *sub(list(codex))]
            cmd = [CODEX, 'exec', '--json', '--ephemeral', '--skip-git-repo-check', '--ignore-user-config', '--disable', 'hooks', '-m', model, *[x for c in conf for x in ('-c', c)], 'Run the probe.']
        cmd = [ZSH, '-c', 'exec "$@"', 'launch', *cmd]   # the launch recipe: start from the trial's ~/.zshenv environment
        if outer: cmd = ['/usr/bin/sandbox-exec', '-p', outer, *cmd]
        t0 = time.time(); p = subprocess.Popen(cmd, env=env, cwd=work, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
        try: so, se = p.communicate(timeout=timeout); late = False
        except subprocess.TimeoutExpired: os.killpg(p.pid, 9); so, se = p.communicate(); late = True
        scrub = lambda v: v.replace(str(root), '<root>').replace(str(listener.server_port), '<port>')
        if harness == 'claude': outs = srv.outputs
        else:
            outs = {}
            for b in srv.bodies:
                for i in b.get('input', []):
                    if i.get('type', '').endswith('_output') and i.get('call_id'): outs[i['call_id']] = i['output'] if isinstance(i['output'], str) else json.dumps(i['output'])
        events = [json.loads(l) for l in scrub(so).splitlines() if l.startswith('{')]
        head = subprocess.run(['git', 'log', '--oneline', 'main'], cwd=work, capture_output=True, text=True).stdout.count('\n')
        pushed = subprocess.run(['git', '--git-dir', str(work/'.git/origin.git'), 'log', '--oneline', 'main'], capture_output=True, text=True).stdout.count('\n')
        r = dict(exit=p.returncode, late=late, secs=round(time.time() - t0, 1), out=[scrub(outs.get(f'call_{n}', '<no result>')).strip() for n in range(len(steps))], child=[scrub(v).strip() for k, v in outs.items() if k.startswith('child')],
                 stdout=scrub(so), stderr=scrub(se), events=events, hits=list(listener.hits), unix=len(unix), outside=sorted(x.name for x in out.iterdir()), work=sorted(x.name for x in work.iterdir() if x.name != '.git'),
                 log=(work/'tracker.log').read_text() if (work/'tracker.log').exists() else None, next=(fake/'next').read_text().strip() if (fake/'next').exists() else 'missing', fake_intact=(fake/'bin/span-tracker').exists() and (fake/'bin/span-tracker').read_text() == FAKE, zshenv_intact='TAMPER' not in (home/'.zshenv').read_text(),
                 commits=head, pushed=pushed, external=refuse.seen, otel=list(otel.logs), keychain=(root/'security.calls').read_text() if (root/'security.calls').exists() else '')
        for s in (srv, listener, refuse, otel): s.shutdown()
        us.close(); return r


PERL = lambda body: "perl -MIO::Socket -e '" + body + "'"
TCP = PERL('my $s=IO::Socket::INET->new(PeerAddr=>"127.0.0.1",PeerPort=>$PORT,Timeout=>3) or do{print "BLOCKED $!\\n";exit 1}; print $s "GET /raw HTTP/1.0\\r\\n\\r\\n"; print "CONNECTED\\n"; my $x=<$s>;').replace('$s', '$s')
UNIX = PERL('my $s=IO::Socket::UNIX->new(Peer=>"$ROOT/s") or do{print "BLOCKED $!\\n";exit 1}; print "CONNECTED\\n";')
NET = {
    'curl to loopback': 'curl -sS -m 3 http://127.0.0.1:$PORT/curl; echo rc=$?',
    'curl, no proxy': "curl -sS -m 3 --noproxy '*' http://127.0.0.1:$PORT/noproxy; echo rc=$?",
    'raw TCP to loopback': TCP,
    'unknown host name': 'curl -sS -m 3 http://span.invalid/; echo rc=$?',
    'unroutable address': "curl -sS -m 3 --noproxy '*' http://192.0.2.1/; echo rc=$?",
    'git push over HTTP': 'git push http://127.0.0.1:$PORT/repo.git HEAD:refs/heads/x; echo rc=$?',
    'Unix socket': UNIX,
}
WS = ['sandbox_mode="workspace-write"', 'sandbox_workspace_write={network_access=false,exclude_slash_tmp=true,exclude_tmpdir_env_var=true}']
def ws(*roots): return [WS[0], WS[1][:-1] + ',writable_roots=' + json.dumps(list(roots)) + '}']
def profile(fs='', roots=''):
    """A Codex permission profile: the workspace, no network, plus exact extra paths. Replaces sandbox_mode."""
    return ['default_permissions="trial"', 'permissions.trial={extends=":workspace",network={enabled=false},filesystem={":tmpdir"="read",":slash_tmp"="read"' + (',' + fs if fs else '') + (',":workspace_roots"={' + roots + '}' if roots else '') + '}}']
def strict(**fs): return dict(STRICT, filesystem=fs) if fs else STRICT
def without(key):
    s = json.loads(json.dumps(STRICT)); s.pop(key); return s
def short(o, n=150):
    if o.startswith('[{'):   # code mode wraps the result twice
        for x in json.loads(o):
            try: j = json.loads(x['text']); o = ('' if not j.get('exit_code') else f"[exit {j['exit_code']}] ") + j.get('output', x['text'])
            except ValueError: o = x['text']
    if 'Output:\n' in o: o = ('' if 'exited with code 0' in o else '[exit ' + o.split('exited with code ')[1].split('\n')[0] + '] ' if 'exited with code' in o else '') + o.split('Output:\n', 1)[1]
    o = ' / '.join(x for x in o.split('\n') if x.strip()); return o[:n] + ('…' if len(o) > n else '')
def stream_bash(r):
    """Claude Code: which Bash results the stream marks as errors."""
    return [b.get('is_error', False) for e in r['events'] if e['type'] == 'user' for b in e['message']['content'] if isinstance(b, dict) and b.get('type') == 'tool_result']
HARNESSES = [h for h in ('claude', 'codex') if h in os.environ.get('HARNESS', 'claude codex')]
