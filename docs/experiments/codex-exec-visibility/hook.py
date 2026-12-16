"""Does a SessionStart hook supplied for one run report the model, and what else does trusting it switch on?"""
import hashlib, json, sys
from lab import run

KEY = '/<session-flags>/config.toml:session_start:0:0'


def supply(command, timeout=600): return 'hooks.SessionStart=[{hooks=[{type="command",command=%s,timeout=%d}]}]' % (json.dumps(command), timeout)
def digest(command, timeout=600):
    """Same normalisation as Codex 0.177.4: sha256 of the hook definition as sorted compact JSON."""
    body = dict(event_name='session_start', hooks=[dict(type='command', command=command, timeout=timeout, **{'async': False})])
    return 'sha256:' + hashlib.sha256(json.dumps(body, sort_keys=True, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()
def trust(command, timeout=600): return 'hooks.state={%s={trusted_hash="%s"}}' % (json.dumps(KEY), digest(command, timeout))  # `-c` splits keys on dots, so the key goes in the value


OURS = 'cat > ours.out'
def toml_hook(name): return f'[[hooks.SessionStart]]\n[[hooks.SessionStart.hooks]]\ntype="command"\ncommand="cat > $HOOKS/{name}.out"\n'
def json_hook(name): return json.dumps(dict(hooks=dict(SessionStart=[dict(hooks=[dict(type='command', command=f'cat > $HOOKS/{name}.out')])])))
OTHERS = dict(user_config='', files={'$STATE/hooks.json': json_hook('user'), '$WORK/.codex/hooks.json': json_hook('project')})


def show(label, r):
    h = {k: json.loads(v) if v.strip().startswith('{') else v for k, v in r['hooks'].items()}
    ours = h.get('ours.out')
    said = [e['item']['message'][:160] if e['type'] == 'item.completed' else e.get('message', '')[:160] for e in r['events'] if e['type'] == 'error' or (e['type'].startswith('item') and e['item']['type'] == 'error')]
    err = [l for l in r['stderr'].splitlines() if l.strip() and 'Reading additional' not in l]
    print(f"{label:50} hook says model={ours.get('model') if isinstance(ours, dict) else ours!r} | model service got {r['models']} {r['efforts']} | hooks that ran: {sorted(h) or 'none'} | exit {r['exit']} | stdout notes: {said or '-'} | stderr: {[l[-160:] for l in err] or '-'}", flush=True)
    ids = [e['thread_id'] for e in r['events'] if e['type'] == 'thread.started']
    if isinstance(ours, dict) and ids != [ours['session_id']]: print('   SESSION ID DIFFERS FROM thread_id')
    return ours


def go(label, command='cat > $HOOKS/ours.out', model='gpt-6.2-sol', effort='high', hashed=True, args=(), timeout=600, trusted_user_hook=False, ignore=False, **k):
    # The path is substituted inside the lab, so the hash has to be computed on a fixed path instead.
    import lab, tempfile, os
    with tempfile.TemporaryDirectory(dir='/private/tmp' if lab.MAC else '/tmp', prefix='hookout-') as d:
        command = command.replace('$HOOKS', d)
        cfg = [supply(command, timeout)] + ([trust(command if hashed is True else hashed, timeout)] if hashed else [])
        if trusted_user_hook:
            mine = f'cat > {d}/user.out'
            k['files'] = {**k['files'], '$STATE/hooks.json': json.dumps(dict(hooks=dict(SessionStart=[dict(hooks=[dict(type='command', command=mine)])])))}
            k['tail_config'] = f'[hooks.state."$STATE/hooks.json:session_start:0:0"]\ntrusted_hash="{digest(mine)}"\n'
        if ignore:
            args = [*args, '--ignore-user-config']
            cfg += ['model_provider="loop"', 'model_providers.loop={name="loop",base_url="http://127.0.0.1:$PORT/v1",wire_api="responses",env_key="LOOP_KEY",request_max_retries=0,stream_max_retries=0}']
        r = run([], model=model, effort=effort, config=cfg, args=args, **k)
        for f in os.listdir(d): r['hooks'][f] = open(os.path.join(d, f)).read()
        return show(label, r)


if __name__ == '__main__':
    print('# model'); full = go('trusted by hash, gpt-6.2-sol high'); go('trusted by hash, gpt-5.5 low', model='gpt-5.5', effort='low'); go('trusted by hash, model Codex does not know', model='made-up-model')
    print('  full input:', json.dumps(full))
    print('# trust'); go('not trusted', hashed=False); go('trust bypass flag', hashed=False, args=['--dangerously-bypass-hook-trust']); go('trusted hash is for another command', hashed='cat > elsewhere')
    print('# hooks the user and project already have (never trusted)'); go('ours trusted by hash', **OTHERS); go('trust bypass flag', hashed=False, args=['--dangerously-bypass-hook-trust'], **OTHERS)
    # The user trusted their own hook earlier: its hash sits in their config.toml.
    with_trusted = dict(files=dict(OTHERS['files']), trusted_user_hook=True)
    go('ours by hash, user hook already trusted', **with_trusted); go('same, plus --ignore-user-config', ignore=True, **with_trusted)
    print('# failures'); go('hook exits 1', command='exit 1'); go('hook exits 2', command='echo no >&2; exit 2'); go('hook command missing', command='/nonexistent/hook'); go('hook times out', command='sleep 5', timeout=1); go('--disable hooks', args=['--disable', 'hooks'])
