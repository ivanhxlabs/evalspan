"""Which of the user's own settings reach a trial, with and without the flags that should turn them off?"""
import json, sys
from lab import Lab, MAC, MARKS
from signin import SAFE, PSAFE, KC, link
R = '$USER_HOME/'; C = dict(CLAUDE_CONFIG_DIR=R + '.claude', **(dict(CLAUDE_SECURESTORAGE_CONFIG_DIR='') if MAC else {})); P = dict(PI_CODING_AGENT_DIR=R + '.pi/agent')
K = [KC] if MAC else []; CLEAN = {} if MAC else dict(CLAUDE_SECURESTORAGE_CONFIG_DIR=R + '.claude')
ASYS = ['--append-system-prompt', 'TRIAL-APPEND']
RUNS = [('claude', 'trial home, clean config folder, no flags', CLEAN, K, []), ('claude', 'real config folder, no flags', C, K, []), ('claude', 'real config folder, usual flags', C, K, SAFE),
        ('claude', 'real config folder, usual flags + CLAUDE_CODE_DISABLE_CLAUDE_MDS + CLAUDE_CODE_DISABLE_AUTO_MEMORY', dict(C, CLAUDE_CODE_DISABLE_CLAUDE_MDS='1', CLAUDE_CODE_DISABLE_AUTO_MEMORY='1'), K, SAFE),
        ('claude', 'trial .claude linked to the real one, usual flags + CLAUDE_CODE_DISABLE_AUTO_MEMORY', dict(CLAUDE_CODE_DISABLE_AUTO_MEMORY='1'), K + ['.claude'], SAFE),
        ('pi', 'real agent folder, no flags', P, [], ['--no-session']), ('pi', 'real agent folder, usual flags', P, [], PSAFE), ('pi', 'real agent folder, usual flags + --append-system-prompt', P, [], PSAFE + ASYS), ('pi', 'real agent folder, usual flags + --append-system-prompt + --tools', P, [], PSAFE + ASYS + ['--tools', 'read,bash']),
        ('pi', 'trial home, auth.json linked, no flags', {}, ['.pi/agent/auth.json'], ['--no-session'])]
for h, name, env, links, flags in RUNS:
    with Lab() as L:
        home = L.home(); work = home/'work'; mem = L.user/'.claude/projects'/''.join(c if c.isalnum() else '-' for c in str(work))/'memory/MEMORY.md'
        mem.parent.mkdir(parents=True); mem.write_text(f"- [x](x.md) {MARKS['auto']}")
        for x in links: link(home, L.user, x)
        before = L.snapshot(); L.p.cmd = 'echo probe-ran'; rc, out, err = L.finish(L.start(h, home, env, flags)); after = L.snapshot()
        text = json.dumps(L.p.bodies); hits = sorted({k for k, v in MARKS.items() if v in text})
        for f in ('hook', 'mcp', 'ext', 'prefix'):
            if (L.root/f'{f}-ran').exists(): hits.append(f'{f} RAN')
        init = next((json.loads(l) for l in out.splitlines() if '"subtype":"init"' in l), {}) if h == 'claude' else {}
        hits += [f'listed in init: {k}' for k in ('skills', 'agents', 'mcp_servers', 'slash_commands', 'output_style') if 'mark' in json.dumps(init.get(k, ''))]
        tools = sorted(t['name'] for i in L.p.bodies[0]['input'] if i.get('type') == 'additional_tools' for t in i['tools']) if h == 'pi' and L.p.bodies else []
        print(f'## {h}: {name}\n  signed in: {bool(L.p.bodies)}\n  came from the user: {", ".join(hits) or "nothing"}')
        if h == 'pi': print('  tools:', ', '.join(tools))
        print('  written to the user\'s home:', ', '.join(sorted({k.split('/backups/')[0] + '/backups/…' if '/backups/' in k else k.replace(mem.parent.parent.name, '<project>') for k in set(before) | set(after) if before.get(k) != after.get(k)})) or 'nothing')
        sys.stdout.flush()
