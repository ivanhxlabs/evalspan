// usage: node extract.mjs <suite-repo> <private-out.json>   (read-only; prints aggregates only)
import { createRequire } from 'node:module'; import { execFileSync } from 'node:child_process';
import fs from 'node:fs'; import path from 'node:path';
const [root, out] = process.argv.slice(2);
const YAML = createRequire(path.join(root, 'package.json'))('yaml');
const git = (...a) => execFileSync('git', ['-C', root, ...a], { encoding: 'utf8', maxBuffer: 1e8 });
const files = git('ls-tree', '-r', '--name-only', 'HEAD').split('\n').filter(f => /^evals\/.*\/case\.yaml$/.test(f));
const rows = [], keys = {}, inc = (o, k) => { o[k] = (o[k] || 0) + 1; };
for (const f of files) {
  const c = YAML.parse(git('show', `HEAD:${f}`), { version: '1.1', merge: true, uniqueKeys: false });
  c.graders.forEach((g, i) => {
    if (g.type === 'regex') { inc(keys, Object.keys(g).sort().join(',')); rows.push({ f, i, kind: 'regex', p: g.pattern, flags: g.flags ?? '', match: g.match ?? '', target: g.target == null ? '(default)' : typeof g.target === 'string' ? g.target : '<file object>', count: g.count ?? null }); }
    for (const [k, v] of [['input_match', g.input_match], ['before', g.before?.input_match], ['after', g.after?.input_match]]) if (v) rows.push({ f, i, kind: 'tool', p: typeof v === 'string' ? v : JSON.stringify(v), flags: '', match: '', target: 'tool-input', count: null, obj: typeof v !== 'string' });
  });
}
fs.writeFileSync(out, JSON.stringify(rows));
const t = (n, fn, rs = rows) => { const o = {}; rs.forEach(r => inc(o, fn(r))); console.log(n, o); };
const rx = rows.filter(r => r.kind === 'regex');
console.log('cases', files.length, 'regex checks', rx.length, 'tool-input patterns', rows.length - rx.length, 'distinct pattern+flags', new Set(rows.map(r => r.p + '\0' + r.flags)).size, 'distinct regex', new Set(rx.map(r => r.p + '\0' + r.flags)).size);
console.log('grader keys', keys); t('flags', r => r.flags || '(none)'); t('match', r => r.match || '(default)', rx); t('count', r => JSON.stringify(r.count), rx);
t('target', r => r.target.replace(/"[^"]*[./][^"]*"/g, '<path>'), rx); t('objInput', r => String(!!r.obj));
const F = { lookahead: /\(\?=/, neglookahead: /\(\?!/, lookbehind: /\(\?<=/, neglookbehind: /\(\?<!/, named: /\(\?<[A-Za-z]/, backref: /\\[1-9]|\\k</, anchors: /(^|[^\\])[$^]/, propesc: /\\[pP]\{/, uXXXX: /\\u/, cls_neg_any: /\[\^\]|\[\]/, ffff: /￿/, nonascii: /[^\x00-\x7f]/, astral: /[\u{10000}-\u{10ffff}]/u, inlineflags: /\(\?[ims-]+[:)]/, dotall_idiom: /\[\\s\\S\]/, b: /\\b/, w: /\\w/, s: /\\s/ };
for (const [k, r] of Object.entries(F)) { const h = rows.filter(x => r.test(x.p)); console.log(k, h.length, 'checks', new Set(h.map(x => x.f)).size, 'cases'); }
const la = rx.filter(r => /\(\?<?[=!]/.test(r.p)); console.log('lookaround regex', la.length, new Set(la.map(r => r.f)).size);
let bad = {}; for (const r of rows) { try { new RegExp(r.p, r.flags); } catch (e) { inc(bad, e.message.replace(/\/.*\//s, '<p>')); } } console.log('Node compile failures', bad);
let bu = 0; for (const r of rows) { try { new RegExp(r.p, r.flags + 'u'); } catch { bu++; } } console.log('would fail under u flag', bu);
console.log('max pattern length', Math.max(...rows.map(r => r.p.length)));
