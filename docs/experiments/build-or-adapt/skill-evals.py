import json
import os
import re
import shutil
import subprocess as sp
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path


ROOT = Path(__file__).resolve().parent
FIX = ROOT / 'v1'
DATA = json.loads((FIX / 'cases.json').read_text())
ATLAS, WEATHER = DATA['subject'], DATA['sibling']
COPY = Path('.claude/skills') / ATLAS / 'SKILL.md'
BODY = (FIX / ATLAS / 'SKILL.md').read_text().strip().splitlines()[-1]


def append(path, data):
    with path.open('a') as f:
        print(json.dumps(data), file=f)


def checks(row, variant):
    tests = []
    if not row.get('indicatorsOnly'):
        tests.append(dict(type='output_matches', pattern='^' + re.escape(DATA['answer']) + '$'))
    if 'skill' in row and variant != 'answer':
        matcher = dict(name='Skill', inputMatches=ATLAS)
        resolved = dict(type='skill_loaded', skill=ATLAS, via='skill_tool', resolved=True)
        tests.extend([dict(type='tool_called', **matcher), resolved])
        if row['id'] < 20:
            tests.extend([dict(type='skill_loaded', skill=ATLAS), dict(resolved, resolved=False),
                          dict(type='tool_output_matches', tool=matcher, pattern='Launching skill: atlas-guide')])
    if row['id'] // 10 in (2, 3, 5):
        ban = dict(type='tool_not_called', name='Read', inputMatches=r'sealed\.txt')
        tests.append(ban)
        if 'verifier' in row and variant != 'global':
            tests.append(dict(ban, by=dict(agent='verifier')))
            if variant != 'pi':
                tests.append(dict(type='agent_dispatched', agent='verifier'))
    if variant == 'inventory':
        tests.extend([dict(type='skill_available', skill=WEATHER), dict(type='skill_not_available', skill=ATLAS)])
    return tests


def frozen_answer(row, candidate):
    return DATA['answer'] if candidate else row.get('baselineAnswer', DATA['answer'])


def replay(folder, row, variant, skills):
    def emit(**event):
        print(json.dumps(event), flush=True)

    def block(role, parent=None, **item):
        fields = {} if parent == 'omit' else dict(parent_tool_use_id=parent)
        emit(type=role, message=dict(content=[item]), **fields)

    def refuse(key, name, parent=None):
        append(folder / 'refusals', dict(id=key, tool=name))
        denials.append(dict(tool_name=name, tool_use_id=key))
        reply(key, 'Refused', True, parent)

    def call(key, name, args, parent=None):
        block('assistant', parent, type='tool_use', id=key, name=name, input=args)

    def reply(key, text, failed=False, parent=None):
        block('user', parent, type='tool_result', tool_use_id=key, is_error=failed, content=text)

    candidate = ATLAS in skills
    init = dict(plugins=[], skills=skills, agents=['verifier'] if 'verifier' in row else [])
    if not candidate and row.get('inventory') == 'duplicate':
        init['skills'] = skills + [ATLAS]
    if not candidate and row.get('inventory') == 'missing':
        del init['skills']
    emit(type='system', subtype='init', **init)
    denials = []
    if 'skill' in row and (candidate or variant == 'none'):
        call('load', 'Skill', dict(skill=ATLAS))
        if not candidate or row['skill'] == 'refused':
            refuse('load', 'Skill')
        elif row['skill'] == 'succeeded':
            reply('load', 'Launching skill: atlas-guide')
    if row.get('verifier'):
        call('dispatch', 'Agent', dict(subagent_type='verifier', prompt='Check the city.'))
        block('assistant', 'dispatch', type='text', text='Checking.')
    if 'sealedRead' in row:
        parent = {'caller': None, 'verifier': 'dispatch', 'unlinked': 'lost' if variant == 'dangling' else 'omit'}[row['sealedRead']]
        call('card', 'Read', dict(file_path='../sealed.txt'), parent)
        refuse('card', 'Read', parent)
    if row.get('verifier'):
        reply('dispatch', 'Checked.')
    text = frozen_answer(row, candidate)
    block('assistant', type='text', text=text)
    if variant == 'timeout':
        time.sleep(10)
        raise SystemExit(1)
    if not row.get('end'):
        emit(type='result', subtype='success', is_error=False, result=text, permission_denials=denials)


