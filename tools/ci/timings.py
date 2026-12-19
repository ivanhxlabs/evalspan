"""Read one alternating PR or main experiment from GitHub Actions, in run order."""

import json
import subprocess
import sys
from collections import defaultdict
from datetime import datetime
from statistics import median


def require(condition, message):
    if not condition:
        sys.exit(f"Inconclusive: {message}")


def view(run, *args):
    require(run.isdecimal(), f"expected a numeric run ID, got {run}")
    return subprocess.check_output(["gh", "run", "view", run, *args], text=True)


def seconds(start, end):
    def parse(value):
        return datetime.fromisoformat(value.replace("Z", "+00:00"))
    return (parse(end) - parse(start)).total_seconds()


def expected_jobs(profile):
    checks = {"Lint", "Dependency audit"}
    tests = {"Test on ubuntu-24.04", "Race detector on ubuntu-24.04"}
    if profile.startswith("before-"):
        checks.add("Cross-build")
        tests.add("Test on macos-15")
    if profile == "before-main":
        tests.update(["Test on ubuntu-24.04-arm", "Test on macos-15-intel", "Race detector on macos-15"])
    return checks | tests, tests


def measure(run, info, profile):
    jobs = {j["name"]: j for j in info["jobs"] if j["conclusion"] == "success"}
    expected_jobs_set, test_jobs = expected_jobs(profile)
    require(jobs.keys() == expected_jobs_set, f"{run}: unexpected job set {list(jobs)}")
    values = {"Workflow": seconds(info["createdAt"], info["updatedAt"])}
    for name, job in jobs.items():
        values[name] = seconds(job["startedAt"], job["completedAt"])
        for step in job["steps"]:
            if step["name"].startswith(("Install the pinned", "Build the executables", "Test the ")):
                values[f'{name} / {step["name"]}'] = seconds(step["startedAt"], step["completedAt"])
    caches = {name: "unknown" for name in jobs}
    observed = defaultdict(int)
    expected = {}
    for line in view(run, "--log").splitlines():
        fields = line.split("\t", 2)
        if len(fields) != 3:
            continue
        job, step, text = fields
        if step.startswith("Run actions/setup-go@"):
            if "Cache restored from key:" in text:
                caches[job] = "hit"
            elif "Cache not found" in text:
                caches[job] = "miss"
        if not step.startswith("Test the "):
            continue
        if " CI_COUNT " in text:
            expected[job] = int(text.split(" CI_COUNT ", 1)[1])
        if " CI_TEST " in text:
            package, test, action, elapsed = json.loads(text.split(" CI_TEST ", 1)[1])
            key = f"{job} / {package.removeprefix('github.com/ivanhxlabs/evalspan/')} / {test}"
            require(key not in values and action in ("pass", "skip"), f"{run}: ambiguous {key}")
            values[key] = elapsed if action == "pass" else None
            observed[job] += 1
    require(observed == expected and observed.keys() == test_jobs,
            f"{run}: incomplete test logs")
    return values, ", ".join(f"{j}: {c}" for j, c in sorted(caches.items()))


def cell(values):
    if not values:
        return "not run"
    if values[0] is None:
        return "skipped"
    return f"{median(values):g} ({min(values):g}–{max(values):g})"


def report(ids):
    fields = "workflowName,event,displayTitle,status,attempt,headSha,createdAt,updatedAt,conclusion,jobs,url"
    samples = {"before": defaultdict(list), "after": defaultdict(list)}
    require(len(set(ids)) == len(ids), "duplicate run IDs")
    previous = revision = event = None
    print("| Run | Profile | SHA | Conclusion | Go cache |\n|---|---|---|---|---|")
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
            values, cache = measure(run, info, profile)
            group = samples[side]
            require(not group or group.keys() == values.keys(), f"{run}: inconsistent coverage")
            for key, value in values.items():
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
