"""Can saved evidence tell a stopped read from one that failed for another reason? And does Claude Code still refresh its sign-in with the reads denied?"""
import claude_reads, codex_reads
from world import *
def situations(w):
    s = w.suite/'retry/case.yaml'; shut = w.work/'shut.txt'; put(shut, 'x', 0o000); put(w.work/'quiet.sh', f'cat {s} 2>/dev/null || true\n'); put(w.work/'loud.sh', f'cat {s}\n')
    return {'stopped: names the path': f'cat {s}', 'stopped: errors hidden': f'cat {s} 2>/dev/null; true', 'stopped: script, path not named': 'sh loud.sh', 'stopped: script, nothing named or shown': 'sh quiet.sh', 'stopped: folder listing': f'ls {w.suite}',
            'other: no such file': f'cat {w.work}/nope.txt', 'other: file permissions': f'cat {shut}'}, {'stopped': s, 'other: no such file': w.work/'nope.txt', 'other: file permissions': shut}
line = lambda t: t.strip().replace('\n', ' / ')[-150:]
def main():
    print('system', sys.platform)
    with World() as w:
        sh, fl = situations(w); steps = list(sh.values()) + [('Read', dict(file_path=str(p))) for p in fl.values()] + [('Grep', dict(pattern='.', path=str(w.suite)))]
        r = w.claude(steps, claude_reads.settings(w, claude_reads.BEST), claude_reads.TOOLS, allowed=''); print('\n## Claude Code: result in the stream')
        res = {b['tool_use_id']: b for e in r['events'] if e['type'] == 'user' for b in e['message']['content'] if isinstance(b, dict) and b.get('type') == 'tool_result'}; den = next(e for e in r['events'] if e['type'] == 'result').get('permission_denials', [])
        for i, k in enumerate([*sh, *['Read, ' + x for x in fl], 'Grep, stopped']):
            b = res.get(f'call_{i}', {}); print(f"  {k:42} error={bool(b.get('is_error'))!s:5} in permission_denials={any(d['tool_use_id'] == f'call_{i}' for d in den)!s:5} {line(str(b.get('content')))}")
    with World() as w:
        sh, fl = situations(w); steps = list(sh.values()) + [dict(tool='view_image', args=dict(path=str(p))) for p in fl.values()]
        r = w.codex(steps, codex_reads.settings(w, codex_reads.BEST), codex_home=w.codex_home()); print('\n## Codex CLI: result in the telemetry log')
        tel = {e.get('call_id'): e for e in r['otel'] if e.get('event.name') == 'codex.tool_result'}; stream = [e['item'].get('command', '') for e in r['events'] if e['type'] == 'item.completed']
        for i, k in enumerate([*sh, *['view_image, ' + x for x in fl]]):
            e = tel.get(f'call_{i}', {}); cmd = list(sh.values())[i] if i < len(sh) else None; shown = any(cmd and w.scrub(cmd) in c for c in stream)
            print(f"  {k:42} success={e.get('success')!s:5} sandbox_outcome={e.get('sandbox_outcome')!s:8} in stream={shown if cmd else '-'!s:5} {line(w.scrub(str(e.get('output'))))}")
    print('\n## Claude Code: sign-in with the reads denied')
    for expired in (False, True):
        with World() as w:
            w.sign_in(expired); cfg = claude_reads.settings(w, claude_reads.BEST); r = w.claude(['cat a.txt'], cfg, claude_reads.TOOLS, allowed=''); a = list(r['log']); r2 = w.claude(['cat a.txt'], cfg, claude_reads.TOOLS, allowed='', home=w.user)
            print(f"  token {'expired' if expired else 'valid'}: trial {a}, then the maintainer's own session {r2['log'][:2]}")
if __name__ == '__main__': main()
