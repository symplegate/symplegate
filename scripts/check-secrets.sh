#!/bin/sh
# Fails if commits hold a secret that gitleaks knows and .gitleaks.toml does not allow
# (spec 013, What becomes public):
#
#   check-secrets.sh [<commits>]
#
# The commits are a range such as origin/main..HEAD, or --all. Without them it reads
# every commit behind HEAD. gitleaks is the binary in $GITLEAKS, or else the release
# in scripts/gitleaks-release.txt.
set -eu

commits=${1:-HEAD}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

if [ -z "${GITLEAKS:-}" ]; then
	system=$(uname -sm | tr ' ' _)
	release=$(awk -v s="$system" '$2 == s { print $1, $3, $4 }' scripts/gitleaks-release.txt)
	[ -n "$release" ] || { echo "gitleaks: no release is pinned for $system, so set GITLEAKS to a binary" >&2; exit 1; }
	set -- $release
	curl -fsSL --retry 3 -o "$dir/gitleaks.tar.gz" "https://github.com/gitleaks/gitleaks/releases/download/$1/gitleaks_${1#v}_$2.tar.gz"
	echo "$3  $dir/gitleaks.tar.gz" | sha256sum -c - >&2
	tar -xzf "$dir/gitleaks.tar.gz" -C "$dir" gitleaks
	GITLEAKS=$dir/gitleaks
fi

# gitleaks reads this file, too, and nothing switches that off.
if [ -e .gitleaksignore ]; then
	echo "Allow test data in .gitleaks.toml, not in .gitleaksignore." >&2
	exit 1
fi

# --remerge-diff shows what a person changed in a merge, and --text what stands in a
# file that Git takes for a binary one. git log leaves out both.
found=0
"$GITLEAKS" git --no-banner --no-color --log-level error --verbose --redact --ignore-gitleaks-allow \
	--log-opts "--remerge-diff --text --no-color $commits" . 2>"$dir/errors" || found=$?
# gitleaks ends with success if git fails, for example at an unknown commit.
if [ -s "$dir/errors" ]; then
	cat "$dir/errors" >&2
	exit 1
fi
if [ "$found" != 0 ]; then
	echo "If this is a secret, replace it wherever it is in use, and take it out of these commits. If it is test data, allow it in .gitleaks.toml."
	exit 1
fi
echo "no secret in $(git rev-list --count $commits) commits"
