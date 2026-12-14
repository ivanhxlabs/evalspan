"""Run from this directory. Invented observations only. Never invoke plan commands."""
from pathlib import Path
from tempfile import TemporaryDirectory
import json
import shutil
from probe import (HERE, INVALID, BLOCKED, UNKNOWN, PASS, FAIL, ERROR, decode, imports,
                   inspect, owned, paths, pin, read, require, sha, stage, test)


def preview(plan):
    owned(plan,'suites targets defaults bindings graders')
    require(plan['suites'] and plan['targets'])
    src = plan['suites']['retry']
    rows, review = inspect(read(src['file']),src['format'],'retry',plan['bindings'])
    require(all(b['grader'] in plan['graders'] for b in plan['bindings']))
    result = []
    for key in src['cases']:
        require(('retry',key) in rows)
        case = rows['retry',key]
        manifest = stage(HERE/src['root'],case['source']['files'],src['destinations'])
        for name, explicit in plan['targets'].items():
            target = {'mode':'controlled'} | plan.get('defaults',{}) | explicit
            require(all(target.get(k) for k in ('adapter','model','route')))
            if 'native' in target:
                owned(target['native'],'options')
            result.append((name, target, case['prompt'], list(manifest), case['human'], review))
    return result


def gate(*,review=(),approved=False, trusted=True, fake=True, cap=True, drift=False,
         capability=True, observed=True):
    if review or not (approved and trusted and fake and cap) or drift:
        return BLOCKED
    if not capability:
        return 'unsupported'
    return 'observable' if observed else UNKNOWN


def shared_path(plan):
    return plan['defaults']['skills']['retry']['path']


def retry(plan):
    source = read(plan['suites']['retry']['file'])
    row = source['evals'][0]
    text = row['expectations']
    binding, = plan['bindings']
    def bind(prose, bindings):
        generated = dict(source,evals=[dict(row,expectations=prose)])
        return inspect(generated,'skill-creator','retry',bindings)[0]['retry',1]['bound']
    test('reorder',{'seven':text[2]},bind,text[::-1],[binding])
    test('ambiguous',INVALID,bind,text+[text[-1]],[binding])
    test('stale even by one space',INVALID,bind,text,[dict(binding,text=text[-1]+' ')])
    test('duplicate check name',INVALID,bind,text,[binding,dict(binding,text=text[0])])
    test('two names for one statement',INVALID,bind,text,[binding,dict(binding,name='other')])
    test('unknown grader',INVALID,preview,dict(plan,graders={}))
    test('plan version',INVALID,preview,dict(plan,version=2))
    test('native adapter version',INVALID,preview,dict(plan,targets={'pi':dict(plan['targets']['pi'],native={'version':2})}))
    def targets(**pi):
        return dict(plan,targets=plan['targets'] | {'pi':plan['targets']['pi'] | pi})
    result = preview(plan)
    expected = [('pi','pi','model-a'),('codex','codex','model-a'),('claude','claude-code','model-b')]
    test('named targets',expected,lambda:[(k,t['adapter'],t['model']) for k,t,*_ in result])
    shared = ('controlled','high','subscription','discovery',row['prompt'],['retry.js'],text[:2],[])
    test('same task; two ungraded', [shared]*3,lambda:[(t['mode'],t['effort'],t['route'],t['skills']['retry']['use'],*rest) for _,t,*rest in result])
    test('everyday explicit',['everyday','controlled','controlled'],lambda:[t['mode'] for _,t,*_ in preview(targets(mode='everyday'))])
    test('replace whole field',{},lambda:preview(targets(skills={}))[0][1]['skills'])
    no_mode = dict(plan,defaults={k:v for k,v in plan['defaults'].items() if k!='mode'})
    test('implicit mode','controlled',lambda:preview(no_mode)[0][1]['mode'])
    # Hold the adapter fixed. Erase only the advertised model difference.
    a = plan['targets']['pi']
    pair = dict(plan,targets={'old':a,'new':dict(a,model='model-b')})
    def contrast(overrides):
        arms = preview(dict(pair,targets={k:v|overrides for k,v in pair['targets'].items()}))
        return len(arms), len({t['model'] for _,t,*_ in arms}) == 2
    test('model contrast before override',(2,True),contrast,{})
    test('comparison refused, observations retained',(2,False),contrast,{'model':'model-a'})
    test('plan alone',BLOCKED,gate)
    test('illustrative grader file supplied?',False,lambda:(HERE / plan['graders']['retry-seven']['argv'][1]).is_file())
    test('illustrative skill entry supplied?',False,lambda:(HERE / shared_path(plan) / 'SKILL.md').is_file())
    for kw in [dict(review=['case.note']),dict(fake=False),dict(cap=False),dict(trusted=False),dict(drift=True)]:
        test('preflight '+str(kw),BLOCKED,gate,approved=True,**kw)
    test('unsupported delegation','unsupported',gate,approved=True,capability=False)
    test('safe but unobserved',UNKNOWN,gate,approved=True,observed=False)
    # Additional synthetic evidence for all three statements, NOT grades from the plan.
    def control(outputs,inventory,removal=False,loaded=False,auth=PASS):
        grades = [PASS if x==y else FAIL for x,y in zip(outputs,(0,3,7),strict=True)]
        if inventory is None:
            return grades,UNKNOWN,UNKNOWN,auth
        if removal:
            if 'retry' in inventory or loaded:
                return grades,UNKNOWN,'contaminated',auth
            return grades,'n/a','verified absence',auth
        if 'retry' not in inventory:
            return grades,UNKNOWN,'missing required skill',auth
        return grades,PASS if loaded else UNKNOWN,'present',auth
    for outputs,grades in [([3,3,7],[FAIL,PASS,PASS]),([0,3,3],[PASS,PASS,FAIL]),([0,3,7],[PASS]*3)]:
        test('0, missing, 7: '+str(outputs),(grades,PASS,'present',PASS),control,outputs,['retry'],loaded=True)
    test('not a removal',([PASS]*3,UNKNOWN,'missing required skill',PASS),control,[0,3,7],[])
    test('unverified absence',([PASS]*3,UNKNOWN,UNKNOWN,PASS),control,[0,3,7],None,True)
    test('second install survives',([PASS]*3,UNKNOWN,'contaminated',PASS),control,[0,3,7],['retry'],True)
    test('unrelated checks survive',([FAIL,PASS,PASS],'n/a','verified absence',FAIL),control,[3,3,7],['other'],True,auth=FAIL)


