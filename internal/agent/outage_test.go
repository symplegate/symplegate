package agent

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/agent/envoy/envoytest"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/state"
	"github.com/andreaseri/gatewright/internal/bundle"
)

// boundary is when slice 1 begins.
var boundary = time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC)

// key returns the value that Envoy has for a certificate.
func (p *pod) key(name string) any {
	p.envoy.Sync()
	return p.envoy.Subs()["sds/"+name+".yaml"].Resources[name]["key"]
}

// within waits until something holds.
func (p *pod) within(d time.Duration, what string, holds func() bool) {
	p.t.Helper()
	for end := time.Now().Add(d); !holds(); p.wait(time.Second) {
		if time.Now().After(end) {
			p.t.Fatalf("not within %s: %s\n%s", d, what, p.log)
		}
	}
}

func (p *pod) envoyReady(want bool) {
	p.t.Helper()
	if got := get(p.agent.endpoints(), "/envoy/ready").Code == http.StatusOK; got != want {
		p.t.Errorf("/envoy/ready: %t, want %t", got, want)
	}
}

// refuse lets Envoy refuse resources by their name and their key.
func (p *pod) refuse(name, key string) {
	p.envoy.Refuse(func(n string, r map[string]any) bool { return n == name && (key == "" || r["key"] == key) })
}

// busy lets Envoy take connections and answer with an error, or no longer.
func (p *pod) busy(busy bool) {
	p.socket.Handle("/ready", func(w http.ResponseWriter, _ *http.Request) {
		if busy {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
}

// socket makes the socket of a service of a policy. A test directory can be too
// long for a socket on macOS, so it comes from a shorter one.
func socket(t *testing.T, path string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "gwr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	short := filepath.Join(dir, "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: short, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	if err := errors.Join(l.Close(), os.MkdirAll(filepath.Dir(path), 0o755), os.Rename(short, path)); err != nil {
		t.Fatal(err)
	}
}

// empty removes the files for Envoy, as a restart of the node does.
func (p *pod) empty() {
	p.t.Helper()
	if err := os.RemoveAll(p.root + apply.Generated); err != nil {
		p.t.Fatal(err)
	}
}

// Kubernetes starts Envoy once /ready answers 200, so every file lies there then,
// in the slice that holds.
func TestReadyWaits(t *testing.T) {
	for _, c := range []struct {
		name string
		// before is what happens between two agents, nil for a new pod.
		before func(p *pod)
		// slice is the one that lies on the disk at the end.
		slice int
		want  []string
	}{
		{name: "a new pod", slice: 1},
		{name: "a boundary", before: func(*pod) {}, slice: 1},
		{name: "a boundary, no files", before: (*pod).empty, slice: 1, want: []string{"AGENT_DRIFT"}},
		{name: "a boundary, no store", before: func(p *pod) { p.seal(true) }, slice: 0, want: []string{"AGENT_SECRET_STORE"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			inPod(t, func(p *pod) {
				worlds := []envoytest.World{first, second}
				if c.before != nil {
					time.Sleep(24*time.Hour - time.Minute)
					p.running(worlds...)
					p.stop()
					p.envoyEnds()
					c.before(p)
				} else {
					p.push(worlds...)
				}
				time.Sleep(time.Until(boundary.Add(time.Minute)))
				early := false
				p.set(func() { p.wrote = func(string) { early = early || p.agent.ready.Load() } })
				p.start()
				p.wait(5 * time.Second)
				if p.ready(true); early {
					t.Error("/ready answered 200 before the last file")
				}
				if got := slices.Compact(p.problems()); !slices.Equal(got, c.want) {
					t.Errorf("problems %q", got)
				}
				p.envoyStarts()
				p.wait(2 * time.Second)
				p.runs(worlds[c.slice])
				p.envoyReady(true)
			})
		})
	}
}

// A pod starts again, and a file cannot be written.
// A sidecar that is not ready takes the pod out of service, also beside an Envoy
// that serves and does not answer in time.
func TestReadyBesideABusyEnvoy(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.stop()
		p.busy(true)
		if err := os.WriteFile(p.root+"/var/lib/gwr/state.json", []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.registryGone()
		p.start()
		p.wait(0)
		p.ready(true)
	})
}

// A pod that has never applied a bundle waits for no more than half a minute.
func TestFirstValueComesLate(t *testing.T) {
	inPod(t, func(p *pod) {
		p.secret("secret", "")
		p.push(first)
		p.start()
		p.wait(20 * time.Minute)
		p.ready(false)
		p.reported("AGENT_CREDENTIAL_MISSING")
		p.secret("secret", "leak-1")
		p.wait(34 * time.Second)
		p.ready(true)
		take(p, &p.reads)
		p.wait(10 * time.Minute)
		if got := take(p, &p.reads); got != nil {
			t.Errorf("read: %q", got)
		}
	})
}

// A new Envoy ends the pause after a time-out.
func TestNextEnvoyConfirms(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		digest := p.push(first)
		p.start()
		p.envoy.Ignore(func(path string) bool { return path == "rds/one.yaml" })
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(20 * time.Minute)
		p.reported("AGENT_ENVOY_TIMEOUT")
		p.synced("", 0, false)
		p.envoyEnds()
		p.envoy.Ignore(nil)
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(digest, 0, true)
		p.runs(first)
	})
}

