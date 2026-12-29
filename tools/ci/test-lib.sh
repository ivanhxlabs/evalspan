# shellcheck shell=sh

ci_tmp_dir=""

ci_cleanup() {
	if [ -n "$ci_tmp_dir" ]; then
		rm -rf "$ci_tmp_dir"
	fi
}

ci_init_tmp() {
	if [ -z "$ci_tmp_dir" ]; then
		ci_tmp_dir=$(mktemp -d)
		trap 'ci_cleanup' EXIT
	fi
}

ci_require_executables() {
	for ci_exe in "$@"; do
		if [ ! -x "$ci_exe" ]; then
			echo "missing executable: $ci_exe" >&2
			return 1
		fi
	done
}

ci_require_zsh() {
	if [ ! -x /bin/zsh ] && [ ! -x /usr/bin/zsh ]; then
		echo 'offline Claude Code, Pi and Codex CLI tests need zsh' >&2
		return 1
	fi
}

ci_require_race_binaries() {
	for ci_exe in "$@"; do
		if ! go version -m "$ci_exe" | grep -q 'build[[:space:]]*-race=true$'; then
			echo "not built with -race: $ci_exe" >&2
			return 1
		fi
	done
}

ci_focus_pattern() {
	ci_focus_file=$1
	if [ ! -f "$ci_focus_file" ] || [ ! -r "$ci_focus_file" ]; then
		echo "missing race test selection: $ci_focus_file" >&2
		return 1
	fi
	ci_pattern=$(awk '
		{
			sub(/^[[:space:]]+/, "")
			sub(/[[:space:]]+$/, "")
		}
		length($0) {
			printf "%s%s", separator, $0
			separator = "|"
		}
	' <"$ci_focus_file") || return "$?"
	if [ -z "$ci_pattern" ]; then
		echo 'empty race selection' >&2
		return 1
	fi
	printf '%s\n' "$ci_pattern"
}

ci_run_go_test() {
	ci_mode=$1
	ci_focus=${2:-}
	ci_allow_absent=${3:-}

	set -- -count=1 -json
	case "$ci_mode" in
	short)
		unset EVALSPAN_TEST_FAST_RACE_EXIT
		set -- "$@" -short
		;;
	full)
		unset EVALSPAN_TEST_FAST_RACE_EXIT
		set -- "$@" -timeout=20m
		;;
	race)
		export CGO_ENABLED=1
		export EVALSPAN_TEST_FAST_RACE_EXIT=1
		set -- "$@" -race -timeout=25m
		;;
	focused|local-focused)
		ci_pattern=$(ci_focus_pattern "$ci_focus") || return "$?"
		export CGO_ENABLED=1
		unset EVALSPAN_TEST_FAST_RACE_EXIT
		set -- "$@" -race -timeout=15m -run "^($ci_pattern)$"
		;;
	*)
		echo "unknown test mode: $ci_mode" >&2
		return 1
		;;
	esac

	ci_init_tmp
	ci_events="$ci_tmp_dir/events.json"

	echo "go test $* ./..."
	if ! go test "$@" ./... >"$ci_events"; then
		go run ./tools/ci/testcheck --dump-output "$ci_events" >&2
		return 1
	fi

	set -- --mode "$ci_mode"
	case "$ci_mode" in
	focused|local-focused)
		set -- "$@" --focus "$ci_focus"
		;;
	esac
	if [ -n "$ci_allow_absent" ]; then
		set -- "$@" --allow-absent "$ci_allow_absent"
	fi
	go run ./tools/ci/testcheck "$@" "$ci_events"
}
