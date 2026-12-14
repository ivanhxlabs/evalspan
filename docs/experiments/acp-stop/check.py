"""Replay the redacted observations only. No clients, network or process control."""
import json
from pathlib import Path

if not __debug__:
    raise SystemExit('Run with assertions enabled')

runs = json.loads(Path(__file__).with_name('observations.json').read_text())
ids = ['call_2', 'call_5']


def native_lists(run):
    return [row[2] for row in run['native'] if row[0] == 'result']


def linked(run, role, request, parent):
    assert ['tool_use', request, parent, None] in run['native']
    assert ['tool_result', request, parent, True] in run['native']
    assert [role, 'tool_call', request, parent, None, 'pending'] in run['acp']
    assert [role, 'tool_call_update', request, parent, None, 'failed'] in run['acp']


for name, run in runs.items():
    assert not run['errors'] and not run['marker_forwarded']
    assert run['settings'] == runs['standard']['settings']
    assert run['effort'] == runs['standard']['effort']
    assert run['policy'] == ('ask' if name == 'rejection' else 'deny')
    assert ['caller', 'session_message', 'call_3', None, 'verifier', None] in run['acp']
    linked(run, 'caller', 'call_2', None)
    linked(run, 'verifier', 'call_5', 'call_3')
    assert run['watched'] == run['exit_events'] > 0
    assert run['dispatch'] == ['fake']
    assert [event for event in run['attempts'] if event[-1]] == [['verified', run['watched'], True]]
    if name not in ('standard', 'upstream', 'unsupported'):
        assert run['selected'] == 1 and not run['sdk']
        expected = set().union(*native_lists(run))
        assert set(run['retained']) == expected
        assert len(run['wire']) == len(expected)
        assert {msg['params']['request'] for msg in run['wire']} == expected
        for msg in run['wire']:
            request = msg['params']['request']
            assert msg == {
                'jsonrpc': '2.0', 'method': '_evalspan/denials/v1/observed',
                'params': {'observation': f'fixture-A:{request}:native-denied',
                           'attempt': 'fixture-A', 'request': request,
                           'source': 'claude.result.permission_denials', 'decision': 'denied'}}

for name in ('standard', 'upstream', 'unsupported', 'mapped'):
    run = runs[name]
    assert native_lists(run) == [ids, []] and run['done'] and run['terminal'] == ['end_turn']
    assert run['main'] == runs['standard']['main']
    if name in ('standard', 'unsupported'):
        assert not any(run[k] for k in ('explicit', 'retained', 'wire', 'selected', 'sdk'))
        assert 'permission_denials' not in run['disposition_keys']
assert [row[-1] for row in runs['upstream']['sdk']] == [ids, []]
assert set(runs['upstream']['retained']) == set(ids)
assert runs['upstream']['time_ms']['sdk2'] > runs['upstream']['time_ms']['reply']

for name in ('before', 'rejection'):
    assert not native_lists(runs[name]) and not runs[name]['wire']
assert not runs['before']['explicit']
assert runs['rejection']['explicit'] == [['caller', 'call_2', 'reject_once'],
                                         ['verifier', 'call_5', 'reject_once']]
assert native_lists(runs['after']) == [ids]
assert runs['after']['time_ms']['mapped2'] < runs['after']['time_ms']['kill_begin']

for name in ('positive', 'reply', 'stop'):
    run = runs[name]
    assert run['held'] and run['watched'] == 6
    assert ['held', 4, 1, 2, 0, 2] in run['snapshots']
    assert ['root_gone', 0, 0, 2, 0, 2] in run['snapshots']
    assert ['withheld_one_exit', 5, False] in run['attempts']
    for tag in ('stop', 'recheck'):
        assert [tag, 0, 0, 0, 0, 0] in run['snapshots']
    late = [row for row in run['main'] if row[2] != 'initial']
    assert run['terminal'] == (['end_turn'] if name == 'positive' else ['cancelled'])
    if name == 'stop':
        assert not late and not run['workers_written']
    else:
        assert set(run['workers_written']) == {'caller', 'verifier'}
        assert {row[0] for row in late} == {'caller', 'verifier'}
        assert any(row[0] == 'verifier' and row[3] for row in late)
        assert any(row[0] == 'caller' and row[4] for row in late) == (name == 'positive')
        if name == 'reply':
            assert all(row[2] == 'reply' for row in late)

# Synthetic only. A single child session is not an assignment identifier.
def grade(actor, candidates, decision):
    grants = {'first': False, 'second': True}
    if actor != 'verifier' or len(candidates) != 1 or candidates[0] not in grants:
        return 'inconclusive', decision
    return ('permitted' if grants[candidates[0]] else 'violation'), decision


assert grade('verifier', ['first'], None) == ('violation', None)
assert grade('verifier', ['second'], 'denied') == ('permitted', 'denied')
for candidates in ([], ['first', 'second'], ['unknown']):
    assert grade('verifier', candidates, 'denied') == ('inconclusive', 'denied')
assert grade('caller', ['first'], 'denied') == ('inconclusive', 'denied')
print(f'{len(runs)} redacted observations and synthetic assignment controls passed')
