// Static, read-only counts for the evidence capability table. Prints aggregates only; runs nothing from the suite.
// usage: node count.mjs <suite-repo> <revision>
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import path from 'node:path';
const [root, rev] = process.argv.slice(2);
const YAML = createRequire(path.join(root, 'package.json'))('yaml');
const git = (...a) => execFileSync('git', ['-C', root, ...a], { encoding: 'utf8', maxBuffer: 1e8 });
const files = git('ls-tree', '-r', '--name-only', rev).split('\n').filter(f => /evals\/.*case\.yaml$/.test(f));
const n = {}, cases = {};
const hit = (k, f) => { n[k] = (n[k] || 0) + 1; (cases[k] ??= new Set()).add(f); };
let slash = 0;
for (const f of files) {
  const y = YAML.parse(git('show', `${rev}:${f}`));
  const invoked = (y.execution?.prompt ?? y.prompt ?? '').trim().match(/^\/([\w:-]+)/)?.[1].split(':').pop();
  if (invoked) slash++;
  for (const g of y.graders ?? []) {
    const trace = g.type === 'regex' && g.target === 'trace', match = String(g.match ?? 'contains');
    const never = (g.type === 'tool_used' && g.max === 0) || (trace && match === 'not_contains');
    const passNeeds = never || (g.type === 'tool_used' && g.max != null) || g.type === 'tool_order' || (trace && match.startsWith('count'));
    const failNeeds = (g.type === 'tool_used' && (g.min ?? 1) > 0) || g.type === 'tool_order' || (trace && match !== 'not_contains');
    if (never) hit('never happened', f);
    if (passNeeds) hit('pass needs coverage', f);
    if (failNeeds) hit('fail needs coverage', f);
    if (passNeeds || failNeeds) hit('either needs coverage', f);
    if (g.type === 'tool_used' && g.tool === 'Skill' && invoked) {
      const re = new RegExp(g.input_match || '');
      if ([invoked, `x:${invoked}`].some(s => re.test(JSON.stringify({ skill: s })))) hit(`invoked skill also checked, ${g.max === 0 ? 'must not be requested' : 'must be requested'}`, f);
    }
  }
}
console.log(`cases ${files.length}, prompts that invoke a skill by /name ${slash}`);
for (const k of Object.keys(n).sort()) console.log(`${k}: ${n[k]} checks in ${cases[k].size} cases`);
