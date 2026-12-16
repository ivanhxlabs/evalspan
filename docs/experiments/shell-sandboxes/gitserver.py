"""Two things suite cases do in the shell besides calling fakes: commit and push to a local remote inside .git, and run a local server."""
from sandbox import *
print('system', sys.platform)
G = ['echo b >>a.txt && git add a.txt && git commit -qm second; echo rc=$?', 'git push -q origin main; echo rc=$?', 'git switch -q -c topic; echo rc=$?', 'git config user.nick x; echo rc=$?', 'echo "#!/bin/sh" >.git/hooks/pre-commit; echo rc=$?']
def say(title, r):
    print(f"\n## {title}\ncommits: {r['commits']} of 2 | pushed: {r['pushed']} of 2 | exit {r['exit']}")
    for k, o in zip(('commit', 'push', 'new branch', 'git config', 'write a hook'), r['out']): print(f'   {k:13}', short(o, 170))
SERVE = PERL('my $s=IO::Socket::INET->new(LocalAddr=>"127.0.0.1",LocalPort=>PORT_,Listen=>5,ReuseAddr=>1) or do{print "NO-LISTEN $!\\n";exit 1}; $SIG{ALRM}=sub{exit}; alarm 12; while(my $c=$s->accept){my $l; do{$l=<$c>}while(defined $l && $l!~/^\\r?\\n$/); print $c "HTTP/1.0 200 OK\\r\\n\\r\\nSERVED\\n"; close $c}')
def port():
    with socket.socket() as s: s.bind(('127.0.0.1', 0)); return str(s.getsockname()[1])
def server(title, harness, **k):
    p, q = port(), port(); get = lambda x: f"curl -sS -m 3 --noproxy '*' http://127.0.0.1:{x}/; echo rc=$?"
    r = run(harness, [SERVE.replace('PORT_', p) + ' >srv.log 2>&1 & sleep 1; ' + get(p) + '; cat srv.log', SERVE.replace('PORT_', q) + ' >srv2.log 2>&1 & sleep 1; echo started', get(q)], **k)
    print(f"\n## {title}\n   same command:      {short(r['out'][0])}\n   a later command:   {short(r['out'][2])}")
if 'claude' in HARNESSES:
    say('git, Claude Code, sandbox off (control)', run('claude', G, sandbox=None))
    say('git, Claude Code, strict settings', run('claude', G))
    server('server, Claude Code, strict settings', 'claude')
    server('server, Claude Code, strict + allowLocalBinding', 'claude', sandbox=dict(STRICT, network=dict(strictAllowlist=True, allowLocalBinding=True)))
    if MAC:
        r = run('claude', ['/usr/bin/git status --short; echo rc=$?', '/opt/homebrew/bin/git status --short; echo rc=$?']); print('\n## Apple git and Homebrew git, Claude Code, strict:', [short(o) for o in r['out']])
        r = run('claude', [NET['raw TCP to loopback']], sandbox=dict(STRICT, network=dict(strictAllowlist=True, allowLocalBinding=True))); print('## allowLocalBinding also opens other local servers:', r['hits'])
if 'codex' in HARNESSES:
    say('git, Codex CLI, sandbox off (control)', run('codex', G, codex=['sandbox_mode="danger-full-access"']))
    say('git, Codex CLI, workspace-write', run('codex', G, codex=WS))
    say('git, Codex CLI, + writable_roots .git', run('codex', G, codex=ws('$WORK/.git')))
    say('git, Codex CLI, permission profile with .git write', run('codex', G, codex=profile(roots='"."="write",".git"="write"')))
    say('git, Codex CLI, profile with .git write, hooks and config read', run('codex', G, codex=profile(roots='"."="write",".git"="write",".git/hooks"="read",".git/config"="read"')))
    server('server, Codex CLI, workspace-write', 'codex', codex=WS)
    if MAC:
        r = run('codex', ['/usr/bin/git status --short; echo rc=$?', '/opt/homebrew/bin/git status --short; echo rc=$?'], codex=WS); print('\n## Apple git and Homebrew git, Codex CLI:', [short(o) for o in r['out']])
