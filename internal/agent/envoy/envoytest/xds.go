package envoytest

import (
	"encoding/json/v2"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v4"
)

// XDS reads the files for an Envoy as the real one does with file-based xDS, as
// far as the agent can see it: it takes a file over when somebody has moved it
// into place, takes over those parts of the file of clusters or listeners that
// it accepts, and needs the route file of a listener and the SDS file of a
// cluster to exist. It looks at the disk when it is asked for its statistics,
// and when a test calls Sync. See Lag for another pace.
type XDS struct {
	envoy *Envoy
	dir   string

	mu      sync.Mutex
	running bool
	// seen are the files that it has read, still open, so that no other file gets
	// the place of one on the disk.
	seen       map[string]*os.File
	subs       map[string]*Sub
	clock      uint64
	refuse     func(name string, resource map[string]any) bool
	version    string
	misread    string
	ignore     func(path string) bool
	pending    func(path string) bool
	ends       func(path string) bool
	warming    []string
	starting   int
	lag, asked int
	listeners  int
	// draining are listeners that are gone from the file, or have another route
	// file now, and still take the requests that reach them.
	draining map[string]map[string]any
}

// Sub is a subscription to a file. Resources are those in use, by name.
type Sub struct {
	Version                            string
	updated, rejected, failed, reloads uint64
	Resources                          map[string]map[string]any
}

