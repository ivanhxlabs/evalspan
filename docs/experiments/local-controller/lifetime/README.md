# Synthetic lifetime experiment

Use a disposable copy of this directory on the same Mac, with the verified offline Go kit and pinned Ubuntu image described in the [experiment index](../README.md). Check `docker image inspect ubuntu:26.04 --format '{{.Id}}'` against that digest before running. The original Chrome run used installed headless Chrome with a disposable profile and loopback proxy/resolver restrictions, not a verified OS-level firewall. Stop if Chrome is absent; the active-terminal checks do not need it. Port 18765 on loopback must be free. No service is exposed to the LAN. The only job and approval are synthetic.

## Active terminal (native Mac and Linux guest)

From this directory (`bash`), where `KIT` points at the verified kit:

```sh
export KIT=$(find "$TMPDIR" -maxdepth 1 -type d -name 'evalspan-go-sqlite.*' -print)
mkdir -p cache tmp
export GOTOOLCHAIN=local GOPROXY=off GOENV=off GOWORK=off CGO_ENABLED=0
export GOMODCACHE="$KIT/modcache" GOCACHE="$PWD/cache" GOTMPDIR="$PWD/tmp"
for os in darwin linux; do
  case "$os" in darwin) target=app-mac ;; linux) target=app-linux ;; esac
  GOOS=$os GOARCH=arm64 sandbox-exec -p '(version 1)(allow default)(deny network*)' \
    "$KIT/go/bin/go" build -mod=readonly -o "$target" .
done
GOOS=linux GOARCH=arm64 sandbox-exec -p '(version 1)(allow default)(deny network*)' \
  "$KIT/go/bin/go" build -mod=readonly -o guest-driver ./guestpty
python3 terminal-active.py
sh guest-run.sh
```

The terminal client posts a fake approval itself. The Mac PTY and the Linux guest PTY tests close the PTY master while the client is waiting. The subprocess receipt is independent of the SQLite status update; the reattachment checks fetch the original ID twice. [Mac transcript](terminal-active.log) includes an earlier host-side Docker PTY run that did **not** show guest HUP. [Linux guest transcript](guest-run.log) shows actual guest HUP. The first guest attempt used a blocking PTY read and delayed closure until after work finished ([transcript](guest-run-first-attempt.log)).

## Original Chrome and HTTP-client disconnects

In a **separate disposable copy**, replace `main.go` with `main-original.go.txt` before rebuilding the two binaries as above. Run `python3 run-original.py`. The [original transcript](run.log) is evidence of Mac Chrome disconnect and Linux protocol-only HTTP disconnect, not Linux browser support. The original terminal part merely killed a waiter unrelated to the active job; use the stronger terminal tests above. A Chrome startup attempt failed before the recorded successful run. No Linux browser was found in the bounded inventory in `terminal-active.log` and none was downloaded. The scripts remove the disposable profile/container but retain synthetic Mac database and receipt files; discard the scratch copy after review.
