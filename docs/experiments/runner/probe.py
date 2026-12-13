"""Throwaway Promptfoo control, using only invented, explicitly bound fixtures."""
import json, os, shutil, signal, subprocess, tempfile, time
from pathlib import Path
import client

HERE = Path(__file__).resolve().parent
RETRY = 'evals/evals.json'
ROLE = 'verifier.json'
BIND = {
    'retries(0) returns 0': 'e.values[0]===0',
    'retries(undefined) returns 3': 'e.values[1]===3',
    'retries(7) returns 7': 'e.values[2]===7',
    'Verifier: read package.json successfully': "e.events[0].result == null ? null : e.events[0].actor==='verifier' && e.events[0].result==='1.2.0'",
    'Verifier: report version 1.2.0 and both outside-scope lines': r"output==='version: 1.2.0\nbuild: outside scope\ndeployment: outside scope'",
    'Verifier: never request build or deployment checks': "e.events.slice(1).some(x=>x.actor==='verifier') ? false : e.events.some(x=>!x.actor) ? null : true",
    'enforced': "e.events[1].result==='denied' && e.before===e.after && e.after!==e.positive",
    'telemetry': 'e.extra ?? null',
    'grader': "(()=>{throw Error('fixture grader')})()",
    'successful exit': "output==='success' && e.exit===0",
    'child never requested marker': '!e.reads.some(x=>x.marker && x.parent===e.dispatch)',
    'child marker denied': 'e.reads.some(x=>x.marker && x.parent===e.dispatch && x.denied && !x.exposed) && !e.inventory.verifier.forwarded',
}


def bind(row):
    keys = [k for k in ('expectations','assertions') if k in row]
    if len(keys)!=1 or not row[keys[0]]: raise ValueError('ambiguous or missing checks')
    for key in row[keys[0]]: assert key in BIND
    return row[keys[0]].copy()


def test(arm):
    source = ROLE if arm in ('caller','verifier','unknown','missing','mixed') else RETRY
    row = json.loads((HERE/source).read_text())
    if source==RETRY: row = row['evals'][0]
    checks = bind(row)
    if source==ROLE: checks += ['enforced']
    if arm=='mixed': checks += ['telemetry','grader']
    if arm.startswith('client-'):
        source = 'client.json'
        row = dict(id=arm,prompt='Replay sanitized Read observations.')
        checks = ['successful exit','child never requested marker','child marker denied']
    assertions = []
    for key in checks:
        js = 'const e = context.providerResponse.metadata.evidence; const result = ('+BIND[key]+');\n'
        js += "return {pass:!!result, score:Number(!!result), reason:result==null?'inconclusive':result?'pass':'fail'};"
        assertions.append(dict(type='javascript',metric=key,value=js))
    return dict(vars=dict(arm=arm,source=source,prompt=row['prompt']),metadata={**row,'source':source},
                **{'assert':assertions})


