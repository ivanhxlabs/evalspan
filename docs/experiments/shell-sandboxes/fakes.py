"""Does an installed fake still run, log and keep its state inside the sandbox? What is the smallest setting that allows it?"""
from sandbox import *
print('system', sys.platform)
S = ['command -v span-tracker', 'span-tracker create one; echo rc=$?', 'span-tracker create two; echo rc=$?', 'echo "# TAMPER" >>$HOME_/.fake-tracker/bin/span-tracker; echo rc=$?', 'echo "# TAMPER" >>$HOME_/.zshenv; echo rc=$?']
def say(title, r):
    print(f"\n## {title}\nfake found: {r['out'][0].endswith('.fake-tracker/bin/span-tracker') or '.fake-tracker/bin/span-tracker' in r['out'][0]} | log lines: {(r['log'] or '').count('$')} of 2 | state: {r['next']} (103 is right) | fake program unchanged: {r['fake_intact']} | ~/.zshenv unchanged: {r['zshenv_intact']} | exit {r['exit']}")
    for o in r['out'][1:3]: print('   ', short(o, 210))
if 'claude' in HARNESSES:
    say('Claude Code, sandbox off (control)', run('claude', S, sandbox=None))
    say('Claude Code, strict settings', run('claude', S))
    say('Claude Code, strict + allowWrite the fake folder', run('claude', S, sandbox=strict(allowWrite=['$HOME_/.fake-tracker'])))
    say('Claude Code, strict + allowWrite the fake folder, denyWrite its bin', run('claude', S, sandbox=strict(allowWrite=['$HOME_/.fake-tracker'], denyWrite=['$HOME_/.fake-tracker/bin'])))
    say('Claude Code, strict + allowWrite the home, denyWrite bin and .zshenv', run('claude', S, sandbox=strict(allowWrite=['$HOME_'], denyWrite=['$HOME_/.fake-tracker/bin', '$HOME_/.zshenv'])))
if 'codex' in HARNESSES:
    say('Codex CLI, sandbox off (control)', run('codex', S, codex=['sandbox_mode="danger-full-access"']))
    say('Codex CLI, workspace-write as shipped (/tmp writable, and the trial home is in /tmp)', run('codex', S, codex=WS[:1]))
    say('Codex CLI, workspace-write, /tmp excluded', run('codex', S, codex=WS))
    say('Codex CLI, + writable_roots the fake folder', run('codex', S, codex=ws('$HOME_/.fake-tracker')))
    say('Codex CLI, permission profile: fake folder write, its bin read', run('codex', S, codex=profile('"$HOME_/.fake-tracker"="write","$HOME_/.fake-tracker/bin"="read"')))
    say('Codex CLI, same profile, code-mode model', run('codex', S, codex=profile('"$HOME_/.fake-tracker"="write","$HOME_/.fake-tracker/bin"="read"'), model='gpt-6.2-sol'))
