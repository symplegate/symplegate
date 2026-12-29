#!/bin/sh
# Fails if a commit holds a definition of the catalog that is not the same as
# in the newest release (spec 014, The catalog, rule 7). A definition that is
# new or gone passes, and so does everything before the first release.
#
#   catalog-unchanged.sh [<commit> [<tag>]]
#
# The repository needs its tags. A tag of a release has the form v1.2.3. The tag that
# the workflow of a release is about to publish does not count as a release yet.
set -eu

commit=${1:-HEAD}
tags=$(git tag --list 'v*' --sort=-version:refname)
releases=$(printf '%s\n' "$tags" | grep -x -E 'v[0-9]+\.[0-9]+\.[0-9]+' | grep -v -x -F "${2:-}") || [ $? = 1 ]
newest=$(printf '%s\n' "$releases" | head -n 1)
if [ -z "$newest" ]; then
	if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
		echo "a shallow clone does not know the releases: fetch the whole history with its tags"
		exit 1
	fi
	echo "no release yet"
	exit
fi
changed=$(git diff --name-only --no-renames --diff-filter=ad "refs/tags/$newest" "$commit" -- :/catalog/policy-definitions)
if [ -n "$changed" ]; then
	echo "$newest holds these definitions with other content. Add a new version instead:"
	printf '%s\n' "$changed"
	exit 1
fi
echo "every definition of $newest is unchanged or gone"