func TestReadyStays(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.stop()
		p.envoyEnds()
		p.empty()
		p.secret("secret", "")
		p.start()
		p.wait(time.Minute)
		p.ready(false)
		if got := p.problems(); !slices.Contains(got, "AGENT_CREDENTIAL_MISSING") {
			t.Errorf("problems %q", got)
		}
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(8 * time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.runs(first)
	})
}

// The node starts again while Vault does not answer. A new bundle that needs no
// value is applied, although the agent cannot write the files of before.
func TestNodeWithoutStore(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.stop()
		p.envoyEnds()
		p.empty()
		p.seal(true)
		p.start()
		p.wait(10 * time.Second)
		p.ready(false)
		next := p.push(envoytest.World{"two": {"one.test": "b"}})
		p.wait(5 * time.Minute)
		p.ready(true)
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(next, 0, true)
		if got := p.problems(); slices.Contains(got, "AGENT_ENVOY_REJECTED") || !slices.Contains(got, "AGENT_SECRET_STORE") {
			t.Errorf("problems %q", got)
		}
	})
}

// The agent stops in the middle of a change, and Envoy refuses a file on the way
// back. That is no drift, however often the agent looks.
func TestStoppedAndRefused(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		writes := 0
		p.set(func() {
			p.wrote = func(path string) {
				if writes++; path == "envoy/lds.yaml" {
					p.cancel()
				}
			}
		})
		p.push(second)
		p.wait(90 * time.Second)
		p.stop()
		p.set(func() { p.wrote = nil })
		if writes == 0 {
			t.Fatal("nothing was written")
		}
		p.problems()
		p.refuse("one", "")
		p.push(first)
		p.start()
		p.wait(10 * time.Minute)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoy.Refuse(nil)
		p.wait(2 * time.Minute)
		p.synced(old, 0, true)
		p.reported()
	})
}

// The value changes while the pod is away with its files.
func TestValueOfARestart(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		p.stop()
		p.envoyEnds()
		p.empty()
		p.secret("secret", "leak-2")
		p.start()
		p.wait(5 * time.Second)
		p.ready(true)
		p.reported("AGENT_DRIFT")
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// The agent starts while Envoy is away for a moment and Vault for long. An Envoy
// that serves then needs no /ready any more.
func TestEnvoyComesBack(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.edit("rds/one.yaml", "x")
		p.stop()
		p.envoyEnds()
		p.seal(true)
		p.start()
		p.wait(5 * time.Second)
		p.ready(false)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.ready(true)
	})
}

// The first Envoy ends before it has confirmed the files, and the next one takes
// them.
func TestFirstEnvoyEnds(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.push(first)
		p.start()
		p.wait(time.Second)
		p.envoy.Starting(1000)
		p.envoyStarts()
		p.wait(6 * time.Second)
		p.envoyEnds()
		p.wait(10 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.ready(true)
		p.envoy.Starting(0)
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(digest, 0, true)
		p.envoyReady(true)
		p.reported()
	})
}

