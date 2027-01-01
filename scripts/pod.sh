#!/bin/sh
# Runs spg-agent with the real Envoy, a registry and a Vault dev server (spec 004,
# End-to-end tests). It needs Docker, and oras from $ORAS or from its pinned
# release. No container has a network, so nothing can reach another host.
set -eu

arch=$(docker version --format '{{.Server.Arch}}')
envoy=$(cat scripts/envoy-image.txt)
dir=$(mktemp -d)
containers=
volumes=
trap 'rm -rf "$dir"; [ -z "$containers" ] || docker rm -fv $containers >/dev/null; [ -z "$volumes" ] || docker volume rm $volumes >/dev/null' EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

mkdir "$dir/tools" "$dir/large"
while read -r image path; do
	container=$(docker create "$image")
	containers="$containers $container"
	docker cp -q "$container:$path" "$dir/tools/"
done <scripts/pod-images.txt
for command in spg spg-agent; do
	GOOS=linux GOARCH=$arch sh scripts/build.sh "$dir/tools/$command" "./cmd/$command"
done
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$dir/tools/pod.test" ./test/e2e/pod
# As a release publishes it (spec 015, criterion 1).
sh scripts/release-module.sh spg-client-contract 1.3.0 "$dir/tools/module"
cp test/e2e/render/testdata/definitions/spg-*.yaml "$dir/tools/"
SPG_LARGE=$dir/large go test -count=1 -run '^TestLargeBundles$' ./test/e2e/pod
chmod -R a+rX "$dir"

docker run --rm --network none -v "$dir/tools:/tools:ro" -e SPG_POD=/tools --entrypoint /tools/pod.test "$envoy" -test.v -test.timeout 10m -test.run '^TestPod$'

# The agent alone in a container with the memory of spec 011. The files for Envoy
# lie in the memory of whoever writes them.
generated=$(docker volume create --opt type=tmpfs --opt device=tmpfs --opt o=size=128m,mode=0777)
volumes=$generated
admin=$(docker volume create --opt type=tmpfs --opt device=tmpfs --opt o=size=1m,mode=0777)
volumes="$volumes $admin"
state=$(docker volume create)
volumes="$volumes $state"
docker run --rm --user 0 -v "$state:/state" --entrypoint chmod "$envoy" 0777 /state
config='{"gateway": "main", "environment": "prod", "envoy": {"version": "1.40.2"}, "bundle": {"layout": "/large/layout", "pollInterval": "5s"}, "registry": {"allowedSources": ["registry.internal"]}, "secretStore": {"type": "env"}, "drainTime": "2s"}'
bootstrap='{"admin": {"address": {"pipe": {"path": "/var/run/envoy/admin.sock", "mode": 432}}}, "node": {"id": "main", "cluster": "main-prod"}, "dynamic_resources": {"lds_config": {"resource_api_version": "V3", "path_config_source": {"path": "/etc/envoy/generated/lds.yaml"}}, "cds_config": {"resource_api_version": "V3", "path_config_source": {"path": "/etc/envoy/generated/cds.yaml"}}}}'
agent=$(docker create --network none --memory 320m --memory-swap 320m --user 10001:101 --tmpfs /etc/spg/files:mode=0777 \
	-v "$state:/var/lib/spg" -v "$generated:/etc/envoy/generated" -v "$admin:/var/run/envoy" -v "$dir/tools:/tools:ro" -v "$dir/large:/large:ro" \
	-e "SPG_AGENT_CONFIG=$config" -e "SPG_ENVOY_BOOTSTRAP=$bootstrap" --entrypoint /tools/spg-agent "$envoy")
containers="$containers $agent"
docker start "$agent" >/dev/null
# The most MiB that the kernel cannot take back from the agent, which are those of
# Go, of the files for Envoy and of the kernel, and the most that wait for the disk.
# If the agent has ended already, the test below fails and prints why.
docker exec -d --user 0 "$agent" sh -c 'held=0 waiting=0
while sleep 0.01; do
	set -- $(awk "/^(anon|shmem|kernel) / { held += \$2 } /^file_(dirty|writeback) / { waiting += \$2 }
		END { print int(held / 1048576), int(waiting / 1048576) }" /sys/fs/cgroup/memory.stat)
	[ "$1" -le "$held" ] || held=$1
	[ "$2" -le "$waiting" ] || waiting=$2
	echo "$held $waiting" >/tmp/next && mv /tmp/next /tmp/most
done' || true
needed() {
	docker cp -q "$agent:/tmp/most" "$dir/most" && read -r held waiting <"$dir/most"
	echo "the agent held $held of its 320 MiB, and $waiting MiB waited for the disk, on Linux $(docker run --rm --entrypoint uname "$envoy" -r)"
}
docker run --rm --network "container:$agent" -v "$generated:/etc/envoy/generated:ro" -v "$admin:/var/run/envoy" -v "$dir/tools:/tools:ro" -v "$dir/large:/large" -e SPG_POD=/tools -e SPG_LARGE=/large --entrypoint /tools/pod.test "$envoy" -test.v -test.timeout 10m -test.run '^TestMemory$' ||
	{ docker logs "$agent"; docker inspect --format 'killed for memory: {{.State.OOMKilled}}, exit code {{.State.ExitCode}}' "$agent"; needed; exit 1; }
needed
[ "$held" -le 288 ] || { echo "that leaves too little room"; exit 1; }
[ "$waiting" -le 16 ] || { echo "too much waited for the disk"; exit 1; }
