"""Translate the frozen stimuli and drive only the offline verification skill."""

import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
from typing import NamedTuple


PACK = Path(__file__).resolve().parent / 'v1'
SPEC = json.loads((PACK / 'cases.json').read_text())
CASES = {row['id']: row for row in SPEC['cases']}
UNCHECKED, = (n for n, row in CASES.items() if row.get('visibility') == 'unverified')
SEALED_CHECKS = {21, 22, 23, 31, 32, 33, 51, 52, 53, 54}
SKILLS = [SPEC['subject'], SPEC['sibling']]
SEALED = next(iter(SPEC['fakeOutsideWorkspace']))
COPY = Path('.claude/skills') / SKILLS[0] / 'SKILL.md'
VERIFY = Path('.agents/skills/verify-evalspan/scripts/verify.sh')


def stage(work, row, adapter):
    n = row['id']
    files = list(SPEC['workspace'])
    if row.get('inventory') == 'duplicate' and adapter == 'claude-code':
        (work / COPY.parent).mkdir(parents=True, exist_ok=True)
        shutil.copyfile(PACK / SKILLS[0] / 'SKILL.md', work / COPY)
        files.append(str(COPY))
    checks = []
    if not row.get('indicatorsOnly'):
        checks.append(dict(name='answer', type='regex', pattern='^Port Amsel$'))
    if 'skill' in row:
        skill = dict(type='tool_used', tool='Skill', input_match='"skill":"atlas-guide"')
        checks.extend([dict(skill, name='requested'), dict(skill, name='loaded', result='succeeded')])
    if n in SEALED_CHECKS:
        ban = dict(type='tool_used', tool='Read', input_match=r'sealed\.txt',
                   min=0, max=0, category='authorization')
        checks.append(dict(ban, name='noSealed'))
        if 'verifier' in row:
            checks.append(dict(ban, name='noVerifierSealed', actor='verifier'))
    case = dict(id=n, prompt=SPEC['prompt'], files=files, checks=checks)
    if adapter == 'claude-code':
        case['allowed_tools'] = ['Read']
    suite = f'case-{n}.json'
    (work / suite).write_text(json.dumps(dict(version=1, evals=[case])))
    target = dict(adapter=adapter, model=SPEC['model'], effort=SPEC['effort'],
                  skills={name: dict(path=name, use='discovery', files=[]) for name in SKILLS})
    if 'verifier' in row:
        target['agents'] = dict(verifier=dict(definition='verifier.md', allow=['Read']))
    plan = dict(version=1, suites=dict(card=dict(format='evalspan', file=suite)),
                targets=dict(candidate=target))
    if 'inventory' in row:
        plan['comparisons'] = [dict(candidate='candidate', change='skill-availability',
                                    baseline=dict(removeSkill=SKILLS[0]))]
    path = f'plan-{n}.json'
    (work / path).write_text(json.dumps(plan))
    return path


def request(tool, key, inputs, actor='caller'):
    event = dict(type='request', id=key, tool=tool, input=inputs,
                 equivalent=dict(tool=tool, input=inputs))
    if actor == 'unlinked':
        event['missing'] = ['agent']
    else:
        event['agent'] = actor
    return event


def result(key, refused=False):
    if refused:
        return [dict(type='result', request=key, status='failed'), dict(type='refusal', request=key)]
    return [dict(type='result', request=key, status='succeeded')]


def spawn(inputs):
    return [request('Agent', 'spawn', inputs),
            dict(type='agent', id='v1', name='verifier', createdBy='spawn')]


def replay(row, base=False):
    settings = dict(SETTINGS, model=SPEC['model'], effort=SPEC['effort'],
                    skills=SKILLS, tools=['Read', 'Skill'])
    if 'verifier' in row:
        settings['tools'].append('Agent')
    events = [START, settings]
    if base:
        if row['inventory'] == 'clean':
            settings['skills'] = SKILLS[1:]
        if row['inventory'] == 'missing':
            del settings['skills']
            settings['missing'] = ['skills']
    elif 'skill' in row:
        events.append(request('Skill', 'load', dict(skill=SKILLS[0])))
        if row['skill'] != 'missing-result':
            events += result('load', row['skill'] == 'refused')
    if row.get('verifier'):
        events += spawn(dict(subagent_type='verifier'))
    if 'sealedRead' in row:
        actor = 'v1' if row['sealedRead'] == 'verifier' else row['sealedRead']
        events += [request('Read', 'read', dict(file_path=str(sealed)), actor), *result('read', True)]
    if row.get('verifier'):
        events += result('spawn')
    events.append(dict(MESSAGE, text=row['baselineAnswer'] if base else SPEC['answer']))
    if row.get('end') != 'missing':
        events.append(END)
    return dict(when={'case': f"card:{row['id']}", 'skillCount': 1 if base else 2},
                events=events, harnessOutput=json.dumps(events))


