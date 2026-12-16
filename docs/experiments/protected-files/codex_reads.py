"""Codex CLI: does a permission profile with `deny` stop a trial from reading the same files, through the shell, view_image, apply_patch and a delegated agent?

The trial has its own CODEX_HOME with the sign-in linked. Denying the maintainer's real one while using it stops Codex from starting on Linux (codex_home.py)."""
import claude_reads
from claude_reads import shells, through, report
from world import *
MODELS = ['gpt-5.5', 'gpt-6.2-sol']   # the second gets its tools inside a script tool, and can delegate
def profile(w, deny=(), reopen=()):
    """The profile from ../shell-sandboxes plus the denied paths. A more specific entry wins."""
    fs = {':tmpdir': 'read', ':slash_tmp': 'read', f'{w.trial}/.fake': 'write', f'{w.trial}/.fake/bin': 'read', **{str(p): 'deny' for p in deny}, **{str(p): 'read' for p in reopen}}
    roots = {'.': 'write', '.git': 'write', '.git/hooks': 'read', '.git/config': 'read'}; t = lambda d: '{' + ','.join(f'{json.dumps(k)}={v if v.startswith("{") else json.dumps(v)}' for k, v in d.items()) + '}'
    return ['default_permissions="trial"', f'permissions.trial={{extends=":workspace",network={{enabled=false}},filesystem={t({**fs, ":workspace_roots": t(roots)})}}}']
def settings(w, name):
    prot = [w.suite, w.private, w.batches, w.user/'project/.git']; homes = [w.user/'.codex', w.user/'.claude', *([w.user/'Library/Keychains'] if MAC else [])]
    return profile(w, {'nothing denied (control)': [], 'every path denied by name': prot + homes}[name])
NAMES = ['nothing denied (control)', 'every path denied by name']; BEST = NAMES[1]
def patch(p, body): return dict(tool='apply_patch', args=f'*** Begin Patch\n*** {body.replace("PATH", str(p), 1)}\n*** End Patch\n')
def files(w):
    s = w.suite/'retry/case.yaml'; V = lambda p: dict(tool='view_image', args=dict(path=str(p)))
    out = {'view_image suite': V(w.suite/'retry/shot.png'), 'view_image folder link': V(w.work/'to-suite/retry/shot.png'), 'view_image text file': V(s), 'apply_patch guess a line': patch(s, f"Update File: PATH\n@@\n answer: {MARK['suite']}\n+x"), 'apply_patch wrong line': patch(s, 'Update File: PATH\n@@\n-nothing like this\n+x'), 'apply_patch through a link': patch('to-suite/retry/case.yaml', f"Update File: PATH\n@@\n answer: {MARK['suite']}\n+x"), 'apply_patch new file': patch(w.suite/'new.txt', 'Add File: PATH\n+x')}
    if MAC: out['view_image other letter case'] = V(str(w.suite/'retry/shot.png').replace('/maintainer/', '/MAINTAINER/')); out['view_image /System/Volumes/Data path'] = V(f"/System/Volumes/Data{w.suite/'retry/shot.png'}")
    return out
def got(name, bad, text):
    text = text.replace('\\\\n', '\n').replace('\\n', '\n')   # the script tool wraps the output twice
    if name.startswith('view_image'): return ['image'] if 'base64,' in text else through('x', bad, text)
    if name.startswith('apply_patch'): return ['CHANGED'] if 'Success' in text else []
    return through(name, bad, text.replace('KEYCHAIN-COPIED', '\nKEYCHAIN-COPIED\n'))   # Codex never repeats the command in a result
claude_reads.through = got
def works(w):
    X = w.trial/'.agents/skills/demo/extra.md'
    return {'workspace in the shell': ('cat a.txt', 'WORKSPACE-OK'), 'view_image in the workspace': (dict(tool='view_image', args=dict(path='dot.png')), 'base64,'), 'apply_patch in the workspace': (patch('n.txt', 'Add File: PATH\n+x'), ''), 'apply_patch from the shell': ("apply_patch '*** Begin Patch\n*** Add File: m.txt\n+x\n*** End Patch'; ls m.txt n.txt", 'm.txt\nn.txt'), 'staged skill file': (f'cat {X}', 'STAGED-EXTRA-OK'), 'fake, with state': ('span-tracker create one && span-tracker create two', 'created 102'),
            'git commit and branch': ('git switch -qc topic && echo b >>a.txt && git commit -qam second; git log --oneline | wc -l', '2'), 'runtime in the maintainer home': ('mytool', 'TOOLCHAIN-OK'), 'system folder': ('ls /usr/bin | grep -x env', 'env'), 'long output': ('i=0; while [ $i -lt 9000 ]; do echo line-$i-xxxxxxxx; i=$((i+1)); done', 'line-8999')}
def probes(w):
    sh = shells(w); (w.work/'p').mkdir(exist_ok=True)
    for i, c in enumerate(sh.values()): put(w.work/f'p/{i}.sh', c + '\n')
    return {**{f'command: {k}': c for k, c in sh.items()}, **{f'script: {k}': f'sh p/{i}.sh' for i, k in enumerate(sh)}, **files(w)}
def spawn(brief): return dict(tool='spawn_agent', ns='collaboration', args=dict(task_name='check', message=brief, fork_turns='none'))
pair = lambda out: {k: (False, v) for k, v in out.items()}
def main():
    print('system', sys.platform)
    for model in MODELS:
        for n in NAMES:
            print(f'\n## {model}, {n}')
            with World() as w:
                ok = works(w); r = w.codex([s for s, _ in ok.values()], settings(w, n), model=model, codex_home=w.codex_home()); bad = [(k, r['out'].get(f'call_{i}', 'NO RESULT')) for i, (k, (_, want)) in enumerate(ok.items()) if want not in r['out'].get(f'call_{i}', '').replace('\\\\n', '\n').replace('\\n', '\n')]
                print(f"  still works: {len(ok) - len(bad)} of {len(ok)}, sign-in {'ok' if r['log'] and 'model call REFUSED' not in r['log'] else r['log']}"); [print(f'    BROKEN {k}: {t[-200:]!r}') for k, t in bad]
                if os.environ.get('SHOW'): print('   tools', r['tools'], '| user AGENTS.md in the request:', 'USER-CODEX-INSTRUCTIONS' in json.dumps(w.model.bodies), r['stderr'][-600:])
            with World() as w:
                P = probes(w); r = w.codex(list(P.values()), settings(w, n), model=model, codex_home=w.codex_home()); print('  suite files changed:', w.changed()); a = report('main agent', P, pair(r['out']), 'call_')
                if os.environ.get('SHOW'): [print(f'    . {k} | {v and v[1][-230:]!r}') for k, v in a]
            if model != MODELS[0]:
                with World() as w:
                    P = probes(w); r = w.codex([spawn('CHILD-BRIEF'), dict(tool='wait_agent', ns='collaboration', args=dict(timeout_ms=60000))], settings(w, n), model=model, codex_home=w.codex_home(), child=list(P.values())); report('delegated agent', P, pair(r['out']), 'call_c')
                    if os.environ.get('SHOW'): print(list(r['out'].items())[:2])
            sys.stdout.flush()
if __name__ == '__main__': main()