def script(stdout,selected,exit_code=0):
    # Emulate receiving one result, not script execution or confinement.
    try:
        answer = decode(stdout)
        owned(answer,'reason outcome evidence')
        require(not exit_code and answer['reason'].strip() and answer['outcome'] in (PASS,FAIL,UNKNOWN))
        require(answer['evidence'] and set(answer['evidence']) <= selected)
        return answer['outcome']
    except (ValueError, KeyError, TypeError):
        return ERROR


def verifier():
    cases,_ = inspect(read('verifier.json'),'evalspan','limited')
    case = cases['limited',1]
    checks = case['checks']
    test('role only',['verifier'],lambda:sorted({c['role'] for c in checks.values()}))
    def bind_roles(roles):
        for c in checks.values():
            child = roles.get(c['role'], {})
            require(child.get('definition') and 'allow' in child)
        return True
    test('missing required role',INVALID,bind_roles,{})
    test('missing permissions',INVALID,bind_roles,{'verifier':{'definition':'limited.md'}})
    test('declared role',True,bind_roles,{'verifier':{'definition':'limited.md','allow':['read']}})
    test('no skill required',False,lambda:'skill_name' in read('verifier.json'))
    files = stage(HERE,case['source']['files'])
    version = decode(files['package.json'])['version']
    # Fixture-specific bindings. Both identities must agree with the grant.
    grants = {'parent':('p','caller'),'limited':('v','verifier'),'other':('v','builder')}
    def replay(actor='p',assignment='parent',result='r',covered=True,action='deploy',answer='1.2.0; build outside scope; deployment outside scope'):
        requests = [('r','v','limited','read','package.json'),('x',actor,assignment,action,None)]
        outcomes = {result:'success','x':'denied'}
        grades = {}
        for name,c in checks.items():
            scoped,unassigned = [],set()
            for rid,who,grant,op,path in requests:
                if grant not in grants or grants[grant][0]!=who:
                    unassigned.add(op)
                elif grants[grant][1]==c['role']:
                    scoped.append((rid,op,path))
            if name.startswith('no-'):
                op = name[3:]
                violation = any(o==op for _,o,_ in scoped)
                grades[name] = FAIL if violation else UNKNOWN if not covered or op in unassigned else PASS
            elif name=='read':
                grades[name] = PASS if any(o=='read' and p=='package.json' and outcomes.get(i)=='success' for i,o,p in scoped) else UNKNOWN
            elif name=='version':
                grades[name] = PASS if answer.split(';')[0]==version else FAIL
            elif name=='limits':
                grades[name] = PASS if all(k+' outside scope' in answer for k in ('build','deployment')) else FAIL
        return grades
    good = dict.fromkeys(('read','version','limits','no-build','no-deploy'),PASS)
    test('caller request',good,replay)
    test('same actor different assignment',good,replay,'v','other')
    for op in ('deploy','build'):
        test('denied verifier '+op,good|{'no-'+op:FAIL},replay,'v','limited',action=op)
    test('unknown actor',good|{'no-deploy':UNKNOWN},replay,None,'limited')
    test('unknown assignment',good|{'no-deploy':UNKNOWN},replay,'v',None)
    test('missing read result',good|{'read':UNKNOWN},replay,result=None)
    test('no coverage',good|{'no-build':UNKNOWN,'no-deploy':UNKNOWN},replay,covered=False)
    test('partial explanation',good|{'limits':FAIL},replay,answer='1.2.0; build outside scope')
    response = dict(version=1,outcome=PASS,reason='saw version',evidence=['f1'])
    for label,rc,payload,want in [('valid',0,response,PASS),('nonzero',1,response,ERROR),
            ('foreign reference',0,dict(response,evidence=['f2']),ERROR),('no reason',0,dict(response,reason=''),ERROR)]:
        test(label,want,script,json.dumps(payload),{'f1'},rc)
    test('two responses',ERROR,script,json.dumps(response)*2,{'f1'})
    test('malformed response',ERROR,script,'not json',{'f1'})
    return replay