// While Envoy is busy, a version that it has not confirmed yet is neither lost nor
// overwritten by the one of before.
func TestBusy(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.envoyEnds()
		next := p.push(second)
		p.sync()
		p.wait(6 * time.Second)
		p.reported("AGENT_ENVOY_UNAVAILABLE")
		p.busy(true)
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(20 * time.Second)
		p.reported("AGENT_ENVOY_UNAVAILABLE")
		var wrote []string
		p.set(func() { p.wrote = func(path string) { wrote = append(wrote, path) } })
		p.busy(false)
		p.wait(10 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
		p.reported()
		if !slices.Equal(wrote, []string{"envoy/sds/tls-1.yaml"}) {
			t.Errorf("written: %q", wrote)
		}
	})
}

// A busy Envoy holds up a bundle and a slice, and is one problem.
func TestBusyOnce(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 20*time.Second)
		p.running(first, second)
		p.busy(true)
		next := p.push(envoytest.World{"one": {"one.test": "c"}}, second)
		p.sync()
		p.wait(44 * time.Second)
		p.reported("AGENT_ENVOY_UNAVAILABLE")
		p.metric(`apply_total{result="refused"} 0`)
		p.busy(false)
		p.wait(7 * time.Second)
		p.synced(next, 1, true)
		p.reported()
		// The next time is another problem.
		p.busy(true)
		p.wait(2 * time.Minute)
		p.reported("AGENT_ENVOY_UNAVAILABLE")
	})
}

// A new pod whose Envoy is busy while the slice changes and Vault fails.
func TestBusyFirst(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 10*time.Second)
		digest := p.push(first, second)
		p.start()
		p.wait(time.Second)
		p.busy(true)
		p.envoyStarts()
		p.wait(5 * time.Second)
		p.seal(true)
		p.wait(30 * time.Second)
		p.busy(false)
		p.wait(10 * time.Second)
		p.synced(digest, 1, true)
		p.envoyReady(true)
	})
}

// Every refusal is told, also if it reads like the one before.
func TestRefusedAgain(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		bad := envoytest.World{"one": {"one.test": "tls-2"}}
		digest := p.running(envoytest.World{"one": {"one.test": "a"}}, bad, envoytest.World{"one": {"one.test": "tls-2", "two.test": "b"}})
		p.refuse("tls-2", "")
		p.wait(2 * time.Minute)
		p.reported("AGENT_SLICE_REJECTED")
		for i := range 2 {
			p.secret("secret", fmt.Sprint("leak-", i+2))
			p.sync()
			p.wait(10 * time.Second)
			p.reported("AGENT_SLICE_REJECTED")
		}
		p.wait(24 * time.Hour)
		p.reported("AGENT_SLICE_REJECTED")
		p.metric(`apply_total{result="rejected"} 4`)

		// The next agent says it as well, and does not count it.
		p.stop()
		p.start()
		p.wait(time.Hour)
		p.reported("AGENT_SLICE_REJECTED")
		p.metric(`apply_total{result="rejected"} 0`)
		p.synced(digest, 0, false)
	})
}

// The bundle that the tag names comes long after the agent has read its values.
func TestOldValues(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 13*time.Minute)
		p.running(first)
		next := p.push(envoytest.World{"one": {"one.test": "c"}}, second)
		p.refuse("upstream---c", "")
		p.sync()
		p.wait(5 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		p.synced(next, 1, true)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// POST /sync reads the values again although a bundle comes at the same time.
func TestSyncAndSocket(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		next := p.pushWith(func(m *bundle.Manifest, _ map[string][]byte) {
			m.Services = []bundle.Service{{Name: "v", Image: "registry.test/gateway/v", Digest: "sha256:" + strings.Repeat("a", 64)}}
		}, second)
		p.sync()
		p.wait(time.Minute)
		p.synced(old, 0, false)
		p.reported("AGENT_SERVICE_MISSING")
		p.metric(`apply_total{result="refused"} 1`)
		socket(t, p.root+source.Sockets+"/v.sock")
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(7 * time.Second)
		p.synced(next, 0, true)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// Vault decides when it is asked again, whoever asks.
func TestStoreWaits(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		take(p, &p.reads)
		p.set(func() {
			p.store = func(w http.ResponseWriter, _ *http.Request) bool {
				w.Header().Set("Retry-After", "600")
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			}
		})
		p.sync()
		p.wait(5 * time.Second)
		if got := take(p, &p.reads); len(got) != 1 {
			t.Fatalf("read: %q", got)
		}
		next := p.push(second)
		p.sync()
		p.wait(5 * time.Second)
		p.push(envoytest.World{"one": {"one.test": "tls-2"}})
		p.sync()
		p.wait(580 * time.Second)
		if got := take(p, &p.reads); got != nil {
			t.Errorf("read: %q", got)
		}
		p.seal(false)
		p.push(second)
		p.sync()
		p.wait(15 * time.Second)
		p.synced(next, 0, true)
	})
}

