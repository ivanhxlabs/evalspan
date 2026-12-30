"""Read one alternating PR or main experiment from GitHub Actions, in run order."""

import json
import math
import re
import subprocess
import sys
from collections import defaultdict
from datetime import datetime
from statistics import median

UBUNTU_TEST = "Test on ubuntu-24.04"
SHARD_RE = re.compile(rf"^{re.escape(UBUNTU_TEST)} \(([1-9][0-9]*)/([1-9][0-9]*)\)$")


def require(condition, message):
    if not condition:
        sys.exit(f"Inconclusive: {message}")


def view(run, *args):
    require(run.isdecimal(), f"expected a numeric run ID, got {run}")
    return subprocess.check_output(["gh", "run", "view", run, *args], text=True)


def parse_time(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def seconds(start, end):
    return (parse_time(end) - parse_time(start)).total_seconds()


def shard_jobs(total):
    require(isinstance(total, int) and total >= 2, f"invalid shard count {total}")
    return {f"{UBUNTU_TEST} ({i}/{total})" for i in range(1, total + 1)}


def expected_jobs(profile, shards=None):
    checks = {"Lint", "Dependency audit"}
    tests = {"Race detector on ubuntu-24.04"}
    if profile.startswith("after-"):
        require(shards is not None and shards >= 2, f"sharded {profile} requires shard count >= 2")
        tests.update(shard_jobs(shards))
    else:
        require(shards is None, f"unsharded {profile} cannot specify shards")
        tests.add(UBUNTU_TEST)
    if profile.startswith("before-"):
        checks.add("Cross-build")
        tests.add("Test on macos-15")
    if profile == "before-main":
        tests.update(["Test on ubuntu-24.04-arm", "Test on macos-15-intel", "Race detector on macos-15"])
    return checks | tests, tests


def detect_ubuntu_shards(run, job_names):
    parsed = []
    for name in job_names:
        match = SHARD_RE.match(name)
        if match:
            parsed.append((int(match.group(1)), int(match.group(2))))
    require(len(parsed) >= 2 and UBUNTU_TEST not in job_names, f"{run}: expected sharded {UBUNTU_TEST} jobs")
    totals = {total for _, total in parsed}
    require(len(totals) == 1, f"{run}: inconsistent shard totals {sorted(totals)}")
    total = next(iter(totals))
    require(total >= 2 and {idx for idx, _ in parsed} == set(range(1, total + 1)) and len(parsed) == total,
            f"{run}: incomplete shard set for {UBUNTU_TEST}")
    return total, sorted(shard_jobs(total))


CACHE = "Cache the pinned harnesses"
INSTALL = "Install the pinned harnesses"
VERIFY = "Verify the cached pinned harnesses"


def log_records(run, ubuntu_shards):
    active = {}
    for line in view(run, "--log").splitlines():
        fields = line.split("\t", 2)
        if len(fields) != 3:
            continue
        job, step, text = fields
        message = text.partition(" ")[2]
        if step == "UNKNOWN STEP" and job in ubuntu_shards:
            if message.startswith("##[group]Run "):
                active[job] = message.removeprefix("##[group]")
            elif message == "Post job cleanup.":
                active.pop(job, None)
            elif message.startswith("  SHARD: ") and active.get(job) == 'Run tools/ci/test.sh "$MODE"':
                shard = message.removeprefix("  SHARD: ")
                require(job == f"{UBUNTU_TEST} ({shard})", f"{run}: mismatched SHARD for {job}")
                active[job] = "Test the built executables"
            step = active.get(job, "")
        yield job, step, message


def measure(run, info, profile):
    success_jobs = [j for j in info["jobs"] if j["conclusion"] == "success"]
    jobs = {j["name"]: j for j in success_jobs}
    require(len(jobs) == len(success_jobs), f"{run}: duplicate job name")
    if profile.startswith("after-"):
        total_shards, ubuntu_shards = detect_ubuntu_shards(run, jobs.keys())
        expected_jobs_set, test_jobs = expected_jobs(profile, shards=total_shards)
    else:
        ubuntu_shards = []
        expected_jobs_set, test_jobs = expected_jobs(profile)
    require(jobs.keys() == expected_jobs_set, f"{run}: unexpected job set {list(jobs)}")
    ubuntu_shard_set = set(ubuntu_shards)
    values = {"Workflow": seconds(info["createdAt"], info["updatedAt"])}
    harnesses = {}
    for name, job in jobs.items():
        values[name] = seconds(job["startedAt"], job["completedAt"])
        for step in job["steps"]:
            label = step["name"]
            if label not in (CACHE, INSTALL, VERIFY, f"Post {CACHE}") and not label.startswith(("Build the executables", "Test the ")):
                continue
            key = f"{name} / {label}"
            require(key not in values and step["conclusion"] in ("success", "skipped"), f"{run}: ambiguous {key}")
            values[key] = None if step["conclusion"] == "skipped" else seconds(step["startedAt"], step["completedAt"])
        if name in test_jobs:
            setup = [f"{name} / {label}" for label in (CACHE, INSTALL, VERIFY)]
            require(all(key in values for key in setup), f"{run}: missing harness steps for {name}")
            cache, install, verify = (values[key] for key in setup)
            require(cache is not None and (install is None) != (verify is None), f"{run}: ambiguous harness setup for {name}")
            harnesses[name] = "hit" if install is None else "miss"
    if ubuntu_shards:
        start = min(parse_time(jobs[name]["startedAt"]) for name in ubuntu_shards)
        end = max(parse_time(jobs[name]["completedAt"]) for name in ubuntu_shards)
        require(end >= start, f"{run}: invalid shard timestamps")
        values[UBUNTU_TEST] = (end - start).total_seconds()
    caches = {name: "unknown" for name in jobs}
    observed = defaultdict(int)
    expected = {}
    ubuntu_tests = set()
    for job, step, message in log_records(run, ubuntu_shard_set):
        if step.startswith("Run actions/setup-go@"):
            if "Cache restored from key:" in message:
                caches[job] = "hit"
            elif "Cache not found" in message:
                caches[job] = "miss"
        tag, _, payload = message.partition(" ")
        if tag not in ("CI_COUNT", "CI_TEST"):
            continue
        require(job in test_jobs and step.startswith("Test the ") and values.get(f"{job} / {step}") is not None,
                f"{run}: unattributed {tag} for {job}")
        if tag == "CI_COUNT":
            require(job not in expected and re.fullmatch(r"[0-9]+", payload), f"{run}: invalid or duplicate CI_COUNT for {job}")
            expected[job] = int(payload)
        else:
            record = json.loads(payload)
            require(isinstance(record, list) and len(record) == 4, f"{run}: invalid CI_TEST for {job}")
            package, test, action, elapsed = record
            require(all(isinstance(s, str) and s for s in (package, test)) and
                    type(elapsed) in (int, float) and math.isfinite(elapsed) and elapsed >= 0,
                    f"{run}: invalid CI_TEST for {job}")
            short_pkg = package.removeprefix("github.com/ivanhxlabs/evalspan/")
            metric_job = UBUNTU_TEST if job in ubuntu_shard_set else job
            key = f"{metric_job} / {short_pkg} / {test}"
            require(key not in values and action in ("pass", "skip"), f"{run}: duplicate or invalid {key}")
            values[key] = elapsed if action == "pass" else None
            if metric_job == UBUNTU_TEST:
                ubuntu_tests.add((short_pkg, test))
            observed[job] += 1
    require(observed == expected and observed.keys() == test_jobs and all(count > 0 for count in observed.values()),
            f"{run}: incomplete test logs")
    notes = [f"{j}: Go {c}" + (f", harnesses {harnesses[j]}" if j in harnesses else "")
             for j, c in sorted(caches.items())]
    return values, "; ".join(notes), ubuntu_tests


def cell(values):
    if not values:
        return "not run"
    skipped = values.count(None)
    if skipped == len(values):
        return "skipped"
    measured = [v for v in values if v is not None]
    result = f"{median(measured):g} ({min(measured):g}–{max(measured):g})"
    return f"{result}; {skipped} skipped" if skipped else result


def report(ids):
    fields = "workflowName,event,displayTitle,status,attempt,headSha,createdAt,updatedAt,conclusion,jobs,url"
    samples = {"before": defaultdict(list), "after": defaultdict(list)}
    side_ubuntu_tests = {"before": None, "after": None}
    require(len(set(ids)) == len(ids), "duplicate run IDs")
    previous = revision = event = None
    print("| Run | Profile | SHA | Conclusion | Caches |\n|---|---|---|---|---|")
    for run in ids:
        info = json.loads(view(run, "--json", fields))
        profile = info["displayTitle"].removeprefix("Go / ")
        require(info["workflowName"] == "Go" and info["event"] == "workflow_dispatch" and
                info["attempt"] == 1 and info["status"] == "completed" and
                profile in ("before-pr", "after-pr", "before-main", "after-main"), f"{run}: not a completed comparison")
        side, target = profile.split("-")
        if previous:
            require(revision == info["headSha"] and event == target, f"{run}: different revision or event")
            require(previous[0] != side and previous[1] <= info["createdAt"], f"{run}: not alternating sequential runs")
        previous, revision, event = (side, info["updatedAt"]), info["headSha"], target
        result = info["conclusion"]
        cache = "excluded"
        if result == "success":
            values, cache, ubuntu_tests = measure(run, info, profile)
            group = samples[side]
            require(not group or group.keys() == values.keys(), f"{run}: inconsistent coverage")
            require(side_ubuntu_tests[side] is None or side_ubuntu_tests[side] == ubuntu_tests, f"{run}: inconsistent ubuntu test set")
            side_ubuntu_tests[side] = ubuntu_tests
            for key, value in values.items():
                if key.partition(" / ")[2] not in (INSTALL, VERIFY):
                    require(not group[key] or (group[key][0] is None) == (value is None), f"{run}: inconsistent skip for {key}")
                group[key].append(value)
        else:
            result += ": " + ", ".join(f'{j["name"]} {j["conclusion"]}' for j in info["jobs"]
                                      if j["conclusion"] not in ("success", "skipped"))
        print(f'| [{run}]({info["url"]}) | {profile} | {revision} | {result} | {cache} |')
    before, after = samples.values()
    before_seconds, after_seconds = before["Workflow"], after["Workflow"]
    require(min(len(before_seconds), len(after_seconds)) >= 5, "need five green runs per side")
    require(min(before_seconds + after_seconds) > 0, "invalid workflow duration")
    before_tests = side_ubuntu_tests["before"] or set()
    after_tests = side_ubuntu_tests["after"] or set()
    require(before_tests and before_tests == after_tests,
            f"sharded ubuntu tests differ from unsharded baseline (missing: {sorted(before_tests - after_tests)}, extra: {sorted(after_tests - before_tests)})")
    target_seconds = median(before_seconds) / 100
    ratio = median(before_seconds) / median(after_seconds)
    gap = max(0, median(after_seconds) - target_seconds)
    print(f"\n{event}: {ratio:.2f}×; target {target_seconds:g}s; gap {gap:g}s.")
    if min(before_seconds) <= max(after_seconds):
        print("Ranges overlap or worse; investigate noise.")
    else:
        print("After range entirely below before.")
    print(f"\n| Seconds: median (range) | Before (n={len(before_seconds)}) | After (n={len(after_seconds)}) |\n|---|---|---|")
    for key in ["Workflow"] + sorted((before.keys() | after.keys()) - {"Workflow"}, key=lambda k: (k.count(' / '), k)):
        label = key.replace("|", "\\|")
        print(f"| {label} | {cell(before.get(key))} | {cell(after.get(key))} |")


if __name__ == "__main__":
    report(sys.argv[1:])
