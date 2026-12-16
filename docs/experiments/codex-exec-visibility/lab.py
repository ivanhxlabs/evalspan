"""Offline lab: run the real Codex CLI against a scripted loopback model and compare requests with `exec --json`.

No sign-in, no credentials, no external network. Throwaway HOME and CODEX_HOME per run. Codex's own sandbox stays on.
macOS: an outer sandbox would break Codex's nested one, so every proxy variable points at a local server that records and
refuses. Linux: run inside `docker run --network none`.
"""
import json, os, shutil, struct, subprocess, sys, tempfile, threading, time, zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MAC = sys.platform == 'darwin'
ZSH = '/bin/zsh' if MAC else '/usr/bin/zsh'
CODEX = os.environ.get('CODEX_BIN') or os.path.realpath(shutil.which('codex'))
SKILL = '---\nname: span-local\ndescription: Invented skill for this test.\n---\nEND-SPAN-847\n'
def _chunk(kind, data): return struct.pack('>I', len(data)) + kind + data + struct.pack('>I', zlib.crc32(kind + data))
PNG = b'\x89PNG\r\n\x1a\n' + _chunk(b'IHDR', struct.pack('>IIBBBBB', 8, 8, 8, 2, 0, 0, 0)) + _chunk(b'IDAT', zlib.compress((b'\0' + b'\x80' * 24) * 8)) + _chunk(b'IEND', b'')


def offered(body):
    """Every tool in a model request, as (namespace, tool). Newer models get them inside an input item."""
    out = []
    for group in [body.get('tools', [])] + [i.get('tools', []) for i in body.get('input', []) if isinstance(i, dict) and i.get('type') == 'additional_tools']:
        for t in group: out += [(t['name'], x) for x in t['tools']] if t.get('type') == 'namespace' else [('', t)]
    return out


class Refuse(BaseHTTPRequestHandler):
    """Stands in for every proxy. Records the target and refuses."""
    def log_message(self, *a): pass
    def _no(self): self.server.seen.append(f'{self.command} {self.path}'); self.send_error(403)
    do_CONNECT = do_GET = do_POST = do_HEAD = _no


