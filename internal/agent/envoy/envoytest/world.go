package envoytest

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/canonical"
)

// World is a small gateway: groups by the name of their route file, each with
// its hosts and the backend of each host. The listener of a group has the name
// of its route file without the number of slots, as in a---40.
type World map[string]map[string]string

// Hosts returns the group of every host.
func (w World) Hosts() map[string]string {
	out := map[string]string{}
	for group, hosts := range w {
		for host := range hosts {
			out[host] = group
		}
	}
	return out
}

// YAML returns a file with resources as spg writes it.
func YAML(t testing.TB, resources ...any) []byte {
	t.Helper()
	data, err := canonical.YAML(map[string]any{"resources": slices.Concat([]any{}, resources)})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Routes returns a route configuration with the cluster of each host.
func Routes(name string, clusters map[string]string) map[string]any {
	hosts := []any{}
	for _, host := range slices.Sorted(maps.Keys(clusters)) {
		hosts = append(hosts, map[string]any{"domains": []any{host}, "name": strings.ReplaceAll(host, ".", "-"), "routes": []any{map[string]any{"route": map[string]any{"cluster": clusters[host]}}}})
	}
	return map[string]any{"name": name, "virtual_hosts": hosts}
}

// Files returns the rendered files. A backend with the name tls-<n> has an SDS
// file with the credential secret in it.
func (w World) Files(t testing.TB) map[string][]byte {
	clusters, listeners := map[string]any{}, []any{map[string]any{"name": "spg---ingress", "path": generated + "rds/spg---ingress.yaml"}}
	out := map[string][]byte{}
	public := map[string]string{}
	for _, group := range slices.Sorted(maps.Keys(w)) {
		listener, _, _ := strings.Cut(group, "---")
		listeners = append(listeners, map[string]any{"name": listener, "path": generated + "rds/" + group + ".yaml"})
		clusters["hcm---"+listener] = map[string]any{"name": "hcm---" + listener, "listener": listener}
		to := map[string]string{}
		for host, backend := range w[group] {
			name := "upstream---" + backend
			c := map[string]any{"name": name}
			if strings.HasPrefix(backend, "tls-") {
				c["path"] = generated + "sds/" + backend + ".yaml"
				out["envoy/sds/"+backend+".yaml"] = YAML(t, map[string]any{"name": backend, "key": bundle.Placeholder("secret")})
			}
			clusters[name], to[host], public[host] = c, name, "hcm---"+listener
		}
		out["envoy/rds/"+group+".yaml"] = YAML(t, Routes(group, to))
	}
	sorted := []any{}
	for _, name := range slices.Sorted(maps.Keys(clusters)) {
		sorted = append(sorted, clusters[name])
	}
	out["envoy/cds.yaml"] = YAML(t, sorted...)
	out["envoy/lds.yaml"] = YAML(t, listeners...)
	out["envoy/rds/spg---ingress.yaml"] = YAML(t, Routes("spg---ingress", public))
	return out
}
