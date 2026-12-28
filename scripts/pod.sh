#!/bin/sh
# Runs gwr-agent with the real Envoy, a registry and a Vault dev server (spec 004,
# End-to-end tests). It needs Docker. No container has a network, so nothing can
# reach another host.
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
for command in gwr gwr-agent; do
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$dir/tools/$command" "./cmd/$command"
done
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go test -c -o "$dir/tools/pod.test" ./test/e2e/pod
(cd wasm && GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o "$dir/tools/gwr-client-contract.wasm" ./policies/gwr-client-contract)
cp test/e2e/render/testdata/definitions/gwr-*.yaml "$dir/tools/"
GWR_LARGE=$dir/large go test -count=1 -run '^TestLargeBundles$' ./test/e2e/pod
chmod -R a+rX "$dir"

docker run --rm --network none -v "$dir/tools:/tools:ro" -e GWR_POD=/tools --entrypoint /tools/pod.test "$envoy" -test.v -test.timeout 10m -test.run '^TestPod$'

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
agent=$(docker create --network none --memory 256m --memory-swap 256m --user 10001:101 --tmpfs /etc/gwr/files:mode=0777 \
	-v "$state:/var/lib/gwr" -v "$generated:/etc/envoy/generated" -v "$admin:/var/run/envoy" -v "$dir/tools:/tools:ro" -v "$dir/large:/large:ro" \
	-e "GWR_AGENT_CONFIG=$config" -e "GWR_ENVOY_BOOTSTRAP=$bootstrap" --entrypoint /tools/gwr-agent "$envoy")
containers="$containers $agent"
docker start "$agent" >/dev/null
docker run --rm --network "container:$agent" -v "$generated:/etc/envoy/generated:ro" -v "$admin:/var/run/envoy" -v "$dir/tools:/tools:ro" -v "$dir/large:/large" -e GWR_POD=/tools -e GWR_LARGE=/large --entrypoint /tools/pod.test "$envoy" -test.v -test.timeout 10m -test.run '^TestMemory$' ||
	{ docker logs "$agent"; docker inspect --format 'killed for memory: {{.State.OOMKilled}}, exit code {{.State.ExitCode}}' "$agent"; exit 1; }
