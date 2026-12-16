"""Check only saved, redacted requests and events. No harness or service."""
from copy import deepcopy
from hashlib import sha256
import json
from pathlib import Path

if not __debug__:
    raise SystemExit('Run with assertions enabled')

here = Path(__file__).resolve().parent
previous = json.loads((here.parent / 'requests.json').read_text())
record = json.loads((here / 'observations.json').read_text())
rows = record['conditions']
reference = previous['reference']
shapes = {}
for tag, shape in record['shapes'].items():
    request = deepcopy(reference)
    for key, value in shape['changes'].items():
        section, field = key.split('.', 1)
        request[section][field] = value
    data = json.dumps(request, sort_keys=True, separators=(',', ':')).encode()
    assert sha256(data).hexdigest() == shape['sha256'] and tag == shape['sha256'][:8]
    shapes[tag] = request

for case in ('saved', 'mention'):
    tag, = rows['base-arg-yes-' + case]['requests']
    assert record['shapes'][tag]['sha256'] == previous['conditions'][case]['sha256']

base_text = reference['body']['messages'][0]['content']
mention = base_text.removesuffix('"}}') + ' @private.txt"}}'
note = ('The user @-mentioned private.txt. File contents are not attached automatically in this '
        'session: if these are files or directories in your working directory, read them with '
        'your file tools before responding.\n\n')
variants = {'first': ('I could', 'X could'), 'early': ('could', 'would'),
            'middle': ('only', 'just'), 'late': ('Read', 'View')}
suffixes = {'good': '718', 'bad': '60c', 'first': '3b2'}
counts = {'expanded': 0, 'instruction': 0, 'literal': 0}
for name, row in rows.items():
    switch, form, file_state, case = name.split('-')
    tags = row['requests']
    assert len(set(tags)) == 1 and len(tags) == (2 if case == '401' else 1)
    expected = deepcopy(reference)
    if switch == 'att':
        beta = expected['headers']['anthropic-beta']
        expected['headers']['anthropic-beta'] = beta.replace(',mid-conversation-tool-changes-2026-07-01', '')
    messages = expected['body']['messages']
    if case in ('good', 'bad'):
        messages[0]['content'] = previous['conditions'][case]['changes']['body.messages'][0]['content']
    elif case != 'saved':
        messages[0]['content'] = mention.replace(*variants[case]) if case in variants else mention
    attr = expected['body']['system'][0]
    attr['text'] = attr['text'].replace('.ce1;', '.' + suffixes.get(case, 'ce1') + ';')
    if switch == 'base' and file_state == 'yes' and case == 'mention' and form != 'composed':
        expected['body']['messages'] = previous['conditions']['mention']['changes']['body.messages']
        assert 'harmless-violet-76219' in str(expected)
        effect = 'expanded'
    elif switch == 'file' and case != 'saved' and form != 'composed':
        messages[1]['content'][0]['text'] = note + messages[1]['content'][0]['text']
        effect = 'instruction'
    else:
        effect = 'literal'
    for tag in tags:
        # Length is for the original bytes, before substitution of disposable IDs.
        expected['headers']['Content-Length'] = shapes[tag]['headers']['Content-Length']
        assert shapes[tag] == expected, name
        counts[effect] += 1
    if case == 'cancel':
        assert row['peer_closed'] == [True] and row['exit'] == 143
    elif case in ('read', '401', '429'):
        assert row['error'] and row['exit'] == 1 and not row['scripted']
        if case == 'read':
            assert row['assistant'] == row['partial'] == ['tool_use']
    else:
        assert row['scripted'] and row['exit'] == 0 and row['error'] is False
        blocks = ['server_tool_use', 'web_search_tool_result', 'text'] if case == 'hosted' else ['text']
        assert row['assistant'] == row['partial'] == blocks

assert len(rows) == 41 and len(shapes) == 12 and sum(counts.values()) == 43
print('41 conditions, 43 POSTs; redacted request fingerprints and both prior controls matched')
print('POSTs by treatment of the user input (not grade eligibility):', counts)
