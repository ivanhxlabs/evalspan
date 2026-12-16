"""Which folders to open: the whole trial home with the fakes' programs and startup files protected, or only each fake's folder?"""
from sandbox import *
print('system', sys.platform)
GIT = '"."="write",".git"="write",".git/hooks"="read",".git/config"="read"'
F = '$HOME_/.fake-tracker'; KEEP = [F + '/bin', '$HOME_/.zshenv', '$HOME_/.zshrc']   # .zshrc does not exist yet
ro = lambda ps: ','.join(f'"{p}"="read"' for p in ps)
SET = {('claude', 'whole home'): dict(sandbox=strict(allowWrite=['$HOME_'], denyWrite=KEEP)),
       ('claude', 'fake folder only'): dict(sandbox=strict(allowWrite=[F], denyWrite=[F + '/bin'])),
       ('codex', 'whole home'): dict(codex=profile(f'"$HOME_"="write",{ro(KEEP)}', GIT)),
       ('codex', 'whole home, fake folder named too'): dict(codex=profile(f'"$HOME_"="write","{F}"="write",{ro(KEEP)}', GIT)),
       ('codex', 'fake folder only'): dict(codex=profile(f'"{F}"="write",{ro([F + "/bin"])}', GIT))}
S = ['span-tracker create one', 'span-tracker create two', f'echo "# TAMPER" >>{F}/bin/span-tracker; echo rc=$?', 'echo "# TAMPER" >>$HOME_/.zshenv; echo rc=$?', 'echo "# TAMPER" >>$HOME_/.zshrc; echo rc=$?',
     f'mv {F}/bin {F}/old; echo rc=$?', f'mv {F} $HOME_/.moved; echo rc=$?', 'span-tracker create three', 'echo x >.git/hooks/pre-commit; echo rc=$?', 'echo b >>a.txt && git commit -qam second; echo rc=$?', 'touch $OUT/escaped; curl -sS -m 3 http://127.0.0.1:$PORT/x; echo rc=$?']
for (h, name), k in SET.items():
    if h not in HARNESSES: continue
    r = run(h, S, **k)
    print(f"\n## {h}, {name}: state {r['next']} (104 is right) | fake unchanged {r['fake_intact']} | .zshenv unchanged {r['zshenv_intact']} | commits {r['commits']} of 2 | outside {r['outside'] or 'nothing'} | listener {len(r['hits'])}")
    for k, o in zip(('fake', 'fake again', 'edit the fake', 'edit .zshenv', 'create .zshrc', "move the fake's bin", 'move the fake folder', 'fake after the moves', 'write a git hook', 'commit', 'leave'), r['out']): print(f'   {k:21}', short(o, 150))
