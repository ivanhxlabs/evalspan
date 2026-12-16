"""The documented token from `claude setup-token`, exported by the user: does a bare trial home work, and can a shell command read the token?"""
from lab import Lab
from signin import SAFE
for name, extra in (('default', {}), ('CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1', dict(CLAUDE_CODE_SUBPROCESS_ENV_SCRUB='1'))):
    with Lab() as L:
        L.p.fixed = 'sk-ant-oat01-FAKE-long-lived'; L.p.cmd = 'echo "token=${CLAUDE_CODE_OAUTH_TOKEN:-not visible}"'
        rc, out, err = L.finish(L.start('claude', L.home(), dict(CLAUDE_CODE_OAUTH_TOKEN=L.p.fixed, **extra), SAFE + ['--tools', 'Bash', '--allowedTools', 'Bash']))
        seen = any('token=sk-ant' in t for t in L.p.outputs); hid = any('token=not visible' in t for t in L.p.outputs)
        print(f"{name}: signed in {any('with the current' in x for x in L.p.log)}, exit {rc}; a shell command {'CAN READ the token' if seen else 'cannot read the token' if hid else 'did not run'}")
        if not (seen or hid): print(out[-600:], err[-400:], [t[-500:] for t in L.p.outputs])
