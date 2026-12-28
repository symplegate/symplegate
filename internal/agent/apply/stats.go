package apply

import (
	"context"
	"slices"
	"strings"
)

// sub is what Envoy says about its subscription to a file. All of it is 0 for a
// file without one.
type sub struct {
	exists  bool
	version string
	// updated is when Envoy last took the file over, and refused how often it
	// did not. reloaded is how often it began to use other content.
	updated, refused, reloaded uint64
}

// The two gauges for what Envoy has confirmed and does not use yet.
const (
	warmingClusters  = "cluster_manager.warming_clusters"
	warmingListeners = "listener_manager.total_listeners_warming"
)

// filter covers all subscriptions (spec 004, Confirmation).
const filter = `^(listener_manager\.lds|cluster_manager\.cds|http\.[^.]+\.rds\.[^.]+|sds\.[^.]+|extension_config_discovery\.http_filter\.[^.]+)` +
	`\.(version_text|update_time|update_rejected|update_failure|config_reload)$` +
	`|^cluster_manager\.warming_clusters$|^listener_manager\.total_listeners_warming$`

// file returns the path of the file that a statistic is about, and what it
// counts.
func file(name string) (path, what string) {
	root, what := cut(name)
	switch root {
	case "listener_manager.lds":
		return listenersFile, what
	case "cluster_manager.cds":
		return clustersFile, what
	}
	above, name := cut(root)
	switch {
	case above == "sds":
		return "sds/" + name + ".yaml", what
	case above == "extension_config_discovery.http_filter":
		return "ecds/" + name + ".yaml", what
	case strings.HasSuffix(above, ".rds"):
		return "rds/" + name + ".yaml", what
	}
	return "", ""
}

func cut(name string) (string, string) {
	i := strings.LastIndexByte(name, '.')
	return name[:max(i, 0)], name[i+1:]
}

// subscriptions asks Envoy for its subscriptions by file, and for the gauges.
func (e *Engine) subscriptions(ctx context.Context) (map[string]sub, map[string]uint64, error) {
	stats, err := e.envoy.Stats(ctx, filter)
	if err != nil {
		return nil, nil, err
	}
	subs := map[string]sub{}
	for name, text := range stats.Texts {
		if path, what := file(name); what == "version_text" {
			s := subs[path]
			s.exists, s.version = true, text
			subs[path] = s
		}
	}
	for name, n := range stats.Numbers {
		path, what := file(name)
		s := subs[path]
		switch what {
		case "update_time":
			s.updated = n
		case "update_rejected", "update_failure":
			s.refused += n
		case "config_reload":
			s.reloaded = n
		default:
			continue
		}
		s.exists = true
		subs[path] = s
	}
	return subs, stats.Numbers, nil
}

// warming returns the names of the clusters that Envoy does not use yet, sorted.
func (e *Engine) warming(ctx context.Context) ([]string, error) {
	stats, err := e.envoy.Stats(ctx, `^cluster\.[^.]+\.warming_state$`)
	var names []string
	for name, n := range stats.Numbers {
		if n > 0 {
			root, _ := cut(name)
			_, name := cut(root)
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, err
}
