// Invented: does Node itself slow down on a pattern that rescans the rest of a trace from every start?
import vm from 'node:vm';
const line = i => `{"tool":"${['Bash', 'Read', 'Edit', 'Write'][i % 4]}","n":${i}}\n`;
for (const kb of [50, 200, 800]) { let s = ''; for (let i = 0; s.length < kb * 1024; i++) s += line(i);
  for (const p of ['"tool":"Read"[\\s\\S]*"tool":"Deploy"', '(?:(?!"tool":"Deploy")[\\s\\S])*"tool":"Never"']) { const c = vm.createContext({ p, s }); const t = performance.now(); let r; try { r = vm.runInContext('new RegExp(p).test(s)', c, { timeout: 5000 }); } catch (e) { r = e.code; } console.log(kb + ' KB', p, r, Math.round(performance.now() - t) + ' ms'); } }
