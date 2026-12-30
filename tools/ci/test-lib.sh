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

ci_run_sharded_short() {
	ci_shard=$1
	unset EVALSPAN_TEST_FAST_RACE_EXIT

	ci_init_tmp
	ci_list_events="$ci_tmp_dir/list-events.json"
	ci_expected="$ci_tmp_dir/expected.tsv"
	ci_events="$ci_tmp_dir/events.json"
	ci_pkg_events="$ci_tmp_dir/pkg-events.json"
	ci_pkgs="$ci_tmp_dir/pkgs.txt"

	echo "go test -count=1 -json -list '^Test' ./..."
	if ! go test -count=1 -json -list '^Test' ./... >"$ci_list_events"; then
		go run ./tools/ci/testcheck --dump-output "$ci_list_events" >&2
		return 1
	fi

	if ! go run ./tools/ci/testcheck --partition --shard "$ci_shard" "$ci_list_events" >"$ci_expected"; then
		return 1
	fi

	: >"$ci_events"
	awk -F '\t' '!seen[$1]++ { print $1 }' <"$ci_expected" >"$ci_pkgs"
	while IFS= read -r ci_pkg; do
		[ -n "$ci_pkg" ] || continue
		ci_pkg_pattern=$(awk -F '\t' -v target="$ci_pkg" '
			$1 == target {
				printf "%s%s", separator, $2
				separator = "|"
			}
		' <"$ci_expected") || return "$?"
		if [ -z "$ci_pkg_pattern" ]; then
			echo "empty shard selection for package $ci_pkg" >&2
			return 1
		fi
		echo "go test -count=1 -json -short (shard $ci_shard) $ci_pkg"
		if ! go test -count=1 -json -short -run "^($ci_pkg_pattern)$" "$ci_pkg" >"$ci_pkg_events"; then
			go run ./tools/ci/testcheck --dump-output "$ci_pkg_events" >&2
			return 1
		fi
		cat "$ci_pkg_events" >>"$ci_events"
	done <"$ci_pkgs"

	go run ./tools/ci/testcheck --mode short --shard "$ci_shard" --expected-list "$ci_expected" "$ci_events"
}

ci_run_go_test() {
	ci_mode=$1
	ci_focus=${2:-}
	ci_allow_absent=${3:-}
	ci_shard=${4:-}

	if [ -n "$ci_shard" ]; then
		if [ "$ci_mode" != short ]; then
			echo "sharding is only supported in short mode, not $ci_mode" >&2
			return 1
		fi
		ci_run_sharded_short "$ci_shard"
		return "$?"
	fi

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
