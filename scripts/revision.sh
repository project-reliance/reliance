#!/bin/sh
# Prints the revision stamp of the source that this module is built from,
# as one line: 40 lowercase hex digits, the same with +dirty when the source
# holds changes that are not committed, or unknown. It always ends with exit
# status 0, so a build never fails on the stamp.
#
# The stamp comes only from git in the directory that holds go.mod, and only
# when that directory is the top of a git working tree that tracks go.mod.
# A copy of the source that lies inside some other repository gets unknown,
# so the stamp never names a source that the build was not made from.

# Variables like these could point git at another repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

stamp() {
	case $0 in
	*/*) script_dir=${0%/*} ;;
	*) script_dir=. ;;
	esac
	module_dir=$(CDPATH='' cd -- "$script_dir/.." && pwd -P) || return 1
	[ -f "$module_dir/go.mod" ] || return 1
	cd -- "$module_dir" || return 1

	top=$(git rev-parse --show-toplevel 2>/dev/null) || return 1
	[ -n "$top" ] || return 1
	top=$(CDPATH='' cd -- "$top" && pwd -P) || return 1
	[ "$top" = "$module_dir" ] || return 1
	git ls-files --error-unmatch -- go.mod >/dev/null 2>&1 || return 1

	rev=$(git rev-parse --verify 'HEAD^{commit}' 2>/dev/null) || return 1
	[ ${#rev} -eq 40 ] || return 1
	case $rev in
	*[!0-9a-f]*) return 1 ;;
	esac

	# The status is read without optional locks, so taking it changes
	# nothing in the repository.
	changes=$(git --no-optional-locks status --porcelain --untracked-files=normal 2>/dev/null) || return 1
	if [ -n "$changes" ]; then
		rev="$rev+dirty"
	fi
	printf '%s\n' "$rev"
}

if result=$(stamp); then
	printf '%s\n' "$result"
else
	printf '%s\n' unknown
fi
exit 0