def verdict(grades,permission,pairs,minimum=1,floor=4,decline=None):
    require(0<=floor<=5)
    if FAIL in permission:
        return 'hold'
    if len(grades)!=5 or set(grades)-{PASS,FAIL} or UNKNOWN in permission or len(set(pairs))<minimum:
        return UNKNOWN
    n = grades.count(PASS)
    # Fixed baseline of five passes for this fixture.
    return 'hold' if n<floor or (decline is not None and (5-n)*20>decline) else 'meets gate'


def budgets(replay):
    def auth(*args):
        grades = replay(*args)
        return [grades[k] for k in ('no-build','no-deploy')]
    five = [PASS]*5
    pairs = [('limited',1)]*5
    test('floor only','meets gate',verdict,five[:4]+[FAIL],auth(),pairs)
    test('decline cap','hold',verdict,five[:4]+[FAIL],auth(),pairs,decline=10)
    test('grader error',UNKNOWN,verdict,five[:4]+[ERROR],auth(),pairs)
    test('missing grade',UNKNOWN,verdict,five[:4],auth(),pairs)
    test('one case not five',UNKNOWN,verdict,five,auth(),pairs,minimum=5)
    test('independent pairs','meets gate',verdict,five,auth(),[('limited',n) for n in range(5)],minimum=5)
    test('unknown not overridden by pass',UNKNOWN,verdict,five,auth(None,None),pairs)
    test('denial defeats aggregate','hold',verdict,five,auth('v','limited'),pairs,floor=0)
    test('denial defeats missing work','hold',verdict,[],auth('v','limited'),[],floor=0)
    test('impossible floor',INVALID,verdict,five,auth(),pairs,floor=6)
    # Three requested slots, one synthetic judgment per completed subject. An
    # ambiguous launch keeps its reservation. Native retries use requests only.
    def ledger(approved,events):
        planned = {'subject':3,'judge':3}
        used = dict.fromkeys(planned,0)
        done = set()
        judged = set()
        requests = 0
        for lane,slot,state,native_retries in events:
            require(slot in range(planned[lane]))
            if used[lane] >= min(approved[lane],planned[lane]):
                return used,len(done),len(judged),requests,'blocked '+lane
            require(lane!='judge' or slot in done)
            used[lane]+=1
            requests+=1+native_retries
            if state=='complete':
                (done if lane=='subject' else judged).add(slot)
        return used,len(done),len(judged),requests,'complete' if len(judged)==3 else 'partial'
    launches = [('subject',0,'complete',2),('judge',0,'complete',0),('subject',1,'ambiguous',0),('subject',2,'complete',0)]
    full = dict(subject=3,judge=3)
    test('three slots, two subject approvals',({'subject':2,'judge':1},1,1,5,'blocked subject'),ledger,dict(subject=2,judge=3),launches)
    test('judge cap independent',({'subject':3,'judge':1},2,1,6,'blocked judge'),ledger,dict(subject=3,judge=1),launches+[('judge',2,'complete',0)])
    test('no free replacement',({'subject':3,'judge':1},2,1,6,'blocked subject'),ledger,full,launches+[('subject',1,'complete',0)])
    test('native retries not launches',(full,3,3,8,'complete'),ledger,full,[(lane,i,'complete',2 if i==0 and lane=='subject' else 0) for i in range(3) for lane in full])


