#!/bin/sh
# Fails unless a tag may be released (spec 015, The workflow):
#
#   release-check.sh <tag>
#
# The clone needs the history of main with its tags. gh asks GitHub for the result
# of ci and needs the right to read the runs of workflows.
set -eu

tag=$1
fail() {
	echo "$tag: $*" >&2
	exit 1
}

number='(0|[1-9][0-9]*)'
label='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
printf '%s\n' "$tag" | grep -q -x -E "((wasm|validators)/[a-z0-9-]+/|chart/|sdk/)?v$number\.$number\.$number(-$label(\.$label)*)?" ||
	fail "a tag has the form v1.2.3, wasm/<policy>/v1.2.3, validators/<name>/v1.2.3, chart/v1.2.3 or sdk/v1.2.3, with -rc.1 or the like for a candidate"
commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || fail "there is no such tag"
git merge-base --is-ancestor "$commit" refs/remotes/origin/main || fail "$commit does not lie on main"

version=${tag##*/}
version=${version#v}
name=${tag#*/}
name=${name%/*}
holds() { git cat-file -e "$commit:$1" 2>/dev/null; }
case $tag in
wasm/*)
	holds "wasm/policies/$name" || fail "there is no wasm/policies/$name"
	;;
validators/*)
	case $name in spg | spg-agent) fail "$name is no validator" ;; esac
	holds "cmd/$name" || fail "there is no cmd/$name"
	;;
chart/*)
	holds deploy/helm/symplegate || fail "there is no deploy/helm/symplegate"
	;;
sdk/*)
	holds scripts/release-sdk.sh || fail "there is no scripts/release-sdk.sh, which checks a version of the SDK"
	;;
*)
	case $version in
	*-*) ;; # a candidate
	*) holds "testdata/bundles/$version" || fail "there is no testdata/bundles/$version, see scripts/golden-bundle.sh" ;;
	esac
	sh scripts/catalog-unchanged.sh "$commit" "$tag" || fail "a released definition has changed"
	;;
esac

# ci runs every job only for a commit that changes code. For one that changes only
# documents, the result of the commit before it counts, too.
at=$commit
while :; do
	run=$(gh api "repos/{owner}/{repo}/actions/workflows/ci.yml/runs?head_sha=$at&event=push&branch=main" \
		--jq '.workflow_runs[0] // empty | "\(.id) \(.conclusion // .status)"')
	[ -n "$run" ] || fail "ci has not run for $at"
	[ "${run#* }" = success ] || fail "ci has not passed $at: ${run#* }"
	skipped=$(gh api "repos/{owner}/{repo}/actions/runs/${run%% *}/jobs?per_page=100" --jq '[.jobs[] | select(.conclusion == "skipped")] | length')
	[ "$skipped" != 0 ] || break
	at=$(git rev-parse --verify --quiet "$at^1") || fail "ci has run every job for no commit"
done
echo "$tag may be released: ci has passed $at"
