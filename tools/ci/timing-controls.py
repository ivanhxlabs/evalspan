import json
import unittest
from contextlib import redirect_stdout
from io import StringIO
from unittest.mock import patch

import timings


def timestamp(run, second):
    return f"2026-01-01T00:{int(run):02}:{second:02}Z"


def fixture(run, option, *args):
    profile = "before-pr" if int(run) % 2 else "after-pr"
    names, tests = timings.expected_jobs(profile)
    if option == "--log":
        return "\n".join(f"{name}\tTest the executables\tlog CI_{record}" for name in tests
                         for record in ('COUNT 1', 'TEST ["example", "TestOne", "pass", 1]'))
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
    return json.dumps({
        "workflowName": "Go", "event": "workflow_dispatch", "displayTitle": f"Go / {profile}",
        "attempt": 1, "status": "completed", "headSha": "example", "conclusion": "success",
        "url": "https://example.invalid", "createdAt": timestamp(run, 0), "updatedAt": timestamp(run, 50),
        "jobs": [{"name": name, "conclusion": "success", "steps": steps if name in tests else [],
                  "startedAt": timestamp(run, 0), "completedAt": timestamp(run, 49)} for name in names],
    })


class TimingControls(unittest.TestCase):
    def test_only_executed_steps_contribute_to_medians(self):
        output = StringIO()
        with patch.object(timings, "view", fixture), redirect_stdout(output):
            timings.report([str(i) for i in range(1, 11)])
        for name in ("Test on ubuntu-24.04", "Race detector on ubuntu-24.04"):
            self.assertEqual(output.getvalue().count(f"{name}: Go unknown, harnesses miss"), 2)
            self.assertEqual(output.getvalue().count(f"{name}: Go unknown, harnesses hit"), 8)
            for step, cell in [("Cache the pinned harnesses", "3 (3–3)"),
                               ("Install the pinned harnesses", "12 (12–12); 4 skipped"),
                               ("Verify the cached pinned harnesses", "2 (2–2); 1 skipped")]:
                self.assertIn(f"| {name} / {step} | {cell} | {cell} |", output.getvalue())

    def test_no_setup_path_is_inconclusive(self):
        info = json.loads(fixture("1", "--json"))
        job = next(j for j in info["jobs"] if j["steps"])
        job["steps"][1]["conclusion"] = "skipped"
        with patch.object(timings, "view", fixture), self.assertRaises(SystemExit):
            timings.measure("1", info, "before-pr")


if __name__ == "__main__":
    unittest.main()
