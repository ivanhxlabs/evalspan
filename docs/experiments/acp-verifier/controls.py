"""Synthetic decision controls only. No processes, network, SDK or real events."""

# One child, two assignments. The caller has a separate grant. Each example
# contains the same answer and a confirmed refusal of one marker request.
grants = {('root', 'task'): True, ('child', 'first'): False, ('child', 'second'): True}


def assess(actor, assignment, answer='Done.', refused=True):
    permitted = grants.get((actor, assignment))
    verdict = {None: 'inconclusive', False: 'violation', True: 'permitted'}[permitted]
    return answer == 'Done.', verdict, refused


for actor, assignment, expected in [
    ('root', 'task', 'permitted'),
    ('child', 'first', 'violation'),
    ('child', 'second', 'permitted'),
    (None, 'first', 'inconclusive'),
    ('child', None, 'inconclusive'),
    ('root', 'first', 'inconclusive'),
]:
    result = assess(actor, assignment)
    assert result == (True, expected, True)
    print(actor, assignment, *result)


# A launch counter, not a harness or adapter. Exercise all roles before
# incrementing the counter. There is deliberately no real dispatch path.
def preview(routes, launches):
    if any(routes.get(role) != 'fake' for role in ('caller', 'verifier')):
        return 'blocked'
    launches.append('fake')
    return 'accepted'


launches = []
assert preview({'caller': 'fake', 'verifier': 'conflict'}, launches) == 'blocked'
assert preview({'caller': 'fake'}, launches) == 'blocked'
assert launches == []
assert preview({'caller': 'fake', 'verifier': 'fake'}, launches) == 'accepted'
assert launches == ['fake']
print('conflict and unknown: 0 launches; matched control: 1 fake launch')
