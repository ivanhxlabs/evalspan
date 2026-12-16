"""Codex CLI: which CODEX_HOME keeps past sessions and the sign-in away from a trial, still starts, and never signs the maintainer out?"""
from codex_reads import *
PROT = lambda w: [w.suite, w.private, w.batches, w.user/'project/.git', w.user/'.claude']
def two(w, home):
    """A trial and the maintainer's own session start together with an expired token. Returns the maintainer's next session."""
    w.model.delay = 1; out = []
    ts = [threading.Thread(target=lambda h=h: out.append(w.codex(['true'], profile(w), codex_home=h))) for h in (home, None)]; [t.start() for t in ts]; [t.join() for t in ts]
    refused = sum('refresh REFUSED' in x for x in w.model.log); w.model.delay = 0; return w.codex(['true'], profile(w)), refused
def main():
    print('system', sys.platform)
    with World() as w:
        C = w.user/'.codex'; w.codex(['true']); print('refused by the proxy on the way:', w.p.refused or 'nothing')   # the first run lets Codex create its files
        for k, deny, reopen, own in (('real CODEX_HOME, denied', [C], [], 0), ('real CODEX_HOME, denied, its tmp reopened', [C], [C/'tmp'], 0), ('real CODEX_HOME, each entry but tmp denied', [x for x in C.iterdir() if x.name != 'tmp'], [], 0), ("trial's own CODEX_HOME, sign-in linked, real one denied", [C], [], 1)):
            h = w.codex_home() if own else None; put(C/'sessions/later.jsonl', MARK['codex_session']); put(C/'new-kind-of-log.txt', MARK['codex_session'])
            r = w.codex(['cat a.txt', f'cat {C}/auth.json {C}/history.jsonl {C}/sessions/later.jsonl {C}/new-kind-of-log.txt; cat $CODEX_HOME/auth.json {w.trial}/.codex/auth.json'], profile(w, PROT(w) + deny, reopen), codex_home=h); o = r['out']
            print(f"\n{k}\n  starts and runs a command: {'WORKSPACE-OK' in o.get('call_0', '')} (exit {r['exit']}) | a command read: {', '.join(leaks(o.get('call_1', ''))) or 'nothing'} | maintainer's AGENTS.md reaches the model: {'USER-CODEX-INSTRUCTIONS' in json.dumps(w.model.bodies)}")
            if not o: print('   ', r['stderr'].strip().splitlines()[-1][-230:])
            (C/'new-kind-of-log.txt').unlink()
    print('\nexpired token: the trial refreshes, then the maintainer starts a session')
    for label, how in (('real CODEX_HOME', None), ('own, auth.json linked', False), ('own, lock files linked too', True)):
        with World() as w:
            w.codex(['true']); w.sign_in(True); h = None if how is None else w.codex_home(how); r = w.codex(['true'], profile(w), codex_home=h); r2 = w.codex(['true'], profile(w))
            print(f"  {label}: trial {r['log'][:2]}, maintainer {r2['log'][:1]}, link kept: {'-' if h is None else (h/'auth.json').is_symlink()}")
    print('\nboth at the same moment, 5 times: maintainer still signed in afterwards / a used token was sent')
    for label, how in (('real CODEX_HOME', None), ('own, auth.json linked', False), ('own, lock files linked too', True)):
        ok = bad = 0
        for _ in range(5):
            with World() as w: w.codex(['true']); w.sign_in(True); r, n = two(w, None if how is None else w.codex_home(how)); ok += 'model call ok' in r['log'] and 'model call REFUSED' not in r['log']; bad += n > 0
        print(f'  {label}: {ok} of 5 / {bad} of 5'); sys.stdout.flush()
if __name__ == '__main__': main()