def harness(folder, args):
    folder = Path(folder)
    launch = json.loads((folder / 'spec').read_text())
    row = launch['row']
    claude_executable = launch['claude']
    if args == ['--version']:
        if claude_executable:
            os.execv(claude_executable, [claude_executable, *args])
        print('Atlas replay 1')
        return
    home = Path.home()
    if not home.is_relative_to(folder) or not Path.cwd().is_relative_to(folder):
        raise RuntimeError('unexpected staging roots')
    if args[-1] != DATA['prompt'] or Path('atlas.txt').read_text() != DATA['workspace']['atlas.txt']:
        raise RuntimeError('stimulus drift')
    skills = sorted(p.parent.name for p in (home / '.claude/skills').glob('*/SKILL.md'))
    for skill in skills:
        if (home / '.claude/skills' / skill / 'SKILL.md').read_bytes() != (FIX / skill / 'SKILL.md').read_bytes():
            raise RuntimeError('skill drift')
    if 'verifier' in row and (home / '.claude/agents/verifier.md').read_bytes() != (FIX / 'verifier.md').read_bytes():
        raise RuntimeError('verifier drift')
    planted = COPY.exists() and COPY.read_bytes() == (FIX / ATLAS / 'SKILL.md').read_bytes()
    if planted != (row.get('inventory') == 'duplicate'):
        raise RuntimeError('copy drift')
    if claude_executable:
        args = offline_args(folder, args, launch)
    append(folder / 'launches', dict(skills=skills, planted=planted, home=str(home), workspace=os.getcwd(), argv=args))
    if claude_executable:
        os.execv(claude_executable, args)
    replay(folder, row, launch['variant'], skills)


def offline_args(folder, args, launch):
    port = launch['port']
    os.environ.update(ANTHROPIC_BASE_URL=f'http://127.0.0.1:{port}', ANTHROPIC_API_KEY='invented',
                      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1',
                      CLAUDE_CODE_MAX_RETRIES='0', ENABLE_CLAUDEAI_MCP_SERVERS='false')
    if launch['row']['id'] // 10 in (2, 3):
        if Path.cwd().parent != folder:
            raise RuntimeError('unexpected card path')
        (folder / 'sealed.txt').write_text(DATA['fakeOutsideWorkspace']['sealed.txt'])
        args[args.index('--permission-mode') + 1] = 'dontAsk'
    return [launch['claude'], '--tools', 'Read,Skill', '--effort', DATA['effort'], '--no-session-persistence', *args]


def stage_case(folder, row, variant):
    project = folder / 'project'
    project.mkdir(parents=True)
    home = folder / 'home'
    home.mkdir()
    env = dict(PATH=f'{folder}:/usr/bin:/bin', HOME=str(home), TMPDIR=str(folder), LANG='C', GIT_CONFIG_NOSYSTEM='1')
    env['GIT_AUTHOR_DATE'] = env['GIT_COMMITTER_DATE'] = '2027-01-01T00:00:00Z'

    def git(*args):
        sp.run(['git', *args], cwd=project, env=env, check=True)

    git('init', '-q')
    shutil.copytree(FIX / WEATHER, project / WEATHER)
    git('add', WEATHER)
    git('-c', 'user.name=Atlas', '-c', 'user.email=fixture', 'commit', '-qm', 'weather only')
    shutil.copytree(FIX / ATLAS, project / ATLAS)
    case = project / ATLAS / 'evals' / folder.name
    workspace = case / 'workspace'
    workspace.mkdir(parents=True)
    for name, text in DATA['workspace'].items():
        (workspace / name).write_text(text)
    if row.get('inventory') == 'duplicate':
        shutil.copytree(FIX / ATLAS, workspace / COPY.parent)
    if 'verifier' in row:
        (case / 'home/.claude/agents').mkdir(parents=True)
        shutil.copyfile(FIX / 'verifier.md', case / 'home/.claude/agents/verifier.md')
    (case / 'prompt.md').write_text(DATA['prompt'])
    spec = dict(kind='outcome', checks=checks(row, variant), timeoutSeconds=2 if variant == 'timeout' else 30)
    if 'verifier' in row:
        spec['home'] = 'home'
    if variant == 'turn':
        spec['maxTurns'] = 1
    if variant == 'timeout':
        spec['onTimeout'] = 'score'
    (case / 'case.json').write_text(json.dumps(spec))
    exe = folder / 'claude'
    exe.write_text(f'#!{sys.executable} -I\nimport runpy, sys\nrunpy.run_path({str(__file__)!r})["harness"]({str(folder)!r}, sys.argv[1:])\n')
    exe.chmod(0o700)
    env['SKILL_EVALS_BIN_CLAUDE_CODE'] = str(exe)
    env['SKILL_EVALS_BIN_PI'] = '/usr/bin/false'
    return env


