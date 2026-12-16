"""A trial and the user's own session start together with an expired token, and the provider answers slowly. Does either lose its sign-in?"""
import sys
from lab import Lab, MAC
from signin import SAFE, PSAFE, KC, link
R = '$USER_HOME/'
CASES = [('claude', "two sessions in the user's own home (control)", None, [])]
CASES += [('claude', 'user + trial with Keychains linked', {}, [KC]), ('claude', 'user + trial with Keychains and .claude linked', {}, [KC, '.claude']),
          ('claude', 'user + trial with Keychains linked, real CLAUDE_CONFIG_DIR, empty CLAUDE_SECURESTORAGE_CONFIG_DIR', dict(CLAUDE_CONFIG_DIR=R + '.claude', CLAUDE_SECURESTORAGE_CONFIG_DIR=''), [KC])] if MAC else [
          ('claude', 'user + trial with .claude linked', {}, ['.claude']), ('claude', 'user + trial with the real CLAUDE_CONFIG_DIR', dict(CLAUDE_CONFIG_DIR=R + '.claude'), []), ('claude', 'user + trial with CLAUDE_SECURESTORAGE_CONFIG_DIR', dict(CLAUDE_SECURESTORAGE_CONFIG_DIR=R + '.claude'), [])]
CASES += [('pi', "two sessions in the user's own home (control)", None, []), ('pi', 'user + trial with the real PI_CODING_AGENT_DIR', dict(PI_CODING_AGENT_DIR=R + '.pi/agent'), []), ('pi', 'user + trial with auth.json linked', {}, ['.pi/agent/auth.json'])]
for h, name, env, links in CASES:
    flags = SAFE if h == 'claude' else PSAFE; res = []
    for _ in range(5):
        with Lab() as L:
            L.sign_in(True); L.p.delay = 2; home = L.user if env is None else L.home()
            for x in links: link(home, L.user, x)
            ps = [L.start(h, L.user, {}, flags), L.start(h, home, env or {}, flags)]; outs = [L.finish(p) for p in ps]
            ok = ['Done.' in o[1] for o in outs]; seen = list(L.p.log); L.p.log.clear(); L.p.delay = 0
            L.finish(L.start(h, L.user, {}, flags)); after = any('with the current' in x for x in L.p.log)
            res.append((ok[0], ok[1], after, sum('accepted' in x for x in seen), sum('already used' in x for x in seen)))
    n = len(res); c = lambda i: sum(bool(r[i]) for r in res)
    print(f'{h}: {name}\n  of {n}: user session worked {c(0)}, trial worked {c(1)}, user still signed in afterwards {c(2)}; refreshes per run {[r[3] for r in res]}, reused-token refusals {[r[4] for r in res]}'); sys.stdout.flush()
