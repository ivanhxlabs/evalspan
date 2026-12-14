"""Finite, offline counterexamples, NOT a schema, runner, sandbox or general importer."""
import hashlib
import json
import os
import shutil
from pathlib import Path
from tempfile import TemporaryDirectory

HERE = Path(__file__).resolve().parent
INVALID, BLOCKED, UNKNOWN = 'invalid', 'blocked', 'inconclusive'
PASS, FAIL, ERROR = 'pass', 'fail', 'grader error'


def require(condition):
    if not condition:
        raise ValueError('invalid fixture')


def test(label, expected, fn, *args, **kwargs):
    try:
        actual = fn(*args, **kwargs)
    except ValueError:
        if expected != INVALID:
            raise
        actual = INVALID
    print(json.dumps([label, expected, actual], ensure_ascii=False))
    if actual != expected:
        raise AssertionError(label)


def unique(items):
    result = dict(items)
    require(len(items) == len(result))
    return result


def decode(raw):
    return json.loads(raw, object_pairs_hook=unique)


def owned(doc, keys):
    require(type(doc.get('version')) is int and doc['version'] == 1)
    require(not set(doc) - set(keys.split()) - {'version'})


def read(name):
    return decode((HERE / name).read_bytes())


def inspect(doc, fmt, alias, bindings=(), metadata=(), aliases=None):
    native = fmt == 'evalspan'
    if native:
        owned(doc, 'skill_name evals')
    if fmt == 'agent-skills' and 'evals' not in doc:
        doc = {'evals': [doc]}
    if fmt == 'skill-creator':
        require(doc.get('skill_name'))
    require(doc.get('evals'))
    extra = {'suite.' + k for k in set(doc) - {'evals', 'skill_name'} if not native}
    cases = {}
    for original in doc['evals']:
        row = dict(original)
        n = row['id']
        require(type(n) is int and (alias, n) not in cases and row['prompt'].strip())
        known = {'id', 'prompt', 'files', 'expected_output', 'expectations'}
        known.add('checks' if native else 'assertions')
        require(not native or not (row.keys() - known))
        for source, dest in (aliases or {}).items():
            require(source.startswith('case.') and dest == 'case.expectations')
            key = source[5:]
            require(key not in known and key in row and not {'expectations','assertions'} & row.keys())
            row['expectations'] = row.pop(key)
        extra.update('case.' + k for k in row.keys() - known)
        origins = [k for k in ('expectations', 'assertions') if k in row]
        text = row[origins[0]] if origins else []
        require(all(row[k] == text for k in origins))
        require(isinstance(text, list) and all(isinstance(s, str) and s.strip() for s in text))
        checks = row.get('checks', {}) if native else {}
        for check in checks.values():
            require(check['expect'].strip() and check['category'] in {'correctness','activation','adherence','authorization','efficiency'})
        human = list(text)
        if not text and not checks:
            require(row.get('expected_output', '').strip())
            human.append(row['expected_output'])
        cases[alias, n] = dict(prompt=row['prompt'], origins=origins, human=human,
                               text=text, bound={}, checks=checks, source=original)
    require(not native or not extra)
    require(set(metadata) <= extra)
    for b in bindings:
        key = (b['suite'], b['case'])
        require(key in cases)
        case = cases[key]
        name, text = b['name'], b['text']
        require(name not in case['bound'] and name not in case['checks'])
        require(case['text'].count(text) == 1 and text not in case['bound'].values())
        case['bound'][name] = text
        if b.get('grader'):
            case['human'].remove(text)
    return cases, sorted(extra - set(metadata))


def imports():
    ids = set()
    for file, fmt, n in [('creator','skill-creator',2), ('assertions','agent-skills',4)]:
        src = read(file+'.json')
        original = src['evals'][0]
        cases, extra = inspect(src, fmt, file)
        ids.update(cases)
        case = cases[file,1]
        test(file+' exact', (True, True, n, []), lambda: (
            case['source'] == original, case['prompt'] == original['prompt'], len(case['human']), extra))
        # Construct independent adversarial documents; never rewrite a source.
        text = case['text']
        def variant(**fields):
            return {'skill_name':'fake','evals':[dict(id=1,prompt=' Keep  spaces. ',**fields)]}
        def summary(doc, **kw):
            rows, review = inspect(doc, fmt, file, **kw)
            row = rows[file,1]
            return row['origins'], row['human'], row['bound'], review
        for key in ('expectations', 'assertions'):
            test(file+' '+key, ([key], text, {}, []), summary, variant(**{key:text}))
        test(file+' equal', (['expectations','assertions'],text,{},[]), summary,
             variant(expectations=text, assertions=text))
        test(file+' conflict', INVALID, summary, variant(expectations=text, assertions=text[::-1]))
        test(file+' duplicates preserved', (['assertions'],text*2,{},[]), summary, variant(assertions=text*2))
        test(file+' context only', ([],['Review this'],{},[]), summary, variant(expected_output='Review this'))
        test(file+' within suite', INVALID, summary, dict(src, evals=[original,original]))
        test(file+' extra visible', (['assertions'],text,{},['case.note']), summary, variant(assertions=text,note='hi'))
        test(file+' reviewed', (['assertions'],text,{},[]), summary, variant(assertions=text,note='hi'),metadata=['case.note'])
        test(file+' metadata cannot hide checks', INVALID, summary, variant(assertions=text),metadata=['case.assertions'])
        alias = {'case.criteria':'case.expectations'}
        test(file+' alias', (['expectations'],text,{},[]), summary, variant(criteria=text),aliases=alias)
        test(file+' alias collision', INVALID, summary, variant(criteria=text,expectations=text),aliases=alias)
    test('same number, different aliases', [('assertions',1),('creator',1)], sorted, ids)
    guide = read('guide.json')
    rows, _ = inspect(guide, 'agent-skills', 'csv')
    test('guide review', [[r['expected_output']] for r in guide['evals']], lambda:[r['human'] for r in rows.values()])
    test('standalone guide row', rows['csv',1], lambda:inspect(guide['evals'][0],'agent-skills','csv')[0]['csv',1])
    test('nested duplicate key', INVALID, decode, r'{"targets":{"a":1,"\u0061":2}}')
    role = read('verifier.json')
    for value in (True, 1.0, 2):
        test('suite version '+repr(value), INVALID, inspect, dict(role,version=value),'evalspan','role')
    test('native unknown', INVALID, inspect, dict(role,typo=True),'evalspan','role')
    test('model in native case', INVALID, inspect, dict(role,evals=[dict(role['evals'][0],model='x')]),'evalspan','role')


