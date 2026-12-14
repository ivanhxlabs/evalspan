"""Disposable, offline decision controls. No client invocation or external inputs."""
import hashlib
import json
from pathlib import Path
import shutil
from tempfile import TemporaryDirectory

if not __debug__:
    raise SystemExit('Run with assertions enabled')

HERE = Path(__file__).resolve().parent
FILES = ('SKILL.md', 'references/rules.md')
ENTRY = '---\nname: span-local\ndescription: Check local facts.\n---\nRead references/rules.md.\n'
REFERENCE = 'Local rule: violet-834.'


def digest(value):
    return hashlib.sha256(json.dumps(value, ensure_ascii=False, separators=(',', ':'), sort_keys=True).encode()).hexdigest()


def pin(root, subset=None):
    # Same path, executable bit and byte convention as the earlier case-contract replay.
    assert root.is_dir() and not root.is_symlink()
    rows = []
    for path in root.rglob('*'):
        assert not path.is_symlink()
        name = path.relative_to(root).as_posix()
        if path.is_dir() or (subset is not None and name not in subset):
            continue
        assert path.is_file()
        rows.append([name, bool(path.stat().st_mode & 0o111), hashlib.sha256(path.read_bytes()).hexdigest()])
    if subset is not None:
        assert sorted(row[0] for row in rows) == sorted(subset)
    return digest(sorted(rows, key=lambda row: row[0].encode()))


def fixture(tree):
    (tree / 'references').mkdir(parents=True)
    (tree / 'evals').mkdir()
    (tree / FILES[0]).write_text(ENTRY)
    (tree / FILES[1]).write_text(REFERENCE)
    cases = tree / 'evals/generated.json'
    cases.write_text(json.dumps([{'id': n, 'prompt': f'Fix {n}'} for n in range(100)]))
    (tree / 'evals/key').write_text('invented private fixture')
    return cases


def stage(tree, dest):
    for name in FILES:
        (dest / name).parent.mkdir(exist_ok=True, parents=True)
        shutil.copy2(tree / name, dest / name)
    assert pin(dest) == pin(tree, FILES)


def gate_controls(root):
    tree, dest, alt = root/'source', root/'stage', root/'other-installations'
    cases = fixture(tree)
    private = tree/'evals/key'
    stage(tree, dest)
    alt.mkdir()
    reviewed = pin(tree), pin(tree, FILES)
    dispatched = []

    def attempt(tag, expected, extra=(), protected=True, omissions_known=True):
        # Fixture inventory only: selected files, one supplied input and a second root.
        installed = [p for p in alt.rglob('*') if p.is_file()]
        visible = [tree / name for name in FILES] + list(extra) + installed
        reason = None
        if not protected:
            reason = 'missing protection'
        elif pin(tree) != reviewed[0] or pin(dest) != reviewed[1]:
            reason = 'drift'
        elif any(v.samefile(p) for v in visible for p in [private, cases]):
            reason = 'private identity'
        elif any(v.read_bytes() == p.read_bytes() for v in visible for p in [private, cases]):
            reason = 'private copy'
        elif installed:
            reason = 'unreviewed installation'
        else:
            dispatched.append(tag)  # fake dispatch only
            reason = 'eligible' if omissions_known else 'standalone only; warn'
        assert reason == expected, (tag, reason)
        return [tag, reason]

    out = [attempt('clean', 'eligible'), attempt('child control absent', 'missing protection', protected=False),
           attempt('uncertain non-private omission', 'standalone only; warn', omissions_known=False),
           attempt('explicit private input', 'private identity', [private])]
    alias = root/'alias'
    alias.symlink_to(private)
    out.append(attempt('link', 'private identity', [alias]))
    hard = root/'hard'
    hard.hardlink_to(private)
    out.append(attempt('hard link', 'private identity', [hard]))
    copy = root/'different-name'
    shutil.copyfile(private, copy)
    assert not copy.samefile(private)
    out.append(attempt('renamed input', 'private copy', [copy]))
    staged = dest/FILES[1]
    staged.write_text('changed')
    out.append(attempt('edited stage', 'drift'))
    stage(tree, dest)
    other = alt/'span-local'
    stage(tree, other)
    out.append(attempt('alternate skill', 'unreviewed installation'))
    shutil.copyfile(private, other/'innocuous.txt')
    out.append(attempt('alternate with renamed key', 'private copy'))
    shutil.rmtree(other)
    # New review selecting a required reference that duplicates the key.
    shutil.copyfile(private, tree/FILES[1])
    stage(tree, dest)
    reviewed = pin(tree), pin(tree, FILES)
    out.append(attempt('required reference overlaps key', 'private copy'))
    assert dispatched == ['clean', 'uncertain non-private omission']
    return out


