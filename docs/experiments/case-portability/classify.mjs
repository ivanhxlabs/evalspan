// Static, read-only classification of a Claude Code plugin-evals suite for portability to Pi and Codex CLI.
// usage: node classify.mjs <suite-repo> <private-out-dir>
// Reads tracked evals/**/case.yaml (and the scaffold / history files they name). Runs nothing from the suite.
// Prints aggregates only. Per-case rows (which carry case names) go to <private-out-dir>/cases.tsv.
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs'; import path from 'node:path';
const [root, outDir] = process.argv.slice(2);
const YAML = createRequire(path.join(root, 'package.json'))('yaml');
const git = (...a) => execFileSync('git', ['-C', root, ...a], { encoding: 'utf8', maxBuffer: 1e8 });
const tracked = git('ls-files').split('\n');
const agentNames = new Set(tracked.filter(f => /^agents\/[^/]+\.md$/.test(f)).map(f => path.basename(f, '.md')));
const RANK = { unchanged: 0, mapped: 1, change: 2, unsupported: 3 }, LEVELS = Object.keys(RANK), H = ['claude', 'pi', 'codex'];
// Reasons, in priority order: when several set a case's worst level, the first listed is its one-line reason.
const REASONS = {
  model_pin: 'pins a Claude model; another model does not reproduce a model-specific failure',
  history_live_agent: 'resumes a Claude session whose history left a sub-agent running; how the resumed session treats it is the test',
  history: 'resumes a Claude session file; prior turns need reconstruction in the target\'s own session format',
  trace_actor: 'trace pattern needs actor or sub-agent lifecycle evidence (parent link, task events, per-message model)',
  trace_linked: 'trace pattern pairs a request with its result by id',
  trace_brief: 'trace pattern reads a delegation request (agent type or brief text)',
  trace_edit_content: 'trace pattern reads the content of a write or edit request',
  trace_sequence: 'trace pattern orders or excludes several tool requests',
  trace_single: 'trace pattern is one tool request with an input predicate',
  agent_role: 'check names one of the suite\'s agents; the target needs delegation and that role defined',
  web: 'case grants web fetch and search; needs the target\'s web tool',
  delegation: 'check observes delegation; needs the target\'s delegation mechanism',
  judge: 'subjective check; needs a judge route for the target',
  skill_load: 'skill-used check; maps to a successful read of the skill\'s SKILL.md',
  tool_name: 'tool check; needs the tool-name and input-key table',
  trace_text: 'trace pattern is plain text; maps to a search of the target\'s event stream',
  invocation: 'prompt invokes a skill by /name; needs the target\'s explicit-invocation syntax',
  fake_shell: 'scaffold installs a fake CLI through the shell profile; the target\'s shell must load it',
  system_prompt: 'appended system instructions; needs the target\'s equivalent placement',
  none: 'final answer, file content, created-file and existence checks only',
};
const ORDER = Object.keys(REASONS);
const STRUCT = /\\?"?name\\?"|"input"|tool_use|tool_result|"command"|file_path|subagent_type|"type":|"subtype"|"role"|"model"|is_error/;
function traceKind(p) {
  if (!STRUCT.test(p)) return 'trace_text';
  if (/parent_tool_use_id|task_started|task_notification|"model":"claude|Subagent hand-back/.test(p)) return 'trace_actor';
  if (/tool_use_id|tool_result|is_error|toolu_|"id":"\(\?</.test(p)) return 'trace_linked';
  if (/"name":"Agent"|subagent_type|SendMessage/.test(p)) return 'trace_brief';
  if (/content\|new_string|"content":"/.test(p)) return 'trace_edit_content';
  if ((p.match(/\\?"name\\?"/g) || []).length > 1 || /\[\\s\\S\]|\(\?!|\(\?<!/.test(p)) return 'trace_sequence';
  return 'trace_single';
}
const namesSuiteAgent = p => [...p.matchAll(/subagent_type[\\?"s*:]*(?:\(\?:\[\\w-\]\+:\)\?)?\(?(?:\?:)?([\w|-]+)/g)].some(m => m[1].split('|').some(n => agentNames.has(n)));
// One check -> [claude, pi, codex] as [level, reason].
function check(g) {
  const all = (l, r) => ({ claude: ['unchanged', 'none'], pi: [l, r], codex: [l, r] });
  if (g.type === 'file_exists') return all('unchanged', 'none');
  if (g.type === 'llm') return { claude: ['mapped', 'judge'], pi: ['mapped', 'judge'], codex: ['mapped', 'judge'] };
  if (g.type === 'regex') {
    if (g.target !== 'trace') return all('unchanged', 'none');
    const k = traceKind(g.pattern);
    return k === 'trace_text' ? all('mapped', k) : all('change', k);
  }
  const refs = g.type === 'tool_used' ? [{ tool: g.tool, input_match: g.input_match }] : [g.before, g.after].map(v => typeof v === 'string' ? { tool: v } : v);
  let pi = ['unchanged', 'none'], codex = pi;
  const up = (cur, l, r) => RANK[l] > RANK[cur[0]] || (RANK[l] === RANK[cur[0]] && ORDER.indexOf(r) < ORDER.indexOf(cur[1])) ? [l, r] : cur;
  for (const { tool, input_match: im } of refs) {
    const absent = g.type === 'tool_used' && g.max === 0;
    if (tool === 'Skill') { pi = up(pi, 'mapped', 'skill_load'); codex = up(codex, 'mapped', 'skill_load'); }
    else if (tool === 'Agent') {
      const role = !absent && im && namesSuiteAgent(im);
      const r = role ? 'agent_role' : 'delegation'; pi = up(pi, 'mapped', r); codex = up(codex, 'mapped', r);
    } else { pi = up(pi, 'mapped', 'tool_name'); codex = up(codex, 'mapped', 'tool_name'); }
  }
  return { claude: ['unchanged', 'none'], pi, codex };
}
const files = tracked.filter(f => /^evals\/.*\/case\.yaml$/.test(f));
const rows = [], inc = (h, k, n = 1) => { h[k] = (h[k] || 0) + n; };
const checkTotals = {}, toolUse = {}, flags = {}, lookaround = { checks: 0, cases: 0, backref: 0, rx: 0, rxCases: 0, rxBackref: 0 }; let absent = 0;
const TOOLS = ['Bash', 'Write', 'Edit', 'MultiEdit', 'NotebookEdit', 'Skill', 'Read', 'Agent', 'Grep', 'Glob', 'SendMessage', 'WebFetch', 'WebSearch'];
for (const f of files) {
  const dir = path.dirname(path.join(root, f));
  const c = YAML.parse(fs.readFileSync(path.join(root, f), 'utf8'), { version: '1.1', merge: true, uniqueKeys: false });
  const per = { claude: [], pi: [], codex: [] }, add = (h, l, r) => per[h].push([l, r]);
  let la = false, laRx = false;
  for (const g of c.graders) {
    const d = check(g);
    for (const h of H) { add(h, ...d[h]); inc(checkTotals, `${h}\t${g.type}${g.type === 'regex' ? ':' + (g.target === 'trace' ? 'trace' : 'other') : ''}\t${d[h][0]}\t${d[h][1]}`); }
    const pats = [g.pattern, g.input_match, g.before?.input_match, g.after?.input_match].filter(Boolean);
    if (pats.some(p => /\(\?<?[=!]/.test(p))) { lookaround.checks++; la = true; }
    if (pats.some(p => /\\[1-9]|\\k</.test(p))) lookaround.backref++;
    if (g.type === 'regex' && /\(\?<?[=!]/.test(g.pattern)) { lookaround.rx++; laRx = true; }
    if (g.type === 'regex' && /\\[1-9]|\\k</.test(g.pattern)) lookaround.rxBackref++;
    if (g.type === 'tool_used' && g.max === 0) absent++;
    if (g.type === 'tool_used') inc(toolUse, `tool_used\t${g.tool}`);
    if (g.type === 'tool_order') for (const v of [g.before, g.after]) inc(toolUse, `tool_order\t${typeof v === 'string' ? v : v.tool}`);
    if (g.type === 'regex' && g.target === 'trace' && STRUCT.test(g.pattern)) for (const t of TOOLS) if (new RegExp(`(?:"|\\||\\(\\?:)${t}(?:\\\\\\?"|"|\\||\\))`).test(g.pattern)) inc(toolUse, `trace regex\t${t}`);
  }
  if (la) lookaround.cases++; if (laRx) lookaround.rxCases++;
  const ex = c.execution, tools = ex.allowed_tools || [], prompt = ex.prompt.trim();
  const fl = [];
  if (ex.model) { fl.push('model_pin'); add('pi', 'mapped', 'model_pin'); add('codex', 'unsupported', 'model_pin'); }
  if (c.context?.history_file) {
    const live = /run_in_background"\s*:\s*true/.test(fs.readFileSync(path.join(dir, c.context.history_file), 'utf8'));
    fl.push('history'); if (live) fl.push('history_live_agent');
    for (const h of ['pi', 'codex']) add(h, live ? 'unsupported' : 'change', live ? 'history_live_agent' : 'history');
  }
  if (tools.includes('WebFetch') || tools.includes('WebSearch')) { fl.push('web'); add('pi', 'mapped', 'web'); add('codex', 'mapped', 'web'); }
  if (/^\/[\w:-]+/.test(prompt)) { fl.push('invocation'); add('pi', 'mapped', 'invocation'); add('codex', 'mapped', 'invocation'); }
  if (ex.append_system_prompt) { fl.push('system_prompt'); add('codex', 'mapped', 'system_prompt'); }
  if (c.context?.scaffold_script) {
    fl.push('scaffold');
    if (/install\.sh/.test(fs.readFileSync(path.join(dir, c.context.scaffold_script), 'utf8'))) { fl.push('fake_shell'); add('pi', 'mapped', 'fake_shell'); add('codex', 'mapped', 'fake_shell'); }
  }
  if (c.plugins) fl.push('plugins');
  if (/^agents\//.test(c.name)) { fl.push('agent_case'); add('pi', 'mapped', 'agent_role'); add('codex', 'mapped', 'agent_role'); }
  const deleg = c.graders.some(g => (g.type === 'tool_used' && g.tool === 'Agent' && g.max !== 0) || (g.type === 'tool_order' && [g.before, g.after].some(v => (v.tool || v) === 'Agent')) || (g.type === 'regex' && g.target === 'trace' && g.match !== 'not_contains' && /"name":"Agent"|subagent_type|task_started|parent_tool_use_id":"toolu|Subagent hand-back|SendMessage/.test(g.pattern))) || /^agents\//.test(c.name);
  if (deleg) fl.push('needs_delegation');
  if (c.graders.some(g => g.type === 'llm')) fl.push('needs_judge');
  if (tools.some(t => /Write|Edit/.test(t)) && !tools.includes('Bash')) fl.push('edits_without_shell');
  if (!tools.some(t => /Write|Edit|Bash/.test(t))) fl.push('read_only_tools');
  fl.forEach(x => inc(flags, x));
  const row = { name: c.name, flags: fl };
  for (const h of H) {
    const worst = per[h].reduce((a, b) => RANK[b[0]] > RANK[a[0]] ? b : a, ['unchanged', 'none'])[0];
    const reason = ORDER.find(r => per[h].some(([l, rr]) => l === worst && rr === r));
    row[h] = [worst, reason];
  }
  rows.push(row);
}
fs.mkdirSync(outDir, { recursive: true });
fs.writeFileSync(path.join(outDir, 'cases.tsv'), ['case\tclaude\tclaude_reason\tpi\tpi_reason\tcodex\tcodex_reason\tflags', ...rows.map(r => [r.name, ...H.flatMap(h => [r[h][0], REASONS[r[h][1]]]), r.flags.join(',')].join('\t'))].join('\n') + '\n');
const out = [];
const table = (head, lines) => { out.push('', '| ' + head.join(' | ') + ' |', '|' + head.map((_, i) => i ? '---:' : '---').join('|') + '|', ...lines.map(l => '| ' + l.join(' | ') + ' |')); };
out.push(`Suite revision ${git('rev-parse', 'HEAD').trim()}, ${rows.length} cases, ${Object.entries(checkTotals).filter(([k]) => k.startsWith('claude')).reduce((a, [, v]) => a + v, 0)} checks.`);
out.push('', '## Cases by disposition');
table(['Harness', ...LEVELS], H.map(h => [h, ...LEVELS.map(l => rows.filter(r => r[h][0] === l).length)]));
for (const h of ['pi', 'codex']) {
  out.push('', `## ${h}: cases by disposition and one-line reason`);
  const m = {}; rows.forEach(r => inc(m, r[h].join('\t')));
  table(['Disposition', 'Reason', 'Cases'], Object.entries(m).sort((a, b) => RANK[b[0].split('\t')[0]] - RANK[a[0].split('\t')[0]] || b[1] - a[1]).map(([k, v]) => { const [l, r] = k.split('\t'); return [l, REASONS[r], v]; }));
}
out.push('', '## Pi and Codex CLI jointly');
const j = {}; rows.forEach(r => inc(j, `${r.pi[0]}\t${r.codex[0]}`));
table(['Pi', 'Codex CLI', 'Cases'], Object.entries(j).sort((a, b) => b[1] - a[1]).map(([k, v]) => [...k.split('\t'), v]));
out.push('', '## Checks by type and disposition');
const ct = {}; for (const [k, v] of Object.entries(checkTotals)) { const [h, t, l] = k.split('\t'); inc(ct, `${t}\t${h}\t${l}`, v); }
const types = [...new Set(Object.keys(ct).map(k => k.split('\t')[0]))];
table(['Check type', 'Total', ...['pi', 'codex'].flatMap(h => LEVELS.slice(0, 3).map(l => `${h} ${l}`))], types.map(t => [t, LEVELS.reduce((a, l) => a + (ct[`${t}\tclaude\t${l}`] || 0), 0), ...['pi', 'codex'].flatMap(h => LEVELS.slice(0, 3).map(l => ct[`${t}\t${h}\t${l}`] || 0))]));
out.push('', '## Trace-text checks by kind');
const tk = {}, tkc = {}; 
for (const [k, v] of Object.entries(checkTotals)) { const [h, t, , r] = k.split('\t'); if (h === 'pi' && t === 'regex:trace') inc(tk, r, v); }
table(['Kind', 'Checks'], Object.entries(tk).sort((a, b) => b[1] - a[1]).map(([k, v]) => [REASONS[k], v]));
out.push('', '## Tool names in checks');
const tu = {}; for (const [k, v] of Object.entries(toolUse)) { const [s, t] = k.split('\t'); (tu[t] ||= {})[s] = v; }
table(['Tool', 'tool_used', 'tool_order', 'trace regex'], Object.entries(tu).map(([t, s]) => [t, s['tool_used'] || 0, s['tool_order'] || 0, s['trace regex'] || 0]));
out.push('', '## Case-level features (overlapping)');
table(['Feature', 'Cases'], Object.entries(flags).sort((a, b) => b[1] - a[1]));
out.push('', '## Sensitivity');
const cnt = f => rows.filter(f).length;
table(['Condition', 'Cases'], [
  ['needs delegation (unsupported on Pi without a delegation extension)', cnt(r => r.flags.includes('needs_delegation'))],
  ['needs delegation, and not otherwise change or unsupported on Pi', cnt(r => r.flags.includes('needs_delegation') && RANK[r.pi[0]] < 2)],
  ['needs a judge', cnt(r => r.flags.includes('needs_judge'))],
  ['needs a judge, and otherwise unchanged or mapped on both Pi and Codex CLI', cnt(r => r.flags.includes('needs_judge') && RANK[r.pi[0]] < 2 && RANK[r.codex[0]] < 2)],
  ['history or model pin (unsupported on both if sessions cannot be reconstructed and no Claude model is reachable)', cnt(r => r.flags.includes('history') || r.flags.includes('model_pin'))],
  ['unchanged or mapped on both Pi and Codex CLI', cnt(r => RANK[r.pi[0]] < 2 && RANK[r.codex[0]] < 2)],
  ['same, and needs neither delegation nor a judge', cnt(r => RANK[r.pi[0]] < 2 && RANK[r.codex[0]] < 2 && !r.flags.includes('needs_delegation') && !r.flags.includes('needs_judge'))],
  ['absence checks (tool_used with max 0)', absent],
  ['checks with lookaround syntax, all pattern fields', lookaround.checks], ['cases with lookaround syntax', lookaround.cases], ['checks with a backreference', lookaround.backref],
  ['regex checks with lookaround syntax', lookaround.rx], ['cases with a regex check using lookaround', lookaround.rxCases], ['regex checks with a backreference', lookaround.rxBackref],
]);
console.log(out.join('\n'));
