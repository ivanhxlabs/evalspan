#!/bin/bash
# Ask each harness whether the real sign-in works from a trial home. Run only with the owner's approval. Sends no prompt; prints no identity.
set -u; U=$HOME; CL=$(readlink -f "$(command -v claude)"); PI=$(command -v pi); N=$(dirname "$(command -v node)")
H=$(mktemp -d "${TMPDIR:-/tmp}/trial-XXXX")
go() { env -i HOME="$H" USER="$USER" PATH="$N:/usr/bin:/bin:/usr/sbin:/sbin" LANG=C.UTF-8 DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 PI_OFFLINE=1 "$@" 2>/dev/null; }
ask() { echo "$1"
  go "$CL" auth status | python3 -c 'import json,sys; j=json.load(sys.stdin); print("  Claude Code:", {k: j.get(k) for k in ("loggedIn","authMethod")})'
  go "$PI" auth check --provider openai --json --no-refresh | python3 -c 'import json,sys; j=json.load(sys.stdin); print("  Pi:", {k: j[k] for k in ("status","reason") if k in j})'; }
ask "empty trial home (control)"
rm -rf "$H/.claude" "$H/.pi"; mkdir -p "$H/.pi/agent" "$H/Library"
ln -s "$U/.claude" "$H/.claude"; ln -s "$U/.pi/agent/auth.json" "$H/.pi/agent/auth.json"; [ "$(uname)" = Darwin ] && { rm -rf "$H/Library/Keychains"; ln -s "$U/Library/Keychains" "$H/Library/Keychains"; }
ask "trial home with the links"
rm -f "$H/.claude" "$H/.pi/agent/auth.json" "$H/Library/Keychains"; rm -rf "$H"
