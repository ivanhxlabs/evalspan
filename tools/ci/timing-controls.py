import json
import unittest
from contextlib import redirect_stdout
from io import StringIO
from unittest.mock import patch

import timings


def timestamp(run, second):
    return f"2026-01-01T00:{int(run):02}:{second:02}Z"


SHARD_TESTS = {
    3: {
        "Test on ubuntu-24.04 (1/3)": [('e2e', 'TestOne', 'pass', 1), ('e2e', 'TestOne/a / b', 'pass', 1)],
        "Test on ubuntu-24.04 (2/3)": [('e2e', 'TestSetup', 'skip', 0)],
        "Test on ubuntu-24.04 (3/3)": [('tools/ci/diffmap', 'TestDiffMap', 'pass', 2)],
    },
    2: {
        "Test on ubuntu-24.04 (1/2)": [('e2e', 'TestOne', 'pass', 1), ('e2e', 'TestOne/a / b', 'pass', 1), ('tools/ci/diffmap', 'TestDiffMap', 'pass', 2)],
        "Test on ubuntu-24.04 (2/2)": [('e2e', 'TestSetup', 'skip', 0)],
    },
}

BEFORE_UBUNTU_TESTS = [
    ('e2e', 'TestOne', 'pass', 1),
    ('e2e', 'TestOne/a / b', 'pass', 1),
    ('e2e', 'TestSetup', 'pass', 120),
    ('tools/ci/diffmap', 'TestDiffMap', 'pass', 2),
]

RACE_TESTS = [('e2e', 'TestRace', 'pass', 3)]


def test_step(job):
    return "Test the race-enabled executables" if job.startswith("Race detector on ") else "Test the built executables"


def format_records(job, records, unknown_steps):
    shard = timings.SHARD_RE.fullmatch(job)
    unknown = unknown_steps and shard
    step = "UNKNOWN STEP" if unknown else test_step(job)
    prefix = f"{job}\t{step}\t2026-01-01T00:02:21.1234567Z "
    lines = []
    if unknown:
        lines.extend([prefix + '##[group]Run tools/ci/test.sh "$MODE"',
                      prefix + "  MODE: short", prefix + f"  SHARD: {shard[1]}/{shard[2]}",
                      prefix + "##[endgroup]"])
    for pkg, test, action, elapsed in records:
        payload = json.dumps([f"github.com/ivanhxlabs/evalspan/{pkg}", test, action, elapsed])
        lines.append(f"{prefix}CI_TEST {payload}")
    lines.append(f"{prefix}CI_COUNT {len(records)}")
    return lines


def make_fixture(shards=3, target="pr", omit_test=None, dup_test=False, drop_shard=None, zero_shard=None,
                 unknown_steps=False):
    def fixture(run, option, *args):
        profile = f"before-{target}" if int(run) % 2 else f"after-{target}"
        if profile.startswith("after-"):
            names, tests = timings.expected_jobs(profile, shards=shards)
        else:
            names, tests = timings.expected_jobs(profile)
        if option == "--log":
            lines = []
            for name in sorted(tests):
                if name.startswith("Race detector on "):
                    recs = list(RACE_TESTS)
                elif name == "Test on ubuntu-24.04":
                    recs = list(BEFORE_UBUNTU_TESTS)
                elif name in SHARD_TESTS[shards]:
                    recs = list(SHARD_TESTS[shards][name])
                    if omit_test is not None:
                        recs = [r for r in recs if r[1] != omit_test]
                    if dup_test and name.endswith(f"(2/{shards})"):
                        recs.append(('e2e', 'TestOne', 'pass', 1))
                    if zero_shard == name:
                        recs = []
                else:
                    recs = [('e2e', 'TestOne', 'pass', 1)]
                lines.extend(format_records(name, recs, unknown_steps))
            return "\n".join(lines)
        hit = int(run) > 2
        steps = [
            {"name": name, "conclusion": "success" if active else "skipped",
             "startedAt": timestamp(run, start), "completedAt": timestamp(run, end if active else start)}
            for name, active, start, end in [
                ("Cache the pinned harnesses", True, 0, 3),
                ("Install the pinned harnesses", not hit, 3, 15),
                ("Verify the cached pinned harnesses", hit, 3, 5),
            ]
        ]
        job_list = []
        for name in sorted(names):
            if profile.startswith("after-") and drop_shard == name:
                continue
            start_s, end_s = 0, 49
            if name == "Test on ubuntu-24.04 (1/3)":
                start_s, end_s = 2, 22
            elif name == "Test on ubuntu-24.04 (2/3)":
                start_s, end_s = 5, 32
            elif name == "Test on ubuntu-24.04 (3/3)":
                start_s, end_s = 4, 24
            job_list.append({
                "name": name, "conclusion": "success",
                "steps": steps + [{"name": test_step(name), "conclusion": "success",
                                   "startedAt": timestamp(run, 16), "completedAt": timestamp(run, end_s)}] if name in tests else [],
                "startedAt": timestamp(run, start_s), "completedAt": timestamp(run, end_s),
            })
        return json.dumps({
            "workflowName": "Go", "event": "workflow_dispatch", "displayTitle": f"Go / {profile}",
            "attempt": 1, "status": "completed", "headSha": "example", "conclusion": "success",
            "url": "https://example.invalid", "createdAt": timestamp(run, 0), "updatedAt": timestamp(run, 50),
            "jobs": job_list,
        })
    return fixture


