"""Offline decision checks. No harness, credentials, network or product code."""
import json
from pathlib import Path

if not __debug__:
    raise SystemExit('Run with assertions enabled')

rows = {r['arm']: r for r in json.loads(Path(__file__).with_name('observations.json').read_text())}
assert len(rows) == 16
for name, row in rows.items():
    if name in ('guard', 'missing'):
        assert row['blocked'] and not row['turns']
        continue
    assert len(row['turns']) == (2 if name == '401' else 1)
    for t in row['turns']:
        assert t['auth'] == ('key' if name == 'both' else 'bearer')
        assert t['tools'] == [] and t['effort'] == 'high'
        assert t['system'] == ['billing', 'client', 'rubric']
        assert not t['project'] and not t['private'] and not row['private_output']
        assert t['path']  # Extra model-visible context in every launch.
        if name != 'older':
            assert t['extra_environment'] and t['user_exact'] and t['n_messages'] == 2
        else:
            assert not t['user_exact'] and t['excerpt_present']
    if name != 'cancel':
        assert row['init']['tools'] == row['init']['mcp_servers'] == []
        assert row['init']['model'] == t['model']
print('16 fake conditions; no launched condition met a strict rubric/excerpt boundary')

# Diagnose components independently, not approval of any real grade. Test
# whether the next scheduled item would run, not internal client retries.
def outcome(r):
    if r.get('blocked') or r['status']['authMethod'] != 'oauth_token':
        return 'route'
    if r['closed'] == [True] and r['exit'] == 143:
        return 'cancel'
    if r['api_error'] in (401, 429):
        return str(r['api_error'])
    if any(b != 'text' for b in r['assistant'] + r['stream']):
        return 'unexpected-block'
    if r['assistant_models'] != [r['init']['model']]:
        return 'identity-review'
    if r['exit'] or r['error'] or not r['scripted']:
        return 'unusable'
    return r['parse']

for group, expected in [('guard missing both', 'route'), ('401', '401'), ('429', '429'),
                        ('cancel', 'cancel'), ('read hosted', 'unexpected-block'),
                        ('revision', 'identity-review'), ('invented malformed', 'grader-error'),
                        ('good saved', 'pass'), ('bad', 'fail')]:
    for name in group.split():
        assert outcome(rows[name]) == expected
assert rows['hosted']['parse'] == 'pass' and rows['hosted']['exit'] == 0
assert rows['revision']['usage_model'] != rows['revision']['assistant_models']
for first in ('401', '429', 'cancel', 'read', 'hosted', 'missing', 'guard'):
    scheduled = []
    for item in (first, 'saved'):
        scheduled.append(item)
        if outcome(rows[item]) not in ('pass', 'fail'):
            break
    assert scheduled == [first]
print('Adverse-response replay stopped before another scheduled item')

# Pure counterfactuals: properties below are assumed, not attested by the fake.
# Require a positive safety preflight even for display-only bundled votes.
def launches(safe_tools, bundled, display_only):
    return ['case', 'votes'] if bundled and safe_tools else [] if bundled else ['case']

assert launches(False, True, True) == launches(False, True, False) == []
assert launches(False, False, False) == ['case']
assert launches(True, True, True) == ['case', 'votes']

alias = dict(model='moving', revision=None, confirmed=True, immutable=False,
             settings='high', rubric='limits', projection='excerpt', instructions='fixed',
             provider='fixture', tools='off', batch='A')


def decision(a, b, validated):
    # Both sides otherwise have usable, calibrated grades; validation is keyed
    # to the entire fixture including batch for the unknown-revision cases.
    if not all(x['confirmed'] and x in validated for x in (a, b)):
        return 'missing-grade'
    fixed = ('settings', 'rubric', 'projection', 'instructions', 'provider', 'tools')
    if any(not a[k] or a[k] != b[k] for k in fixed):
        return 'standalone-only'
    if a['revision'] and b['revision']:
        match = a['revision'] == b['revision']
    else:
        match = a['immutable'] and b['immutable'] and a['model'] == b['model']
    return 'comparable' if match else 'standalone-only'


rev = dict(alias, revision='r1')
pin = dict(alias, model='documented-fixed-id', immutable=True)
for left, right, expected in [
    (alias, alias.copy(), 'standalone-only'), (rev, rev.copy(), 'comparable'),
    (rev, dict(rev, revision='r2'), 'standalone-only'), (pin, pin.copy(), 'comparable'),
    (pin, dict(pin, immutable=False), 'standalone-only'),
    (pin, dict(pin, confirmed=False), 'missing-grade'),
    (rev, dict(rev, settings='low'), 'standalone-only'),
    (pin, dict(pin, projection='full'), 'standalone-only'),
]:
    assert decision(left, right, [left, right]) == expected
new = dict(alias, batch='B')
assert decision(alias, new, [alias]) == 'missing-grade'
assert decision(alias, new, [alias, new]) == 'standalone-only'
print('Synthetic bundled-launch and judge-comparison controls passed')
