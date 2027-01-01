#!/bin/sh
# The demo of spec 019 on one machine: an author builds the five example policies
# against the published SDK, pushes them to a registry and signs them. A platform checks
# the signatures, copies the policies into its own part of the registry and runs them in a
# gateway with a published spg and its agent. None of these programs knows the
# examples. TestDemo in test/e2e/compose starts the gateway and sends the requests.
#
# It needs Docker with Compose, oras (scripts/oras.sh), cosign (scripts/cosign-binary.sh),
# and gh with a login at GitHub, of any account: gh release view refuses to work without
# one. SPG_DEMO_SPG and SPG_DEMO_AGENT name a binary of spg and an
# image of the agent with its digest that take the place of the release.
set -eu

release=v0.1.0-rc.2
project=symplegate-demo # of the gateway in the demo
volume=$project-registry # and the name of its container
host=localhost:5003 # Docker and spg speak plain HTTP with a registry on this machine
dir=$(mktemp -d)
started=
clean() {
	# A signal or a timeout ends the test without its own cleanup.
	if [ -n "$started" ]; then
		docker compose -p $project down --volumes --remove-orphans --timeout 1 >/dev/null 2>&1 || true
		docker rm -f $volume >/dev/null 2>&1 || true
		docker volume rm $volume >/dev/null 2>&1 || true
		docker image ls -q --filter "reference=$host/*/*" --filter "reference=$host/*/*/*" | xargs docker rmi -f >/dev/null 2>&1 || true
	fi
	rm -rf "$dir"
}
trap clean EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

# quiet runs a command and prints what it says only if it fails.
quiet() {
	"$@" >"$dir/quiet" 2>&1 || { cat "$dir/quiet"; echo "demo: failed: $*"; exit 1; }
}