class TimingControls(unittest.TestCase):
    def test_only_executed_steps_contribute_to_medians_and_sharded_after_aggregates(self):
        output = StringIO()
        with patch.object(timings, "view", make_fixture(shards=3, target="pr")), redirect_stdout(output):
            timings.report([str(i) for i in range(1, 11)])
        text = output.getvalue()
        self.assertEqual(text.count("Race detector on ubuntu-24.04: Go unknown, harnesses miss"), 2)
        self.assertEqual(text.count("Race detector on ubuntu-24.04: Go unknown, harnesses hit"), 8)
        self.assertEqual(text.count("Test on ubuntu-24.04: Go unknown, harnesses miss"), 1)
        self.assertEqual(text.count("Test on ubuntu-24.04: Go unknown, harnesses hit"), 4)
        for idx in (1, 2, 3):
            shard = f"Test on ubuntu-24.04 ({idx}/3)"
            self.assertEqual(text.count(f"{shard}: Go unknown, harnesses miss"), 1)
            self.assertEqual(text.count(f"{shard}: Go unknown, harnesses hit"), 4)
        self.assertIn("| Test on ubuntu-24.04 | 49 (49–49) | 30 (30–30) |", text)
        self.assertIn("| Test on ubuntu-24.04 (1/3) | not run | 20 (20–20) |", text)
        self.assertIn("| Test on ubuntu-24.04 (2/3) | not run | 27 (27–27) |", text)
        self.assertIn("| Test on ubuntu-24.04 (3/3) | not run | 20 (20–20) |", text)
        self.assertIn("| Test on ubuntu-24.04 / e2e / TestOne | 1 (1–1) | 1 (1–1) |", text)
        self.assertIn("| Test on ubuntu-24.04 / e2e / TestSetup | 120 (120–120) | skipped |", text)
        self.assertIn("| Test on ubuntu-24.04 / tools/ci/diffmap / TestDiffMap | 2 (2–2) | 2 (2–2) |", text)
        for step, cell in [("Cache the pinned harnesses", "3 (3–3)"),
                           ("Install the pinned harnesses", "12 (12–12); 4 skipped"),
                           ("Verify the cached pinned harnesses", "2 (2–2); 1 skipped")]:
            self.assertIn(f"| Race detector on ubuntu-24.04 / {step} | {cell} | {cell} |", text)

    def test_two_shard_after_main_passes(self):
        output = StringIO()
        with patch.object(timings, "view", make_fixture(shards=2, target="main")), redirect_stdout(output):
            timings.report([str(i) for i in range(1, 11)])
        text = output.getvalue()
        self.assertIn("| Test on ubuntu-24.04 (1/2) | not run | 49 (49–49) |", text)
        self.assertIn("| Test on ubuntu-24.04 (2/2) | not run | 49 (49–49) |", text)
        self.assertIn("| Test on ubuntu-24.04 / tools/ci/diffmap / TestDiffMap | 2 (2–2) | 2 (2–2) |", text)

    def test_hosted_unknown_steps_match_named_shards(self):
        named = make_fixture()
        hosted = make_fixture(unknown_steps=True)
        info = json.loads(hosted("2", "--json"))
        with patch.object(timings, "view", named):
            expected = timings.measure("2", info, "after-pr")
        with patch.object(timings, "view", hosted):
            self.assertEqual(timings.measure("2", info, "after-pr"), expected)

    def test_hosted_shard_requires_attributed_complete_records(self):
        hosted = make_fixture(unknown_steps=True)
        info = json.loads(hosted("2", "--json"))
        log = hosted("2", "--log")
        for original, replacement in [
            ('Run tools/ci/test.sh "$MODE"', 'Run go build'),
            ('SHARD: 1/3', 'SHARD: 2/3'),
            ('##[endgroup]', 'Post job cleanup.'),
            ('CI_COUNT 2', 'CI_COUNT 3'),
            ('CI_COUNT 2', 'CI_COUNT +2'),
            ('"TestOne", "pass", 1]', '"TestOne", "pass", null]'),
            ('CI_COUNT 2', 'missing count'),
            ('CI_TEST ["github.com/ivanhxlabs/evalspan/e2e", "TestOne"', 'missing test'),
        ]:
            with self.subTest(replacement=replacement), patch.object(timings, "view", return_value=log.replace(original, replacement, 1)):
                with self.assertRaises(SystemExit):
                    timings.measure("2", info, "after-pr")

    def test_hosted_shard_malformed_json_is_not_ignored(self):
        hosted = make_fixture(unknown_steps=True)
        info = json.loads(hosted("2", "--json"))
        log = hosted("2", "--log").replace('"TestOne", "pass", 1]', '"TestOne", "pass", ]', 1)
        with patch.object(timings, "view", return_value=log), self.assertRaises(json.JSONDecodeError):
            timings.measure("2", info, "after-pr")

    def test_no_setup_path_is_inconclusive(self):
        fx = make_fixture()
        info = json.loads(fx("1", "--json"))
        job = next(j for j in info["jobs"] if j["steps"])
        job["steps"][1]["conclusion"] = "skipped"
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit):
            timings.measure("1", info, "before-pr")

    def test_duplicate_test_across_shards_is_inconclusive(self):
        fx = make_fixture(shards=3, dup_test=True)
        info = json.loads(fx("2", "--json"))
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit) as ctx:
            timings.measure("2", info, "after-pr")
        self.assertIn("TestOne", str(ctx.exception))

    def test_missing_shard_is_inconclusive(self):
        fx = make_fixture(shards=3, drop_shard="Test on ubuntu-24.04 (3/3)")
        info = json.loads(fx("2", "--json"))
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit) as ctx:
            timings.measure("2", info, "after-pr")
        self.assertIn("incomplete shard set", str(ctx.exception))

    def test_zero_test_shard_is_inconclusive(self):
        fx = make_fixture(shards=3, zero_shard="Test on ubuntu-24.04 (3/3)")
        info = json.loads(fx("2", "--json"))
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit) as ctx:
            timings.measure("2", info, "after-pr")
        self.assertIn("incomplete test logs", str(ctx.exception))

    def test_missing_test_across_shards_vs_before_is_inconclusive(self):
        output = StringIO()
        with patch.object(timings, "view", make_fixture(shards=2, omit_test="TestDiffMap")), redirect_stdout(output):
            with self.assertRaises(SystemExit) as ctx:
                timings.report([str(i) for i in range(1, 11)])
        self.assertIn("TestDiffMap", str(ctx.exception))

    def test_missing_subtest_with_delimiter_in_name_is_inconclusive(self):
        output = StringIO()
        with patch.object(timings, "view", make_fixture(shards=3, omit_test="TestOne/a / b")), redirect_stdout(output):
            with self.assertRaises(SystemExit) as ctx:
                timings.report([str(i) for i in range(1, 11)])
        self.assertIn("TestOne/a / b", str(ctx.exception))

    def test_before_rejects_sharded_jobs(self):
        fx = make_fixture(shards=3)
        info = json.loads(fx("2", "--json"))
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit) as ctx:
            timings.measure("2", info, "before-pr")
        self.assertIn("unexpected job set", str(ctx.exception))

    def test_after_rejects_unsharded_ubuntu_job(self):
        fx = make_fixture(shards=3)
        info = json.loads(fx("1", "--json"))
        info["jobs"] = [j for j in info["jobs"] if j["name"] in ("Lint", "Dependency audit", "Test on ubuntu-24.04", "Race detector on ubuntu-24.04")]
        with patch.object(timings, "view", fx), self.assertRaises(SystemExit) as ctx:
            timings.measure("1", info, "after-pr")
        self.assertIn("expected sharded Test on ubuntu-24.04 jobs", str(ctx.exception))


if __name__ == "__main__":
    unittest.main()