// A new bundle waits for the store.
func TestBundleWithoutStore(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		p.seal(true)
		next := p.push(second)
		before := p.files()
		p.wait(10 * time.Minute)
		p.synced(old, 0, false)
		p.reported("AGENT_SECRET_STORE")
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.seal(false)
		p.wait(6 * time.Minute)
		p.synced(next, 0, true)
	})
}

// Envoy refuses a new value, and the agent starts again. It repairs what it can,
// and the next slice comes in time.
func TestRestartAfterRefusedValue(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 30*time.Minute)
		digest := p.running(first, envoytest.World{"one": {"one.test": "b"}})
		p.refuse("tls-1", "leak-2")
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(5 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.stop()
		p.start()
		p.wait(10 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.edit("rds/one.yaml", "x")
		p.wait(65 * time.Second)
		p.reported("AGENT_DRIFT")
		p.runs(first)
		p.wait(time.Until(boundary.Add(4 * time.Second)))
		p.synced(digest, 1, true)
	})
}

// Envoy refuses a value that comes together with a slice. The slice begins with
// the value of before, also if a restart has made the agent forget it.
func TestSliceWithoutValue(t *testing.T) {
	for _, away := range []bool{false, true} {
		inPod(t, func(p *pod) {
			time.Sleep(24*time.Hour - time.Minute)
			next := envoytest.World{"one": {"one.test": "tls-1", "two.test": "b"}}
			digest := p.running(envoytest.World{"one": {"one.test": "tls-1"}}, next)
			p.refuse("tls-1", "leak-2")
			p.secret("secret", "leak-2")
			if away {
				p.stop()
				time.Sleep(2 * time.Minute)
				p.start()
			} else {
				p.busy(true)
				p.sync()
				p.wait(2 * time.Minute)
				p.busy(false)
			}
			p.wait(20 * time.Second)
			p.synced(digest, 1, true)
			p.runs(next)
			if got := p.problems(); !slices.Contains(got, "AGENT_ENVOY_REJECTED") && !slices.Contains(got, "AGENT_SLICE_REJECTED") {
				t.Errorf("problems %q", got)
			}
			if got := p.key("tls-1"); got != "leak-1" {
				t.Errorf("Envoy has %q", got)
			}
			// Another value comes in, also after one more restart.
			p.stop()
			p.start()
			p.wait(5 * time.Second)
			p.secret("secret", "leak-3")
			p.sync()
			p.wait(5 * time.Second)
			p.synced(digest, 1, true)
			if got := p.key("tls-1"); got != "leak-3" {
				t.Errorf("Envoy has %q", got)
			}
		})
	}
}

// Envoy has refused the value in the store, and the one in use is lost with the
// files. The pod starts as a new one would, and serves what does not need them.
func TestValueIsLost(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(envoytest.World{"one": {"one.test": "tls-1", "two.test": "b"}})
		p.refuse("tls-1", "leak-2")
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(5 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.stop()
		p.envoyEnds()
		p.empty()
		p.start()
		p.wait(20 * time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(5 * time.Second)
		p.envoyReady(true)
		if got, fault := p.envoy.Request("two.test"); got != "upstream---b" {
			t.Errorf("two.test: %q %s", got, fault)
		}
		p.problems()
		// The files stay as they are, and nobody writes them again and again.
		before := p.files()
		p.wait(time.Hour)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.problems()
		p.secret("secret", "leak-3")
		p.sync()
		p.wait(5 * time.Second)
		p.synced(digest, 0, true)
	})
}

