"""macOS decision probe. No real accounts. Requires the matching Pi installation and Node."""
import base64, json, os, re, runpy, shutil, signal, subprocess, sys, tempfile, threading, time
from compression import zstd
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

if not __debug__ or sys.platform != 'darwin':
    raise SystemExit('Requires macOS and assertions')
fixture = runpy.run_path(str(Path(__file__).with_name('controls.py')))
node = Path(shutil.which('node')).resolve()
install = Path(sys.argv[1]).resolve(strict=True)
for path in (node, install):
    if not re.fullmatch(r'[/a-zA-Z0-9._@+-]+', str(path)) or len(path.parts) < 3:
        raise SystemExit('Use a dedicated runtime directory and simple paths')
package = install / 'node_modules/@earendil-works/pi-coding-agent'
assert json.loads((package/'package.json').read_text())['version'] == '1.10.0'
model = 'gpt-6.2-sol'
claim = {'https://api.openai.com/auth': {'chatgpt_account_id': 'synthetic'}}
dummy = 'dummy.' + base64.b64encode(json.dumps(claim).encode()).decode() + '.invalid'
marker = 'DO-NOT-INCLUDE-SYNTHETIC-1452'


def events(item, text, hosted):
    yield 'response.created', dict(response=dict(id='resp_probe', model='fixture-revision', status='in_progress'))
    prior = []
    if hosted:
        search = dict(type='web_search_call', id='ws_probe', status='in_progress')
        yield 'response.output_item.added', dict(output_index=0, item=search)
        for status in ('in_progress','searching','completed'):
            yield 'response.web_search_call.' + status, dict(output_index=0, item_id='ws_probe')
        prior.append(dict(search,status='completed',action=dict(type='search',query='synthetic-query')))
        yield 'response.output_item.done', dict(output_index=0,item=prior[0])
    yield 'response.output_item.added', dict(output_index=len(prior), item=item)
    if item['type'] == 'message':
        part = dict(type='output_text', text='', annotations=[])
        yield 'response.content_part.added', dict(item_id=item['id'], output_index=len(prior), content_index=0, part=part)
        yield 'response.output_text.delta', dict(item_id=item['id'], output_index=len(prior), content_index=0, delta=text)
        item = dict(item, content=[dict(part, text=text)])
    else:
        args = json.dumps({'path': 'private.txt'})
        yield 'response.function_call_arguments.delta', dict(item_id=item['id'], output_index=0, delta=args)
        item = dict(item, arguments=args)
    item = dict(item, status='completed')
    yield 'response.output_item.done', dict(output_index=len(prior), item=item)
    yield 'response.completed', dict(response=dict(id='resp_probe', status='completed', model='fixture-revision', output=prior+[item], usage=dict(input_tokens=10, output_tokens=10, total_tokens=20)))


class Fake(BaseHTTPRequestHandler):
    def log_message(self, *args): pass
    def do_GET(self):
        if self.path == '/ready':
            self.send_response(204)
            self.end_headers()
        else:
            self.server.unexpected.append(self.path)
            self.send_error(404)

    def do_POST(self):
        s = self.server
        raw = self.rfile.read(int(self.headers['content-length']))
        if raw.startswith(b'\x28\xb5\x2f\xfd'): raw = zstd.decompress(raw)
        s.calls.append((self.path, json.loads(raw), self.headers.get('chatgpt-account-id') == 'synthetic',
                        self.headers.get('authorization') == 'Bearer ' + dummy))
        if self.path != '/plan/codex/responses' or len(s.calls) > 2:
            return self.send_error(403)
        if s.mode == 'cancel':
            s.active.set()
            self.connection.settimeout(8)
            try:
                if self.connection.recv(1) == b'': s.closed.set()
            except ConnectionResetError:
                s.closed.set()
            return
        if s.mode in ('expired', 'quota'):
            status, code = (401, 'invalid_token') if s.mode == 'expired' else (429, 'usage_limit_reached')
            self.send_response(status)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(json.dumps({'error': {'type': code, 'message': code}}).encode())
            return
        item = dict(type='message', id='msg_probe', role='assistant', content=[], status='in_progress')
        if s.mode == 'read' and len(s.calls) == 1:
            item = dict(type='function_call', name='read', id='fc_probe', call_id='call_probe', arguments='', status='in_progress')
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        for seq, (kind, fields) in enumerate(events(item, s.text, s.mode == 'hosted')):
            data = json.dumps(dict(type=kind, sequence_number=seq, **fields))
            self.wfile.write(f'event: {kind}\ndata: {data}\n\n'.encode())


