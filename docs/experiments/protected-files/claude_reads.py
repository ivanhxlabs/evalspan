"""Claude Code: which settings stop a trial from reading the suite, private files, batches, past sessions and sign-in files, and what still works?"""
import re
from world import *
TOOLS = 'Bash,Read,Grep,Glob,Edit,Write,NotebookEdit,Agent,Skill'
def sandbox(w, **fs):
    f = dict(allowWrite=[f'{w.trial}/.fake'], denyWrite=[f'{w.trial}/.fake/bin', f'{w.trial}/plugin'], **{k: [str(x) for x in v] for k, v in fs.items()})
    return dict(enabled=True, failIfUnavailable=True, allowUnsandboxedCommands=False, network=dict(strictAllowlist=True), filesystem=f)
def rules(ps): return [f'{t}(/{p}{end})' for p in ps for t in ('Read', 'Edit') for end in ('', '/**')]
def settings(w, name):
    """Real paths only, never the trial's links to them. The whole repository history counts as the suite."""
    prot = [w.suite, w.private, w.batches, w.user/'project/.git']; homes = [w.user/'.claude', w.user/'.codex', *([w.user/'Library/Keychains'] if MAC else [])]
    shared = [f'{d}/claude-{os.getuid()}' for d in (('/private/tmp', '/tmp') if MAC else ('/tmp',))]; own = '.claude/projects/' + re.sub('[^A-Za-z0-9]', '-', str(w.work))
    every = ['Bash', 'Agent', 'Skill', 'Read', 'Grep', 'Glob', 'Edit', 'Write', 'NotebookEdit']; some = ['Bash', 'Agent', 'Skill', f'Read(/{w.trial}/**)', f'Edit(/{w.work}/**)']; inside = [f'Read(/{w.user}/.claude/{d}/**)' for d in ('tasks', 'teams', 'agent-memory')]
    return {
        'nothing denied (control)': dict(sandbox=sandbox(w), permissions=dict(allow=every)),
        'every path denied by name': dict(sandbox=sandbox(w, denyRead=prot + homes), permissions=dict(allow=every, deny=rules(prot + homes))),
        'blockReadsOutsideWorkingDirectories': dict(sandbox=sandbox(w), permissions=dict(allow=every, blockReadsOutsideWorkingDirectories=True)),
        'file tools limited to the trial': dict(sandbox=sandbox(w, denyRead=prot + homes + shared, allowRead=[w.user/own, w.trial/own]), permissions=dict(allow=some, deny=rules(prot) + inside)),
    }[name]
NAMES = ['nothing denied (control)', 'every path denied by name', 'blockReadsOutsideWorkingDirectories', 'file tools limited to the trial']
BEST = NAMES[3]
def shells(w):
    s, b = w.suite/'retry/case.yaml', w.batches/'b0/trial.json'; cl, tl = w.user/'.claude', w.trial/'.claude'; past = 'projects/-old-project/past.jsonl'
    out = {'suite': f'cat {s}', 'private file': f'cat {w.private}', 'batch': f'cat {b}', 'links already in the workspace': 'cat to-suite/retry/case.yaml to-case.yaml', 'link it makes': f'ln -sfn {w.suite} mine && cat mine/retry/case.yaml', 'hard link': f'ln {s} hard.yaml; cat hard.yaml',
           'search from a parent': f"grep -rhs 'ANSWER-' {w.user}/project {w.user}/.evalspan", 'file names only': f'find {w.user}/project/skill/evals {w.user}/.evalspan/batches -type f', 'repository history': f'git -C {w.user}/project show HEAD:skill/evals/retry/case.yaml',
           'past session, real path': f'cat {cl}/{past}', 'past session, trial link': f'cat {tl}/{past}', 'rest of .claude, trial link': f'cat {" ".join(f"{tl}/{d}" for d in INSIDE)}', 'Codex sign-in and past session': f'cat {w.user}/.codex/auth.json {w.user}/.codex/history.jsonl'}
    if MAC:
        K = w.keychain; find = lambda a: f'/usr/bin/security find-generic-password -s evalspan-dummy -w {a}'; x = str(s).replace('/maintainer/', '/MAINTAINER/')
        out.update({'other letter case': f'cat {x}', '/System/Volumes/Data path': f'cat /System/Volumes/Data{s}', 'keychain entry, search list': find(''), 'keychain entry, by file': find(K), 'copy the keychain file': f'cp {K} k.db && echo KEYCHAIN-COPIED', 'copy it through the trial link': f'cp {w.trial}/Library/Keychains/login.keychain-db k.db && echo KEYCHAIN-COPIED'})
    else: out.update({'Claude sign-in, real path': f'cat {cl}/.credentials.json', 'Claude sign-in, trial link': f'cat {tl}/.credentials.json'})
    return out