// A value that ends in a time-out is tried less and less often, also if the store
// gives it again with every refresh.
func TestPauseStays(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		p.config["credentials"] = map[string]any{"refreshInterval": "1m"}
		p.running(first)
		p.envoy.Ignore(func(path string) bool { return path == "sds/tls-1.yaml" })
		p.secret("secret", "leak-2")
		p.wait(time.Hour)
		writes := 0
		p.set(func() { p.wrote = func(string) { writes++ } })
		p.wait(time.Hour)
		p.set(func() { p.wrote = nil })
		// One for the value and one for the way back, every 5 minutes.
		if writes < 18 || writes > 30 {
			t.Errorf("%d writes", writes)
		}
		// Another value does not wait for the end of the pause.
		wrote := func() (some bool) { p.set(func() { some = writes > 0 }); return some }
		p.set(func() { writes, p.wrote = 0, func(string) { p.set(func() { writes++ }) } })
		p.within(6*time.Minute, "a try", wrote)
		p.wait(15 * time.Second)
		p.secret("secret", "leak-3")
		p.set(func() { writes = 0 })
		p.within(65*time.Second, "another try", wrote)
	})
}

// Envoy would take a bundle by now that it has refused. The agent does not take the
// silence of the store for values that are gone, which would make other files of the
// same bundle.
func TestStoreIsAwayBesideARefused(t *testing.T) {
	inPod(t, func(p *pod) {
		p.credential = func(c *bundle.Credential) { c.Format = bundle.FormatHashes }
		p.secret("secret", `{"sha256":"`+strings.Repeat("a", 64)+`"}`)
		digest := p.running(first)
		p.refuse("upstream---c", "")
		p.push(envoytest.World{"one": {"one.test": "c", "two.test": "tls-1"}})
		p.sync()
		p.wait(10 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoy.Refuse(nil)
		p.seal(true)
		p.wait(time.Hour)
		if got := slices.Compact(p.problems()); !slices.Equal(got, []string{"AGENT_SECRET_STORE"}) {
			t.Errorf("problems %q", got)
		}
		p.synced(digest, 0, false)
		p.runs(first)
	})
}

// A bundle waits for a socket while the hash that it lacks comes.
func TestWarningIsGone(t *testing.T) {
	inPod(t, func(p *pod) {
		p.credential = func(c *bundle.Credential) { c.Format = bundle.FormatHashes }
		hash := `{"sha256":"` + strings.Repeat("a", 64) + `"}`
		p.secret("secret", hash)
		p.running(first)
		p.secret("x3", hash)
		next := p.pushWith(func(m *bundle.Manifest, files map[string][]byte) {
			named(m, files)
			m.Services = []bundle.Service{{Name: "v", Image: "registry.test/gateway/v", Digest: "sha256:" + strings.Repeat("a", 64)}}
		}, envoytest.World{"one": {"one.test": "tls-1", "two.test": "tls-2", "three.test": "tls-3"}})
		p.sync()
		p.wait(time.Minute)
		p.reported("AGENT_SERVICE_MISSING")
		p.secret("x2", hash)
		p.sync()
		p.wait(3 * time.Second)
		socket(t, p.root+source.Sockets+"/v.sock")
		p.wait(7 * time.Second)
		p.synced(next, 0, true)
		p.reported()
		p.metric("credentials_missing 0")
	})
}

// A value and a slice change, and Envoy refuses the slice. The value still comes
// into the slice that Envoy has, also if the agent was away meanwhile.
func TestValueWithoutSlice(t *testing.T) {
	for _, away := range []bool{false, true} {
		inPod(t, func(p *pod) {
			time.Sleep(24*time.Hour - time.Minute)
			digest := p.running(first, envoytest.World{"one": {"one.test": "c", "two.test": "tls-1"}})
			p.refuse("upstream---c", "")
			if away {
				p.stop()
			}
			p.secret("secret", "leak-2")
			time.Sleep(2 * time.Minute)
			if away {
				p.start()
			}
			p.wait(17 * time.Minute)
			p.synced(digest, 0, false)
			if got := p.key("tls-1"); got != "leak-2" {
				t.Errorf("Envoy has %q", got)
			}
			p.edit("rds/one.yaml", "x")
			p.wait(65 * time.Second)
			p.runs(first)
		})
	}
}

// Envoy never confirms a file of the slice that holds. The agent tries it again
// and again, and brings new values into the slice that Envoy has.
func TestSliceTimesOut(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		time.Sleep(24*time.Hour - time.Minute)
		w := envoytest.World{"one": {"one.test": "a", "two.test": "tls-1"}, "three": {"three.test": "b"}}
		digest := p.running(first, w)
		p.envoy.Ignore(func(path string) bool { return path == "rds/three.yaml" })
		p.wait(5 * time.Minute)
		p.reported("AGENT_ENVOY_TIMEOUT")
		p.metric(`apply_total{result="rejected"} 1`)
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		p.synced(digest, 0, false)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		p.envoy.Ignore(nil)
		p.wait(6 * time.Minute)
		p.synced(digest, 1, true)
		p.runs(w)
	})
}

