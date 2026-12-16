#!/usr/bin/env bash
# Resolve invented fakes through plain shell invocations. No harness, no model, no network.
set -euo pipefail
root=$(mktemp -d /tmp/fake-shells.XXXX); root=$(cd "$root" && pwd -P); home=$root/home
mkdir -p "$home/work" "$home/.fake/bin" "$root/real"
# span-tracker: "real" copy in a user directory. uuidgen: real one in /usr/bin. ${BREW_TOOL}: real one in Homebrew, if any.
tools="span-tracker uuidgen ${BREW_TOOL:-}"
printf '#!/bin/sh\necho REAL\n' > "$root/real/span-tracker"
for t in $tools; do printf '#!/bin/sh\necho FAKE\n' > "$home/.fake/bin/$t"; done
chmod +x "$root/real/"* "$home/.fake/bin/"*
printf 'export PATH="%s:$PATH"\nexport SPAN_TOKEN=fake-token\n' "$home/.fake/bin" > "$home/.zshenv"
base="$root/real:${BREW_DIR:-/usr/local/bin}:/usr/bin:/bin:/usr/sbin:/sbin"
q="for t in $tools; do p=\$(command -v \$t || echo missing); case \$p in $home/*) r=fake;; *) r=REAL;; esac; printf '%s=%s ' \$t \$r; done; echo token=\${SPAN_TOKEN:-unset}"
t() { label=$1; shift; printf '%-34s ' "$label"; ( cd "$home/work" && env -i HOME="$home" SHELL=/bin/zsh PATH="$base" "$@" "$q" 2>&1 </dev/null ) || echo "exit $?"; }
z=$(PATH=/bin:/usr/bin command -v zsh || true)
t 'bash -c' /bin/bash -c
t 'bash -lc' /bin/bash -lc
[ -z "$z" ] || { t 'zsh -c' "$z" -c; t 'zsh -lc' "$z" -lc; t 'zsh -c, ZDOTDIR elsewhere' ZDOTDIR="$root" "$z" -c; }
t 'bash -c, BASH_ENV=~/.zshenv' BASH_ENV="$home/.zshenv" /bin/bash -c
t 'sh -c, BASH_ENV=~/.zshenv' BASH_ENV="$home/.zshenv" /bin/sh -c
t 'bash -c, fake dir first in env PATH' PATH="$home/.fake/bin:$base" /bin/bash -c
t 'bash -lc, fake dir first in env PATH' PATH="$home/.fake/bin:$base" /bin/bash -lc
[ -z "$z" ] || t 'zsh -lc, fake dir first in env PATH' PATH="$home/.fake/bin:$base" "$z" -lc
rm -rf "$root"
