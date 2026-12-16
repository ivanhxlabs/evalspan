"""Break the recorders on purpose. What is lost, does Codex say so, and can EvalSpan tell?

`verdict` is the rule EvalSpan could use: it never looks at the fake's script, only at what a live trial would have.
"""
import json, os, signal, subprocess, sys, threading, time
import watch as W
from watch import RECORD, recs, tools, lab
from probes import cmd

THREE = [cmd(f'echo n{i}') for i in range(3)]
ALL = [f'echo n{i}' for i in range(3)]


def hooks_ok(r):
    """Hooks alone: started, stopped, and a tool record between every two model requests."""
    why = []
    if not recs(r, 'SessionStart'): why.append('no start')
    if not recs(r, 'Stop'): why.append('no stop')
    seq = [x['hook_event_name'] for x in r['rec'] if x['hook_event_name'] in ('PreModelRequest', 'PreToolUse')]
    if any(a == b == 'PreModelRequest' for a, b in zip(seq, seq[1:])): why.append('model asked twice with no tool record between')
    return why


def telemetry_ok(r):
    """Telemetry alone: started, tool_result_seq has no hole, the last event is a completed response, and the stream finished its turn."""
    why = []; names = [x.get('event.name') for x in r['otel']]
    if 'codex.conversation_starts' not in names: why.append('no start')
    s = sorted(int(t['tool_result_seq']) for t in tools(r))
    if s != list(range(1, len(s) + 1)): why.append(f'sequence has holes: {s}')
    seq = ['tool' if n == 'codex.tool_result' else 'model' for n in names if n in ('codex.tool_result', 'codex.api_request')]
    if any(a == b == 'model' for a, b in zip(seq, seq[1:])): why.append('model asked twice with no tool result between')
    if not r['otel'] or r['otel'][-1].get('event.kind') != 'response.completed': why.append('does not end with a completed response')
    if not any(e['type'] == 'turn.completed' for e in r['events']): why.append('turn not completed')
    return why


def show(label, r, want=ALL):
    pre = [x['tool_input'].get('command') for x in recs(r, 'PreToolUse')]
    tel = [json.loads(t['arguments']).get('cmd') for t in tools(r) if t['tool_name'] == 'exec_command']
    ran = [c for c in want if any(c.split()[-1] in v for v in r['outputs'].values())]
    err = [l[:150] for l in r['stderr'].splitlines() if 'ERROR' in l or 'hook' in l.lower()]
    said = [e['item']['message'][:110] for e in r['events'] if e['type'] == 'item.completed' and e['item']['type'] == 'error']
    n = lambda got: f"{sum(any((g or '').endswith(c) for g in got) for c in want)}/{len(want)}"
    print(f"{label:46} ran {len(ran)}/{len(want)} | hooks {n(pre)} {hooks_ok(r) or 'looks complete'} | telemetry {n(tel)} {telemetry_ok(r) or 'looks complete'} | stream {sum(i['type'] == 'command_execution' for i in lab.items(r))} | exit {r['exit']} | said: {[e[-150:] for e in (err + said)[:2]] or '-'} | {r['secs']}s", flush=True)
    return r


nth = lambda bad: 'n=$(ls "$REC" | grep -c pre-); touch "$REC/pre-$$"; [ $n -eq 1 ] && { %s; }; %s' % (bad, RECORD)
if __name__ == '__main__':
  for model in sys.argv[1:] or ['gpt-6.2-sol', 'gpt-5.5']:
      go = lambda label, steps=THREE, want=ALL, **k: show(label, W.watch(steps, model=model, policy='on-request', **k), want)
      print(f'\n## {model}: PreToolUse hook broken. "looks complete" beside a count below the total is a gap EvalSpan would miss'); go('all working')
      for policy in (None, 'block'):
          o = lambda c, **k: dict(override=dict(PreToolUse=dict(command=c, onFailure=policy, **k)))
          t = f' (onFailure={policy or "default"})'
          go('exits 1' + t, **o('exit 1')); go('command missing' + t, **o('/nonexistent/hook')); go('times out' + t, **o('sleep 5; ' + RECORD, timeout=1)); go('fails on the second call only' + t, **o(nth('exit 1')))
      go('not trusted', override=dict(PreToolUse=dict(trusted=False))); go('matcher does not match', override=dict(PreToolUse=dict(matcher='Nothing')))
      go('not trusted, onFailure=block', override=dict(PreToolUse=dict(trusted=False, onFailure='block')))
      go('slow but works (1 s)', override=dict(PreToolUse=dict(command='sleep 1; ' + RECORD)))
      go('hooks disabled by a flag', args=['--disable', 'hooks'])
      go("another hook blocks the second command", override=dict(PermissionRequest=None, PreToolUse=dict(command=RECORD + '; [ $(ls "$REC" | wc -l) -gt 12 ] || exit 0; echo no >&2; exit 2')))
      go("same, hooks disabled by a flag", override=dict(PreToolUse=dict(command='exit 2')), args=['--disable', 'hooks'])
      mixed = [cmd('echo n0'), dict(tool='exec_command', args=dict(command='echo n1')), cmd('echo n2')]
      go('malformed request in the middle', steps=mixed, want=['echo n0', 'echo n2'])
      print(f'## {model}: telemetry broken')
      go('receiver answers 503', receiver_up=False); go('telemetry not configured', telemetry=False)
      go('receiver loses the second batch', steps=[cmd(f'sleep 0.2; echo n{i}') for i in range(20)], want=[f'echo n{i}' for i in range(20)], drop=2)
      go('60 quick commands', steps=[cmd(f'echo n{i}') for i in range(60)], want=[f'echo n{i}' for i in range(60)], timeout=200)
      r = go('1 MB of output', steps=[cmd('head -c 1000000 /dev/zero | tr "\\0" x'), *THREE]); print('    output_truncated:', [t['output_truncated'] for t in tools(r)], 'lengths', [len(t['output']) for t in tools(r)])
      # Stopped part-way: the third command signals Codex itself.
      for sig in ('TERM', 'INT', 'KILL'):
          flag = {}
          real = subprocess.Popen
          class P(real):
              def __init__(s, c, *a, **k):
                  super().__init__(c, *a, **k)
                  if c[0] == lab.CODEX: threading.Timer(4, lambda: s.poll() is None and os.kill(s.pid, getattr(signal, 'SIG' + sig))).start()
          subprocess.Popen = P
          try: go(f'Codex gets SIG{sig} during the last command', steps=[cmd('echo n0'), cmd('echo n1'), cmd('echo n2; sleep 8')], want=['echo n0', 'echo n1', 'echo n2; sleep 8'])
          finally: subprocess.Popen = real
