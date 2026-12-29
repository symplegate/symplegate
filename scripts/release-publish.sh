#!/bin/sh
# Publishes a release of gwr on GitHub: the files that release-gwr.sh has written,
# and the notes (spec 015, The release of gwr).
#
#   release-publish.sh <tag> <directory> <image of the agent> <digest>
#
# It runs in the tree of the tag, because the notes name the artifacts of its
# catalog, and needs gh with the right to write releases.
#
# The release is a draft until all its files are there. A run that failed leaves the
# draft, and the next one starts it again. A published release stays as it is: the
# script passes if it has the same archives, and fails otherwise.
set -eu

tag=$1 files=$2 image=$3 digest=$4
[ "$(git rev-parse HEAD)" = "$(git rev-parse "refs/tags/$tag^{commit}")" ] || { echo "this is not the tree of $tag" >&2; exit 1; }
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

# Asking for a release by its tag can miss a draft without an error, so the script
# reads the list and works with the numbers in it.
list() {
	gh api --paginate 'repos/{owner}/{repo}/releases?per_page=100' \
		--jq ".[] | select(.tag_name == \"$tag\") | \"\(.id) \(.draft)\"" >"$dir/releases"
}
list
if grep -q ' false$' "$dir/releases"; then
	gh release download "$tag" --pattern checksums.txt --dir "$dir"
	cmp "$dir/checksums.txt" "$files/checksums.txt" >&2 || { echo "the release $tag is published with other archives" >&2; exit 1; }
	echo "the release $tag is published already"
	exit
fi
while read -r id draft; do
	gh api -X DELETE "repos/{owner}/{repo}/releases/$id"
done <"$dir/releases"

go run ./scripts/release notes "$image" "$digest" >"$dir/notes.md"
case $tag in
*-*) kind=--prerelease latest= ;;
*) kind= latest=make_latest=legacy ;; # the highest version, also when an older tag runs again
esac
gh release create "$tag" --draft --verify-tag --title "gwr $tag" --notes-file "$dir/notes.md" $kind "$files"/*.tar.gz "$files/checksums.txt"
list
[ "$(wc -l <"$dir/releases")" -eq 1 ] || { echo "GitHub does not list one draft of $tag" >&2; exit 1; }
read -r id draft <"$dir/releases"
gh api -X PATCH "repos/{owner}/{repo}/releases/$id" -F draft=false ${latest:+-f "$latest"} --jq .html_url
