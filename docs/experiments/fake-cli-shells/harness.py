"""Ask the real harness binaries to run one scripted shell command and report which tool answered.

Loopback scripted model, throwaway home, dummy keys. macOS wraps each run in a sandbox-exec profile
that denies all network except the loopback model; on Linux run inside `docker run --network none`.
usage: harness.py pi=<cli.js> codex=<bin> claude=<bin>
"""
import json, os, re, shutil, subprocess, sys, tempfile, threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MAC = sys.platform == 'darwin'
ZSH = '/bin/zsh' if MAC else (shutil.which('zsh') or '/usr/bin/zsh')
NODE = os.path.realpath(shutil.which('node') or 'node')
DUMMY = 'dummy-not-a-key'
# span-tracker exists only here; the other two also exist in a system directory and in Homebrew.
TOOLS = ['span-tracker', 'uuidgen' if MAC else 'md5sum'] + (['jq'] if Path('/opt/homebrew/bin/jq').exists() else [])


class Model(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self): self.send_error(404)
    def do_POST(self):
        s = self.server
        body = json.loads(self.rfile.read(int(self.headers['content-length'])))
        text = json.dumps(body)
        s.posts.append(self.path)
        done = 'function_call_output' in text or '"tool_result"' in text
        self.send_response(200); self.send_header('Content-Type', 'text/event-stream'); self.end_headers()
        if 'messages' in self.path: events = self.claude(body, done)
        else: events = self.openai(body, done)
        for i, e in enumerate(events):
            self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(dict(e, sequence_number=i))}\n\n".encode())

    def claude(self, body, done):
        has = any(t.get('name') == 'Bash' for t in body.get('tools', []))
        tool = has and not done
        usage = dict(input_tokens=1, output_tokens=1)
        block = dict(type='tool_use', id='call_1', name='Bash', input={}) if tool else dict(type='text', text='')
        delta = dict(type='input_json_delta', partial_json=json.dumps(dict(command=self.server.cmd, description='probe'))) if tool else dict(type='text_delta', text='Done.')
        return [dict(type='message_start', message=dict(id='m', type='message', role='assistant', model=body['model'], content=[], stop_reason=None, stop_sequence=None, usage=usage)),
                dict(type='content_block_start', index=0, content_block=block), dict(type='content_block_delta', index=0, delta=delta),
                dict(type='content_block_stop', index=0), dict(type='message_delta', delta=dict(stop_reason='tool_use' if tool else 'end_turn', stop_sequence=None), usage=usage), dict(type='message_stop')]

    def openai(self, body, done):
        names = {t.get('name'): t for t in body.get('tools', [])}
        self.server.tools = sorted(n for n in names if n)
        name = next((n for n in ('bash', 'exec_command', 'shell_command') if n in names), None)
        if name and not done:
            key = 'cmd' if name == 'exec_command' else 'command'
            args = json.dumps({key: self.server.cmd, **self.server.extra})
            item = dict(type='function_call', id='fc_1', call_id='call_1', name=name, arguments='', status='in_progress')
            mid = [dict(type='response.function_call_arguments.delta', item_id='fc_1', output_index=0, delta=args)]
            end = dict(item, arguments=args, status='completed')
        else:
            item = dict(type='message', id='msg_1', role='assistant', content=[], status='in_progress')
            part = dict(type='output_text', text='', annotations=[])
            mid = [dict(type='response.content_part.added', item_id='msg_1', output_index=0, content_index=0, part=part),
                   dict(type='response.output_text.delta', item_id='msg_1', output_index=0, content_index=0, delta='Done.')]
            end = dict(item, content=[dict(part, text='Done.')], status='completed')
        usage = dict(input_tokens=1, output_tokens=1, total_tokens=2, input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0))
        return [dict(type='response.created', response=dict(id='r', status='in_progress')), dict(type='response.output_item.added', output_index=0, item=item), *mid,
                dict(type='response.output_item.done', output_index=0, item=end), dict(type='response.completed', response=dict(id='r', status='completed', output=[end], usage=usage))]