// ReadFiles lets the Envoy read the files below a directory, which stand for those
// in /etc/envoy/generated.
func (e *Envoy) ReadFiles(dir string) *XDS {
	x := &XDS{envoy: e, dir: dir}
	e.Handle("/stats", x.stats)
	e.Handle("/ready", func(w http.ResponseWriter, _ *http.Request) {
		x.mu.Lock()
		defer x.mu.Unlock()
		if x.starting > 0 {
			x.starting--
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	return x
}

// Start starts the Envoy. It reads all files.
func (x *XDS) Start(t testing.TB) {
	x.mu.Lock()
	x.forget()
	x.running, x.seen, x.subs, x.draining = true, map[string]*os.File{}, map[string]*Sub{}, map[string]map[string]any{}
	x.mu.Unlock()
	t.Cleanup(func() { x.set(x.forget) })
	x.envoy.Start(t)
	x.sync()
}

func (x *XDS) forget() {
	for _, f := range x.seen {
		f.Close()
	}
	x.seen = nil
}

// Stop ends it.
func (x *XDS) Stop() {
	x.mu.Lock()
	x.running = false
	x.mu.Unlock()
	x.envoy.Stop()
}

// Refuse sets which resources it does not accept from now on.
func (x *XDS) Refuse(f func(name string, resource map[string]any) bool) {
	x.set(func() { x.refuse = f })
}

// RefuseVersion sets the version of a file that it does not accept from now on, ""
// for none.
func (x *XDS) RefuseVersion(v string) { x.set(func() { x.version = v }) }

// Misread sets the version of a file that it cannot read from now on.
func (x *XDS) Misread(v string) { x.set(func() { x.misread = v }) }

// Ignore sets which files it does not notice.
func (x *XDS) Ignore(f func(path string) bool) { x.set(func() { x.ignore = f }) }

// Pending sets which route files it takes over and does not use.
func (x *XDS) Pending(f func(path string) bool) { x.set(func() { x.pending = f }) }

// Use lets it use a file that it has taken over.
func (x *XDS) Use(path string) {
	x.set(func() {
		x.pending = nil
		x.subs[path].reloads++
	})
}

// EndWith lets it end when it reads one of these files.
func (x *XDS) EndWith(f func(path string) bool) { x.set(func() { x.ends = f }) }

// Warming sets the clusters that wait for DNS.
func (x *XDS) Warming(names ...string) { x.set(func() { x.warming = names }) }

// WarmListeners lets it say as many times that a listener does not listen yet.
func (x *XDS) WarmListeners(times int) { x.set(func() { x.listeners = times }) }

// WarmingListeners returns how often it will still say so.
func (x *XDS) WarmingListeners() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.listeners
}

// Lag lets it look at the disk only every n-th time that it is asked for its
// statistics, and not when a test calls Sync.
func (x *XDS) Lag(n int) { x.set(func() { x.lag, x.asked = n, 0 }) }

// Starting lets /ready answer 503 as many times.
func (x *XDS) Starting(times int) { x.set(func() { x.starting = times }) }

func (x *XDS) set(f func()) {
	x.mu.Lock()
	defer x.mu.Unlock()
	f()
}

// Subs returns the subscriptions by file, nil if it does not run.
func (x *XDS) Subs() map[string]Sub {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.running {
		return nil
	}
	out := map[string]Sub{}
	for path, s := range x.subs {
		out[path] = *s
	}
	return out
}

// Sync lets it look at the disk.
func (x *XDS) Sync() {
	x.mu.Lock()
	lag := x.lag
	x.mu.Unlock()
	if lag == 0 {
		x.sync()
	}
}

func (x *XDS) sync() {
	x.mu.Lock()
	end := x.running && !x.read()
	x.running = x.running && !end
	x.mu.Unlock()
	if end {
		x.envoy.Stop()
	}
}

// read returns false if a file ends the process.
func (x *XDS) read() bool {
	for _, path := range []string{"cds.yaml", "lds.yaml"} {
		if x.subs[path] == nil {
			x.subs[path] = &Sub{Resources: map[string]map[string]any{}}
		}
	}
	for {
		again := false
		for path, s := range x.subs {
			f, err := os.Open(filepath.Join(x.dir, path))
			if err != nil {
				continue
			}
			last := x.seen[path]
			if x.ignore != nil && x.ignore(path) || last != nil && same(last, f) {
				f.Close()
				continue
			}
			if last != nil {
				last.Close()
			}
			x.seen[path], again = f, true
			if x.ends != nil && x.ends(path) {
				return false
			}
			x.load(path, s)
		}
		if !again {
			return true
		}
	}
}

func same(a, b *os.File) bool {
	x, err := a.Stat()
	y, err2 := b.Stat()
	return err == nil && err2 == nil && os.SameFile(x, y)
}

const generated = "/etc/envoy/generated/"

var paths = regexp.MustCompile(regexp.QuoteMeta(generated) + `([a-z]+ds/[a-z0-9-]+\.yaml)`)

// files returns the files that a resource subscribes to.
func files(resource map[string]any) []string {
	text, _ := json.Marshal(resource)
	var out []string
	for _, m := range paths.FindAllStringSubmatch(string(text), -1) {
		out = append(out, m[1])
	}
	return out
}

func (x *XDS) load(path string, s *Sub) {
	data, _ := os.ReadFile(filepath.Join(x.dir, path))
	var file struct {
		Resources []map[string]any `yaml:"resources"`
		Version   string           `yaml:"version_info"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil || x.misread != "" && x.misread == file.Version {
		s.failed++
		return
	}
	if x.version != "" && x.version == file.Version {
		s.rejected++
		return
	}
	next, refused := map[string]map[string]any{}, false
	for _, r := range file.Resources {
		name, _ := r["name"].(string)
		ok := x.refuse == nil || !x.refuse(name, r)
		// It does not look at a resource again that has not changed.
		if !reflect.DeepEqual(r, s.Resources[name]) {
			for _, f := range files(r) {
				_, err := os.Stat(filepath.Join(x.dir, f))
				ok = ok && err == nil
			}
		}
		if !ok {
			refused = true
			r = s.Resources[name]
		}
		if r != nil {
			next[name] = r
		}
	}
	whole := path == "cds.yaml" || path == "lds.yaml"
	if refused {
		s.rejected++
	}
	if refused && !whole {
		return
	}
	if path == "lds.yaml" {
		for name, r := range s.Resources {
			if next[name] == nil || !slices.Equal(files(next[name]), files(r)) {
				x.draining[name] = r
			}
		}
	}
	s.Resources = next
	if whole {
		x.subscribe(path)
	}
	if refused {
		return
	}
	x.clock++
	s.updated = x.clock
	if s.Version != file.Version && !(x.pending != nil && x.pending(path)) {
		s.reloads++
	}
	s.Version = file.Version
}

// subscribe follows the files that the resources of a file name.
func (x *XDS) subscribe(path string) {
	kind := map[string]string{"cds.yaml": "sds/", "lds.yaml": "rds/"}[path]
	named := map[string]bool{}
	resources := slices.Collect(maps.Values(x.subs[path].Resources))
	if path == "lds.yaml" {
		resources = slices.AppendSeq(resources, maps.Values(x.draining))
	}
	for _, r := range resources {
		for _, f := range files(r) {
			named[f] = true
			if x.subs[f] == nil {
				x.subs[f] = &Sub{Resources: map[string]map[string]any{}}
			}
		}
	}
	for f := range x.subs {
		if strings.HasPrefix(f, kind) && !named[f] {
			delete(x.subs, f)
			if x.seen[f] != nil {
				x.seen[f].Close()
				delete(x.seen, f)
			}
		}
	}
}

// Drained ends the listeners that drain.
func (x *XDS) Drained() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.running {
		clear(x.draining)
		x.subscribe("lds.yaml")
	}
}

// Request sends a request to a host through the listener spg---ingress and that
// of a group. It returns the cluster that it reaches, or why it reaches none.
func (x *XDS) Request(host string) (cluster, fault string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.running {
		return "", "Envoy does not run"
	}
	listener := "spg---ingress"
	for range 2 {
		l := x.subs["lds.yaml"].Resources[listener]
		if l == nil {
			l = x.draining[listener]
		}
		if l == nil {
			return "", "no listener " + listener
		}
		routes := files(l)
		cluster = ""
		for _, r := range x.subs[routes[0]].Resources {
			for _, v := range r["virtual_hosts"].([]any) {
				v := v.(map[string]any)
				if slices.Contains(v["domains"].([]any), any(host)) {
					cluster = v["routes"].([]any)[0].(map[string]any)["route"].(map[string]any)["cluster"].(string)
				}
			}
		}
		if cluster == "" {
			return "", "no route in " + routes[0]
		}
		c := x.subs["cds.yaml"].Resources[cluster]
		if c == nil {
			return "", "no cluster " + cluster
		}
		for _, f := range files(c) {
			if x.subs[f].Version == "" {
				return "", "no secret " + f
			}
		}
		listener, _ = c["listener"].(string)
	}
	return cluster, ""
}

func (x *XDS) stats(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	x.asked++
	looks := x.lag == 0 || x.asked%x.lag == 0
	x.mu.Unlock()
	if looks {
		x.sync()
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.running {
		panic(http.ErrAbortHandler)
	}
	filter, err := regexp.Compile(r.URL.Query().Get("filter"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	type stat struct {
		Name  string `json:"name"`
		Value any    `json:"value"`
	}
	var out struct {
		Stats []stat `json:"stats"`
	}
	add := func(name string, value any) {
		if filter.MatchString(name) {
			out.Stats = append(out.Stats, stat{name, value})
		}
	}
	for path, s := range x.subs {
		name := strings.TrimSuffix(filepath.Base(path), ".yaml")
		root := map[string]string{"cds.yaml": "cluster_manager.cds", "lds.yaml": "listener_manager.lds"}[path]
		switch filepath.Dir(path) {
		case "sds":
			root = "sds." + name
		case "ecds":
			root = "extension_config_discovery.http_filter." + name
		case "rds":
			// The prefix is that of the group, which the file need not have.
			group, _, _ := strings.Cut(name, "---")
			root = "http." + group + ".rds." + name
		}
		add(root+".version_text", s.Version)
		add(root+".update_time", s.updated)
		add(root+".update_rejected", s.rejected)
		add(root+".update_failure", s.failed)
		add(root+".config_reload", s.reloads)
		add(root+".config_reload_time_ms", 7)
	}
	add("cluster_manager.warming_clusters", len(x.warming))
	add("listener_manager.total_listeners_warming", min(x.listeners, 1))
	x.listeners = max(x.listeners-1, 0)
	for name := range x.subs["cds.yaml"].Resources {
		warming := 0
		if slices.Contains(x.warming, name) {
			warming = 1
		}
		add("cluster."+name+".warming_state", warming)
	}
	_ = json.MarshalWrite(w, out)
}