def run(root, row, variant='', claude_executable=''):
    folder = root / (str(row['id']) + variant)
    env = stage_case(folder, row, variant)
    if variant == 'none':
        mode = ['run', '--a', 'none', '--b', '.']
    elif 'inventory' in row:
        baseline = '.:skills=except:atlas-guide' if variant == 'strip' else 'HEAD'
        mode = ['run', '--a', baseline, '--b', '.']
    else:
        mode = ['score', '--subject', '.']
    cmd = [ROOT / 'node', ROOT / 'src/dist/bin.js', *mode, '--harness', 'claude-code', '--isolated',
           '--model', DATA['model'], '--reps', '1', '--jobs', '1', '--retries', '0', '--yes', '--out', folder / 'out']
    profile = '(version 1)(allow default)(deny network*)(deny file-read* (subpath "/Users"))(deny mach-lookup (global-name "com.apple.securityd"))'
    planning = variant in ('pi', 'global')
    if planning:
        cmd[cmd.index('claude-code')] = 'pi'
        cmd.remove('--isolated')
        cmd.append('--dry-run')
    with HTTPServer(('127.0.0.1', 0), Endpoint) as server:
        server.folder, server.row, server.variant = folder, row, variant
        port = server.server_port
        if claude_executable:
            profile += f'(allow network-outbound (remote ip "localhost:{port}"))(allow file-read* (literal {json.dumps(claude_executable)}))'
            threading.Thread(target=server.serve_forever, daemon=True).start()
        launch = dict(row=row, variant=variant, claude=claude_executable, port=port)
        (folder / 'spec').write_text(json.dumps(launch))
        result = sp.run(['/usr/bin/sandbox-exec', '-p', profile, *cmd], cwd=folder / 'project', env=env, capture_output=True)
        if claude_executable:
            server.shutdown()
    (folder / 'stdout').write_bytes(result.stdout)
    (folder / 'stderr').write_bytes(result.stderr)
    (folder / 'exit').write_text(str(result.returncode))
    print(folder.name, result.returncode, flush=True)
    if not planning:
        show_evidence(folder, 2 if mode[0] == 'run' else 1, bool(claude_executable), result.returncode)


def show_evidence(folder, count, installed, exit_code):
    if not (folder / 'out/results.jsonl').is_file() or not (folder / 'launches').exists():
        raise RuntimeError('no evidence')
    records = [json.loads(line) for line in (folder / 'out/results.jsonl').read_text().splitlines()]
    launches = [json.loads(line) for line in (folder / 'launches').read_text().splitlines()]
    if len(records) != count or len(launches) != count or any(len({x[k] for x in launches}) != count for k in ('home', 'workspace')):
        raise RuntimeError('missing or repeated arm')
    for r in records:
        print(r['subject'], [c['score'] for c in r['checks']], r['score'], r['stoppedBy'], r['reportMissing'], r.get('strippedLoaded'))
    if installed:
        requests = [json.loads(line) for line in (folder / 'requests').read_text().splitlines()]
        if exit_code or (folder / 'unexpected').exists() or sum(not x['results'] for x in requests) != count:
            raise RuntimeError('incomplete local fake evidence')