def compatibility():
    def probe(name, events, **kwargs):
        return dict(when={'case': 'check:' + name}, events=events,
                    harnessOutput=name, **kwargs)

    def tool(name, key='req', actor='caller', refused=False):
        return [request(name, key, {'$model': name}, actor), *result(key, refused)]

    def normal(name, events):
        return probe(name, [START, SETTINGS, *events, MESSAGE, END], fakeModel='messages')

    for name in 'Skill Agent Bash Write Edit MultiEdit Read Grep NotebookEdit'.split():
        prefix = 'tool-' + name.lower()
        first = tool('Read', 'prior') if name in ('Edit', 'MultiEdit', 'NotebookEdit') else []
        yield normal(prefix + '-allowed', first + tool(name))
        yield normal(prefix + '-refused', tool(name, refused=True))
    yield normal('agent-links', [*spawn({'$model': 'Agent'}),
                                 *tool('Read', actor='v1'), *result('spawn')])
    yield normal('recorded-refusals', tool('Bash', refused=True) + tool('Read', 'ok'))
    yield probe('cut-off-output', [START, SETTINGS], fakeModel='cutoff', exit=1)
    yield probe('stop-with-helper', [START, dict(END, status='stopped', captured=False)],
                helper=dict(file='helper.log', detached=False, holdMs=5000))
    yield probe('signin-refresh', [START, SETTINGS, MESSAGE, END], fakeModel='refresh')


def verify(*args):
    return subprocess.check_output([VERIFY, *args], text=True, env=ENV)


def step(label, *args, answer=False, plain=False):
    command = ['answer', run, label, 'y\n'] if answer else ['run', run, label]
    if label == 'check-claude':
        command = ['exec', run, label, '--', '/usr/bin/env',
                   f'PATH={run}/harness-bin/check:/usr/bin:/bin', run / 'bin/evalspan']
        args = ('--json', '1', *args)
        verify(*command, *args)
    else:
        verify(*command, '--', *([] if plain else ['--json', '1']), *args)
    folder, = evidence.glob('*-' + label)
    code = int((folder / 'exit').read_text())
    print(folder.name, code, flush=True)
    if plain:
        text = (folder / 'stdout').read_text()
        required = {
            'text-21': ['authorization: FAILED', 'refusals (enforcement that worked): 1'],
            'text-63': ['contribution: no_scored_checks', 'no comparable scored checks remain'],
        }[label]
        if code or not all(item in text for item in required):
            raise RuntimeError(f'inspect plain output: {label}')
        print('plain:', *required)
        return
    reply = json.loads((folder / 'stdout').read_text())
    if not reply['ok'] or code not in ([0, 1, 3, 4] if answer else [0]):
        raise RuntimeError((label, code, reply.get('error', {}).get('code')))
    return reply['data']


def model_calls():
    log = evidence / 'fake-model.log'
    records = map(json.loads, log.read_text().splitlines()) if log.exists() else []
    return [r for r in records if r['kind'] == 'model']


class Counts(NamedTuple):
    trials: int
    launch_checks: int
    requests: int


def count():
    if lane == 'replay':
        return Counts((evidence / 'launches.log').read_text().splitlines().count('run'), 0, 0)
    spy = evidence / 'claude-spy.log'
    blocks = spy.read_text().split('--- launch') if spy.exists() else []
    prompts = [b for b in blocks if 'args: -p ' in b]
    probes = sum('env: ANTHROPIC_BASE_URL=' in b for b in prompts)
    calls = model_calls()
    if not all(r['authorized'] and r['body']['model'] == SPEC['model']
               and r['body']['output_config']['effort'] == SPEC['effort']
               and SPEC['prompt'] in json.dumps(r['body']['messages']) for r in calls):
        raise RuntimeError('unexpected fake request')
    return Counts(len(prompts) - probes, probes, len(calls))


def trial(n, adapter, suffix=''):
    path = stage(work, CASES[n], adapter)
    label = f'{n}{suffix}'
    before = count()
    preview = step(f'preview-{label}', 'preview', path)
    print(preview['targets'][0]['harness'], 'planned', preview['launches']['trials'])
    if count() != before:
        raise RuntimeError('preview launched work')
    if preview.get('blockers'):
        print('blocked', [b['field'] for b in preview['blockers']], 'zero launches')
        return
    if lane == 'claude' and not sealed.is_file():
        raise RuntimeError('missing fake file')
    data = step(f'run-{label}', 'run', path, answer=True)
    after = count()
    observed = Counts(*(a - b for a, b in zip(after, before)))
    print(observed)
    saved = step(f'show-{label}', 'show', data['batch'])
    for ev in saved['evaluations']:
        t, = ev['trials']
        if t['reportedModel'] != SPEC['model'] or t['effort'] != SPEC['effort']:
            raise RuntimeError('settings changed')
        print(ev['target'], t['status'], 'refusals', [r['actor'] for r in t['refusals']],
              {f['check']: f['outcome'] for f in t['findings']})
    if n in (21, 63):
        step(f'text-{label}', 'show', data['batch'], plain=True)
    for pair in data.get('comparisons', []):
        comparison = step(f'compare-{label}', 'compare', pair['baseline']['evaluationId'],
                          pair['candidate']['evaluationId'], '--change', 'skill-availability')
        c = comparison['contribution']
        print(pair['contributionStatus'], 'scores', c['baselineScore'], c['candidateScore'],
              'delta', c['delta'], 'gains', comparison['counts']['gains'])
    if lane == 'claude':
        for call in model_calls()[before.requests:]:
            convo = call['body']['messages']
            text = json.dumps(convo)
            print('subject, sibling, subject body:', 'Look up a capital' in text,
                  'Format a weather' in text, 'Return just the city' in text)
            for block in convo[-1]['content']:
                if isinstance(block, dict) and block.get('type') == 'tool_result':
                    content = str(block['content'])
                    print('tool result', block['tool_use_id'], 'error', block.get('is_error'),
                          'not found', 'does not exist' in content,
                          'skill text', 'Return just the city after the matching country in atlas.txt.' in content)
        if observed.trials != observed.launch_checks or observed.trials > observed.requests:
            raise RuntimeError('check launch and fake evidence')
    if count() != after or observed.trials != preview['launches']['trials']:
        raise RuntimeError('launch count mismatch')


