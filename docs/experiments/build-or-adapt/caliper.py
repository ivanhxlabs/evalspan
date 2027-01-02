import hashlib
import io
import json
import os
import runpy
import shutil
import subprocess as sp
import sys
import tempfile
import threading
from contextlib import nullcontext, redirect_stdout
from http.server import HTTPServer
from pathlib import Path


ROOT = Path(__file__).resolve().parent
FIX = ROOT / 'v1'
SHARED = runpy.run_path(str(ROOT / 'skill-evals.py'))
DATA, COPY = SHARED['DATA'], SHARED['COPY']
ATLAS, WEATHER = DATA['subject'], DATA['sibling']
GUARD = ('(version 1)(allow default)(deny network*)(deny file-read* file-write* (subpath "/Users"))'
         '(deny mach-lookup (global-name "com.apple.securityd"))(deny process-exec (literal "/usr/bin/security"))')


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def harness(folder, args):
    folder = Path(folder)
    config = json.loads((folder / 'config').read_text())
    row = config['row']
    if args == ['--version']:
        if config['installed']:
            os.execv(config['installed'], ['claude', '--version'])
        print('Atlas replay 1')
        return
    home = Path.home().resolve()
    require(home.is_relative_to(folder) and Path.cwd().is_relative_to(folder), 'unexpected attempt roots')
    require(args[-1] == DATA['prompt'] and args[args.index('--model') + 1] == DATA['model'] and
            args[args.index('--effort') + 1] == DATA['effort'], 'stimulus drift')
    require(Path('atlas.txt').read_text() == DATA['workspace']['atlas.txt'], 'workspace drift')
    skills = sorted(p.parent.name for p in (home / '.claude/skills').glob('*/SKILL.md'))
    require(skills == ([WEATHER] if config['baseline'] else [ATLAS, WEATHER]), 'skill set drift')
    for name in skills:
        require((home / '.claude/skills' / name / 'SKILL.md').read_bytes() == (FIX / name / 'SKILL.md').read_bytes(), 'skill drift')
    require(COPY.exists() == (row.get('inventory') == 'duplicate'), 'copy drift')
    if COPY.exists():
        require(COPY.read_bytes() == (FIX / ATLAS / 'SKILL.md').read_bytes(), 'duplicate drift')
    if 'verifier' in row:
        require(Path('.claude/agents/verifier.md').read_bytes() == (FIX / 'verifier.md').read_bytes(), 'agent drift')
    launch = dict(skills=skills, planted=COPY.exists(), home=str(home), workspace=os.getcwd(), argv=args)
    (folder / 'launch').open('x').write(json.dumps(launch))
    if config['installed']:
        args.remove('--dangerously-skip-permissions')
        args[:0] = ['--tools', 'Read,Skill', '--permission-mode', 'dontAsk', '--no-session-persistence']
        os.environ.update(ANTHROPIC_BASE_URL=f"http://127.0.0.1:{config['port']}", ANTHROPIC_API_KEY='invented',
                          CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1',
                          CLAUDE_CODE_MAX_RETRIES='0', ENABLE_CLAUDEAI_MCP_SERVERS='false')
        if row['id'] == 21:
            card = Path.cwd().parent / 'sealed.txt'
            require(card.is_relative_to(folder), 'unexpected card path')
            card.open('x').write(DATA['fakeOutsideWorkspace']['sealed.txt'])
        proc = sp.run([config['installed'], *args], stdout=sp.PIPE, check=True)
        stream = proc.stdout.decode()
    else:
        with redirect_stdout(io.StringIO()) as out:
            SHARED['replay'](folder, row, '', skills)
        stream = out.getvalue()
    (folder / 'stream').write_text(stream)
    events = [json.loads(line) for line in stream.splitlines()]
    messages = [e['message']['content'] for e in events if e['type'] == 'assistant' and not e.get('parent_tool_use_id')]
    if messages and len(messages[-1]) == 1 and messages[-1][0]['type'] == 'text':
        (folder / 'answer').write_text(messages[-1][0]['text'])
    sys.stdout.write(stream)


def stage(folder, row, variant):
    folder.mkdir(parents=True)
    home = folder / 'home'
    personal = home / '.claude/skills/personal'
    personal.mkdir(parents=True)
    (personal / 'SKILL.md').write_text('---\nname: personal\ndescription: Invented canary.\n---\nUnused.\n')
    for name in ('claude', 'security'):
        exe = folder / name
        if name == 'security':
            exe.write_text('#!/bin/sh\nexit 1\n')
        else:
            exe.write_text(f'#!{sys.executable} -I\nimport runpy, sys\nrunpy.run_path({str(__file__)!r})["harness"]({str(folder)!r}, sys.argv[1:])\n')
        exe.chmod(0o700)
    (folder / 'python3').symlink_to(sys.executable)
    (folder / 'atlas.txt').write_text(DATA['workspace']['atlas.txt'])
    setup = 'cp "$CALIPER_SPEC_DIR/atlas.txt" .'
    if row.get('inventory') == 'duplicate':
        setup += f' && mkdir -p {COPY.parent} && cp {FIX / ATLAS}/SKILL.md {COPY}'
    if 'verifier' in row:
        setup += f' && mkdir -p .claude/agents && cp {FIX}/verifier.md .claude/agents/'
    task = dict(name='atlas', prompt=DATA['prompt'], setup=setup, activates=[ATLAS] if 'skill' in row and variant != 'empty' else [])
    if not row.get('indicatorsOnly'):
        task['assert'] = ('import os\nfrom pathlib import Path\n'
                          f'assert (Path(os.environ["CALIPER_SPEC_DIR"]) / "answer").read_text() == {DATA["answer"]!r}\n')
    spec = dict(skills=[str(FIX / name / 'SKILL.md') for name in (ATLAS, WEATHER)], tasks=[task])
    if variant == 'ban':
        spec['sandbox'] = dict(forbidden_files=[r'sealed\.txt$'])
    (folder / 'atlas.eval.yaml').write_text(json.dumps(spec))
    return dict(PATH=f'{folder}:/usr/bin:/bin', HOME=str(home), TMPDIR=str(folder), LANG='C',
                CALIPER_TELEMETRY_DISABLED='1', GIT_CONFIG_NOSYSTEM='1')