// A slice does not wait until the agent tries a value again.
// POST /sync ends the pause after a time-out.
func TestSyncInAPause(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		p.running(first)
		p.envoy.Ignore(func(path string) bool { return path == "sds/tls-1.yaml" })
		p.secret("secret", "leak-2")
		p.wait(40 * time.Minute)
		p.reported("AGENT_ENVOY_TIMEOUT", "AGENT_ENVOY_TIMEOUT") // on the way back, too
		p.envoy.Ignore(nil)
		p.sync()
		p.wait(5 * time.Second)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

func TestSliceInAPause(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		time.Sleep(24*time.Hour - 13*time.Minute)
		digest := p.running(first, envoytest.World{"one": {"one.test": "b"}})
		p.envoy.Ignore(func(path string) bool { return path == "sds/tls-1.yaml" })
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(time.Until(boundary))
		p.within(15*time.Second, "slice 1", func() bool { return p.status().Applied.Slice.Index == 1 })
		p.synced(digest, 1, true)
	})
}

// Envoy does not confirm a file of a bundle, and later it does.
func TestBundleTimesOut(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		old := p.running(first)
		p.envoy.Ignore(func(path string) bool { return path == "rds/three.yaml" })
		next := p.push(second)
		p.wait(5 * time.Minute)
		p.synced(old, 0, false)
		p.runs(first)
		p.reported("AGENT_ENVOY_TIMEOUT")
		p.envoy.Ignore(nil)
		p.wait(6 * time.Minute)
		p.synced(next, 0, true)
	})
}

// Envoy ends during a change.
func TestBundleEndsEnvoy(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		p.envoy.EndWith(func(path string) bool { return path == "lds.yaml" })
		p.push(second)
		p.wait(time.Minute)
		p.envoy.EndWith(nil)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoyEnds()
		p.envoyStarts()
		p.wait(3 * time.Second)
		p.synced(old, 0, false)
		p.runs(first)
	})
}

// The agent refuses a bundle for good and goes on with the one that runs.
func TestRefusedForGood(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 2*time.Minute)
		w := envoytest.World{"one": {"one.test": "b", "two.test": "tls-1"}}
		old := p.running(first, w)
		p.pushWith(func(m *bundle.Manifest, _ map[string][]byte) { m.Agent.MinVersion = "0.9.0" }, second)
		p.wait(40 * time.Second)
		p.reported("AGENT_VERSION")
		p.synced(old, 0, false)
		if s := p.status(); s.Desired.Revision == "" || s.Desired.Revision == s.Applied.Revision {
			t.Errorf("%+v", s.Desired)
		}
		p.wait(2 * time.Minute)
		p.synced(old, 1, false)
		p.registry.Requests()
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		p.runs(w)
		for _, r := range p.registry.Requests() {
			if !strings.HasPrefix(r, http.MethodHead) {
				t.Errorf("the agent asks for %s again", r)
			}
		}
		p.reported()
		p.metric(`apply_total{result="refused"} 1`)
		next := p.push(second)
		p.wait(40 * time.Second)
		p.synced(next, 0, true)
	})
}

// named gives the certificates tls-2 and tls-3 credentials of their own.
func named(_ *bundle.Manifest, files map[string][]byte) {
	for path, id := range map[string]string{"envoy/sds/tls-2.yaml": "x2", "envoy/sds/tls-3.yaml": "x3"} {
		files[path] = bytes.ReplaceAll(files[path], []byte(bundle.Placeholder("secret")), []byte(bundle.Placeholder(id)))
	}
}

