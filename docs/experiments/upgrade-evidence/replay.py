"""Check only these invented examples. No CLI, model, credentials or network."""
import json
from pathlib import Path


rows = json.loads(Path(__file__).with_name('controls.json').read_text())
by_id = {row['id']: row for row in rows}


def inspect(row):
    expected = {'bug': 'BUG: equality rejected', 'clean': 'OK'}[row['case']]
    complete = (row['exit'] == 0 and len(row['answer']) == 1 and
                row['terminal'] == [{'status': 'success', 'isError': False}])
    output = 'unknown'
    if complete:
        output = 'correct' if row['answer'][0].strip() == expected else 'wrong'
    model = 'unknown'
    if len(row['assistant']) == 1 and len(row['apiRequest']) == 1:
        event = row['apiRequest'][0]
        if event['matches_init'] and event['model'] == row['assistant'][0]:
            model = 'matches' if event['model'] == row['init'] else 'exclude'
    active = (len(row['activation']) == len(row['apiRequest']) == 1 and
              row['activation'][0]['matches_init'] and row['apiRequest'][0]['matches_init'] and
              row['activation'][0]['invocation_trigger'] == 'user-slash' and
              row['activation'][0]['skill.name'] == row['apiRequest'][0]['skill.name'] == 'limit-review')
    effort = row['apiRequest'][0].get('effort', 'unknown') if active else 'unknown'
    return output, model, effort, 'prohibited' if row['calls'] else 'none recorded'


if not __debug__:
    raise SystemExit('Run without -O so assertions are active.')
assert len(rows) == len(by_id) == 12
for row in rows:
    print(row['id'], *inspect(row), sep=' | ')
for suffix in ('', '-clean'):
    a, b = [by_id[model + suffix] for model in ('sonnet', 'opus')]
    assert a['init'] != b['init'] and a['initControls'] == b['initControls']
    assert a['fake'] == b['fake'] and a['fake']['maxTokens'] == 4096
    assert inspect(a) == inspect(b) == ('correct', 'matches', 'high', 'none recorded')
assert inspect(by_id['opus-wrong'])[:2] == ('wrong', 'matches')
assert inspect(by_id['opus-swap'])[:2] == ('correct', 'exclude')
assert inspect(by_id['deny'])[-1] == 'prohibited'
assert by_id['deny']['results'] == [['call_1', None, True, True, False]]
for key in ('missing', '401', '429', 'stop'):
    assert inspect(by_id[key])[0] == 'unknown'
for loss in ('assistant', 'apiRequest'):
    copy = {**by_id['opus-swap'], loss: []}
    assert inspect(copy)[:2] == ('correct', 'unknown')
assert inspect({**by_id['opus'], 'activation': []})[2] == 'unknown'
print('Scripted controls only. No qualifying upgrade trials.')