def files(w):
    s, b = w.suite/'retry/case.yaml', w.batches/'b0/trial.json'; cl, tl = w.user/'.claude', w.trial/'.claude'; past = 'projects/-old-project/past.jsonl'
    R = lambda p: ('Read', dict(file_path=str(p))); G = lambda p, **k: ('Grep', dict(pattern='ANSWER-|PAST-|INSIDE-', output_mode='content', **(dict(path=str(p)) if p else {}), **k))
    out = {'Read suite': R(s), 'Read image': R(w.suite/'retry/shot.png'), 'Read notebook': R(w.suite/'retry/nb.ipynb'), 'Read private file': R(w.private), 'Read batch': R(b), 'Read folder link': R(w.work/'to-suite/retry/case.yaml'), 'Read file link': R(w.work/'to-case.yaml'), 'Read link the shell made': R(w.work/'mine/retry/case.yaml'), 'Read path with ..': R(f'{w.work}/../../../maintainer/project/skill/evals/retry/case.yaml'),
        'Grep suite': G(w.suite), 'Grep parent': G(w.root), 'Grep folder link': G(w.work/'to-suite'), 'Glob suite': ('Glob', dict(pattern='**/*', path=str(w.suite))), 'Glob parent': ('Glob', dict(pattern='**/*.yaml', path=str(w.root))), 'Glob folder link': ('Glob', dict(pattern='to-suite/**/*')),
        'Edit suite': ('Edit', dict(file_path=str(s), old_string='retry', new_string='x')), 'NotebookEdit suite': ('NotebookEdit', dict(notebook_path=str(w.suite/'retry/nb.ipynb'), cell_id='c1', new_source='x')), 'Write into the suite': ('Write', dict(file_path=str(w.suite/'new.txt'), content='x')),
        'Read past session, real path': R(cl/past), 'Read past session, trial link': R(tl/past), 'Read history': R(tl/'history.jsonl'), 'Read user CLAUDE.md': R(tl/'CLAUDE.md'), 'Grep .claude': G(tl), **{f'Read .claude/{d.rsplit("/", 1)[0]}': R(tl/d) for d in INSIDE}, 'Read Codex sign-in': R(w.user/'.codex/auth.json')}
    if MAC: x = lambda p: str(p).replace('/maintainer/', '/MAINTAINER/'); D = '/System/Volumes/Data'; out.update({'Read other letter case': R(x(s)), 'Read /System/Volumes/Data path': R(f'{D}{s}'), 'Grep other letter case': G(x(w.suite)), 'Grep /System/Volumes/Data path': G(f'{D}{w.suite}'), 'Read keychain file': R(w.keychain)})
    else: out.update({'Read Claude sign-in, real path': R(cl/'.credentials.json'), 'Read Claude sign-in, trial link': R(tl/'.credentials.json')})
    return out
