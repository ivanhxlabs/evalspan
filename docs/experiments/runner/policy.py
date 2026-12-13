"""Independent counterexamples and policy fixtures. NOT features of Promptfoo or a client."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from tempfile import TemporaryDirectory
from threading import Barrier
import json


def race(root):
    start = Barrier(2)
    def reserve(controller):
        start.wait()
        try:
            with (root/'last-slot').open('x') as f: f.write(controller)
        except FileExistsError: return 0
        return 1
    with ThreadPoolExecutor(2) as pool:
        assert sum(pool.map(reserve,['cli','dashboard']))==1
    assert (root/'last-slot').read_text() in ('cli','dashboard')
    print('one exclusive reservation, two threads, one slot')


def preflight(root):
    # The only operation is a write to an already-opened local fake. No network fallback.
    route = dict(caller='local',verifier='local',judge='local')
    approved = dict(routes=route,protection='separate',data=['rubric','answer'],attempts=2,concurrency=1)
    fake = root/'fake'
    def try_batch(key=False,expired=False,available=True,wired=True,hard_cap=False,**changes):
        now = {**approved,**changes}
        if key or expired or not available or hard_cap or now!=approved: return 'blocked'
        if not wired or not fake.is_file() or fake.read_text()!='ready': return 'blocked'
        with fake.open('r+') as f:
            assert f.read()=='ready'
            f.write(json.dumps(now))
        return 'launched'
    assert try_batch()=='blocked' and not fake.exists()
    fake.write_text('ready')
    cases = [dict(wired=False),dict(key=True),dict(expired=True),dict(available=False),
             dict(hard_cap=True),dict(protection='outer'),dict(data=['rubric','answer','trace']),
             dict(attempts=3),dict(concurrency=2)]
    for actor in route:
        for value in (None,'api'):
            cases.append(dict(routes={**route,actor:value}))
    for case in cases:
        assert try_batch(**case)=='blocked' and fake.read_text()=='ready'
    assert try_batch()=='launched' and json.loads(fake.read_text()[5:])==approved
    print('missing fake +',len(cases),'refusals; one matching fake batch')


def recovery(root):
    # Controlled minute intervals. Only a verified pause removes wall time.
    clock = root/'clock'
    clock.write_text(json.dumps({'limit':60,'active':[[0,15],[10,20]],'paused':[20,740]}))
    saved = json.loads(clock.read_text())
    active = set().union(*(range(*interval) for interval in saved['active']))
    assert saved['limit']-len(active)==40
    assert saved['limit']-len(active.union(range(*saved['paused'])))<0
    assert 100-(68+4+2)==26 and 100-(68+4)==28
    print('20 unique active minutes, 40 left only with verified pause; 28 needed vs 26 permitted')

    def script(events, stop=False):
        paused, dispatch, requests = set(), [], []
        for role,reason in events:
            if role in paused: continue
            dispatch.append(role)
            requests.append(role)
            if reason=='native-retry': requests.append(role)
            if reason in ('quota','expired'): paused.add(role)
            if reason in ('breach','unknown-stop') or (reason=='blocker' and stop): break
        return dispatch,requests
    for reason in ('quota','expired'):
        assert script([('judge',reason),('judge','ok'),('local','ok')])[0]==['judge','local']
    for reason in ('blocker','breach','unknown-stop'):
        events = [('caller',reason),('local','ok')]
        assert len(script(events)[0])==(2 if reason=='blocker' else 1)
        assert len(script(events,True)[0])==1
    assert script([('caller','native-retry')])==(['caller'],['caller','caller'])
    # Only an explicitly approved transient whole-trial retry may consume the second slot.
    for reason in ('transient','behavior','violation','quota','expired'):
        for limit in (1,2):
            attempts = ['first']
            if reason=='transient' and len(attempts)<limit: attempts.append('replacement')
            assert (len(attempts)==2)==(limit==2 and reason=='transient')
    print('route pauses, retry scopes and stop paths: simulated only')


def reuse():
    scope = {(case,'shared-v1','revision-a') for case in range(100)}
    changed = (scope-{(1,'shared-v1','revision-a')})|{(1,'shared-v1','revision-b')}
    drift = {(case,'shared-v2','revision-a') for case in range(100)}
    assert len(scope & changed)==99 and not (scope & drift)
    # Duplicate reference and second grade must not enlarge the evidence set.
    observations = {1:[0,3,3],2:None}
    grades = {(i,'v1'):None if v is None else v[:2]==[0,3] for i,v in observations.items()}
    for i in [1,2,1]:
        v = observations[i]
        grades[i,'v2'] = None if v is None else v==[0,3,7]
    assert grades=={(1,'v1'):True,(1,'v2'):False,(2,'v1'):None,(2,'v2'):None}
    assert len(set(i for i,_ in grades))==2
    print('99 compatible after local change, 0 after shared drift; old grade retained, missing still unknown')


if __name__=='__main__':
    with TemporaryDirectory() as tmp:
        for check in (race,preflight,recovery): check(Path(tmp))
    reuse()
