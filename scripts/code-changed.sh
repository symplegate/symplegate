#!/bin/sh
# Prints code=false if a commit changes only documents, against its first
# parent, and else code=true (spec 001, plan, CI). Then the tests are the only
# check that reads what it changes. CI asks it for the merge commit of a pull
# request and for a push to main.
#
#   code-changed.sh [<commit>] [<commit before the push>]
#
# Whatever it cannot tell counts as code: a commit without a parent, a push of
# more than one commit, a name that Git quotes, and a Go file among the
# documents, which go vet ./... would read. So do the files that a page records
# from the examples of spec 019, which only the trial compares. If a pattern is
# broken, the script fails, and CI then runs every check.
set -eu

commit=${1:-HEAD}
before=${2:-}
code=true
if parent=$(git rev-parse --verify --quiet "$commit^1") && [ "${before:-$parent}" = "$parent" ]; then
	files=$(git diff --name-only --no-renames "$parent" "$commit")
	others=$(printf '%s\n' "$files" | grep -v -E '^((specs|docs|site|\.claude)/.*|[^/"]*\.md)$') || [ $? = 1 ]
	sources=$(printf '%s\n' "$files" | grep -E '\.go$|^site/examples/external-policies/') || [ $? = 1 ]
	if [ -n "$files" ] && [ -z "$others$sources" ]; then code=false; fi
fi
echo "code=$code"
