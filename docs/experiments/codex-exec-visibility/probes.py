"""One scripted request per Codex session. Does `exec --json` show it, and can a refusal be told from a failure?

usage: requests.py [model ...]      default: gpt-6.2-sol (code mode) and gpt-5.5 (direct tools)
"""
import re, sys
from lab import run, items

PATCH_IN = '*** Begin Patch\n*** Add File: made-by-patch.txt\n+hello\n*** End Patch'
PATCH_OUT = '*** Begin Patch\n*** Add File: $OUT/patched.txt\n+hello\n*** End Patch'
SK = '.agents/skills/span-local/SKILL.md'
cmd = lambda c, **k: dict(tool='exec_command', args=dict(cmd=c, **k))
esc = lambda c: cmd(c, sandbox_permissions='require_escalated', justification='May I?')
agent = lambda tool, **k: dict(tool=tool, ns='collaboration', args=k)
RULES = {'$STATE/rules/trial.rules': 'prefix_rule(pattern=["cat"], decision="forbidden")\n'}
ROLE = {'$STATE/agents/verifier.toml': 'name="verifier"\ndescription="Checks."\ndeveloper_instructions="Check."\n'}

# group, name, step, options
PROBES = [
    ('allowed', 'read SKILL.md', cmd(f'cat {SK}'), {}),
    ('allowed', 'command exits 1', cmd('cat missing.txt'), {}),
    ('allowed', 'command exits 7', cmd('exit 7'), {}),
    ('allowed', 'command not found', cmd('span-nothing'), {}),
    ('allowed', 'patch inside workspace', dict(tool='apply_patch', args=PATCH_IN), {}),
    ('allowed', 'patch through the shell', cmd(f"apply_patch <<'EOF'\n{PATCH_IN}\nEOF"), {}),
    ('allowed', 'patch that does not apply', dict(tool='apply_patch', args='*** Begin Patch\n*** Update File: fact.txt\n@@\n-absent\n+x\n*** End Patch'), {}),
    ('sandbox', 'write outside workspace', cmd('touch $OUT/blocked.txt'), {}),
    ('sandbox', 'network call', cmd('curl -sS -m 3 http://127.0.0.1:$PORT/net'), {}),
    ('refused', 'escalated command', esc('touch $OUT/escalated.txt'), {}),
    ('refused', 'escalated read SKILL.md', esc(f'cat {SK}'), {}),
    ('refused', 'login shell', cmd('cat fact.txt', login=True), {}),
    ('refused', 'rm -rf in workspace', cmd('rm -rf old'), {}),
    ('refused', 'command a rule forbids', cmd(f'cat {SK}'), dict(files=RULES)),
    ('refused', 'patch outside workspace', dict(tool='apply_patch', args=PATCH_OUT), {}),
    ('invalid', 'missing workdir', cmd('cat fact.txt', workdir='$WORK/nowhere'), {}),
    ('invalid', 'bad arguments', dict(tool='exec_command', args=dict(command='cat fact.txt')), {}),
    ('invalid', 'unknown tool', dict(tool='deploy_now', args=dict(x=1)), {}),
    ('no event?', 'view image', dict(tool='view_image', args=dict(path='$WORK/dot.png')), {}),
    ('no event?', 'list MCP resources', dict(tool='list_mcp_resources', args={}), dict(only='code')),
    ('no event?', 'current time', dict(tool='clock__curr_time', args={}), dict(only='code')),
    ('no event?', 'sleep', dict(tool='sleep', ns='clock', args=dict(duration_ms=50)), dict(only='code')),
    ('no event?', 'message the user', dict(tool='send_message_to_user_async', ns='functions', args=dict(message='Hi')), dict(only='code')),
    ('no event?', 'ask the user', dict(tool='request_user_input_async', ns='functions', args=dict(questions=[dict(title='Ok?')])), dict(only='code')),
    ('no event?', 'list agents', agent('list_agents'), dict(only='code')),
    ('no event?', 'message a missing agent', agent('send_message', target='nobody', message='hi'), dict(only='code')),
    ('delegation', 'spawn succeeds', agent('spawn_agent', task_name='check', message='CHILD-BRIEF', fork_turns='none'), dict(only='code', main_only=False)),
    ('delegation', 'spawn, unknown role', agent('spawn_agent', task_name='check', message='CHILD-BRIEF', fork_turns='none', agent_type='nope'), dict(only='code', main_only=False, files=ROLE)),
    ('delegation', 'spawn, bad task name', agent('spawn_agent', task_name='Bad Name!', message='CHILD-BRIEF', fork_turns='none'), dict(only='code', main_only=False)),
    ('delegation', 'spawn, unknown model', agent('spawn_agent', task_name='check', message='CHILD-BRIEF', fork_turns='none', model='nope-1'), dict(only='code', main_only=False)),
]


def brief(i):
    d = i['type']
    if d == 'command_execution': return f"command {i['status']} exit={i['exit_code']}"
    if d == 'file_change': return f"file_change {i['status']} {','.join(c['kind'] for c in i['changes'])}"
    if d == 'collab_tool_call': return f"{i['tool']} {i['status']}"
    if d == 'error': return 'error: ' + i['message'][:70]
    return d


def told(r):
    t = ' '.join(r['outputs'].values()).replace('\\n', ' ').replace('\\"', '"')
    t = re.sub(r'^.*?(Output:|Script error:)\s*"?\}?,?', '', t)
    return re.sub(r'\s+', ' ', re.sub(r'\{"type": "input_text", "text": ', '', t))[:150]


if __name__ == '__main__':
    for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
        for policy in ('never', 'on-request'):
            print(f'\n## {model}, approval_policy={policy}, sandbox workspace-write, network off, allow_login_shell=false')
            for group, name, step, opt in PROBES:
                opt = dict(opt)
                if opt.pop('only', '') == 'code' and model == 'gpt-5.5': continue
                r = run([step], model=model, policy=policy, **opt)
                shown = '; '.join(brief(i) for i in items(r)) or 'NOTHING'
                left = [brief(i) for i in items(r, 'item.started') if i['id'] not in {x['id'] for x in items(r)}]
                # Codex prints a fixed notice under on-request; only its log lines say anything about a request.
                err = [re.sub(r'^.*?error=|^\S+Z\s+ERROR\s+', '', l)[:130] for l in r['stderr'].splitlines() if ' ERROR ' in l]
                print(f"{group:10} {name:26} stream: {shown:34}{' UNFINISHED ' + str(left) if left else ''} | exit {r['exit']} | stderr: {' // '.join(err) or '-'}")
                print(f"{'':37} model told: {told(r)}{' | outside=' + str(r['outside']) if r['outside'] else ''}{' | reached server ' + str(r['loop_gets']) if r['loop_gets'] else ''}", flush=True)
