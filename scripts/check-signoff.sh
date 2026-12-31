#!/bin/sh
# Fails if a commit of a pull request has no sign-off (spec 013, Contributions):
#
#   check-signoff.sh <base> <head>
#
# A sign-off is a line "Signed-off-by: <name> <address>" with the address of the author
# or of the committer. A merge needs none.
set -eu

base=$1 head=$2
export LC_ALL=C # a message can hold any bytes

missing=
commits=$(git rev-list --no-merges "$base..$head")
for commit in $commits; do
	# Dependabot signs with another address than that of its commits. The addresses of
	# Claude Code and of GitHub itself belong to no person who could certify something.
	git log -1 --format='%ae%n%ce%n%B' "$commit" | awk '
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