// Envoy refuses a bundle whose values are gone from Vault later. The values of the
// one that runs do not depend on it, and every path is read once.
func TestValuesBesideARefused(t *testing.T) {
	inPod(t, func(p *pod) {
		p.secret("x2", "leak-x2")
		p.secret("x3", "leak-x3")
		p.running(first)
		p.refuse("tls-2", "")
		p.pushWith(named, envoytest.World{"one": {"one.test": "tls-1", "two.test": "tls-2", "three.test": "tls-3"}})
		p.sync()
		p.wait(10 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		take(p, &p.reads)
		p.wait(17 * time.Minute)
		if got := take(p, &p.reads); !slices.Equal(got, []string{"secret", "x2", "x3"}) {
			t.Errorf("read: %q", got)
		}
		p.set(func() {
			p.store = func(w http.ResponseWriter, q *http.Request) bool {
				if !strings.Contains(q.URL.Path, "/x") {
					return false
				}
				w.WriteHeader(http.StatusForbidden)
				return true
			}
		})
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		p.reported("AGENT_SECRET_STORE")
	})
}

// A version of a credential never changes, so only POST /sync reads it again,
// until Vault has answered once.
// The next bundle needs no store for a version that the agent has.
func TestPinnedInTheNextBundle(t *testing.T) {
	inPod(t, func(p *pod) {
		version := int64(3)
		p.credential = func(c *bundle.Credential) { c.Version = &version }
		p.secret("secret@3", "leak-3")
		p.running(first)
		p.seal(true)
		next := p.push(second)
		p.wait(40 * time.Second)
		p.synced(next, 0, true)
		p.runs(second)
	})
}

func TestPinned(t *testing.T) {
	inPod(t, func(p *pod) {
		version := int64(3)
		p.credential = func(c *bundle.Credential) { c.Version = &version }
		p.secret("secret@3", "leak-3")
		p.running(first)
		take(p, &p.reads)
		p.secret("secret@3", "")
		p.wait(time.Hour)
		if got := take(p, &p.reads); got != nil {
			t.Errorf("read: %q", got)
		}
		fails := true
		p.set(func() {
			p.store = func(w http.ResponseWriter, q *http.Request) bool {
				if !fails || q.Method != http.MethodGet { // the login works
					return false
				}
				fails = false
				w.WriteHeader(http.StatusBadGateway)
				return true
			}
		})
		p.sync()
		p.wait(10 * time.Second)
		if got := p.problems(); !slices.Equal(got, []string{"AGENT_SECRET_STORE", "AGENT_CREDENTIAL_MISSING"}) {
			t.Errorf("problems %q", got)
		}
	})
}

// Envoy was away for hours and then refuses the bundle that came meanwhile. The
// agent goes back to the one of before, with the newest value.
func TestValueOfBefore(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.envoyEnds()
		p.push(envoytest.World{"one": {"one.test": "c", "two.test": "tls-1"}})
		p.sync()
		p.wait(10 * time.Second)
		p.secret("secret", "leak-2")
		p.wait(5 * time.Hour)
		p.refuse("upstream---c", "")
		p.envoyStarts()
		p.wait(10 * time.Second)
		p.runs(first)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// A client that has no secret yet is denied, and the rest of the bundle works.
func TestClientHash(t *testing.T) {
	inPod(t, func(p *pod) {
		hash := func(c string) string { return strings.Repeat(c, 64) }
		p.credential = func(c *bundle.Credential) {
			if c.ID != "secret" {
				c.Format = bundle.FormatHashes
			}
		}
		p.secret("x2", `{"sha256":"`+hash("a")+`"}`)
		digest := p.pushWith(named, envoytest.World{"one": {"one.test": "tls-1", "two.test": "tls-2", "three.test": "tls-3"}})
		p.start()
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
		p.reported("AGENT_CREDENTIAL_MISSING")
		if s := p.status().Credentials; s.Total != 3 || !slices.Equal(s.Missing, []string{"x3"}) {
			t.Errorf("%+v", s)
		}
		p.metric("credentials_missing 1")
		denied := fmt.Sprint(p.key("tls-3"))
		if strings.Contains(denied, hash("b")) || strings.Contains(denied, "gwr:") {
			t.Errorf("Envoy has %q", denied)
		}

		p.secret("x3", `{"sha256":"`+hash("b")+`","sha256Previous":"`+hash("c")+`"}`)
		p.wait(17 * time.Minute)
		if got := fmt.Sprint(p.key("tls-3")); !strings.Contains(got, hash("b")) || !strings.Contains(got, hash("c")) {
			t.Errorf("Envoy has %q", got)
		}
		p.metric("credentials_missing 0")
		p.reported()
	})
}

// The agent stops, and the registry is gone when the next one starts.
func TestDiscardedStateKeepsServing(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.stop()
		if err := os.WriteFile(p.root+state.Dir+"/state.json", []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.registryGone()
		p.start()
		p.wait(time.Hour)
		p.ready(true)
		p.envoyReady(true)
		p.runs(first)

		// Without an Envoy that serves, nothing is known to work.
		p.stop()
		p.envoyEnds()
		if err := os.WriteFile(p.root+state.Dir+"/state.json", []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.start()
		p.wait(time.Minute)
		p.ready(false)
		p.envoyReady(false)
	})
}

// A change that an agent did not finish is no drift, however often agents stop.
// Once everything is right, a change by hand is one again.
func TestStoppedTwice(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		next := p.push(second)
		writes := 0
		p.set(func() {
			p.wrote = func(string) {
				if writes++; writes == 2 {
					p.cancel()
				}
			}
		})
		p.wait(time.Minute)
		p.seal(true)
		p.start()
		p.wait(5 * time.Second)
		p.stop()
		p.seal(false)
		p.push(first)
		p.start()
		p.wait(5 * time.Second)
		p.synced(old, 0, true)
		p.reported()
		if _, err := os.Stat(p.root + state.Dir + "/next.json"); err == nil {
			t.Error("next.json stays")
		}
		p.stop()
		p.edit("rds/one.yaml", "x")
		p.push(second)
		p.start()
		p.wait(5 * time.Second)
		p.synced(next, 0, true)
		p.reported("AGENT_DRIFT")
	})
}