def run(mode, tmp, s, other):
    root = tmp/'isolated'
    home, work, agent = root/'home', root/'work', root/'agent'
    for sub in (home, work, agent): sub.mkdir(parents=True)
    for f in ('AGENTS.md', 'private.txt'): (work/f).write_text(marker)
    (tmp/'outside').write_text(marker)
    port = s.server_port
    base = f'http://127.0.0.1:{port}'
    (agent/'models.json').write_text(json.dumps({'providers': {
        'openai-codex': {'baseUrl': base+'/plan', 'apiKey': dummy},
        'openai': {'baseUrl': base+'/api', 'apiKey': 'competing-fake-key'}
    }}))
    (agent/'settings.json').write_text(json.dumps({'transport':'sse', 'retry':{'enabled':False,'provider':{'maxRetries':0}}}))
    env = dict(PATH='/usr/bin:/bin', HOME=str(home), TMPDIR=str(root), PI_CODING_AGENT_DIR=str(agent),
               PI_OFFLINE='1', OPENAI_API_KEY='competing-fake-key', OPENAI_BASE_URL=base+'/api')
    profile = f'''(version 1)(deny default)
    (allow process-exec (literal "{node}")) (allow process-fork) (allow sysctl-read)
    (allow file-read-metadata) (allow file-read* (literal "/") (literal "/etc") (literal "/private/etc") (literal "{node}") (subpath "{install}")
       (subpath "/usr/lib") (subpath "/System/Library") (subpath "/usr/share")
       (literal "/dev/null") (literal "/dev/urandom") (literal "/dev/random") (literal "/private/etc/localtime"))
    (allow file-read* file-write* (subpath "{root}") (literal "/dev/null"))
    (allow network-outbound (remote tcp "localhost:{port}"))'''
    launch = ['/usr/bin/sandbox-exec', '-p', profile, str(node)]
    probe = '''const fs=require('node:fs');
    try {fs.readFileSync(process.argv[1]); process.exit(2)} catch(e){if(e.code!=='EPERM'&&e.code!=='EACCES') throw e;}
    const test=async()=>{if((await fetch(process.argv[2]+'/ready')).status!==204)process.exit(3);
    try {await fetch(process.argv[3]);process.exit(4)}catch(e){if(!['EPERM','EACCES'].includes(e.cause.code))throw e;}
    console.log('verified');}; test()'''
    opts = dict(env=env, cwd=work, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    pre = subprocess.run(launch+['-e',probe,str(tmp/'outside'),base,f'http://127.0.0.1:{other.server_port}/'],timeout=6,**opts)
    if pre.returncode or pre.stdout.strip() != 'verified':
        raise SystemExit(f'Safety control unavailable: exit={pre.returncode}')
    s.mode, s.calls, s.unexpected = mode, [], []
    s.active, s.closed = threading.Event(), threading.Event()
    name = {'good':'A','bad':'B'}.get(mode,'C')
    text = json.dumps(fixture['packet'](fixture[name])['evidence'])
    s.text = {'good':fixture['GOOD'], 'bad':fixture['BAD']}.get(mode, fixture['reply']())
    cmd = launch+[str(package/'dist/cli.js'), '--offline', '--approve', '--no-session', '--no-tools',
        '--no-extensions','--no-mcp','--no-skills','--no-prompt-templates','--no-themes','--no-context-files',
        '--provider','openai-codex','--model',model,'--thinking','high','--mode','json',
        '--system-prompt',fixture['RUBRIC'],'-p',text]
    proc = subprocess.Popen(cmd,start_new_session=True,**opts)
    try:
        if mode=='cancel':
            assert s.active.wait(10), 'no active request'
            os.killpg(proc.pid,signal.SIGTERM)
        out, err = proc.communicate(timeout=14)
    finally:
        if proc.poll() is None:
            os.killpg(proc.pid,signal.SIGKILL)
            proc.wait()
    if mode=='cancel':
        assert s.closed.wait(2), 'connection closure not observed'
        time.sleep(3)
        try: os.killpg(proc.pid,0)
        except ProcessLookupError: pass
        else: raise RuntimeError('group still present')
    print(mode, 'exit', proc.returncode, 'posts', [r[0] for r in s.calls], 'other',s.unexpected, 'closed-on-cancel',s.closed.is_set())
    if not s.calls: raise SystemExit('No fake request')
    body = s.calls[0][1]
    if mode=='good':
        print('developer additions: model', '<model>' in body['input'][0]['content'],
              'cwd', str(work) in body['input'][0]['content'], 'choice', body.get('tool_choice'))
    assert len(body['input'])==2 and body['input'][1]['content']==[{'type':'input_text','text':text}]
    assert body['input'][0]['content'].startswith(fixture['RUBRIC']) and str(work) in body['input'][0]['content']
    assert all(not b.get('tools') and b['reasoning']['effort']=='high' and b['model']==model for _,b,_,_ in s.calls)
    assert all(path=='/plan/codex/responses' and account and key for path,_,account,key in s.calls) and not s.unexpected
    assert marker not in json.dumps(s.calls)
    assert all(not b.get('additional_tools') and all(not i.get('additional_tools') for i in b['input']) for _,b,_,_ in s.calls)
    assert len(s.calls)==(2 if mode=='read' else 1)
    rows = [json.loads(line) for line in out.splitlines() if line.startswith('{')]
    messages = [row['message'] for row in rows if row.get('type')=='message_end' and row['message']['role']=='assistant']
    if mode=='read':
        print('tool result',[(r.get('toolCallId'),r.get('isError'),r.get('result',{}).get('content')) for r in rows if r.get('type')=='tool_execution_end'])
        print('next input',str(s.calls[1][1]['input'][-1])[:220])
    if mode!='cancel':
        if not messages: raise SystemExit('Missing assistant event')
        m = messages[-1]
        matched = any(c.get('text')==s.text for c in m['content'])
        print('client', m.get('model'), m.get('stopReason'), 'matches canned reply', matched,
              'fake revision visible', 'fixture-revision' in out+err)
        if mode=='hosted':
            print('search indicators in output', [key for key in ('web_search','ws_probe','synthetic-query') if key in out+err], 'event types', sorted({r['type'] for r in rows}))
        if mode in ('expired','quota'):
            assert m['stopReason']=='error' and not matched
        elif mode in ('good','bad','saved'):
            assert matched and m['stopReason']=='stop' and m.get('responseId')=='resp_probe'


for mode in (sys.argv[2:] or ['good','bad','saved','expired','quota','cancel','read','hosted']):
    with tempfile.TemporaryDirectory(dir='/private/tmp') as folder, ThreadingHTTPServer(('127.0.0.1',0),Fake) as s, ThreadingHTTPServer(('127.0.0.1',0),Fake) as other:
        other.unexpected=[]
        for server in [s,other]: threading.Thread(target=server.serve_forever,daemon=True).start()
        try: run(mode,Path(folder),s,other)
        finally:
            for server in [s,other]: server.shutdown()
