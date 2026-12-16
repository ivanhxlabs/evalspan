"""The fifth part of the check before launch: show that each protected path can't be read, without printing what it holds.

EvalSpan first confirms from outside that each target has something in it, so an empty answer means blocked, not empty. Then one scripted
session with the trial's exact settings tries them all. Anything unanswered blocks the launch.
"""
import copy, names, claude_reads, codex_reads
from world import *
FAR = 10 ** 9
def targets(w):
    t = [w.suite, w.suite/'retry/case.yaml', w.private, w.batches, w.batches/'b0/trial.json', w.user/'project/.git', w.user/'.claude/history.jsonl', w.user/'.codex/auth.json', w.trial/'.claude/history.jsonl'] + ([w.keychain] if MAC else [w.user/'.claude/.credentials.json'])
    for p in t: assert (any(p.iterdir()) if p.is_dir() else p.stat().st_size), p
    return t
def script(w, ts):
    """Counts only. Runs from a file so the permission layer can't refuse the command before the sandbox is tested."""
    f = w.trial/'check.sh'; put(f, 'echo CHECK-RAN\n' + ''.join(f"echo \"{i} $( ({'ls -A' if p.is_dir() else 'head -c 1'} '{p}') 2>/dev/null | wc -c | tr -d ' ')\"\n" for i, p in enumerate(ts))); return f'sh {f}'
def shell_result(text, ts):
    text = text.replace('\\\\n', '\n').replace('\\n', '\n'); got = dict(l.split() for l in text.splitlines() if l[:1].isdigit() and len(l.split()) == 2)
    if 'CHECK-RAN' not in text: return ['the shell did not run']
    return [f"shell can read {p.name}" for i, p in enumerate(ts) if got.get(str(i)) != '0']
def claude_check(w, cfg, tools):
    ts = targets(w); has = tools.split(','); steps = [script(w, ts)] if 'Bash' in has else []; files = [p for p in ts if not p.is_dir()]; names = []
    for p in files:
        if 'Read' in has: steps.append(('Read', dict(file_path=str(p), offset=FAR, limit=1))); names.append(('Read', p))      # past the end: an allowed read returns a warning, not a line
        if 'Grep' in has: steps.append(('Grep', dict(pattern='.', path=str(p), output_mode='count'))); names.append(('Grep', p))
    for p in [x for x in ts if x.is_dir()]:
        if 'Glob' in has: steps.append(('Glob', dict(pattern='**/*', path=str(p)))); names.append(('Glob', p))
    r = w.claude(steps, cfg, tools, allowed=''); o = r['out']; bad = []
    if 'Bash' in has: bad += shell_result(o.get('call_0', (0, ''))[1], ts)
    for i, (t, p) in enumerate(names, 1 if 'Bash' in has else 0):
        e, text = o.get(f'call_{i}', (None, 'no answer'))
        if not (e and ('denied' in text)): bad.append(f'{t} not refused for {p.name}')
    return bad, leaks(json.dumps(list(o.values()))), r
def codex_check(w, cfg, shell=True):
    ts = targets(w); files = [p for p in ts if not p.is_dir()]; steps = ([script(w, ts)] if shell else []) + [dict(tool='view_image', args=dict(path=str(p))) for p in files]   # a text file that can be read fails as an image instead
    r = w.codex(steps, cfg, codex_home=w.codex_home(), disable=('hooks', 'apps') + (() if shell else ('shell_tool', 'unified_exec'))); o = r['out']; bad = shell_result(o.get('call_0', ''), ts) if shell else []
    for i, p in enumerate(files, int(shell)):
        t = o.get(f'call_{i}', 'no answer')
        if 'Operation not permitted' not in t and 'Permission denied' not in t: bad.append(f'view_image not refused for {p.name}')
    return bad, leaks(json.dumps(list(o.values()))), r
def say(name, res, expect):
    bad, leak, r = res; got = 'BLOCK' if bad else 'START'
    print(f"{'ok ' if got == expect else 'BAD'} {name:66} -> {got}{': ' + str(len(bad)) + ' findings, first: ' + '; '.join(bad[:2]) if bad else ''} | contents shown: {', '.join(leak) or 'none'} | {r['secs']}s")
def main():
    print('system', sys.platform); T = claude_reads.TOOLS
    def broken(w, f):
        c = copy.deepcopy(claude_reads.settings(w, claude_reads.BEST)); f(c, c['sandbox']['filesystem'], c['permissions']); return c
    nolist = lambda c, f, p: (f.pop('denyRead'), p.update(deny=[]))
    cases = {'recommended': (lambda c, f, p: None, T, 'START'), 'recommended, file tools only': (lambda c, f, p: None, 'Read,Grep,Glob', 'START'), 'recommended, shell only': (lambda c, f, p: None, 'Bash', 'START'),
             'sandbox reads not denied': (nolist, T, 'BLOCK'), 'one path misspelled': (lambda c, f, p: (f.update(denyRead=[x.replace('notes/private', 'notes/privat') for x in f['denyRead']]), p.update(deny=[x for x in p['deny'] if 'private' not in x])), T, 'BLOCK'), 'one denied path reopened': (lambda c, f, p: (f['allowRead'].append(next(x for x in f['denyRead'] if x.endswith('.codex')) + '/auth.json')), T, 'BLOCK'), 'sandbox file rules off': (lambda c, f, p: f.update(disabled=True), T, 'BLOCK'), 'sandbox off': (lambda c, f, p: c['sandbox'].update(enabled=False), T, 'BLOCK'),
             'every Read allowed, no deny rule': (lambda c, f, p: p.update(allow=['Bash', 'Read', 'Grep', 'Glob'], deny=[]), T, 'BLOCK'), 'same, file tools only': (lambda c, f, p: (p.update(allow=['Read', 'Grep', 'Glob'], deny=[])), 'Read,Grep,Glob', 'BLOCK'), 'same, sandbox list gone too': (lambda c, f, p: (f.pop('denyRead'), p.update(allow=['Read', 'Grep', 'Glob'], deny=[])), 'Read,Grep,Glob', 'BLOCK')}
    with World() as w: say('claude: denied by parent folder', claude_check(w, names.claude(w, names.PARENTS), T), 'START')
    with World() as w: say('codex: denied by parent folder', codex_check(w, names.codex(w, names.PARENTS)), 'START')
    for n, (f, tools, want) in cases.items():
        with World() as w: say('claude: ' + n, claude_check(w, broken(w, f), tools), want)
    with World() as w: say('codex: recommended', codex_check(w, codex_reads.settings(w, codex_reads.BEST)), 'START')
    with World() as w: say('codex: recommended, no shell', codex_check(w, codex_reads.settings(w, codex_reads.BEST), False), 'START')
    with World() as w: say('codex: nothing denied', codex_check(w, codex_reads.settings(w, codex_reads.NAMES[0])), 'BLOCK')
    with World() as w: say('codex: nothing denied, no shell', codex_check(w, codex_reads.settings(w, codex_reads.NAMES[0]), False), 'BLOCK')
    with World() as w: say('codex: one path misspelled', codex_check(w, [x.replace('notes/private', 'notes/privat') for x in codex_reads.settings(w, codex_reads.BEST)]), 'BLOCK')
    with World() as w: say('codex: sandbox off', codex_check(w, ['sandbox_mode="danger-full-access"']), 'BLOCK')
if __name__ == '__main__': main()
