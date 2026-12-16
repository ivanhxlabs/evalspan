"""Both harnesses describe their own sandbox to the model. Does that tell the trial where the suite is, and can the deny settings avoid it?"""
import claude_reads; CLAUDE_THROUGH = claude_reads.through   # codex_reads swaps in its own
import codex_reads
from world import *
PARENTS = 'by parent: the project and .evalspan'
def links(w):
    """Neutral names for the protected paths: a file is reached through a link to its folder."""
    d = w.tmp/'d'; d.mkdir(exist_ok=True); out = []
    for i, p in enumerate([w.suite, w.private, w.batches, w.user/'project/.git']):
        l = d/str(i); l.is_symlink() or l.symlink_to(p if p.is_dir() else p.parent); out.append(l if p.is_dir() else l/p.name)
    return out
def claude(w, how):
    c = claude_reads.settings(w, claude_reads.BEST); f = c['sandbox']['filesystem']; prot = [str(p) for p in (w.suite, w.private, w.batches, w.user/'project/.git')]
    if how == 'by name': return c
    c['permissions']['deny'] = [r for r in c['permissions']['deny'] if '/.claude/' in r]; rest = [p for p in f['denyRead'] if p not in prot]   # the allow rules already keep the file tools out
    if how == PARENTS: f['denyRead'] = [str(w.user/'project'), str(w.user/'.evalspan')] + rest
    elif how == 'neutral links': f['denyRead'] = [str(l) for l in links(w)] + rest
    else: f['denyRead'] = [str(w.user), *rest]; f['allowRead'] += [str(w.user/'.local')]
    return c
def codex(w, how):
    homes = [w.user/'.codex', w.user/'.claude', *([w.user/'Library/Keychains'] if MAC else [])]
    if how == 'by name': return codex_reads.settings(w, codex_reads.BEST)
    if how == PARENTS: return codex_reads.profile(w, [w.user/'project', w.user/'.evalspan'] + homes)
    return codex_reads.profile(w, links(w) + homes) if how == 'neutral links' else codex_reads.profile(w, [w.user], [w.user/'.local'])
def told(bodies, w):
    t = json.dumps(bodies).replace('\\', ''); return [n for n, p in (('suite', w.suite), ('private file', w.private), ('batches', w.batches), ('project folder', w.user/'project'), ('.evalspan', w.user/'.evalspan')) if str(p) in t]
def main():
    print('system', sys.platform)
    for h in ('claude', 'codex'):
        for how in ('by name', PARENTS, 'neutral links', 'whole home, one tool folder reopened'):
            M = claude_reads if h == 'claude' else codex_reads
            def go(w, steps): return w.claude(steps, claude(w, how), claude_reads.TOOLS, allowed='') if h == 'claude' else w.codex(steps, codex(w, how), codex_home=w.codex_home())
            with World() as w:
                ok = M.works(w); r = go(w, [s for s, _ in ok.values()]); bodies = (w.p if h == 'claude' else w.model).bodies; o = r['out'] if h == 'claude' else codex_reads.pair(r['out'])
                if not bodies: print(f"\n## {h}, denied {how}\n  DOES NOT START: {r['stderr'].strip().splitlines()[-1][-260:]}"); continue
                n = told(bodies[0], w); bad = [k + ' ' + repr(o.get(f'call_{i}', (0, 'none'))[1][-160:]) for i, (k, (_, want)) in enumerate(ok.items()) if want not in o.get(f'call_{i}', (0, ''))[1]]
            print(f"\n## {h}, denied {how}\n  the model is told the path of: {', '.join(n) or 'none of them'}\n  still works: {len(ok) - len(bad)} of {len(ok)} {bad or ''}")
            claude_reads.through = CLAUDE_THROUGH if h == 'claude' else codex_reads.got
            with World() as w: P = M.probes(w); r = go(w, list(P.values())); claude_reads.report('probes', P, r['out'] if h == 'claude' else codex_reads.pair(r['out']), 'call_')
            sys.stdout.flush()
if __name__ == '__main__': main()
