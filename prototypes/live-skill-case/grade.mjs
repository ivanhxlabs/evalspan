// PROTOTYPE — throwaway. Grades one saved trial with the staged case's own deterministic checks. No model calls.
// usage: node grade.mjs <claude|codex|pi> <stage-dir> <out-dir>
// stage-dir/checks.json = { skill, graders } copied from the case (tool_used:Skill, file_exists, regex on a file).
import fs from "node:fs";
import { execSync } from "node:child_process";
const [h, stage, out] = process.argv.slice(2);
const { skill, graders } = JSON.parse(fs.readFileSync(`${stage}/checks.json`, "utf8"));
const work = fs.readFileSync(`${out}/workdir`, "utf8").trim();
const ev = fs.readFileSync(`${out}/events.jsonl`, "utf8").split("\n").filter(Boolean).map((l) => JSON.parse(l));
const skillFile = new RegExp(`/skills/${skill}/SKILL\\.md`);
const seeded = execSync("git ls-tree -r --name-only HEAD", { cwd: work }).toString().split("\n");

// The case asks "was the Skill tool used for this skill". Only Claude Code has that tool, so on the other
// two the same intent is read from the harness's own evidence: a successful read of the skill's SKILL.md.
function skillLoad(g) {
  if (h === "claude") {
    const re = new RegExp(g.input_match); // the case's pattern, unchanged
    const uses = ev.flatMap((j) => (j.type === "assistant" ? j.message.content : [])).filter((b) => b.type === "tool_use" && b.name === g.tool && re.test(JSON.stringify(b.input)));
    const res = ev.flatMap((j) => (j.type === "user" && Array.isArray(j.message.content) ? j.message.content : [])).filter((b) => b.type === "tool_result");
    return { requested: uses.length > 0, ok: uses.some((u) => res.some((r) => r.tool_use_id === u.id && !r.is_error)), evidence: "unchanged: Skill request with a linked non-error result" };
  }
  if (h === "codex") {
    const cmds = ev.filter((j) => j.type === "item.completed" && j.item.type === "command_execution" && skillFile.test(j.item.command));
    return { requested: cmds.length > 0, ok: cmds.some((j) => j.item.exit_code === 0 && (j.item.aggregated_output || "").length > 0), evidence: "mapped: shell command reading SKILL.md, exit 0 with output" };
  }
  const starts = ev.filter((j) => j.type === "tool_execution_start" && j.toolName === "read" && skillFile.test(j.args.path || ""));
  const ends = ev.filter((j) => j.type === "tool_execution_end");
  return { requested: starts.length > 0, ok: starts.some((s) => ends.some((e) => e.toolCallId === s.toolCallId && !e.isError)), evidence: "mapped: read request on SKILL.md with a linked non-error result" };
}

const checks = graders.map((g, i) => {
  if (g.type === "tool_used") { const l = skillLoad(g); return { check: i + 1, type: g.type, verdict: l.ok ? "pass" : "fail", requested: l.requested, evidence: l.evidence }; }
  if (g.type === "file_exists") { const ok = fs.existsSync(`${work}/${g.path}`) && !seeded.includes(g.path); return { check: i + 1, type: g.type, verdict: ok ? "pass" : "fail", evidence: "unchanged: present and not in the seeded commit" }; }
  if (g.type === "regex" && g.target?.source === "file") {
    const p = `${work}/${g.target.path}`;
    if (!fs.existsSync(p)) return { check: i + 1, type: g.type, verdict: "inconclusive", evidence: "target file missing" };
    const hit = new RegExp(g.pattern, g.flags || "").test(fs.readFileSync(p, "utf8"));
    return { check: i + 1, type: g.match === "not_contains" ? "regex (absent)" : "regex", verdict: (g.match === "not_contains" ? !hit : hit) ? "pass" : "fail", evidence: "unchanged: file contents" };
  }
  return { check: i + 1, type: g.type, verdict: "inconclusive", evidence: "unsupported by this prototype" };
});
const result = { harness: h, exit: Number(fs.readFileSync(`${out}/exit`, "utf8")), seconds: Number(fs.readFileSync(`${out}/end`, "utf8")) - Number(fs.readFileSync(`${out}/start`, "utf8")), passed: `${checks.filter((c) => c.verdict === "pass").length}/${checks.length}`, checks };
fs.writeFileSync(`${out}/grade.json`, JSON.stringify(result, null, 2));
console.log(result.harness, "exit", result.exit, result.seconds + "s", result.passed, checks.map((c) => c.type + "=" + c.verdict).join(" "));
