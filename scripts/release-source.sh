# Read by the scripts that build a release, with ". scripts/release-source.sh"
# and the tag in $tag. It enters a clone of this repository at the tag, in the
# new directory $dir/source. The script can put its own files into $dir, which is
# deleted when it ends.
#
# The clone has no other tag, and the settings of the machine that change a binary
# are switched off (spec 015, Builds).

# A hook of Git sets GIT_DIR, and every command below would then work on this
# repository in place of the clone.
unset $(git rev-parse --local-env-vars)
commit=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}") || { echo "there is no tag $tag" >&2; exit 1; }
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above
git clone --quiet --template= --origin origin --no-tags --no-checkout "$(git rev-parse --show-toplevel)" "$dir/source"
cd "$dir/source"
git fetch --quiet --no-tags origin "refs/tags/$tag:refs/tags/$tag"
# Go asks git log for the tags, and a setting of the user can hide them.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1
git config core.attributesFile /dev/null # Git reads that of the user without a setting
git checkout --quiet --detach "$commit"

export GOENV=off GOWORK=off GOTOOLCHAIN=local GOAMD64=v1 GOARM64=v8.0 GOFIPS140=off
unset GOFLAGS GOEXPERIMENT GOWASM GOOS GOARCH GO_EXTLINK_ENABLED
unset SOURCE_DATE_EPOCH # Helm takes the dates of the files without it
make --no-print-directory --quiet go-version >&2
if [ "$(go env GOPROXY)" = off ]; then
	echo "with GOPROXY=off, Go takes the version of a build from its module cache, which can hold another one" >&2
	exit 1
fi
