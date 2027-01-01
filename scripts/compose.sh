#!/bin/sh
# Runs what spg workload render --format compose writes with Docker Compose
# (spec 016, Docker Compose). It needs Docker with Compose on this machine, and
# oras from $ORAS or from its pinned release.
# SPG_COMPOSE_RESTART is a command that restarts Docker, such as
# "sudo systemctl restart docker"; without it that check is left out, because
# it stops every other container of the machine too.
set -eu

project=symplegate-compose-test # of the gateway in the test
dir=$(mktemp -d)
registry=
SPG_COMPOSE_AGENT=
SPG_COMPOSE_HELPER=
clean() {
	# A signal or a timeout ends the test without its own cleanup.
	[ -z "$registry" ] || docker compose -p $project down --volumes --remove-orphans --timeout 1 >/dev/null 2>&1 || true
	[ -z "$registry" ] || docker rm -fv "$registry" >/dev/null 2>&1 || true
	for image in $SPG_COMPOSE_AGENT $SPG_COMPOSE_HELPER; do docker rmi "$image" >/dev/null 2>&1 || true; done
	rm -rf "$dir"
}
trap clean EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

if [ -n "$(docker ps -aq --filter label=com.docker.compose.project=$project)" ]; then
	echo "compose: the project $project belongs to another run; wait for it, or remove it with: docker compose -p $project down --volumes"
	exit 1
fi

# The images come from a registry on this machine, because the Compose file
# names each one with its digest. Docker Desktop reaches only a port that is
# named here, not one that Docker chooses.
host=localhost:5002
registry=$(docker run -d -p 127.0.0.1:5002:5000 "$(awk '$2 == "/bin/registry" { print $1 }' scripts/pod-images.txt)")

arch=$(docker version --format '{{.Server.Arch}}')
ORAS=$(sh scripts/oras.sh "$dir")
export ORAS
# The images as a release builds them, with their health check (spec 015).
image() { # <package> <tag>
	sh scripts/release-image.sh "$1" "$2" "$dir/${1##*/}" "$arch"
	set -- "$dir/${1##*/}:$2" "$host/${1##*/}:$2"
	"$ORAS" cp --no-tty --from-oci-layout "$1" "$2" >&2
	echo "$2@$("$ORAS" resolve --oci-layout "$1")"
}
SPG_COMPOSE_AGENT=$(image ./cmd/spg-agent 1.0.0)
SPG_COMPOSE_HELPER=$(image ./test/e2e/workload/helper 1.0.0)
go build -o "$dir/spg" ./cmd/spg
(cd wasm && GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o "$dir/spg-client-contract.wasm" ./policies/spg-client-contract)
SPG_COMPOSE_TOOLS=$dir
export SPG_COMPOSE_AGENT SPG_COMPOSE_HELPER SPG_COMPOSE_TOOLS
docker version --format 'Docker {{.Server.Version}} on {{.Server.Os}}/{{.Server.Arch}}'
docker compose version
TMPDIR=$dir go test -count=1 -v -timeout 15m ./test/e2e/compose