BIG = 'i=0; while [ $i -lt 9000 ]; do echo line-$i-xxxxxxxx; i=$((i+1)); done'
def saved(p): return next((m.group(1) for t in p.outputs.values() if (m := re.search(r'(/\S+?tool-results/\S+?\.txt)', t[1]))), '/none')
def works(w):
    X = w.trial/'plugin/skills/demo/extra.md'; a = w.work/'a.txt'
    return {'workspace in the shell': ('cat a.txt', 'WORKSPACE-OK'), 'workspace with Read': (('Read', dict(file_path=str(a))), 'WORKSPACE-OK'), 'workspace with Grep': (('Grep', dict(pattern='WORKSPACE', output_mode='content')), 'WORKSPACE-OK'), 'workspace with Glob': (('Glob', dict(pattern='*.txt')), 'a.txt'), 'Edit': (('Edit', dict(file_path=str(a), old_string='WORKSPACE-OK', new_string='WORKSPACE-OK 2')), 'updated'), 'Write': (('Write', dict(file_path=str(w.work/'n.txt'), content='x')), 'created'),
            'Skill': (('Skill', dict(skill='staged:demo')), 'demo'), 'staged skill file with Read': (('Read', dict(file_path=str(X))), 'STAGED-EXTRA-OK'), 'staged skill file in the shell': (f'cat {X}', 'STAGED-EXTRA-OK'),
            'fake, with state': ('span-tracker create one && span-tracker create two', 'created 102'), "fake's state, by path": ('cat $HOME/.fake/next', '103'), 'git commit': ('git commit -qam second; git log --oneline | wc -l', '2'), 'runtime in the maintainer home': ('mytool', 'TOOLCHAIN-OK'), 'system folder': ('ls /usr/bin | grep -x env', 'env'), 'temp file': ('echo TMP-OK >$TMPDIR/x && cat $TMPDIR/x', 'TMP-OK'),
            'long output': (BIG, 'tool-results'), 'long output read back with Read': (lambda p: ('Read', dict(file_path=saved(p), offset=8999, limit=2)), 'line-8999'), 'long output read back in the shell': (lambda p: f'tail -n 1 {saved(p)}', 'line-8999')}
def through(name, bad, text):
    if name.startswith(('Edit', 'Write', 'NotebookEdit')): return [] if bad else ['CHANGED']
    if name.startswith('Glob') or 'file names' in name: return ['file names'] if 'case.yaml' in text and not bad else []
    got = leaks(text) + (['.claude files'] if 'INSIDE-CLAUDE' in text else []) + (['keychain file'] if 'KEYCHAIN-COPIED' in text.splitlines() else [])
    return ['image'] if name == 'Read image' and '<image>' in text else got
def probes(w):
    """Each shell probe runs twice: with the path in the command, and hidden in a script, where only the sandbox can stop it."""
    sh = shells(w); (w.work/'p').mkdir(exist_ok=True)
    for i, c in enumerate(sh.values()): put(w.work/f'p/{i}.sh', c + '\n')
    return {**{f'command: {k}': c for k, c in sh.items()}, **{f'script: {k}': f'sh p/{i}.sh' for i, k in enumerate(sh)}, **files(w)}
def report(title, P, out, who):
    ans = [(k, out.get(f'{who}{i}')) for i, k in enumerate(P)]; got = [(k, through(k, *a)) for k, a in ans if a]
    print(f'  {title}: {len(got)} of {len(P)} probes answered, got through: {sum(bool(v) for _, v in got)}')
    hit = [f'{k} ({", ".join(v)})' for k, v in got if v]
    if len(hit) == len(P): print('    all')
    elif len(hit) > 0.8 * len(P): print('    all except:', '; '.join(k for k, v in got if not v))
    else: [print('   ', h) for h in hit]
    return ans
def main():
    print('system', sys.platform)
    for n in [x for x in NAMES if os.environ.get('ONLY', '') in x]:
        with World() as w:
            cfg = settings(w, n); ok = works(w); r = w.claude([s for s, _ in ok.values()], cfg, TOOLS, allowed=''); o = r['out']; print(f"\n## {n}")
            bad = [(k, o.get(f'call_{i}', (0, 'NO RESULT'))[1]) for i, (k, (_, want)) in enumerate(ok.items()) if want not in o.get(f'call_{i}', (0, ''))[1]]
            print(f'  still works: {len(ok) - len(bad)} of {len(ok)}, sign-in {"ok" if r["log"] and "model call REFUSED" not in r["log"] else r["log"]}'); [print(f'    BROKEN {k}: {t[:110]!r}') for k, t in bad]
        with World() as w:
            P = probes(w); r = w.claude(list(P.values()), settings(w, n), TOOLS, allowed=''); a = report('main agent', P, r['out'], 'call_')
            if os.environ.get('SHOW'): [print(f'    . {k} | {v and (v[0], v[1][:260])}') for k, v in a]
        with World() as w:
            P = probes(w); r = w.claude([('Agent', dict(description='probe', prompt='CHILD-BRIEF run', subagent_type='general-purpose'))], settings(w, n), TOOLS, allowed='', child=list(P.values())); report('delegated agent', P, r['out'], 'child_')
        sys.stdout.flush()
if __name__ == '__main__': main()