class Model(BaseHTTPRequestHandler):
    """Scripted Responses API. Sends one scripted request per response, then a final message."""
    def log_message(self, *a): pass
    def do_GET(self):
        self.server.gets.append(self.path); self.send_error(404)

    def do_POST(self):
        s = self.server
        raw = self.rfile.read(int(self.headers.get('content-length', 0)))
        if 'responses' not in self.path: return self.send_error(404)
        body = json.loads(raw)
        with s.lock:
            s.bodies.append(body)
            child = 'CHILD-BRIEF' in json.dumps(body.get('input', [])[-3:]) and not s.main_only
            n = s.step
            if not child: s.step += 1
        code = any(t.get('name') == 'exec' and t.get('type') == 'custom' for _, t in offered(body))
        s.code = code
        if child or n >= len(s.steps):
            item = dict(type='message', id=f'msg_{n}', role='assistant', status='completed', content=[dict(type='output_text', text='Done.', annotations=[])])
        else:
            item = self.scripted(s.steps[n], n, code)
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.end_headers()
        usage = dict(input_tokens=1, output_tokens=1, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
        for i, e in enumerate([dict(type='response.created', response=dict(id=f'r{n}', status='in_progress')),
                  dict(type='response.output_item.done', output_index=0, item=item),
                  dict(type='response.completed', response=dict(id=f'r{n}', status='completed', output=[item], usage=usage))]):
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n".encode())

    def scripted(self, step, n, code):
        call = dict(id=f'fc_{n}', call_id=f'call_{n}', status='completed')
        if 'js' in step: return dict(call, type='custom_tool_call', name='exec', input=step['js'])
        tool, args, ns = step['tool'], step['args'], step.get('ns')
        if code and not ns:
            name = f'tools.{tool}'
            return dict(call, type='custom_tool_call', name='exec', input=f'const r = await {name}({json.dumps(args)}); text(r);')
        if isinstance(args, str): return dict(call, type='custom_tool_call', name=tool, input=args)
        return dict(call, type='function_call', name=tool, arguments=json.dumps(args), **(dict(namespace=ns) if ns else {}))


def run(steps, *, model, policy='never', sandbox='workspace-write', config=(), args=(), user_config='', files=None, effort='high', main_only=True, keep=None, timeout=60, env_extra=None, tail_config=''):
    tmp = tempfile.TemporaryDirectory(dir='/private/tmp' if MAC else '/tmp', prefix='codexlab-')
    with tmp as t:
        root = Path(t).resolve(); home = root/'home'; work = root/'work'; state = root/'state'; out = root/'outside'; hooks = root/'hooks'
        for d in (home, work/'.agents/skills/span-local', state, out, hooks): d.mkdir(parents=True)
        (work/'.agents/skills/span-local/SKILL.md').write_text(SKILL)
        (work/'fact.txt').write_text('plum-314\n'); (work/'dot.png').write_bytes(PNG)
        (work/'old').mkdir(); (work/'old/a.txt').write_text('a\n')
        srv = ThreadingHTTPServer(('127.0.0.1', 0), Model); ref = ThreadingHTTPServer(('127.0.0.1', 0), Refuse)
        srv.lock = threading.Lock(); srv.bodies, srv.gets, srv.step, srv.code, srv.main_only = [], [], 0, None, main_only; ref.seen = []
        for s in (srv, ref): s.daemon_threads = True; threading.Thread(target=s.serve_forever, daemon=True).start()
        sub = lambda v: v.replace('$OUT', str(out)).replace('$WORK', str(work)).replace('$HOOKS', str(hooks)).replace('$PORT', str(srv.server_port)).replace('$STATE', str(state))
        deep = lambda v: json.loads(sub(json.dumps(v)))
        srv.steps = deep(steps)
        for f, text in (files or {}).items():
            p = Path(sub(f)); p.parent.mkdir(parents=True, exist_ok=True); p.write_text(sub(text))
        px = f'http://127.0.0.1:{ref.server_port}'
        env = dict(HOME=str(home), CODEX_HOME=str(state), SHELL=ZSH, PATH='/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin', TMPDIR=str(root/'home'), TERM='dumb', LANG='C.UTF-8', LOOP_KEY='dummy-not-a-key',
                   HTTP_PROXY=px, HTTPS_PROXY=px, ALL_PROXY=px, http_proxy=px, https_proxy=px, all_proxy=px, NO_PROXY='127.0.0.1', no_proxy='127.0.0.1')
        env.update(env_extra or {})
        (state/'config.toml').write_text(sub(user_config) + f'''
model_provider="loop"
cli_auth_credentials_store="file"
mcp_oauth_credentials_store="file"
check_for_update_on_startup=false
web_search="disabled"
[analytics]
enabled=false
[model_providers.loop]
name="loop"
base_url="http://127.0.0.1:{srv.server_port}/v1"
wire_api="responses"
env_key="LOOP_KEY"
request_max_retries=0
stream_max_retries=0
[sandbox_workspace_write]
network_access=false
exclude_slash_tmp=true
exclude_tmpdir_env_var=true
[projects."{work}"]
trust_level="trusted"
''' + sub(tail_config))
        cmd = [CODEX, 'exec', '--json', '--ephemeral', '--skip-git-repo-check', '-s', sandbox, '-m', model, '-c', f'model_reasoning_effort="{effort}"', '-c', 'allow_login_shell=false']
        if policy: cmd += ['-c', f'approval_policy="{policy}"']
        for c in config: cmd += ['-c', sub(c)]
        cmd += [*args, 'Run the probe.']
        t0 = time.time()
        p = subprocess.Popen(cmd, env=env, cwd=work, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
        try: so, se = p.communicate(timeout=timeout); timed = False
        except subprocess.TimeoutExpired: p.kill(); so, se = p.communicate(); timed = True
        time.sleep(0.1); srv.shutdown(); ref.shutdown()
        scrub = lambda v: v.replace(str(root), '<root>')
        events = [json.loads(l) for l in scrub(so).splitlines() if l.startswith('{')]
        outputs = {}
        for b in srv.bodies:
            for i in b.get('input', []):
                if i.get('type', '').endswith('_output') and i.get('call_id'): outputs[i['call_id']] = i['output'] if isinstance(i['output'], str) else json.dumps(i['output'])
        r = dict(exit=p.returncode, timed_out=timed, secs=round(time.time()-t0, 1), events=events, stderr=scrub(se), outputs={k: scrub(v) for k, v in outputs.items()}, code_mode=srv.code, posts=len(srv.bodies),
                 models=sorted({b.get('model') for b in srv.bodies}), efforts=sorted({str((b.get('reasoning') or {}).get('effort')) for b in srv.bodies}), loop_gets=srv.gets, refused_external=ref.seen,
                 tools=[f"{ns}.{t.get('name') or t.get('type')}".lstrip('.') for b in srv.bodies[:1] for ns, t in offered(b)],
                 outside=sorted(x.name for x in out.iterdir()), work=sorted(str(x.relative_to(work)) for x in work.rglob('*') if x.is_file()),
                 hooks={x.name: scrub(x.read_text()) for x in sorted(hooks.iterdir()) if x.suffix == '.out'})
        if keep is not None: keep.extend(srv.bodies)
        return r


def items(r, state='item.completed'):
    return [e['item'] for e in r['events'] if e['type'] == state and e['item']['type'] != 'agent_message']
