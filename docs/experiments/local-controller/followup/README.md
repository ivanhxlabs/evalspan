# Controller follow-up: Linux browser and first writes

Throwaway probes for [Can a local controller protect evidence and survive client disconnects on macOS and Linux?](https://github.com/ivanhxlabs/evalspan/issues/54). Read alongside the [original access, storage and lifetime observations](../README.md). These are separate mechanisms, not an integrated controller. No live model runs, accounts, provider requests or paid work. The only new download was the approved Microsoft browser image, removed after use.

## Linux browser

[Driver](../lifetime/browser.py) · [Both runs](../lifetime/browser.log)

Go 1.27.5, modernc.org/sqlite v1.64.0, unchanged [active lifetime fixture](../lifetime/main.go), arm64 Linux 7.0.14-linuxkit. The server ran in pinned Ubuntu 26.04.1 Docker, the client in a separate Ubuntu 24.04.3 container with Chromium 141.0.7390.37 as PID 1. Both shared the server's `--network=none` namespace. Only the server mounted the fixture executable, read-only. The browser ran headless without its internal sandbox, non-root, with no host mounts, no capabilities, a temporary profile, and only the synthetic local page. This is a disconnect test, not a browser security test. The page itself sends a fake approval from JavaScript; this does not demonstrate human consent.

Two fresh stores, same executable, page, job ID and five-second fake. In both runs the worker was visible in `/proc`, the status was approved without a receipt and the receipt file was absent. In the control the browser remained running through completion. In the second run the browser container was killed (137); the server recorded `CLIENT_DISCONNECTED` while the job was still approved, then `RECEIPT` five seconds after approval. In each run the independent worker file and two new status clients agreed on `browser-job` and `fake-receipt-browser-job`. Not a test of UI restoration, general job ID generation, controller restart or exactly-once dispatch.

To repeat offline, first verify the [kit and Ubuntu image](../README.md). Require the pre-staged `linux/arm64` Microsoft Playwright v1.56.1-noble manifest `sha256:0dbd754198e27995355163ddb7e4e0d727eb841eade98df3432cd4daea772e91` (index `sha256:f1e7e01021efd65dd1a2c56064be399f3e4de00fd021ac561325f2bfbb2b837a`). Stop if absent. In a disposable copy of `../lifetime`, set the [offline build environment](../lifetime/README.md) through the exports before the loop. Then run:

```sh
GOOS=linux GOARCH=arm64 sandbox-exec -p '(version 1)(allow default)(deny network*)' \
  "$KIT/go/bin/go" build -mod=readonly -trimpath -buildvcs=false -o app-linux .
shasum -a 256 app-linux  # c2fcdb27ae4f634765c1e205f71d5c29856a7506985a79561d108b4862ca483d
python3 browser.py
```

## First writes and interruptions

[Driver](run.py) · [Probe](probe.go) · [Transcript by OS](storage.log)

From this directory with `KIT` exported as above, run `python3 run.py`. It copies the pinned SQLite Go source into scratch and inserts a buffer observer at the entry to the Unix VFS `_unixWrite` function **before** the underlying write. This is an instrumented build, not the original driver binary. The verified module cache stays unchanged. Builds and native execution use Mac network denial. The Linux binary runs in the same pinned Ubuntu container image as the lifetime server, network disabled. Both use private scratch directories. Raw controls deliberately write invented markers, never real data.

| Observation per filtered run | macOS 27.2.1 / Darwin 27.2.0 arm64 | Ubuntu 26.04.1 / Linux 7.0.14-linuxkit arm64 |
| --- | --- | --- |
| DELETE journal mode | 2 staging buffers, 8 DB, 27 journal; zero marker hits | 2 staging buffers, 8 DB, 27 journal; zero marker hits |
| WAL mode | 2 staging buffers, 4 DB, 2 journal, 13 WAL; zero marker hits | 2 staging buffers, 4 DB, 2 journal, 13 WAL; zero marker hits |
| Interrupted filtering and publication | Safe fact, zero payload rows; temp but no published reference | Same |
| Grant expiry during downtime | Same client denied both reads before raw unlink | Same |
| Selective then full removal | Stale index and copy after selective exit; B copy and index after full exit; final inventory empty | Same |

Only filtering changed within each journal-mode pair. The intentionally unfiltered controls produced marker hits in the staging buffer, database and respective journal or WAL on each OS. The fixture commits one row, rolls back a second and rewrites the first page so an old value reaches the rollback journal. The test scans individual buffers for whole literal markers; the staging observer runs immediately before `os.WriteFile`. It cannot rule out split or encoded markers, other writes, upstream logs or network disclosure. The error and cache fields are invented values, not an actual cache or every error path.

Independent child processes exit with code 73 at named boundaries, not a power failure. A client keeps the original grants through a server outage and reuses them over stdin with fresh handlers. The fake clock advances while down; cleanup stops before unlink. The present raw file cannot be fetched through either expired grant. Bytes already returned remain with the client. This is not a streaming response or real dashboard view.

**Counterexample:** revoke A in the current index and unlink its primary file, then exit. The current index denies A and still allows B. A closed-database snapshot taken earlier still permits A and `a.copy` contains its bytes. The current index alone cannot establish deletion. Remove the stale snapshot and A copy, verify B and A's revoked reference, then revoke B and interrupt full cleanup. The remaining index and B copy must still count as incomplete. Only the final directory inventory establishes removal of the listed fixture files. No actual restore, arbitrary backup discovery, forensic erasure or full migration qualification was tested.