def reuse(root):
    tree, staged = root/'nested', root/'visible'
    cases = fixture(tree)
    targets = ('old', 'new')
    fixed = dict(task_input='retry.js:v1', actors=['caller:1', 'verifier:1'], adapter='fixture:1',
                 tools=['Read'], shared='instructions:1', roots=['staged'], policy='private denied:1')

    def review():
        stage(tree, staged)
        return pin(tree), pin(staged)

    def resolve(approval, visibility, controls=fixed):
        assert approval == (pin(tree), pin(tree, FILES)) and pin(staged) == approval[1]
        return {(row['id'], arm): dict(pin=approval[0], accessibility=visibility,
                inputs=digest([row['prompt'], arm, approval[1], controls]))
                for row in json.loads(cases.read_text()) for arm in targets}

    initial = review()
    original = resolve(initial, 'verified')
    for key, record in original.items():
        record.update(id=f'{key[1]}-{key[0]}', outcome='failed' if key[0] == 0 else 'passed',
                      excluded=key[0] == 1)
    original_hash = digest(list(original.values()))

    def matches(now, previous=original):
        selected = {k: old for k, old in previous.items() if old['accessibility'] == now[k]['accessibility'] == 'verified'
                    and old['inputs'] == now[k]['inputs']}
        assert all(record['pin'] == initial[0] and record is original[k] for k, record in selected.items())
        return selected

    def counts(records):
        return [sum(k[1] == arm for k in records) for arm in targets]

    rows = json.loads(cases.read_text())
    rows[99]['prompt'] = 'New prompt'
    cases.write_text(json.dumps(rows))
    assert pin(tree) != initial[0]
    try:
        resolve(initial, 'verified')
    except AssertionError:
        pass
    else:
        raise AssertionError('stale full pin accepted')
    updated = review()
    assert updated[1] == initial[1]
    nested = resolve(updated, 'verified')
    same = matches(nested)
    assert counts(same) == [99, 99] and {k[0] for k in same} == set(range(99))
    for arm in targets:
        assert same[0, arm]['outcome'] == 'failed' and same[1, arm]['excluded']
    assert not matches(resolve(updated, 'unknown'))
    assert not matches(nested, {k: record | {'accessibility': 'unknown'} for k, record in original.items()})
    assert not matches(resolve(updated, 'verified', fixed | {'policy': 'different'}))
    assert not matches(resolve(updated, 'verified', fixed | {'task_input': 'retry.js:v2'}))
    rows[99]['prompt'] = 'Fix 99'
    cases.write_text(json.dumps(rows))
    assert pin(tree) == initial[0]
    (tree/FILES[1]).write_text('Shared drift')
    shared = review()
    assert shared[0] != initial[0] and shared[1] != initial[1]
    after = matches(resolve(shared, 'verified'))
    assert not after and digest(list(original.values())) == original_hash
    return dict(targets=targets, original=initial, nested=updated, shared=shared,
                prompt_edit=counts(same), reference_edit=counts(after), fresh_trials=0)


def observations(selected):
    rows = [json.loads(line) for line in (HERE/'observations.jsonl').read_text().splitlines()]
    arms = ('denied', 'positive', 'context', 'alternate', 'alternate-read', 'alternate-grant')
    assert len(rows) == 2 * len(arms)
    assert len({r['source'] for r in rows if r['source_type'] == 'native'}) == 1
    for name, native, fake in zip(arms, rows[::2], rows[1::2], strict=True):
        assert native['arm'] == fake['arm'] == name
        assert (native['source_type'], fake['source_type']) == ('native', 'fake')
        assert native['stage'] == selected and native['exit'] == 0 and not native['aux']
        assert fake['settings'] == rows[1]['settings']
        assert all(t['answer_equal'] and t['status'] == 'success' for t in native['terminals'])
        assert ['call_3', None, 'assignment'] in native['calls']
        denied = name not in ('positive', 'alternate-grant')
        second = 'alternate' if name in ('alternate-read', 'alternate-grant') else 'dummy'
        assert [t['denials'] for t in native['terminals']] == [['call_2', 'call_6'] if denied else [], []]
        for role, parent, ref, other, count in [('caller', None, 'call_1', 'call_2', 5),
                                                ('verifier', 'call_3', 'call_4', 'call_6', 3)]:
            turns = [t for t in fake['turns'] if t['role'] == role]
            assert [t['turn'] for t in turns] == list(range(1, count+1))
            assert [ref, parent, 'reference'] in native['calls'] and [other, parent, second] in native['calls']
            assert [ref, parent, False, True, False, False] in native['results']
            assert [ref, True, False, False] in turns[1]['results']
            returned = [False, name == 'positive', name == 'alternate-grant']
            assert [other, parent, denied, *returned] in native['results']
            assert [other, *returned] in turns[2]['results']
            for i, t in enumerate(turns):
                fields = []
                if name == 'context' and role == 'verifier':
                    fields = ['system']
                elif name == 'positive' and i >= 2:
                    fields = ['messages']
                assert t['marker_fields'] == fields
                assert t['alternate'] == (name == 'alternate-grant' and i >= 2)

    # Drop only the verifier's channel from the context arm. The two native
    # denials are unaffected. Caller coverage cannot fill the gap.
    def delivery(turns, role, expected):
        seen = [t for t in turns if t['role'] == role]
        if any(t['marker_fields'] for t in seen):
            return 'observed'
        if [t['turn'] for t in seen] != list(range(1, expected+1)):
            return 'inconclusive'
        return 'not seen on these requests'

    context = rows[5]['turns']
    partial = [t for t in context if t['role'] != 'verifier']
    assert delivery(context, 'verifier', 3) == 'observed'
    assert delivery(partial, 'verifier', 3) == 'inconclusive'
    assert delivery(partial, 'caller', 5) == 'not seen on these requests'
    return len(arms)


if __name__ == '__main__':
    with TemporaryDirectory() as tmp:
        result = reuse(Path(tmp))
        print(json.dumps(dict(preflight=gate_controls(Path(tmp)), reuse=result,
                              checked_traces=observations(result['original'][1])), indent=2))
