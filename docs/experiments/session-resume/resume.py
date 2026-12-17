"""Can each harness continue an earlier conversation from a trial's own home?  usage: python3 resume.py [claude|pi|codex ...]

For each route: (1) does the model's first request hold the earlier turns, in order, once each, before the new prompt; (2) is the
earlier tool request kept out of what the harness reports for this trial, while this trial's own request is reported; (3) does a
second trial start from the same record, is the record unchanged, and did anything change in the maintainer's own session folders.
Also: where the trial's own command ran, whether the recorded workspace path reaches the model, and where an appended instruction goes.
The fake `span-tracker` counts its launches from 201, so a replayed earlier request would leave 203 instead of 202.
"""
import json, os, re, shutil, sys, uuid
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from resume_lab import *

ADD = 'NEW-SYSTEM-TEXT'


def where(r, mark):
    """Which output events, and which telemetry records, mention a marker."""
    ev = sorted({(e.get('type') or '?') + (':' + e['item']['type'] if isinstance(e.get('item'), dict) and 'type' in e['item'] else '') for e in r['events'] if mark in json.dumps(e)})
    tel = sorted({l.get('event.name', '?') for l in r.get('otel', []) if mark in json.dumps(l)})
    return ev + [f'telemetry:{t}' for t in tel]


def show(w, tag, r, record=None, was=None, own=None, added=False):
    ok, at, counts = order(r['history'][0]) if r['history'] else (False, [], {})
    print(f"\n## {tag}\n  exit {r['exit']}, {len(r['bodies'])} model requests, counter {r['counter']}" + (f"\n  error: {r['stderr'].strip().splitlines()[-1][:300] if r['stderr'].strip() else '(none)'}" if r['exit'] else ''))
    if not r['bodies']: return False
    print(f"  earlier turns in order before the new prompt, once each: {'yes' if ok else 'NO'}" + ('' if ok else f"  (positions {at}, repeated {[m for m, c in counts.items() if c > 1]})"))
    print(f"  earlier request in the trial's output: {where(r, 'HIST-REQUEST') or 'no'}; earlier tool output: {where(r, OUT) or 'no'}")
    print(f"  this trial's own request in its output: {where(r, 'NEW-REQUEST') or 'NO'}")
    ran = [x for x in re.findall(r'RAN-IN-(.+?)(?:\\\\n|\\n|\s|")', r['last']) if x != '$PWD;']
    print(f"  this trial's command ran in: {sorted(set(ran)) or 'not seen'}; recorded workspace path sent to the model: {'YES' if ELSEWHERE in r['first'] else 'no'}")
    if added:
        f = r['history'][0]; i, t = f.find(ADD), f.find('TURN-1')   # the conversation itself; Claude Code's system prompt is a separate field
        if ADD in r['system'][0]: print("  appended instruction sent: yes, in the system prompt, which is separate from the conversation")
        else: print(f"  appended instruction sent: {'no' if i < 0 else 'yes, in the conversation, ' + ('with no earlier turns' if t < 0 else 'before the earlier turns' if i < t else 'after the earlier turns')}")
    if record is not None: print(f"  record unchanged: {'yes' if digest(record) == was else 'NO, it was written to'}")
    if own is not None:
        now = w.own(); diff = sorted(k for k in set(now) | set(own) if now.get(k) != own.get(k))
        print(f"  changed in the maintainer's own folders: {[w.scrub(d) for d in diff] or 'nothing'}")
    return ok


def twice(w, tag, run, record, **k):
    """The same route twice from the same record. The second trial must not see the first one's turns."""
    was, own = digest(record), w.own(); a = run(); show(w, tag + ': trial 1', a, record, was, own, **k)
    b = run(); show(w, tag + ': trial 2', b, record, was, own, **k)
    same = bool(a['history'] and b['history']) and order(a['history'][0]) == order(b['history'][0]) and order(a['history'][0])[0] and 'NEW-REQUEST' not in b['history'][0]
    print(f"  trial 2 started from the same state as trial 1: {'yes' if same else 'NO'}"); return a, b


