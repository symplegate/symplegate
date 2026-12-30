#!/bin/sh
# Fails if a commit of a pull request has no sign-off (spec 013, Contributions):
#
#   check-signoff.sh <base> <head> [<time at which the pull request was opened>]
#
# A sign-off is a line "Signed-off-by: <name> <address>" with the address of the author
# or of the committer. A merge needs none. The check holds since it came to main: a
# pull request that was open before needs no sign-off, and neither does a commit that
# was written before. Times have the form of GitHub, such as 2027-01-02T15:04:05Z.
set -eu

base=$1 head=$2 opened=${3:-}
export TZ=UTC LC_ALL=C # times compare as text
show() { git log --date=format-local:%Y-%m-%dT%H:%M:%SZ "$@"; }

# The commit on main that added this file, which is the merge of its pull request.
since=$(show --first-parent --diff-filter=A --format=%cd refs/remotes/origin/main -- :/scripts/check-signoff.sh)
since=$(echo "$since" | tail -n 1) # apart from Git, whose failure a pipe would hide
if [ -z "$since" ]; then
	echo "main does not ask for a sign-off yet"
	exit
fi
if [ -n "$opened" ] && expr "$opened" \< "$since" >/dev/null; then
	echo "this pull request was open before main asked for a sign-off"
	exit
fi

missing=
commits=$(git rev-list --no-merges "$base..$head")
for commit in $commits; do
	written=$(show -1 --format=%ad "$commit")
	if expr "$written" \< "$since" >/dev/null; then continue; fi
	# Dependabot signs with another address than that of its commits. The addresses of
	# Claude Code and of GitHub itself belong to no person who could certify something.
	show -1 --format='%ae%n%ce%n%B' "$commit" | awk '
		NR <= 2 {
			address = tolower($0)
			if (address ~ /^[0-9]+\+dependabot\[bot\]@users\.noreply\.github\.com$/) address = "support@github.com"
			if (address !~ /^noreply@(anthropic|github)\.com$/) signs["<" address ">"]
			next
		}
		tolower($1) == "signed-off-by:" && tolower($NF) in signs { found = 1 }
		END { exit !found }' || missing="$missing $commit"
done
if [ -n "$missing" ]; then
	echo "These commits have no sign-off of their author or committer:"
	git log --no-walk --format='  %h %s (%an)' $missing
	echo "CONTRIBUTING.md says what a sign-off means. To add it to every commit: git rebase --signoff $(git merge-base "$base" "$head" | cut -c1-12)"
	exit 1
fi
echo "no commit lacks a sign-off that it needs"