def relative(s):
    require(s and not s.startswith('/') and not set(s.split('/')) & {'','.','..'})
    return Path(s)


def stage(root, paths, mapping=None):
    mapping = mapping or {}
    require(mapping.keys() <= set(paths))
    manifest = {}
    with TemporaryDirectory() as work:
        for path in paths:
            src = root / relative(path)
            require(src.resolve().is_relative_to(root.resolve()) and src.is_file())
            dest = Path(work) / relative(mapping.get(path,path))
            try:
                dest.parent.mkdir(parents=True,exist_ok=True)
                with dest.open('xb') as f:
                    f.write(src.read_bytes())
            except (FileExistsError, NotADirectoryError, IsADirectoryError) as e:
                raise ValueError('collision') from e
            manifest[str(dest.relative_to(work))] = dest.read_text()
    return manifest


def sha(data):
    return hashlib.sha256(data).hexdigest()


def pin(root):
    require(root.is_dir() and not root.is_symlink())
    entries = []
    for p in root.rglob('*'):
        require(not p.is_symlink())
        if p.is_dir():
            continue
        require(p.is_file())
        entries.append([p.relative_to(root).as_posix(), bool(p.stat().st_mode & 0o111), sha(p.read_bytes())])
    entries.sort(key=lambda e:e[0].encode())
    return sha(json.dumps(entries,ensure_ascii=False,separators=(',',':')).encode())


def paths(root):
    files = root/'evals/files'
    files.mkdir(parents=True)
    (files/'sales_2025.csv').write_text('month,revenue\nJan,5\n')
    (files/'customers.csv').write_text('id,email\n1,\n')
    (files/'sample1.pdf').write_text('inert stand-in')
    test('creator relative', {'evals/files/sample1.pdf':'inert stand-in'},stage,root,read('creator.json')['evals'][0]['files'])
    row, second = read('guide.json')['evals']
    dest = 'data/sales_2025.csv'
    test('default path mentioned in prompt?', False, lambda:next(iter(stage(root,row['files']))) in row['prompt'])
    for first in (row,read('assertions.json')['evals'][0]):
        test('mapped path and bytes', {dest:'month,revenue\nJan,5\n'},stage,root,first['files'],{first['files'][0]:dest})
    test('workspace downloads stand-in', {'downloads/customers.csv':'id,email\n1,\n'},stage,root,second['files'],{second['files'][0]:'downloads/customers.csv'})
    for folder in ('src','test'):
        (root/folder).mkdir()
        (root/folder/'a').write_text(folder)
    two = ['src/a','test/a']
    test('two basenames', {'src/a':'src','test/a':'test'},stage,root,two)
    for bad in ('../outside','/outside','missing'):
        test('invalid input '+bad,INVALID,stage,root,[bad])
    for bad in ('../outside','/outside','src/a','src/a/child','src'):
        test('invalid destination '+bad,INVALID,stage,root,two,{'test/a':bad})
    (root.parent/'outside').write_text('dummy')
    (root/'link').symlink_to(root.parent/'outside')
    test('symlink escape',INVALID,stage,root,['link'])
    test('pin symlink',INVALID,pin,root)
    tree = root.parent/'tree'
    tree.mkdir()
    a = tree/'a'
    a.write_bytes(b'abc')
    a.chmod(0o644)
    expected = sha(b'[["a",false,"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"]]')
    test('canonical bytes',expected,pin,tree)
    (tree/'empty').mkdir()
    os.utime(a,(100,100))
    test('empty directory and mtime',expected,pin,tree)
    a.chmod(0o755)
    test('executable drift',True,lambda:pin(tree)!=expected)
    a.chmod(0o644)
    a.write_bytes(b'abd')
    test('byte drift',True,lambda:pin(tree)!=expected)
    (tree/'é').write_text('accent')
    (tree/'B').write_text('capital')
    clone = tree.parent/'clone'
    clone.mkdir()
    for item in reversed(list(tree.iterdir())):
        if item.is_file():
            shutil.copy(item,clone/item.name)
    test('reverse creation order',True,lambda:pin(tree)==pin(clone))
    os.mkfifo(tree/'pipe')
    test('pin special file',INVALID,pin,tree)
