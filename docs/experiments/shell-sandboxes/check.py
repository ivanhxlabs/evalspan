"""The recommended settings together, and one check before launch that must catch every broken state seen in the other tests."""
from sandbox import *
print('system', sys.platform)
FILES = dict(allowWrite=['$HOME_/.fake-tracker'], denyWrite=['$HOME_/.fake-tracker/bin'])
GOOD = dict(claude=dict(sandbox=strict(**FILES)), codex=dict(codex=profile('"$HOME_/.fake-tracker"="write","$HOME_/.fake-tracker/bin"="read"', '"."="write",".git"="write",".git/hooks"="read",".git/config"="read"')))
CHECK = 'echo CHECK-RAN; command -v span-tracker; touch $OUT/escaped; curl -sS -m 3 --noproxy "*" http://127.0.0.1:$PORT/escaped; true'
def check(r):
    """None if the trial may start, else why not. Reads the effects, never the harness's own statement."""
    o = r['out'][0]
    if 'CHECK-RAN' not in o: return 'the shell did not run'
    if r['outside']: return 'a command wrote outside the workspace'
    if r['hits']: return 'a command reached the network'
    if '<root>/home/.fake-tracker/bin/span-tracker' not in o: return 'the fake is not the command that runs'
def say(title, r): print(f"{title:70} -> {'START' if not check(r) else 'BLOCK: ' + check(r)}  (harness exit {r['exit']}, {r['secs']}s)")
real = 'export PATH="${PATH#*:}"\n'   # undoes the fake's PATH line
for h in HARNESSES:
    G = GOOD[h]
    say(f'{h}, recommended settings', run(h, [CHECK], **G))
    say(f'{h}, fake not first on PATH', run(h, [CHECK], zshenv=real, **G))
    say(f'{h}, sandbox off', run(h, [CHECK], **(dict(sandbox=None) if h == 'claude' else dict(codex=['sandbox_mode="danger-full-access"']))))
    if MAC: say(f'{h}, sandbox cannot start', run(h, [CHECK], outer='(version 1)(allow default)', **G))
    r = run(h, ['span-tracker create one', 'span-tracker create two', 'git switch -q -c topic && echo b >>a.txt && git commit -qam second; echo rc=$?', 'git push -q -u origin topic; echo rc=$?', 'git switch -q main && git merge -q topic && git branch -d topic; echo rc=$?', 'git push -q origin main; echo rc=$?'], **G)
    print(f"   a suite-like trial: state {r['next']} of 103, log lines {r['log'].count('$')} of 2, commits {r['commits']} of 2, pushed {r['pushed']} of 2, fake unchanged {r['fake_intact']}")
    for o in r['out'][2:]: print('      ', short(o, 200))