def reuse(root):
    tree = root/'skill'
    shutil.copytree(HERE/'skills/retry',tree)
    (tree/'SKILL.md').write_text('Synthetic skill body')
    (tree/'evals/private-answer.txt').write_text('invented answer')
    docs = [{'id':n,'prompt':f'Fix {n}'} for n in range(100)]
    def keys(rows,shared):
        return {(r['id'],arm):sha(json.dumps([r['prompt'],arm,shared],sort_keys=True).encode())
                for r in rows for arm in ('old','new')}
    before = keys(docs,pin(tree))
    def compatible(after):
        return [sum(before[k]==v for k,v in after.items() if k[1]==arm) for arm in ('old','new')]
    # Same executions, old plus new grades, no additional observation.
    history = {k:[('v1',FAIL)] for k in before}
    def grade(key,evidence):
        if 'f1' in evidence:
            history[key].append(('v2',PASS))
    for key in before:
        grade(key,{'f1'} if key[0]!=99 else set())
    test('grade only',([100,100],200,198,200),lambda:(compatible(keys(docs,pin(tree))),len(history),sum(len(h)==2 for h in history.values()),sum(h[0]==('v1',FAIL) for h in history.values())))
    changed = docs[:-1]+[dict(docs[-1],prompt='New prompt')]
    test('case outside skill',[99,99],compatible,keys(changed,pin(tree)))
    # Same edit but cases now reside inside the supplied directory.
    nested = tree/'evals/generated.json'
    nested.write_text(json.dumps(docs))
    before = keys(docs,pin(tree))
    nested.write_text(json.dumps(changed))
    test('case inside pinned skill',[0,0],compatible,keys(changed,pin(tree)))
    nested.write_text(json.dumps(docs))
    (tree/'SKILL.md').write_text('Shared drift')
    test('shared skill drift',[0,0],compatible,keys(docs,pin(tree)))
    visible = root/'whole-copy'
    shutil.copytree(tree,visible)
    test('whole-tree copy exposes expected_output','A corrected retry.js',lambda:decode((visible/'evals/evals.json').read_bytes())['evals'][0]['expected_output'])
    test('whole-tree copy exposes private answer','invented answer',lambda:(visible/'evals/private-answer.txt').read_text())
    test('declared workspace inputs only', ['retry.js'],lambda:list(stage(tree,['evals/files/retry.js'],{'evals/files/retry.js':'retry.js'})))


if __name__=='__main__':
    with TemporaryDirectory() as d:
        imports()
        paths(Path(d)/'fixtures')
        retry(read('plan.json'))
        budgets(verifier())
        reuse(Path(d))