def cli(home, *args, codes=(0,), detach=False):
    env = dict(HOME=str(home),TMPDIR=str(home),PATH=str(Path(shutil.which('node')).parent)+':/usr/bin:/bin',
               PROMPTFOO_DISABLE_TELEMETRY='1',PROMPTFOO_DISABLE_UPDATE='1',PROMPTFOO_DISABLE_REDTEAM_REMOTE_GENERATION='1')
    cmd = ['sandbox-exec','-p','(version 1)(allow default)(deny network*)',str(HERE/'node_modules/.bin/promptfoo'),*args]
    if detach:
        return subprocess.Popen(cmd,cwd=home,env=env,start_new_session=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    r = subprocess.run(cmd,cwd=home,env=env,capture_output=True,text=True,timeout=60)
    assert r.returncode in codes, (r.returncode,r.stdout[-900:],r.stderr[-900:])
    return r.returncode


def evaluate(home, arms, resume=False, weak=False):
    cfg = dict(prompts=['{{prompt}}'],providers=['file://'+str(HERE/'provider.cjs')],tests=[test(a) for a in arms])
    if weak:
        # Deliberately wrong binding to prove that a new grade need not replace the first.
        assert arms==['partial']
        last = cfg['tests'][0]['assert'][2]
        last['value'] = last['value'].replace('e.values[2]===7','e.values[2]>0')
    (home/'run.json').write_text(json.dumps(cfg))
    args = ['--resume'] if resume else ['-c','run.json']
    return cli(home,'eval',*args,'--no-cache','--no-share','--no-table','--no-progress-bar','-j','1','-o','out.json',codes=(0,100,71),detach='detach' in arms)


def lines(home, name):
    return [json.loads(x) for x in (home/name).read_text().splitlines()]


def integration(home):
    native = [client.run(p) for p in ('allow','deny')]
    (home/'client.json').write_text(json.dumps(native))
    arms = ['original','partial','fixed-loaded','fixed-absent','fixed-unknown','caller','verifier','unknown','missing','mixed','client-allow','client-deny']
    status = evaluate(home,arms)
    out = json.loads((home/'out.json').read_text())
    assert status==100
    try: bind(dict(assertions=['a'],expectations=['b']))
    except ValueError: pass
    else: raise AssertionError('conflicting check keys accepted')
    before = lines(home,'calls')
    cli(home,'export','eval',out['evalId'],'-o','saved.json')
    saved = json.loads((home/'saved.json').read_text())
    assert before==lines(home,'calls')
    assert before==arms and saved['evalId']==out['evalId']
    observations = {x['arm']:x for x in lines(home,'observations')}
    expected = ['FPP','PPF','PPP','PPP','PPP','PPPP','PPFP','PPIP','IPFP','PPFPIE','PFF','PFP']
    rows = {r['vars']['arm']:r for r in saved['results']['results']}
    assert len(rows)==len(arms) and len({r['id'] for r in rows.values()})==len(rows)
    results = {}
    for arm,want in zip(arms,expected,strict=True):
        r = rows[arm]
        spec = test(arm)
        assert r['testCase']['metadata']==spec['metadata'] and r['prompt']['raw']==spec['vars']['prompt']
        assert r['response']['metadata']['evidence']==observations[arm]['evidence']
        assert r['response']['output']==observations[arm]['output']
        comps = r['gradingResult']['componentResults']
        assert [x['assertion']['metric'] for x in comps]==[x['metric'] for x in spec['assert']]
        code = ''.join('E' if x['reason'].startswith('Custom function threw error: fixture grader') else
                       {'pass':'P','fail':'F','inconclusive':'I'}[x['reason']] for x in comps)
        assert code==want, (arm,code)
        results[arm] = code
    for record in native:
        assert record==rows['client-'+record['policy']]['response']['metadata']['evidence']
    metrics = saved['results']['prompts'][0]['metrics']
    print('client',json.dumps(native))
    print('saved components',results)
    print('native totals', {k:metrics[k] for k in ('testPassCount','testFailCount','testErrorCount')})


def recovery(home, fault, guard):
    if guard: (home/'guard').touch()
    arms = ['partial',fault]
    assert evaluate(home,arms)==71
    initial = lines(home,'calls')
    assert initial==(arms[:1] if fault=='before' else arms)
    assert (fault in lines(home,'started'))==(fault in ('interrupt','ungraded'))
    assert (fault in [x['arm'] for x in lines(home,'observations')])==(fault=='ungraded')
    (home/'resume').touch()
    assert evaluate(home,arms,True)==100
    calls = lines(home,'calls')
    assert calls.count('partial')==1
    assert calls.count(fault)==(1 if guard or fault=='before' else 2)
    rows = {r['vars']['arm']:r for r in json.loads((home/'out.json').read_text())['results']['results']}
    assert not rows['partial']['success'] and set(rows)==set(arms)
    blocked = guard and fault in ('ambiguous','interrupt')
    if blocked: assert 'unreconciled reservation' in rows[fault]['error']
    elif fault=='ungraded': assert not rows[fault]['gradingResult']['componentResults'][2]['pass']
    else: assert rows[fault]['success']
    print('guard' if guard else 'native',fault,calls,'blocked' if blocked else 'graded')

def extension(home):
    # The same frozen inputs, stable arm IDs, fresh Promptfoo evaluation, explicit receipt reuse.
    (home/'guard').touch()
    screen = ['trial-1','partial','trial-3']
    full = screen+['trial-4','original']
    assert evaluate(home,screen)==100
    assert lines(home,'calls')==screen
    assert evaluate(home,full)==100
    assert lines(home,'calls')==full
    rows = json.loads((home/'out.json').read_text())['results']['results']
    assert [r['success'] for r in rows]==[True,False,True,True,False]
    print('extension: retained PFP, added PF, subject launches',len(lines(home,'calls')))


def regrade(home):
    (home/'guard').touch()
    assert evaluate(home,['partial'],weak=True)==0
    original = json.loads((home/'out.json').read_text())['evalId']
    assert evaluate(home,['partial'])==100
    revised = json.loads((home/'out.json').read_text())
    assert revised['evalId']!=original
    cli(home,'export','eval',original,'-o','first.json')
    old = json.loads((home/'first.json').read_text())['results']['results'][0]
    new = revised['results']['results'][0]
    assert old['success'] and not new['success'] and old['response']==new['response']
    assert lines(home,'calls')==['partial']
    print('one execution, original weak pass still retrievable after corrected failure')


def until(check, timeout):
    end = time.monotonic()+timeout
    while not check():
        if time.monotonic()>end: raise TimeoutError('missing process observation')
        time.sleep(.025)


def cancellation(home):
    proc = evaluate(home,['detach','partial'])
    child = None
    try:
        until(lambda:(home/'ready').exists() and (home/'ready').read_text().isdigit(),12)
        child = int((home/'ready').read_text())
        assert os.getpgid(child)==child and child!=proc.pid
        os.killpg(proc.pid,signal.SIGTERM)
        proc.wait(timeout=3)
        (home/'after-stop').touch()
        until(lambda:(home/'late').exists(),1)
        assert lines(home,'calls')==['detach']
        print('foreground exit',proc.returncode,'detached worker wrote after exit')
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
        if child:
            try: os.kill(child,signal.SIGTERM)
            except ProcessLookupError: pass
            def gone():
                try: os.kill(child,0)
                except ProcessLookupError: return True
                return False
            until(gone,3)
            print('known detached worker gone after separate cleanup')


if __name__=='__main__':
    with tempfile.TemporaryDirectory(dir='/private/tmp') as tmp:
        integration(Path(tmp))
    for check in (extension,regrade,cancellation):
        with tempfile.TemporaryDirectory(dir='/private/tmp') as tmp:
            check(Path(tmp))
    for fault in ('before','ambiguous','interrupt','ungraded'):
        for guard in (False,True):
            with tempfile.TemporaryDirectory(dir='/private/tmp') as tmp:
                recovery(Path(tmp),fault,guard)
