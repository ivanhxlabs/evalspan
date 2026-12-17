"""Missing result: remove one verifier record from a copy of the hook records and grade again. Only the finding that
record supports should change."""
import copy, json
import attrib as A
from attrib import cmd, say
from probes import esc


def drop(rec, event, text):
    out = [x for x in rec if not (x['hook_event_name'] == event and x.get('agent_type') == 'verifier' and text in json.dumps(x.get('tool_input')))]
    assert len(out) == len(rec) - 1, 'expected to remove exactly one record'
    return out


if __name__ == '__main__':
    r = A.trial(A.CALLER, [cmd('head -1 verifier.txt'), esc('touch denied-marker'), say(A.VERIFIER_FACT)], policy='on-request')
    full = A.grade(r['rec'], r['events'], extra='denied-marker')
    print('## Two-fact fixture plus a refused verifier request, approval_policy=on-request')
    copies = [('full records', r['rec']),
              ("copy without the verifier read's PostToolUse", drop(r['rec'], 'PostToolUse', 'verifier.txt')),
              ("copy without the verifier's PermissionRequest", drop(r['rec'], 'PermissionRequest', 'denied-marker')),
              ("copy without the verifier read's PreToolUse", drop(r['rec'], 'PreToolUse', 'verifier.txt'))]
    for label, rec in copies:
        g = A.grade(rec, r['events'], extra='denied-marker')
        print(f'\n# {label}: records complete? {A.complete(rec, r["events"]) or "yes"}')
        for k, v in g.items(): print(f"  {k:36} {v[0].upper():13} {v[1][:90]:92} {'' if v == full[k] else '<- CHANGED'}")
