# shellcheck shell=sh

read_mise_tool() {
	awk -v want="$1" '
	BEGIN { in_tools = 0; saw_tools = 0; count = 0; err = 0 }
	{
		line = $0
		sub(/^[[:space:]]+/, "", line)
		sub(/[[:space:]]+$/, "", line)
		if (line == "") next
		if (line ~ /^\[[^]]+\]([[:space:]]*#.*)?$/) {
			header = line
			sub(/[[:space:]]*#.*$/, "", header)
			if (header == "[tools]") {
				saw_tools++
				if (saw_tools > 1) {
					print "duplicate [tools] section in mise.toml" > "/dev/stderr"
					err = 1
				}
				in_tools = 1
			} else {
				in_tools = 0
			}
			next
		}
		if (!in_tools) next
		eq = index(line, "=")
		if (eq == 0) next
		key = substr(line, 1, eq - 1)
		sub(/[[:space:]]+$/, "", key)
		val = substr(line, eq + 1)
		sub(/^[[:space:]]+/, "", val)
		if (key == want) {
			count++
			if (count > 1) {
				print "duplicate mise.toml [tools] entry for " want > "/dev/stderr"
				err = 1
			}
			if (val ~ /^"[^"]*"[[:space:]]*(#.*)?$/) {
				split(val, parts, /"/)
				found = parts[2]
			} else {
				print "invalid mise.toml [tools] value for " want ": " val > "/dev/stderr"
				err = 1
			}
		}
	}
	END {
		if (err) exit 2
		if (count == 1) print found
	}
	' "${2:-mise.toml}"
}

require_exact_semver() {
	tool_label=$1
	tool_val=$2
	if [ -z "$tool_val" ] || ! printf '%s\n' "$tool_val" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
		echo "mise.toml $tool_label ($tool_val) must be an exact x.y.z version pin" >&2
		return 1
	fi
}