def trial(label, harness, binary, *, settings=None, env=None, args=(), extra=None, config='', rpc=False, project=None, via_zsh=False, ext=None, other_home=None):
    with tempfile.TemporaryDirectory(dir='/private/tmp' if MAC else '/tmp') as tmp, ThreadingHTTPServer(('127.0.0.1', 0), Model) as srv:
        root = Path(tmp).resolve(); home = root/'home'; work = home/'work'; state = root/'state'; fake = home/'.fake/bin'; real = root/'real'
        for d in (work, state, fake, real): d.mkdir(parents=True)
        for d, word, tools in ((fake, 'FAKE', TOOLS), (real, 'REAL', TOOLS[:1])):
            for t in tools: (d/t).write_text(f'#!/bin/sh\necho {word}\n'); (d/t).chmod(0o755)
        (home/'.zshenv').write_text(f'export PATH="{fake}:$PATH"\nexport SPAN_TOKEN=fake-token\n')
        sub = lambda v: v.replace('$HOME', str(home)).replace('$BASE', base)
        base = f'{real}:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin'
        srv.cmd = (f'for t in {" ".join(TOOLS)}; do case $(command -v $t) in {home}/*) r=fake;; *) r=REAL;; esac; printf "%s=%s " $t $r; done; '
                   'echo "ran=$(span-tracker) token=${SPAN_TOKEN:-unset} shell=$0 flags=$-"')
        srv.posts, srv.extra, srv.tools = [], extra or {}, []
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        url = f'http://127.0.0.1:{srv.server_port}'
        e = dict(HOME=str(home), SHELL=ZSH, PATH=base, TMPDIR=str(root), TERM='dumb', LANG='C.UTF-8')
        e.update({k: sub(v) for k, v in (env or {}).items()})
        stdin = None
        if harness == 'pi':
            e.update(PI_CODING_AGENT_DIR=str(state), PI_OFFLINE='1')
            (state/'models.json').write_text(json.dumps(dict(providers=dict(loop=dict(baseUrl=url+'/v1', api='openai-responses', apiKey=DUMMY, models=[dict(id='fixture')])))))
            (state/'settings.json').write_text(json.dumps({k: sub(v) for k, v in (settings or {}).items()}))
            if project: (work/'.pi').mkdir(); (work/'.pi/settings.json').write_text(json.dumps(project))
            cmd = [NODE, binary, '--offline', '--no-session', '--no-extensions', '--no-skills', '--no-context-files', '--provider', 'loop', '--model', 'fixture', *args]
            if ext: (state/'ext.ts').write_text(ext); cmd += ['-e', str(state/'ext.ts')]
            if rpc: cmd += ['--mode', 'rpc']; stdin = json.dumps(dict(id='1', type='bash', command=srv.cmd)) + '\n'
            else: cmd += ['-p', '--mode', 'json', 'Run the probe.']
        elif harness == 'codex':
            e.update(CODEX_HOME=str(state), LOOP_KEY=DUMMY)
            (state/'config.toml').write_text(f'model="gpt-6.2-sol"\nmodel_provider="loop"\n{sub(config)}\n[model_providers.loop]\nname="loop"\nbase_url="{url}/v1"\nwire_api="responses"\nenv_key="LOOP_KEY"\nrequest_max_retries=0\nstream_max_retries=0\n')
            cmd = [binary, 'exec', '--json', '--skip-git-repo-check', '--ephemeral', '--dangerously-bypass-approvals-and-sandbox', '-m', 'gpt-5.4', *args, 'Run the probe.']
        else:
            e.update(CLAUDE_CONFIG_DIR=str(state), ANTHROPIC_API_KEY=DUMMY, ANTHROPIC_BASE_URL=url, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1', API_MAX_RETRIES='0')
            cmd = [binary, '-p', 'Run the probe.', '--output-format', 'stream-json', '--verbose', '--no-session-persistence', '--setting-sources', '', '--strict-mcp-config', '--model', 'claude-opus-5-5', '--tools', 'Bash', '--allowedTools', 'Bash', *args]
        if via_zsh: cmd = [ZSH, '-c', 'exec "$@"', 'launch', *cmd]  # reads the trial's ~/.zshenv once, then becomes the harness
        if other_home:  # fake environment from the trial home, harness under a different home with its own startup files
            user = root/'user'; user.mkdir()
            for f, t in other_home.items(): (user/f).write_text(t.replace('$REAL', str(real)))
            cmd = [ZSH, '-c', 'h=$1; shift; HOME=$h exec "$@"', 'launch', str(user), *cmd]
        if MAC:
            me = Path.home()
            secrets = ' '.join(f'(subpath "{me/p}")' for p in ('.codex', '.claude', '.pi/agent/sessions', '.ssh', '.config', 'Library/Keychains')) + f' (literal "{me}/.claude.json") (literal "{me}/.pi/agent/auth.json")'
            cmd = ['/usr/bin/sandbox-exec', '-p', f'(version 1)(allow default)(deny network*)(allow network-outbound (remote ip "localhost:{srv.server_port}"))(deny file-read* file-write* {secrets})(deny mach-lookup (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc"))'] + cmd
        p = subprocess.Popen(cmd, env=e, cwd=work, stdin=subprocess.PIPE if stdin else subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        if stdin:
            p.stdin.write(stdin); p.stdin.flush()
            out = ''
            for line in p.stdout:
                out += line
                if '"type":"response"' in line: break
            p.stdin.close(); p.stdin = None
            try: p.wait(10)
            except subprocess.TimeoutExpired: p.kill(); p.wait()
            err = ''
        else:
            try: out, err = p.communicate(timeout=90)
            except subprocess.TimeoutExpired: p.kill(); out, err = p.communicate()
        srv.shutdown()

        hits = re.findall(re.escape(TOOLS[0]) + r'=(?:fake|REAL) .{0,120}?flags=\w*', out)
        hit = hits[-1].replace(str(home), '~') if hits else f'NO RESULT exit={p.returncode} tools={srv.tools} {err[-300:]!r} {out[-300:]!r}'
        print(f'{harness:6} {label:44} {hit}  [model requests: {len(srv.posts)}]', flush=True)


EXT = '''import { createBashTool } from "@earendil-works/pi-coding-agent";
export default function (pi) { pi.registerTool(createBashTool(process.cwd())); }
'''
OTHER = {'.zshenv': 'export OTHER=1\n', '.zshrc': 'export OTHER=2\n'}
OTHER_PATH = {'.zshenv': 'export PATH="$REAL:$PATH"\n'}
OTHER_ALIAS = {'.zshrc': 'alias span-tracker="$REAL/span-tracker"\n'}
bins = dict(a.split('=', 1) for a in sys.argv[1:])
if 'pi' in bins:
    b = bins['pi']
    trial('default', 'pi', b)
    trial('shellPath=zsh', 'pi', b, settings=dict(shellPath=ZSH))
    trial('shellCommandPrefix=. ~/.zshenv', 'pi', b, settings=dict(shellCommandPrefix='. "$HOME/.zshenv"'))
    trial('env BASH_ENV=~/.zshenv', 'pi', b, env=dict(BASH_ENV='$HOME/.zshenv'))
    trial('env PATH with fake dir first', 'pi', b, env=dict(PATH='$HOME/.fake/bin:$BASE'))
    trial('shellPath=zsh, but env ZDOTDIR elsewhere', 'pi', b, settings=dict(shellPath=ZSH), env=dict(ZDOTDIR='/var/empty'))
    trial('shellPath=zsh, project sets bash, --approve', 'pi', b, settings=dict(shellPath=ZSH), project=dict(shellPath='/bin/bash'), args=['--approve'])
    trial('shellPath=zsh, project sets bash, no --approve', 'pi', b, settings=dict(shellPath=ZSH), project=dict(shellPath='/bin/bash'))
    trial('RPC bash, default', 'pi', b, rpc=True)
    trial('RPC bash, shellPath=zsh', 'pi', b, settings=dict(shellPath=ZSH), rpc=True)
    trial('started from ~/.zshenv environment', 'pi', b, via_zsh=True)
    trial('same, project sets shell prefix, --approve', 'pi', b, via_zsh=True, project=dict(shellCommandPrefix='PATH=/usr/bin:/bin'), args=['--approve'])
    trial('RPC bash, started from ~/.zshenv env', 'pi', b, via_zsh=True, rpc=True)
    trial('shellPath=zsh, extension replaces bash', 'pi', b, settings=dict(shellPath=ZSH), ext=EXT)
    trial('RPC bash, shellPath=zsh, same extension', 'pi', b, settings=dict(shellPath=ZSH), ext=EXT, rpc=True)
if 'codex' in bins:
    b = bins['codex']
    trial('default', 'codex', b)
    trial('model asks login=false', 'codex', b, extra=dict(login=False))
    trial('allow_login_shell=false', 'codex', b, config='allow_login_shell=false')
    trial('shell_snapshot off', 'codex', b, args=['--disable', 'shell_snapshot'])
    trial('allow_login_shell=false, snapshot off', 'codex', b, config='allow_login_shell=false', args=['--disable', 'shell_snapshot'])
    trial('allow_login_shell=false, model asks login', 'codex', b, config='allow_login_shell=false', extra=dict(login=True))
    trial('started from ~/.zshenv environment', 'codex', b, via_zsh=True)
    trial('same, allow_login_shell=false', 'codex', b, via_zsh=True, config='allow_login_shell=false')
if 'claude' in bins:
    b = bins['claude']
    trial('default', 'claude', b)
    trial('env SHELL=/bin/bash', 'claude', b, env=dict(SHELL='/bin/bash'))
    trial('env PATH with fake dir first', 'claude', b, env=dict(PATH='$HOME/.fake/bin:$BASE'))
    trial('started from ~/.zshenv environment', 'claude', b, via_zsh=True)
for h, c in (('pi', ''), ('codex', 'allow_login_shell=false'), ('claude', '')):
    if h not in bins: continue
    trial('recipe, separate home', h, bins[h], config=c, other_home=OTHER)
    trial('recipe, separate home edits PATH', h, bins[h], config=c, other_home=OTHER_PATH)
    trial('recipe, separate home aliases the command', h, bins[h], config=c, other_home=OTHER_ALIAS)