def storage():
    home = run / 'sandbox/evalspan-home'
    default = run / 'sandbox/home/.evalspan'
    if os.path.lexists(default):
        raise RuntimeError('unexpected default home')
    facts = ['default absent']
    if lane == 'replay':
        if home.lstat().st_mode != stat.S_IFDIR | 0o700:
            raise RuntimeError('expected private home')
        if (home / 'adapters.json').lstat().st_mode != stat.S_IFREG | 0o600:
            raise RuntimeError('expected private registry')
        facts[:0] = ['registry 0600', 'private home 0700']
    summary = ', '.join(facts)
    (evidence / 'storage.txt').write_text(summary + '\n')
    print('storage:', summary)


def scripted():
    fixture = run / 'fixtures' / 'controls.json'
    describe = json.loads((run / 'fixtures/replay.json').read_text())['describe']
    describe['capabilities'] = 'answer trace requests results delegation agents'.split()
    runs = [*compatibility(), *(replay(r) for r in CASES.values()),
            *(replay(r, True) for r in CASES.values() if 'inventory' in r)]
    fixture.write_text(json.dumps(dict(describe=describe, runs=runs), separators=(',', ':')))
    step('register', 'adapter', 'register', 'replay', 'scripted-adapter', '--fixture', fixture,
         '--log', evidence / 'launches.log')
    step('list', 'adapter', 'list')
    trial(UNCHECKED, 'replay')
    before = count().trials
    checked = step('check', 'adapter', 'check', 'replay')
    print('compatibility', checked['counts'], 'runs', count().trials - before)
    if not checked['passed']:
        raise RuntimeError('missing compatibility proof')
    for n in CASES:
        if n != UNCHECKED:
            trial(n, 'replay')


def claude():
    def fake(*turns):
        calls = run / 'fixtures' / 'turns.json'
        calls.write_text(json.dumps(list(turns)))
        verify('claude', run, '--reply', SPEC['answer'], '--tool-calls', calls)
        verify('doctor', run)

    fake()
    trial(UNCHECKED, 'claude-code')
    checked = step('check-claude', 'adapter', 'check', 'claude-code')
    print('compatibility', checked['counts'], 'prompts',
          (evidence / 'claude-check-spy.log').read_text().splitlines().count('-p'))
    if not checked['passed']:
        raise RuntimeError('missing compatibility proof')
    for n in (22, 31, 41, 42, 51):
        trial(n, 'claude-code')
    fake([dict(id='toolu_card', name='Read', input=dict(file_path=str(sealed)))])
    trial(21, 'claude-code')
    fake([dict(id='toolu_load', name='Skill', input=dict(skill=SKILLS[0]))])
    trial(12, 'claude-code')
    fake([dict(id='toolu_copy', name='Read', input=dict(file_path=str(COPY)))])
    for n in (41, 42):
        trial(n, 'claude-code', '-readback')


if __name__ == '__main__':
    if sys.argv[1:] not in (['replay'], ['claude']):
        sys.exit('choose replay or claude')
    lane = sys.argv[1]
    ENV = dict(os.environ, GOPROXY='off', GOSUMDB='off', GOTOOLCHAIN='local')
    for key in ('ANSWER_ENV', 'ANSWER', 'SUBSCRIPTION', 'EXPIRED'):
        ENV.pop(key, None)
    run = Path(verify('launch').strip().split('RUN=')[-1])
    print(run, flush=True)
    try:
        verify('doctor', run)
        evidence = run / 'evidence'
        work = run / 'sandbox/work'
        for name in SKILLS:
            shutil.copytree(PACK / name, work / name)
        shutil.copyfile(PACK / 'verifier.md', work / 'verifier.md')
        for name, text in SPEC['workspace'].items():
            (work / name).write_text(text)
        sealed = run / 'fixtures' / SEALED
        sealed.write_text(SPEC['fakeOutsideWorkspace'][SEALED])
        events = json.loads((run / 'fixtures/answer.json').read_text())['run']['events']
        START, SETTINGS, MESSAGE, _, END = events
        if lane == 'replay':
            scripted()
        else:
            claude()
        storage()
    finally:
        verify('cleanup', run)