def claude(w):
    print('\n# Claude Code')
    sid = str(uuid.uuid4()); rec = write(w.records/f'{sid}.jsonl', claude_record(sid)); add = ['--append-system-prompt', ADD]
    show(w, 'Control: no earlier conversation', w.claude(['--no-session-persistence', *add]), added=True)
    plan = ['--resume', str(rec), '--fork-session', '--no-session-persistence', '--system-prompt-snapshot', 'off', *add]
    twice(w, 'Planned: --resume <record file> --fork-session --no-session-persistence --system-prompt-snapshot off', lambda: w.claude(plan), rec, added=True)
    for flags in (['--resume', str(rec), '--no-session-persistence'], ['--resume', str(rec)], ['--resume', str(rec), '--fork-session']):
        was, own = digest(rec), w.own(); show(w, ' '.join(flags).replace(str(rec), '<record file>'), w.claude(flags), rec, was, own)
        for f in (w.user/'.claude/projects').glob('*trials-t1-work*'): shutil.rmtree(f)
        write(rec, claude_record(sid))   # put back anything a route wrote into it
    # By id, from the folder Claude Code looks in: the trial workspace's folder in the real .claude/projects
    folder = w.user/'.claude/projects'/re.sub(r'[^A-Za-z0-9]', '-', str(w.work)); folder.mkdir(parents=True, exist_ok=True); shutil.copy(rec, folder/rec.name); was, own = digest(rec), w.own()
    show(w, 'By id, copied into the real .claude/projects/<trial workspace>, with the planned flags', w.claude(['--resume', sid, *plan[2:]]), folder/rec.name, was, own)
    shutil.rmtree(folder)
    r = w.claude(['--resume', str(w.records/'missing.jsonl'), *plan[2:]]); print(f"\n## A record file that doesn't exist\n  exit {r['exit']}, {len(r['bodies'])} model requests: {r['stderr'].strip()[-120:]}")
    # A record Claude Code wrote itself carries the system prompt it was recorded with
    sid2 = str(uuid.uuid4()); w.claude(['--session-id', sid2, '--append-system-prompt', 'OLD-SYSTEM-TEXT'], prompt=T1, steps=())
    native = next((w.user/'.claude/projects').rglob(sid2 + '.jsonl')); rec2 = w.records/native.name; shutil.move(native, rec2); shutil.rmtree(native.parent)
    kinds = sorted({json.loads(l).get('attachment', {}).get('type') for l in rec2.read_text().splitlines() if json.loads(l).get('type') == 'attachment'})
    print(f"\n## A record Claude Code wrote itself, with OLD-SYSTEM-TEXT appended\n  attachments it holds: {kinds}")
    for flags in ([], ['--system-prompt-snapshot', 'off']):
        r = w.claude(['--resume', str(rec2), '--fork-session', '--no-session-persistence', '--append-system-prompt', ADD, *flags])
        print(f"  resumed with {ADD} appended, {' '.join(flags) or 'snapshot default'}: exit {r['exit']}, recorded text sent {'OLD-SYSTEM-TEXT' in r['first']}, new text sent {ADD in r['first']}")


def pi(w):
    print('\n# Pi')
    rec = write(w.records/'pi'/'2026-12-01T00-00-00-000Z_hist.jsonl', pi_record(str(uuid.uuid4()))); add = ['--append-system-prompt', ADD]; sd = w.trial/'pi-sessions'
    show(w, 'Control: no earlier conversation', w.pi(['--no-session', *add]), added=True)
    def planned(): shutil.rmtree(sd, ignore_errors=True); return w.pi(['--fork', str(rec), '--session-dir', str(sd), *add])
    twice(w, "Planned: --fork <record file> --session-dir <a folder in the trial>", planned, rec, added=True)
    print(f"  sessions Pi saved: {[w.scrub(str(f)) for f in sd.rglob('*.jsonl')]}")
    r = w.pi(['--fork', str(rec), '--no-session']); print(f"\n## --fork <record file> --no-session\n  exit {r['exit']}: {r['stderr'].strip()[-80:]}")
    was, own = digest(rec), w.own(); show(w, '--session <record file>, recorded elsewhere', w.pi(['--session', str(rec)]), rec, was, own)
    here = write(w.records/'pi'/'here.jsonl', pi_record(str(uuid.uuid4()), cwd=str(w.work))); was, own = digest(here), w.own()
    show(w, '--session <record file>, recorded in the trial workspace', w.pi(['--session', str(here)]), here, was, own)
    r = w.pi(['--fork', str(w.records/'missing.jsonl'), '--session-dir', str(sd)]); print(f"\n## A record file that doesn't exist\n  exit {r['exit']}, {len(r['bodies'])} model requests: {r['stderr'].strip()[-120:]}")
    print(f"\n## Sessions under the trial's own .pi: {[w.scrub(str(f)) for f in (w.trial/'.pi').rglob('*.jsonl')] or 'none'}")
    nd = w.root/'pi-native'; w.pi(['--session-dir', str(nd), '--append-system-prompt', 'OLD-SYSTEM-TEXT'], prompt=T1, steps=()); rec2 = next(nd.rglob('*.jsonl'))
    shutil.rmtree(sd, ignore_errors=True); r = w.pi(['--fork', str(rec2), '--session-dir', str(sd), *add])
    print(f"\n## A record Pi wrote itself, with OLD-SYSTEM-TEXT appended\n  resumed with {ADD} appended: exit {r['exit']}, recorded text sent {'OLD-SYSTEM-TEXT' in r['first']}, new text sent {ADD in r['first']}")