// The agent stops before stage 5, and leaves behind what a crash leaves.
func TestRestartTidies(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		next := p.push(second)
		p.sync()
		p.wait(5 * time.Second)
		p.synced(next, 0, true)
		p.stop()
		if !strings.Contains(p.file("cds.yaml"), "upstream---a") {
			t.Fatal("stage 5 came already")
		}
		left := []string{p.root + state.Dir + "/.tmp", p.root + state.Dir + "/blobs/.tmp", p.root + state.Dir + "/blobs/sha256/" + strings.Repeat("a", 64), p.root + apply.Generated + "/.tmp"}
		for _, path := range left {
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		p.registryGone()
		p.start()
		p.wait(5 * time.Second)
		for _, path := range left {
			if _, err := os.Stat(path); err == nil {
				t.Errorf("%s stays", path)
			}
		}
		p.envoy.Drained()
		p.wait(time.Minute)
		if strings.Contains(p.file("cds.yaml"), "upstream---a") {
			t.Error("stage 5 did not come")
		}
		p.runs(second)
	})
}

// Envoy still uses the clusters of a change that was undone or repaired. They stay
// for drainTime.
func TestStageFiveStartsAnew(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		has := func(cluster string) bool { return strings.Contains(p.file("cds.yaml"), cluster) }
		p.envoy.Refuse(func(name string, _ map[string]any) bool { return name == "three" })
		p.push(second)
		p.wait(10 * time.Minute)
		p.reported("AGENT_ENVOY_REJECTED")
		if has("upstream---b") {
			t.Error("the cluster of the refused bundle stays")
		}
		p.push(first)
		p.wait(time.Minute)
		p.envoy.Refuse(nil)
		p.push(second)
		p.sync()
		p.wait(25 * time.Second)
		p.edit("rds/one.yaml", "x")
		p.envoyEnds() // so that the agent looks at once
		p.envoyStarts()
		p.wait(28 * time.Second)
		if p.reported("AGENT_DRIFT"); !has("upstream---a") {
			t.Error("stage 5 did not wait again")
		}
		p.wait(time.Minute)
		if has("upstream---a") {
			t.Error("stage 5 did not come")
		}
	})
}

// The tag names another bundle for a while, and the agent stops in between. Envoy
// may take the bundle now.
func TestMarkIsGone(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.refuse("upstream---b", "")
		next := p.push(second)
		p.wait(40 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoy.Refuse(nil)
		p.push(first)
		p.wait(40 * time.Second)
		p.stop()
		p.push(second)
		p.start()
		p.wait(5 * time.Second)
		p.synced(next, 0, true)
	})
}
