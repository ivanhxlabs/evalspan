# What if the controller dies before recording the worker?

**Decision experiment, not an EvalSpan implementation.** On macOS 27.2.1 arm64, a single local owner and prepaid attempts prevented duplicate starts in the tested schedules. This costs availability: after two different crashes the same durable state corresponded to **zero or one** actual operations. A replacement could not safely infer which from the database. A detached writer also outlived its foreground group. Neither the lock nor a process-group signal accounted for it.

## Reproduce

Run `python3 -I probe.py` in this directory on a disposable local Mac with Python 3.11+ and SQLite. No packages, credentials, services or network access required. Tested with Python 3.15.2 and SQLite 3.54.1. The driver creates a private temporary directory per case; it launches copies of this file with an empty environment, uses local Unix sockets, kills its own test processes and discards the directories. It expects orphan reaping by the OS. Use assertions; do not import this as a service. [Observed output](observed.txt) is the common normalized output of two complete runs of [the probe](probe.py), 19 cases each. No timing or statistical claim.

The fake appends its role and PID before responding. Only fake processes write the append-only observation file. The driver compares the ordered launches, checks the independent detached writes, waits for logged PIDs to disappear and checks that writes stay stopped for another 100 ms. Output omits PIDs, random IDs and repetitive ticks. A `trial` in a negative test may be **setup**, not a second start. Assertions check intermediate states before printing a row. This checks the known fixture tree, not discovery of arbitrary children.

## Where dispatch is stopped

`controller` obtains a nonblocking exclusive `flock` on a stable file before opening SQLite, serving or starting work. `Owner.handle` is single threaded. It charges one subject (including retries) or judge credit and commits a held permit with the owner epoch and active interval before launch. The synchronous SQLite transaction is not atomic with `Popen`. The release branch rechecks ownership, stop state, fake route, unresolved older reservations, time, matching prepaid permit and concurrency immediately before the only fake launch site. A reservation uses the last available credit; release checks the permit, not whether *another* credit remains. Revocation and dispatch are ordered by the same owner. Receipt of a client request is not its commitment. The short synchronous test jobs can delay processing a stop; no cancellation latency bound was tested.

The controller persists one invented batch and one saved answer, not a general scheduler. Keys, fault switches, time grants and the `attest` command are **trusted test inputs**, not public commands, authentication or an adapter protocol. `attest` is a test oracle: the driver knows the only possible fake tree and verifies cleanup or a controlled pre-launch cut. It does not refund an attempt. Do not let a real caller assert cleanup. Absent independent evidence, remain blocked.

## Observations

| Forced interleaving | Independent operation and durable state |
| --- | --- |
| Kill inside the reservation transaction | No operation, credit intact. Explicit new reservation and release produced one trial. |
| Kill just after commit | No operation. One charged hold without a PID; takeover refused release and new work. Even after reconciliation no credit remained. |
| Kill after fake operation, before registration | One operation, same charged hold and no PID. No replay. A missing worker record is not proof of no launch. |
| Kill after saving a wrong answer before grading | One trial. Restart retained the wrong answer and missing grade. One separate judge consumed the saved answer and returned failure. No second trial. A separate spare-credit control refused replay of a completed failure. |
| Two owner processes released together for one remaining attempt | One acquired the lock and launched; the other reported contention. One trial in the log, zero subject credits left. |
| Unreachable socket during stalled shutdown | Another process was refused after the synthetic 150 ms idle interval. In a separate forced handoff, the still-running old owner refused release after closing its lock; the new owner rejected the older permit. |
| Lost reply | Submitter closed without reading. The driver waited for its exit before allowing the controller to start the approved fake. Two independent concurrent identical retries returned the same batch and evaluation IDs; a changed scope was refused. One operation. Same IDs and saved result after restart. |
| Trial, transient retry and judge at the release gate | Each refused changed effective route. With changed submission, wrong-scope release, revoke and correct release all outstanding in that order, none launched. In reverse order an admitted trial ran once, and revoke blocked the next. Depleted budgets and absent permits refused retry and judge. The positive transient case launched one trial and one retry. |
| Overlap, crash and downtime | Two workers started at synthetic times 0 and 5. At 10, 50 of 60 remained; at 16 after takeover, 44. Reconciliation at 20 left 40, still 40 at 1000 after verified pause. At 1040 a prepaid release was refused. A separate unknown clock interval required a new time grant and preserved the already charged attempt. |
| Foreground group stopped, child in another session | The driver observed a later tick **after** the foreground PID disappeared. The stopped controller refused queued and new work. |
| Controller killed before registering a still-active tree | New owner had no recorded PID. It blocked queued and new dispatch with spare credit. After separate foreground cleanup the child still wrote. The driver stopped the bounded child via its fixture flag and checked exit. Reconciling only one of two holds was insufficient. After both, the old permit still failed; an explicit fresh trial spent the last credit. The two logged trials straddle verified cleanup, not duplicate dispatch. |

## Limits

The fake route is a string; the local socket is test plumbing. Real browser and terminal disconnects, peer authorization, real harness descendants, Go and its SQLite driver, Linux, power loss, actual reboot clocks, external route changes during spawn, OS containment, true quota and provider-side behavior remain unverified. A deterministic cut or forced socket order is not all possible schedules. The known tree and synthetic time demonstrate a refusal policy, not production evidence of termination, automatic recovery, real-time deadline enforcement or exactly-once provider execution. This fixture intentionally gives up ambiguous capacity; it does not prove a safe refund mechanism.
