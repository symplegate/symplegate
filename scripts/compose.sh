#!/bin/sh
# Runs what gwr workload render --format compose writes with Docker Compose
# (spec 016, Docker Compose). It needs Docker with Compose on this machine.
# GWR_COMPOSE_RESTART is a command that restarts Docker, such as
# "sudo systemctl restart docker"; without it that check is left out, because
# it stops every other container of the machine too.
set -eu

project=gatewright-compose-test # of the gateway in the test
dir=$(mktemp -d)
registry=
GWR_COMPOSE_AGENT=
GWR_COMPOSE_HELPER=
clean() {
	# A signal or a timeout ends the test without its own cleanup.
	[ -z "$registry" ] || docker compose -p $project down --volumes --remove-orphans --timeout 1 >/dev/null 2>&1 || true
	[ -z "$registry" ] || docker rm -fv "$registry" >/dev/null 2>&1 || true
	for image in $GWR_COMPOSE_AGENT $GWR_COMPOSE_HELPER; do docker rmi "$image" >/dev/null 2>&1 || true; done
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
build() { CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$dir/$1/$1" "$2"; }
mkdir "$dir/gwr-agent" "$dir/helper"
build gwr-agent ./cmd/gwr-agent
build helper ./test/e2e/workload/helper
# Until the images of a release have a health check of their own, that of the
# helper stands in for it.
cp "$dir/helper/helper" "$dir/gwr-agent/helper"
printf 'FROM scratch\nCOPY gwr-agent helper /\nENTRYPOINT ["/gwr-agent"]\nHEALTHCHECK CMD ["/helper", "probe"]\n' >"$dir/gwr-agent/Dockerfile"
printf 'FROM scratch\nCOPY helper /\nENTRYPOINT ["/helper"]\nHEALTHCHECK CMD ["/helper", "probe"]\n' >"$dir/helper/Dockerfile"
push() { # <name>
	docker build -q -t "$host/$1:1.0.0" "$dir/$1" >/dev/null
	docker push -q "$host/$1:1.0.0" >/dev/null
	digest=$(docker inspect --format '{{index .RepoDigests 0}}' "$host/$1:1.0.0" | cut -d@ -f2)
	docker rmi "$host/$1:1.0.0" >/dev/null
	echo "$host/$1:1.0.0@$digest"
}
GWR_COMPOSE_AGENT=$(push gwr-agent)
GWR_COMPOSE_HELPER=$(push helper)
go build -o "$dir/gwr" ./cmd/gwr
(cd wasm && GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o "$dir/gwr-client-contract.wasm" ./policies/gwr-client-contract)
GWR_COMPOSE_TOOLS=$dir
export GWR_COMPOSE_AGENT GWR_COMPOSE_HELPER GWR_COMPOSE_TOOLS
docker version --format 'Docker {{.Server.Version}} on {{.Server.Os}}/{{.Server.Arch}}'
docker compose version
TMPDIR=$dir go test -count=1 -v -timeout 15m ./test/e2e/compose