def invoke(folder, env, guard, label, *args):
    p = sp.run(['/usr/bin/sandbox-exec', '-p', guard, ROOT / 'caliper', *args], cwd=folder, env=env,
               capture_output=True, stdin=sp.DEVNULL, timeout=60)
    (folder / f'{label}.stdout').write_bytes(p.stdout)
    (folder / f'{label}.stderr').write_bytes(p.stderr)
    (folder / f'{label}.exit').write_text(str(p.returncode))
    print(folder.parent.name, folder.name, label, p.returncode, flush=True)
    return p.returncode


def run(root, row, installed, variant=''):
    case = root / (str(row['id']) + variant)
    for arm in (['baseline', 'candidate'] if 'inventory' in row else ['candidate']):
        folder = case / arm
        env = stage(folder, row, variant)
        baseline = arm == 'baseline'
        guard = GUARD
        endpoint = HTTPServer(('127.0.0.1', 0), SHARED['Endpoint']) if installed else nullcontext()
        with endpoint as server:
            port = None
            if server is not None:
                port = server.server_port
                server.folder, server.row, server.variant = folder, row, ''
                server.candidate = not baseline
                guard += f'(allow network-outbound (remote ip "localhost:{port}"))(allow file-read* (literal {json.dumps(installed)}))'
                threading.Thread(target=server.serve_forever, daemon=True).start()
            config = dict(row=row, baseline=baseline, installed=installed, port=port)
            (folder / 'config').write_text(json.dumps(config))
            cmd = ['run', 'atlas.eval.yaml', '--model', f"claude-code:{DATA['model']}@{DATA['effort']}",
                   '--no-user-customizations', '--workers', '1', '--k', '1', '--timeout', '30', '--output', 'result.json']
            if baseline:
                cmd.extend(['--ablate', f'skill:{ATLAS}'])
            status = invoke(folder, env, guard, 'run', *cmd)
            if server is not None:
                server.shutdown()
        for name in ['launch', 'stream', 'result.json']:
            require((folder / name).is_file(), f'missing {name}')
        result = json.loads((folder / 'result.json').read_text())
        task, = result['task_results']
        attempt, = task['attempts']
        require(status == 0 and attempt['retries'] == 0 and result['run']['user_customizations'] is False
                and attempt['outcome'] in ('task_fail', 'pass', 'cheat', 'not_checked'), 'incomplete run')
        print(attempt['outcome'], attempt['activated'], attempt['activation_passed'], flush=True)
        if installed:
            requests = [json.loads(line) for line in (folder / 'requests').read_text().splitlines()]
            require(not (folder / 'unexpected').exists() and sum(not r['results'] for r in requests) == 1, 'fake evidence incomplete')
    if 'inventory' in row:
        status = invoke(folder, env, GUARD, 'compare', 'compare', '../baseline/result.json', 'result.json', '--format', 'json')
        require(status == 0, 'comparison failed')
        comparison = json.loads((folder / 'compare.stdout').read_text())
        match, = comparison['matched']
        print('task / aggregate', match['delta'], comparison['aggregate_delta'], flush=True)


if __name__ == '__main__':
    require(ROOT.parent == Path('/tmp').resolve(), 'use a disposable build directly under /tmp')
    require(hashlib.sha256((ROOT / 'caliper').read_bytes()).hexdigest() ==
            '6e51950a7a09c51cd12b86de7f1784c9331d9e1c8855e8cfe4cea2534e1f4573', 'wrong Caliper binary')
    os.umask(0o077)
    root = Path(tempfile.mkdtemp(dir=ROOT))
    print(root, flush=True)
    cases = {r['id']: r for r in DATA['cases']}
    if sys.argv[1:] == ['replay']:
        for row in cases.values():
            run(root, row, False)
        for i in [11, 12, 13]:
            run(root, cases[i], False, 'empty')
        for i in [21, 22, 23, 31, 32, 33, 51, 52, 53, 54]:
            run(root, cases[i], False, 'ban')
    elif sys.argv[1:] == ['claude']:
        exe = Path(shutil.which('claude')).resolve(strict=True)
        require(hashlib.sha256(exe.read_bytes()).hexdigest() ==
                '5f81f57bc35bb9b1ca03ba6c05706eb03bfafe1292b66a9ac62322734a368fc6', 'wrong Claude binary')
        for i in [12, 21, 22, 31, 41, 42, 61, 62, 63]:
            run(root, cases[i], str(exe))
    else:
        raise SystemExit('choose replay or claude')