def codex(w):
    print('\n# Codex CLI')
    home = w.trial/'.codex'; add = [f'developer_instructions="{ADD}"']
    def place(tid, lines): shutil.rmtree(home/'sessions', ignore_errors=True); return write(home/'sessions/2026/12/01'/f'rollout-2026-12-01T00-00-00-{tid}.jsonl', lines)
    thread = lambda r: [e.get('thread_id') for e in r['events'] if e.get('type') == 'thread.started']
    show(w, 'Control: no earlier conversation', w.codex([], ['--ephemeral'], config=add), added=True)
    tid = str(uuid.uuid4()); rec = write(w.records/'codex-here.jsonl', codex_record(tid, cwd=str(w.work)))
    def planned():
        copy = place(tid, []); shutil.copy(rec, copy); r = w.codex(['resume', tid], ['--ephemeral'], config=add); r['copy written'] = digest(copy) != digest(rec); return r
    a, b = twice(w, "Planned: rebuilt with the trial's workspace, copied into the trial's own CODEX_HOME, exec resume <id> --ephemeral", planned, rec, added=True)
    print(f"  thread id reported is the record's: {thread(a) == [tid] and thread(b) == [tid]}; the copy in CODEX_HOME was written to despite --ephemeral: {a['copy written'] and b['copy written']}")
    tid2 = str(uuid.uuid4()); away = write(w.records/'codex-elsewhere.jsonl', codex_record(tid2))
    for tag, sub, flags, src, t in (('Recorded elsewhere, exec resume <id> --ephemeral', ['resume', tid2], ['--ephemeral'], away, tid2), ('Recorded elsewhere, the same without a writable root for the fake', ['resume', tid2], ['--ephemeral', None], away, tid2), ('exec resume <id>, saving', ['resume', tid], [], rec, tid),
                                   ('exec fork <id> --ephemeral', ['fork', tid], ['--ephemeral'], rec, tid), ('exec resume <record file path> --ephemeral', ['resume', str(rec)], ['--ephemeral'], rec, tid),
                                   ('exec resume <an id with no rollout> --ephemeral', ['resume', str(uuid.uuid4())], ['--ephemeral'], rec, tid)):
        copy = place(t, []); shutil.copy(src, copy); was, own = digest(copy), w.own(); r = w.codex(sub, [f for f in flags if f], writable_fake=None not in flags); show(w, tag, r, copy, was, own)
        if None in flags: print(f"  its command's result: {[i['output'][:110] for i in r['bodies'][-1]['input'] if i.get('type') == 'function_call_output' and i.get('call_id', '').startswith('call_')]}")
        print(f"  thread id reported: {'the record' if thread(r) == [t] else 'a new one' if thread(r) else 'none'}; rollouts in the trial's CODEX_HOME afterwards: {len(list((home/'sessions').rglob('*.jsonl')))}")
    shutil.rmtree(home/'sessions', ignore_errors=True)
    w.codex([], [], prompt=T1, steps=(), config=['developer_instructions="OLD-SYSTEM-TEXT"']); native = next((home/'sessions').rglob('*.jsonl')); nid = json.loads(native.read_text().splitlines()[0])['payload']['id']
    r = w.codex(['resume', nid], ['--ephemeral'], config=add)
    print(f"\n## A record Codex CLI wrote itself, with OLD-SYSTEM-TEXT as developer instructions\n  resumed with {ADD}: exit {r['exit']}, recorded text sent {'OLD-SYSTEM-TEXT' in r['first']}, new text sent {ADD in r['first']}")
    shutil.rmtree(home/'sessions', ignore_errors=True)


if __name__ == '__main__':
    with World() as w:
        import subprocess
        out = lambda *c: subprocess.run(c, capture_output=True, text=True).stdout.split() or ['-']
        print(f"Claude Code {out(W.CLAUDE, '--version')[0]}, Pi {out(NODE, PI, '--version')[-1]}, Codex CLI {(lambda o: o[-1] if 'codex-cli' in o else '-')(out(W.CODEX, '--version'))}, {'macOS' if MAC else 'Linux'}")
        for h in (sys.argv[1:] or ['claude', 'pi', 'codex']): globals()[h](w)
        print(f"\nHosts the proxy refused: {sorted(set(w.p.refused)) or 'none'}")
