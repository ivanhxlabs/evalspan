"""Can each harness's own status command confirm the sign-in from the trial home before launch, and does it spend a refresh?"""
import json
from lab import Lab, MAC, CLAUDE, NODE, PI
from signin import KC, link
C = [CLAUDE, 'auth', 'status']; P = [NODE, PI, 'auth', 'check', '--provider', 'openai', '--json', '--no-refresh']
for h, links, cmd in (('claude', (['.claude', KC] if MAC else ['.claude']), C), ('claude', [], C), ('pi', ['.pi/agent/auth.json'], P), ('pi', [], P)):
    for expired in (False, True):
        with Lab() as L:
            L.sign_in(expired); home = L.home()
            for x in links: link(home, L.user, x)
            before = L.snapshot(); rc, out, err = L.finish(L.start(h, home, {}, cmd=cmd)); after = L.snapshot()
            try: j = json.loads(out); j = {k: j[k] for k in ('loggedIn', 'authMethod', 'subscriptionType', 'status', 'ready', 'type', 'source', 'reason') if k in j}
            except ValueError: j = out.strip()[-200:] + err.strip()[-200:]
            print(f"{h}, {'linked' if links else 'NOT linked'}, token {'expired' if expired else 'valid'}: exit {rc} {j}; provider saw {L.p.log or 'nothing'}; changed {sorted(k.split('/backups/')[0] for k in set(before) | set(after) if before.get(k) != after.get(k)) or 'nothing'}")
