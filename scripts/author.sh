# Makes the workplace of an author outside the clone, for a script that sources it
# (spec 019, The consumer check):
#
#   dir=<empty directory> tag=[<tag>|published]; . scripts/author.sh
#
# Afterwards $dir/policies is a copy of the examples in a Git repository of its own, and
# go takes the version $version of the SDK, whose module is $own/sdk.
#
# Without a tag, the version is made from the working tree and lies in a directory in
# the form of a module proxy. With one, such as sdk/v0.1.0, go fetches the version by
# the tag, and this repository stands in for the one on GitHub. scripts/consumer
# checks sdk/go.mod and the exported names first. With published, each example keeps the
# version that it names, and go fetches it from GitHub, with the login of gh while the
# repository is private.
#
# The module cache starts empty, because an earlier run has packed the same version
# from another tree. The other modules come from the download cache of this machine, and
# from the proxies of Go only if it lacks one. There is no go mod tidy: it fetches the
# modules of the tests of every library, which no other check needs, so only a machine
# with a network could run this one.

# A hook of Git sets GIT_DIR, and the commit below would then go into this repository.
unset $(git rev-parse --local-env-vars)
own=github.com/symplegate/symplegate
# A version manager chooses Go by the directory, and there is none outside the clone.
PATH=$(go env GOROOT)/bin:$PATH
if [ "$tag" = published ]; then
	version='' direct=$own
	export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=credential.https://github.com.helper GIT_CONFIG_VALUE_0= \
		GIT_CONFIG_KEY_1=credential.https://github.com.helper GIT_CONFIG_VALUE_1='!gh auth git-credential' GIT_TERMINAL_PROMPT=0
	mkdir "$dir/proxy"
elif [ -n "$tag" ]; then
	version=${tag#sdk/} direct=$own
	go run ./scripts/consumer
	export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.file://$(git rev-parse --show-toplevel).insteadOf" GIT_CONFIG_VALUE_0="https://$own"
else
	version=v0.1.0-consumer direct=none
	go run ./scripts/consumer "$dir/proxy" "$version"
fi
GOPROXY="file://$dir/proxy,file://$(go env GOMODCACHE)/cache/download,$(go env GOPROXY)"
export GOPROXY GOMODCACHE="$dir/cache" GOFLAGS="-mod=mod -modcacherw -trimpath" GOPRIVATE= GONOPROXY=$direct GOSUMDB=off GOWORK=off

# Only the files that Git knows or would take, so none that a build has left behind.
mkdir "$dir/policies"
git ls-files -z --cached --others --exclude-standard examples/policies | tar -cf - --null -T - | tar -xf - -C "$dir/policies" --strip-components 2
(
	cd "$dir/policies"
	for mod in */go.mod; do
		[ -z "$version" ] || ! grep -q "$own/sdk" "$mod" || go mod edit -require "$own/sdk@$version" "$mod"
	done
	# pack.sh takes the date of the commit. A fixed one gives the same commit in each run.
	git init -q .
	git add .
	GIT_AUTHOR_DATE='2027-01-01T00:00:00Z' GIT_COMMITTER_DATE='2027-01-01T00:00:00Z' \
		git -c user.name=author -c user.email=author@example.com -c commit.gpgsign=false -c core.hooksPath=/dev/null commit -q -m 'The policies'
)
