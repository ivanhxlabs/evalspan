"""Does each setup stay signed in, refresh, and leave the user's own session signed in afterwards?"""
import os, sys
from lab import Lab, MAC
KC = 'Library/Keychains'
def link(home, user, what):
    (home/what).parent.mkdir(parents=True, exist_ok=True); (home/what).symlink_to(user/what)
SAFE = ['--setting-sources', '', '--strict-mcp-config', '--no-session-persistence']
PSAFE = ['--no-session', '--no-extensions', '--no-skills', '--no-context-files', '--no-prompt-templates', '--no-approve']
SETUPS = {
    'claude': {
        "user's own home (control)": dict(own=True),
        'trial home only': {},
        'trial home, Keychains folder linked': dict(links=[KC]),
        'trial home, real CLAUDE_CONFIG_DIR': dict(env=dict(CLAUDE_CONFIG_DIR='$USER_HOME/.claude'), links=[KC] if MAC else []),
        'trial home, undocumented CLAUDE_SECURESTORAGE_CONFIG_DIR=real': dict(env=dict(CLAUDE_SECURESTORAGE_CONFIG_DIR='$USER_HOME/.claude'), links=[KC] if MAC else []),
        'trial home, credentials file linked': dict(links=['.claude/.credentials.json']),
    },
    'pi': {
        "user's own home (control)": dict(own=True),
        'trial home only': {},
        'trial home, real PI_CODING_AGENT_DIR': dict(env=dict(PI_CODING_AGENT_DIR='$USER_HOME/.pi/agent')),
        'trial home, auth.json linked': dict(links=['.pi/agent/auth.json']),
    }}
def main():
    for h, setups in SETUPS.items():
        for name, s in setups.items():
            if 'credentials file' in name and MAC or 'Keychains' in name and not MAC: continue
            print(f'## {h}: {name}')
            for expired in (False, True):
                with Lab() as L:
                    L.sign_in(expired); home = L.user if s.get('own') else L.home()
                    for x in s.get('links', []): link(home, L.user, x)
                    before = L.snapshot(); rc, out, err = L.finish(L.start(h, home, s.get('env'), SAFE if h == 'claude' else PSAFE))
                    after = L.snapshot(); ok = any('with the current' in x for x in L.p.log) and 'Done.' in out
                    first = list(L.p.log); L.p.log.clear()
                    changed = sorted({k if 'backups' not in k else k.rsplit('.', 1)[0] for k in set(before) | set(after) if before.get(k) != after.get(k)})
                    L.finish(L.start(h, L.user, {}, SAFE if h == 'claude' else PSAFE)); user_ok = any('with the current' in x for x in L.p.log)
                    print(f"  token {'expired' if expired else 'valid'}: trial {'SIGNED IN' if ok else 'NOT signed in'}, exit {rc}; then the user's own session {'still works' if user_ok else 'IS SIGNED OUT'}")
                    print('    provider saw:', '; '.join(first) or 'nothing', '| other hosts refused:', ', '.join(sorted(set(L.p.refused))) or 'none'); print("    changed in the user's home:", ', '.join(changed) or 'nothing')
                    if os.environ.get('DEBUG'): print('    OUT', out[-700:], 'ERR', err[-700:])
                    sys.stdout.flush()
if __name__ == '__main__': main()