# The container of the registry comes first. Its name shows a second run that this one
# is under way, and the second run then removes nothing.
SPG_DEMO_REGISTRY=$(awk '$2 == "/bin/registry" { print $1 }' scripts/pod-images.txt)
if ! docker create --name $volume -p 127.0.0.1:${host#*:}:5000 -v $volume:/var/lib/registry "$SPG_DEMO_REGISTRY" >/dev/null; then
	echo "demo: if $volume belongs to another run, wait for it, or remove it with: docker rm -f $volume && docker compose -p $project down --volumes && docker volume rm $volume"
	exit 1
fi
started=1
docker start $volume >/dev/null
demo=$dir/demo
mkdir "$demo" "$demo/tls" "$dir/bin"
ORAS=$(sh scripts/oras.sh "$dir")
ln -s "$ORAS" "$dir/bin/oras"
COSIGN=$(sh scripts/cosign-binary.sh "$dir")
ln -s "$COSIGN" "$dir/bin/cosign"

# spg and the agent, as the release holds them.
SPG_DEMO_SPG=${SPG_DEMO_SPG:-}
SPG_DEMO_AGENT=${SPG_DEMO_AGENT:-}
case $SPG_DEMO_SPG in
'' | /*) ;;
*) SPG_DEMO_SPG=$PWD/$SPG_DEMO_SPG ;; # TestDemo changes its directory
esac
if [ -z "$SPG_DEMO_SPG" ]; then
	archive=spg_${release#v}_$(go env GOHOSTOS)_$(go env GOHOSTARCH).tar.gz
	gh release download "$release" --repo symplegate/symplegate --pattern "$archive" --dir "$dir"
	tar -xzf "$dir/$archive" -C "$dir" spg
	SPG_DEMO_SPG=$dir/spg
fi
if [ -z "$SPG_DEMO_AGENT" ]; then
	gh release view "$release" --repo symplegate/symplegate --json body --jq .body >"$dir/notes"
	SPG_DEMO_AGENT=$(grep -o -E '[^` ]+/spg-agent:[^` ]+@sha256:[0-9a-f]{64}' "$dir/notes" | head -1)
	[ -n "$SPG_DEMO_AGENT" ] || { echo "demo: the notes of $release name no spg-agent"; exit 1; }
	docker pull --quiet "$SPG_DEMO_AGENT" >/dev/null
fi
"$SPG_DEMO_SPG" --version
echo "agent $SPG_DEMO_AGENT"

# A CA of the platform, for the registry and for the service of its own.
quiet openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$dir/ca.key" -out "$demo/tls/ca.pem" -days 2 -subj '/CN=Demo CA' \
	-addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign'
certificate() { # <name of the files> <host>
	quiet openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$demo/tls/$1.key" -out "$dir/$1.csr" -subj "/CN=$2"
	printf 'subjectAltName=DNS:%s\nextendedKeyUsage=serverAuth\n' "$2" >"$dir/$1.ext"
	quiet openssl x509 -req -in "$dir/$1.csr" -CA "$demo/tls/ca.pem" -CAkey "$dir/ca.key" -set_serial "$3" -days 2 -extfile "$dir/$1.ext" -out "$demo/tls/$1.crt"
}
certificate registry registry.example.com 1
certificate tls word-filter.policies.svc.cluster.local 2
chmod 644 "$demo"/tls/*.key # each container reads its key as its own user

# The author. Without a signing configuration, cosign would write into the public log of
# Sigstore.
export COSIGN_PASSWORD=demo
(
	out=$demo/policies arch=$(docker version --format '{{.Server.Arch}}') bin=$dir/bin
	mkdir "$dir/author"
	dir=$dir/author tag=published
	. scripts/author.sh
	PATH=$bin:$PATH
	export BUILDKIT_PROGRESS=quiet
	cp -R "$dir/policies" "$out"
	cd "$dir"
	quiet cosign generate-key-pair
	cosign signing-config create --out signing.json
	cp cosign.pub "$demo/author.pub"
	for policy in country-allow-list response-stamp json-depth-limit request-tag word-filter; do
		cd "$dir/policies/$policy"
		GOARCH=$arch sh build.sh
		image=$host/author/$policy
		sh pack.sh "$image:1.0.0" >"$dir/pushed"
		digest=$(grep -o -E 'sha256:[0-9a-f]{64}' "$dir/pushed" | tail -1)
		[ -n "$digest" ] || { echo "demo: pack.sh of $policy has printed no digest"; exit 1; }
		cp "$dir/cosign.key" .
		quiet sh sign.sh "$image@$digest" --signing-config "$dir/signing.json" --yes
		echo "$policy $digest" >>"$demo/digests"
	done
)

# The platform. --rekor-threshold=0 leaves out the public log.
PATH=$dir/bin:$PATH
verify() { # <image>
	quiet sh "$demo/policies/configuration/verify.sh" "$demo/author.pub" "$1" --rekor-threshold=0
}
while read -r policy digest; do
	kind=policies
	[ ! -e "$demo/policies/$policy/Dockerfile" ] || kind=services
	verify "$host/author/$policy@$digest"
	quiet sh "$demo/policies/configuration/mirror.sh" "$host/author/$policy@$digest" "$host/gateway/$kind/$policy:1.0.0" --no-tty
	verify "$host/gateway/$kind/$policy@$digest"
	docker rmi "$host/author/$policy:1.0.0" >/dev/null 2>&1 || true # so that Compose has to pull the copy
	# Docker can reach no registry.example.com here.
	for file in "definition/$policy/1.0.0.yaml" deploy/compose.yaml; do
		file=$demo/policies/$policy/$file
		[ -e "$file" ] || continue
		sed -E "s/sha256:[0-9a-f]{64}/$digest/; s,registry\\.example\\.com/gateway/services/,$host/gateway/services/," "$file" >"$dir/file"
		cp "$dir/file" "$file"
	done
	echo "verified and copied $policy $digest"
done <"$demo/digests"

SPG_DEMO=$demo SPG_DEMO_HOST=$host SPG_DEMO_VOLUME=$volume
export SPG_DEMO SPG_DEMO_HOST SPG_DEMO_VOLUME SPG_DEMO_SPG SPG_DEMO_AGENT SPG_DEMO_REGISTRY
TMPDIR=$dir go test -count=1 -v -timeout 10m -run '^TestDemo$' ./test/e2e/compose
