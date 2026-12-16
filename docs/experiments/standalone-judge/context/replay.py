"""Offline decision fixtures. No client, account, model, tools or network."""
from copy import deepcopy
import hashlib
import json
from pathlib import Path

if not __debug__:
    raise SystemExit('Enable assertions')

saved = json.loads(Path(__file__).with_name('requests.json').read_text())
rows = saved['conditions']
reference = saved['reference']
assert len(rows) == 27 and sum(x['posts'] for x in rows.values()) == 26
requests = {}
for name, row in rows.items():
    if name in ('missing', 'guard'):
        assert row['posts'] == 0
        continue
    assert row['posts'] == (2 if name == '401' else 1)
    request = deepcopy(reference)
    for key, value in row.get('changes', {}).items():
        if key == 'target':
            request[key] = value
        else:
            section, field = key.split('.', 1)
            if value is None:
                del request[section][field]
            else:
                request[section][field] = value
    encoded = json.dumps(request, sort_keys=True, separators=(',', ':')).encode()
    assert hashlib.sha256(encoded).hexdigest() == row['sha256']
    assert request['body']['tools'] == []
    requests[name] = request

for name in 'repeat ancestor config env prior label media project reference token 401 429 read hosted'.split():
    assert requests[name] == reference
assert set(rows['endpoint']['changes']) == {'target'}
assert rows['both']['auth'] == 'api_key' and requests['both']['body'] != reference['body']
assert rows['hosted']['text_only_parse'] == 'pass' and 'server_tool_use' in rows['hosted']['partial']
assert rows['read']['assistant'] == ['tool_use'] and rows['read']['exit'] == 1
assert len({requests[n]['body']['system'][0]['text'] for n in ('saved', 'good', 'bad')}) == 3
print('27 conditions; redacted request fingerprints verified')

marker = 'harmless-violet-76219'
assert [n for n, r in requests.items() if marker in json.dumps(r)] == ['mention']
normal = reference['body']['messages']
extra = requests['mention']['body']['messages']
assert [m['role'] for m in extra] == ['user', 'user', 'system']
assert 'private.txt' in extra[0]['content'] and marker in extra[1]['content'][0]['text']
assert extra[1]['content'][1]['text'] == normal[0]['content'].replace('.]', '.] @private.txt')
assert extra[2] == normal[1]
leak = rows['mention']
assert leak['exit'] == 0 and leak['scripted'] and leak['text_only_parse'] == 'pass'
assert leak['assistant'] == leak['partial'] == ['text'] and not leak['marker_in_output']
print('First request added file text despite a text-only scripted pass')

# Hypothetical reviewed setup, NOT evidence of approval or live equivalence.
# Only this date field can vary, only under the named synthetic assumption.
def fixed(request, date_irrelevant):
    r = deepcopy(request)
    if date_irrelevant and r['body']['model'] == 'claude-opus-5-5':
        block = r['body']['messages'][-1]['content'][0]
        suffix = "Today's date is 2026-12-15."
        if block['text'].endswith(suffix):
            block['text'] = block['text'][:-len(suffix)] + "Today's date is 2026-12-16."
    return r

assert fixed(requests['date'], True) == reference
assert fixed(requests['date'], False) != reference  # freshness criterion
for name in ('side', 'shell', 'effort', 'older', 'mention', 'both', 'endpoint'):
    assert fixed(requests[name], True) != reference

# Compare setups on the SAME saved excerpt; packet-specific handling of the
# attribution suffix across different excerpts is intentionally unresolved.
def eligibility(left, right, reviewed, calibrated, route_proven):
    if not route_proven:
        return 'blocked'
    if any(x not in reviewed or x not in calibrated for x in (left, right)):
        return 'needs-proof'
    return 'same-setup' if left == right else 'standalone-only'

assert eligibility(reference, reference, [reference], [reference], False) == 'blocked'
for name in ('shell', 'effort', 'older'):
    after = requests[name]
    both = [reference, after]
    assert eligibility(reference, after, [reference], both, True) == 'needs-proof'
    assert eligibility(reference, after, both, [reference], True) == 'needs-proof'
    assert eligibility(reference, after, both, both, True) == 'standalone-only'
print('Hypothetical date exception, fixed-input changes and route block checked')

# Known clean prefix vs unknown onset within one batch. Never rewrite originals.
original = [('A', 'pass', 'fail'), ('B', 'fail', 'pass'), ('C', 'pass', 'pass')]
for clean_count, expected in [(1, ['pass', 'inconclusive', 'inconclusive']),
                              (0, ['inconclusive'] * 3)]:
    visible = [(key, grade if i < clean_count else 'inconclusive', version)
               for i, (key, grade, version) in enumerate(original)]
    assert [row[1] for row in visible] == expected
    assert [row[2] for row in visible] == ['fail', 'pass', 'pass']
    assert original[2] == ('C', 'pass', 'pass')
print('Late surprise: preserved originals and independent checks at both boundaries')
