#!/bin/sh
# Checks the reference Helm chart (spec 016) and runs what spg workload render
# writes in a kind cluster, installed with the chart (spec 011, Cluster tests),
# with the images of the agent and of the OpenAPI validator as a release builds
# them (spec 015). It needs Docker, and oras, Helm 3 and Helm 4 from $ORAS, $HELM3
# and $HELM4 or from their pinned releases. kind and kubectl come from $KIND and
# $KUBECTL, or without them as the releases pinned in scripts/cluster-tools.txt,
# which it downloads for Linux on amd64. The cluster has a kubeconfig of its own,
# so the current context of kubectl stays as it is. With SPG_KEEP=1 the cluster
# stays after the run.
set -eu

name=spg-workload
registry=$name-registry
dir=$(mktemp -d)
started=
cleanup() {
	if [ -z "$started" ]; then # what has these names belongs to another run
		rm -rf "$dir"
		return
	fi
	if [ -n "${SPG_KEEP:-}" ]; then
		echo "cluster: kept, kubeconfig $dir/kubeconfig"
		return
	fi
	[ -z "${KIND:-}" ] || "$KIND" delete cluster --name $name --kubeconfig "$dir/kubeconfig" >/dev/null 2>&1 || true
	docker rm -f $registry >/dev/null 2>&1 || true
	rm -rf "$dir"
}
trap cleanup EXIT
trap 'exit 1' INT TERM # a shell that a signal ends does not run the trap above

pinned() { awk -v n="$1" '$1 == n { print $2, $3 }' scripts/cluster-tools.txt; }
download() { # <variable> <url> <sum>
	[ "$(uname -sm)" = "Linux x86_64" ] || { echo "cluster: the pinned releases are for Linux on amd64, so set $1 to a binary for this system"; exit 1; }
	curl -fsSL --retry 3 -o "$dir/$1" "$2"
	echo "$3  $dir/$1" | sha256sum -c - >/dev/null
	chmod +x "$dir/$1"
	eval "$1=\$dir/\$1"
}
if [ -z "${KIND:-}" ]; then
	set -- $(pinned kind)
	download KIND "https://github.com/kubernetes-sigs/kind/releases/download/$1/kind-linux-amd64" "$2"
fi
if [ -z "${KUBECTL:-}" ]; then
	set -- $(pinned kubectl)
	download KUBECTL "https://dl.k8s.io/release/$1/bin/linux/amd64/kubectl" "$2"
fi
HELM3=$(sh scripts/helm.sh 3 "$dir")
HELM4=$(sh scripts/helm.sh 4 "$dir")
for tool in KIND KUBECTL; do
	eval "case \$$tool in /*) ;; *) $tool=\$PWD/\$$tool ;; esac" # go test runs in its own directory
done
export KUBECTL HELM3 HELM4

# The reference chart against the format kubernetes, and its options (spec
# 016). It needs no cluster, so it runs before there is one.
go test -count=1 -run '^TestChart' ./test/e2e/workload

# Images that the cluster pulls from a registry on this machine, as kind
# documents it: the nodes find localhost:5001 at the address of its container.
# Two runs at once would share the names and the port, and the first to end
# would take the cluster away from the other.
for container in $registry $name-control-plane; do
	if docker container inspect $container >/dev/null 2>&1; then
		echo "cluster: the container $container belongs to another run, or to one that SPG_KEEP kept; wait for it, or remove it with: kind delete cluster --name $name; docker rm -f $registry"
		exit 1
	fi
done
started=1
docker run -d --name $registry -p 127.0.0.1:5001:5000 "$(awk '$2 == "/bin/registry" { print $1 }' scripts/pod-images.txt)" >/dev/null
# The cluster gets the 2 CPUs of a CI runner, so that its pods are scheduled
# and run here as they are there. The kubelet reserves the other CPUs.
cpus=2
reserved=$(($(docker info --format '{{.NCPU}}') - cpus))
[ $reserved -gt 0 ] || reserved=0
cat >"$dir/kind.yaml" <<CONFIG
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
kubeadmConfigPatches:
  - |
    kind: KubeletConfiguration
    systemReserved: { cpu: "$reserved" }
containerdConfigPatches:
  - |-
    [plugins."io.containerd.grpc.v1.cri".registry]
      config_path = "/etc/containerd/certs.d"
nodes:
  - role: control-plane
    image: $(pinned node | cut -d' ' -f1)
CONFIG
"$KIND" create cluster --name $name --kubeconfig "$dir/kubeconfig" --config "$dir/kind.yaml" --wait 3m
docker update --cpus $cpus $name-control-plane >/dev/null
docker network connect kind $registry
docker exec $name-control-plane sh -c "mkdir -p /etc/containerd/certs.d/localhost:5001 && printf '[host.\"http://$registry:5000\"]\n' >/etc/containerd/certs.d/localhost:5001/hosts.toml"
docker exec $name-control-plane cat /etc/kubernetes/pki/sa.pub >"$dir/sa.pub"

arch=$(docker version --format '{{.Server.Arch}}')
image() { # <package> <tag>
	sh scripts/release-image.sh "$1" "$2" "$dir/${1##*/}" "$arch"
	set -- "$dir/${1##*/}:$2" "localhost:5001/${1##*/}:$2"
	"$ORAS" cp --no-tty --from-oci-layout "$1" "$2" >&2
	echo "$2@$("$ORAS" resolve --oci-layout "$1")"
}
ORAS=$(sh scripts/oras.sh "$dir")
export ORAS
SPG_CLUSTER_AGENT=$(image ./cmd/spg-agent 0.1.0)
SPG_CLUSTER_HELPER=$(image ./test/e2e/workload/helper test)
SPG_CLUSTER_VALIDATOR=$(image ./cmd/spg-oas-validation 1.0.0)
go build -o "$dir/spg" ./cmd/spg
SPG_CLUSTER_SPG=$dir/spg SPG_CLUSTER_KUBECONFIG=$dir/kubeconfig SPG_CLUSTER_SA_KEY=$dir/sa.pub
export SPG_CLUSTER_AGENT SPG_CLUSTER_HELPER SPG_CLUSTER_VALIDATOR SPG_CLUSTER_SPG SPG_CLUSTER_KUBECONFIG SPG_CLUSTER_SA_KEY
go test -count=1 -v -timeout 40m -run '^TestCluster$' ./test/e2e/workload