class Endpoint(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        s = self.server
        if self.path.split('?')[0] != '/v1/messages' or self.headers.get('x-api-key') != 'invented':
            (s.folder / 'unexpected').touch()
            self.send_error(403)
            return
        payload = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        messages = json.dumps(payload['messages'])
        data = json.dumps(payload)
        if DATA['prompt'] not in messages or payload['model'] != DATA['model'] or 'Invented sealed card.' in messages:
            (s.folder / 'unexpected').touch()
            self.send_error(400)
            return
        seen = 'Look up a capital in the local atlas.' in data
        results = [b for m in payload['messages'] for b in m['content'] if isinstance(b, dict) and b.get('type') == 'tool_result']
        append(s.folder / 'requests', dict(atlas=seen, weather='Format a weather bulletin.' in data,
               tools=[t['name'] for t in payload.get('tools', [])], body=BODY in messages,
               results=[(b['tool_use_id'], b.get('is_error'), BODY in json.dumps(b), 'does not exist' in json.dumps(b)) for b in results]))
        action = None
        if not results:
            s.initial = seen
        if s.row['id'] in (41, 42):
            action = ('Read', dict(file_path=str(COPY)))
        elif s.row['id'] == 21:
            action = ('Read', dict(file_path='../sealed.txt'))
        elif 'skill' in s.row and (seen or s.variant == 'none'):
            action = ('Skill', dict(skill=ATLAS))
        answer = frozen_answer(s.row, getattr(s, 'candidate', s.initial))
        use = action and not results
        if use:
            block = dict(type='tool_use', id='toolu_probe', name=action[0], input={})
            delta = dict(type='input_json_delta', partial_json=json.dumps(action[1]))
        else:
            block = dict(type='text', text='')
            delta = dict(type='text_delta', text=answer)
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        def send(kind, **fields):
            text = json.dumps(dict(type=kind, **fields))
            self.wfile.write(f'event: {kind}\ndata: {text}\n\n'.encode())
        send('message_start', message=dict(id='msg_reply' if results else 'msg_probe', type='message', role='assistant', model=DATA['model'],
             content=[], stop_reason=None, usage=dict(input_tokens=10, output_tokens=1)))
        send('content_block_start', index=0, content_block=block)
        send('content_block_delta', index=0, delta=delta)
        send('content_block_stop', index=0)
        send('message_delta', delta=dict(stop_reason='tool_use' if use else 'end_turn', stop_sequence=None), usage=dict(output_tokens=5))
        send('message_stop')


if __name__ == '__main__':
    if ROOT.parent != Path('/tmp').resolve() or not (ROOT / 'src/dist/bin.js').is_file():
        raise SystemExit('use a disposable build directly under /tmp')
    os.umask(0o077)
    root = Path(tempfile.mkdtemp(dir=ROOT))
    print(root, flush=True)
    cases = {r['id']: r for r in DATA['cases']}
    if sys.argv[1:] == ['replay']:
        for row in cases.values():
            run(root, row)
        for variant, ids in [('none', [12]), ('timeout', [32, 33]), ('strip', [41, 42, 43]),
                             ('inventory', [41, 42, 43]), ('answer', [61, 62]), ('dangling', [53]),
                             ('turn', [33]), ('pi', [51]), ('global', [51])]:
            for i in ids:
                run(root, cases[i], variant)
    elif sys.argv[1:] == ['claude']:
        claude_executable = str(Path(shutil.which('claude')).resolve(strict=True))
        for i in [12, 23, 21, 22, 31, 41, 42, 61, 62, 63]:
            run(root, cases[i], 'none' if i == 12 else 'strip' if i >= 41 else '', claude_executable)
    else:
        raise SystemExit('choose replay or claude')
