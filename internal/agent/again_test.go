package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/apply"
	"github.com/andreaseri/gatewright/internal/agent/envoy/envoytest"
	"github.com/andreaseri/gatewright/internal/agent/source"
	"github.com/andreaseri/gatewright/internal/agent/status"
	"github.com/andreaseri/gatewright/internal/bundle"
)

// The agent and Envoy restart, and Envoy refuses the new value. The old one lies
// only in the file that the agent has overwritten.
func TestValueOfBeforeLater(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		p.stop()
		p.envoyEnds()
		p.secret("secret", "leak-2")
		p.refuse("tls-1", "leak-2")
		p.start()
		p.wait(5 * time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(5 * time.Minute)
		p.synced(digest, 0, true)
		if got := p.key("tls-1"); got != "leak-1" {
			t.Errorf("Envoy has %q", got)
		}
		p.reported("AGENT_ENVOY_REJECTED")
	})
}

// A host whose value is lost does not hold up the slice for the others.
func TestSliceBesideALostValue(t *testing.T) {
	for _, c := range []string{"node before", "node after", "stopped"} {
		t.Run(c, func(t *testing.T) {
			inPod(t, func(p *pod) {
				time.Sleep(24*time.Hour - 10*time.Minute)
				p.running(envoytest.World{"one": {"one.test": "tls-1", "two.test": "b"}}, envoytest.World{"one": {"one.test": "tls-1", "two.test": "c"}})
				p.refuse("tls-1", "leak-2")
				p.secret("secret", "leak-2")
				if c == "stopped" {
					p.set(func() { p.wrote = func(string) { p.cancel() } })
				}
				p.sync()
				p.wait(5 * time.Second)
				p.stop()
				p.set(func() { p.wrote = nil })
				if c != "stopped" {
					p.envoyEnds()
					p.empty()
				}
				if c == "node after" {
					time.Sleep(20 * time.Minute)
				}
				p.start()
				p.wait(20 * time.Second)
				p.ready(true)
				if c != "stopped" {
					p.envoyStarts()
				}
				time.Sleep(time.Until(boundary.Add(20 * time.Minute)))
				if got, fault := p.envoy.Request("two.test"); got != "upstream---c" {
					t.Errorf("two.test: %q %s\n%s", got, fault, p.log)
				}
				if s := p.status(); s.Applied.Slice.Index != 1 {
					t.Errorf("%+v", s.Applied)
				}
				// The right value brings everything back.
				p.secret("secret", "leak-3")
				p.sync()
				p.wait(5 * time.Second)
				if got := p.key("tls-1"); got != "leak-3" || !p.status().InSync {
					t.Errorf("Envoy has %q\n%s", got, p.log)
				}
			})
		})
	}
}

// The node restarts while Envoy refuses the value in the store and the state is in
// an older slice. Envoy starts all the same.
func TestNodeRestartsInASlice(t *testing.T) {
	for _, late := range []bool{true, false} {
		inPod(t, func(p *pod) {
			p.config["confirmTimeout"] = "10s"
			time.Sleep(24*time.Hour - 10*time.Minute)
			p.running(envoytest.World{"one": {"one.test": "tls-1", "two.test": "b"}}, envoytest.World{"one": {"one.test": "tls-1", "two.test": "c"}, "three": {"three.test": "d"}})
			p.refuse("tls-1", "leak-2")
			p.secret("secret", "leak-2")
			p.sync()
			p.wait(5 * time.Second)
			if late {
				p.envoy.Ignore(func(path string) bool { return path == "rds/three.yaml" })
				p.wait(30 * time.Minute)
			}
			for range 2 {
				p.stop()
				p.envoyEnds()
				p.empty()
				p.envoy.Ignore(nil)
				time.Sleep(20 * time.Minute)
				p.start()
				p.wait(time.Minute)
				p.ready(true)
				p.envoyStarts()
				p.wait(5 * time.Minute)
				if got, fault := p.envoy.Request("two.test"); got != "upstream---c" {
					t.Errorf("late %t: two.test: %q %s\n%s", late, got, fault, p.log)
				}
			}
		})
	}
}

// The files of the first bundle stay when an Envoy ends or is late. Another one can
// confirm them while the store does not answer.
func TestFirstFilesStay(t *testing.T) {
	for _, late := range []bool{false, true} {
		inPod(t, func(p *pod) {
			p.config["confirmTimeout"] = "10s"
			digest := p.push(first)
			p.start()
			p.wait(time.Second)
			if late {
				p.envoy.Ignore(func(path string) bool { return path == "rds/one.yaml" })
				p.envoyStarts()
				p.wait(5 * time.Second)
				p.seal(true)
				p.wait(15 * time.Second)
				p.reported("AGENT_ENVOY_TIMEOUT")
				p.envoy.Ignore(nil)
			} else {
				p.envoy.Starting(1000)
				p.envoyStarts()
				p.wait(6 * time.Second)
				p.seal(true)
				p.envoyEnds()
				p.wait(10 * time.Second)
				p.reported("AGENT_ENVOY_REJECTED")
				p.envoy.Starting(0)
				p.envoyStarts()
			}
			p.envoyReady(false)
			p.wait(35 * time.Second)
			p.synced(digest, 0, true)
			p.envoyReady(true)
			p.reported()
		})
	}
}

// A pod whose first Envoy refuses a file never gets traffic, and neither does one
// whose agent has discarded its state.
func TestNeverReady(t *testing.T) {
	inPod(t, func(p *pod) {
		p.push(second)
		p.refuse("upstream---b", "")
		p.start()
		p.wait(time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(time.Hour)
		p.envoyReady(false)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoyEnds()
		p.envoyStarts()
		p.wait(time.Hour)
		p.envoyReady(false)
		// The next bundle passes.
		digest := p.push(first)
		p.wait(35 * time.Second)
		p.synced(digest, 0, true)
		p.envoyReady(true)

		p.stop()
		p.envoyEnds()
		if err := os.WriteFile(p.root+"/var/lib/gwr/state.json", []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		p.registryGone()
		p.start()
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(time.Minute)
		p.envoyReady(false)
	})
}

// The tag goes to another bundle and comes back, and Envoy takes the value now.
func TestTagComesBack(t *testing.T) {
	inPod(t, func(p *pod) {
		old := p.running(first)
		p.refuse("tls-1", "leak-2")
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(6 * time.Second)
		p.reported("AGENT_ENVOY_REJECTED")
		p.envoy.Refuse(nil)
		next := p.push(envoytest.World{"one": {"one.test": "b"}})
		p.sync()
		p.wait(time.Minute)
		p.synced(next, 0, true)
		p.push(first)
		p.wait(time.Minute)
		p.synced(old, 0, true)
		p.reported()

		// It comes back before the next bundle was applied.
		p.pushWith(func(m *bundle.Manifest, _ map[string][]byte) { m.Agent.MinVersion = "0.9.0" }, second)
		p.wait(time.Minute)
		p.synced(old, 0, false)
		p.push(first)
		p.wait(time.Minute)
		p.synced(old, 0, true)
		if s := p.status(); s.Desired.Revision != s.Applied.Revision {
			t.Errorf("%+v", s.Desired)
		}
	})
}

// Envoy refuses the slice with every value. The agent shows it no set of files
// twice, also not after a restart.
// The state does not grow with the values that Envoy refuses.
func TestMarksAreFew(t *testing.T) {
	l := &loop{}
	for i := range 20 {
		for range 2 {
			target := &apply.Target{Files: map[string]apply.File{"a": {SHA256: strconv.Itoa(i)}}}
			l.mark(&version{bundle: &source.Bundle{}, target: target}, &source.Refusal{Problem: &status.Problem{File: strconv.Itoa(i)}})
		}
	}
	if len(l.refused) != 16 || l.refused[0].File != "4" || l.refused[15].File != "19" {
		t.Errorf("%d marks: %+v", len(l.refused), l.refused)
	}
}

func TestMarks(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		digest := p.running(first, envoytest.World{"one": {"one.test": "c", "two.test": "tls-1"}})
		p.refuse("upstream---c", "")
		p.busy(true)
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(2 * time.Minute)
		p.busy(false)
		p.wait(20 * time.Second)
		if got := p.problems(); len(got) == 0 || got[len(got)-1] != "AGENT_SLICE_REJECTED" {
			t.Errorf("problems %q", got)
		}
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
		var wrote []string
		p.set(func() { p.wrote = func(path string) { wrote = append(wrote, path) } })
		p.wait(time.Hour)
		p.reported()
		p.stop()
		p.start()
		p.wait(time.Hour)
		if !strings.Contains(p.log.String(), `"slice":"1"`) {
			t.Errorf("the log does not name the slice:\n%s", p.log)
		}
		p.reported("AGENT_SLICE_REJECTED")
		if p.synced(digest, 0, false); wrote != nil {
			t.Errorf("wrote %q", wrote)
		}
	})
}

// A bundle waits for Envoy, and the next one does not fit into the pod.
func TestNextFailsMeanwhile(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.envoyEnds()
		next := p.push(second)
		p.sync()
		p.wait(6 * time.Second)
		p.reported("AGENT_ENVOY_UNAVAILABLE")
		if err := os.MkdirAll(p.root+apply.Data, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p.root+apply.Data, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(p.root+apply.Data, 0o750)
		third := p.pushWith(func(_ *bundle.Manifest, files map[string][]byte) {
			files["files/g/"+bundle.DataDir(map[string]string{"x.yaml": bundle.Digest([]byte("x"))})+"/x.yaml"] = []byte("x")
		}, second)
		before := p.files()
		p.sync()
		p.wait(20 * time.Second)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.reported("AGENT_STORAGE")
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(next, 0, false)
		p.runs(second)
		if err := os.Chmod(p.root+apply.Data, 0o750); err != nil {
			t.Fatal(err)
		}
		p.wait(5 * time.Minute)
		p.synced(third, 0, true)
	})
}

// A change by hand right after a change that an earlier agent began is drift.
func TestEditAfterAStop(t *testing.T) {
	inPod(t, func(p *pod) {
		p.push(first)
		p.start()
		p.wait(time.Second)
		p.stop()
		p.start()
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(10 * time.Second)
		p.reported()
		p.edit("rds/one.yaml", "x")
		p.wait(65 * time.Second)
		p.reported("AGENT_DRIFT")
		p.runs(first)
	})
}

// A slice that came late does not leave its pause to the next one.
func TestPauseOfASlice(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		time.Sleep(24*time.Hour - time.Minute)
		world := func(backend string) envoytest.World {
			return envoytest.World{"one": {"one.test": "a"}, "three": {"three.test": backend}}
		}
		p.running(world("a"), world("b"), world("c"))
		stuck := func(path string) bool { return path == "rds/three.yaml" }
		p.envoy.Ignore(stuck)
		p.wait(2 * time.Hour)
		p.envoy.Ignore(nil)
		p.within(6*time.Minute, "slice 1", func() bool { return p.status().Applied.Slice.Index == 1 })
		p.wait(time.Until(boundary.Add(24 * time.Hour)))
		p.envoy.Ignore(stuck)
		p.wait(20 * time.Second)
		p.envoy.Ignore(nil)
		p.within(30*time.Second, "slice 2", func() bool { return p.status().Applied.Slice.Index == 2 })
	})
}

// The volume of Envoy was full. After a restart the agent does not say that Envoy
// has refused anything.
func TestFullBefore(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		if err := os.Chmod(p.root+apply.Generated+"/rds", 0o500); err != nil {
			t.Fatal(err)
		}
		p.push(second)
		p.wait(time.Minute)
		p.reported("AGENT_STORAGE")
		if err := os.Chmod(p.root+apply.Generated+"/rds", 0o750); err != nil {
			t.Fatal(err)
		}
		p.stop()
		p.start()
		p.wait(time.Minute)
		p.reported("AGENT_STORAGE")
	})
}

// The slice needs a value that the store does not have. Envoy starts with the one
// before.
func TestReadyWithoutSlice(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - time.Minute)
		p.running(first, envoytest.World{"one": {"one.test": "a", "two.test": "tls-2"}})
		p.stop()
		p.envoyEnds()
		p.credential = nil
		p.secret("secret", "")
		time.Sleep(10 * time.Minute)
		p.start()
		p.wait(10 * time.Second)
		p.ready(true)
		p.envoyStarts()
		p.wait(10 * time.Second)
		p.envoyReady(true)
		p.runs(first)
	})
}

// A service that is missing is reported also while the store does not answer, and
// the agent asks the store for nothing until it runs.
func TestServiceBeforeStore(t *testing.T) {
	inPod(t, func(p *pod) {
		p.pushWith(func(m *bundle.Manifest, _ map[string][]byte) {
			m.Services = []bundle.Service{{Name: "v", Image: "registry.test/gateway/v", Digest: "sha256:" + strings.Repeat("a", 64)}}
		}, first)
		p.seal(true)
		p.start()
		p.wait(5 * time.Minute)
		p.reported("AGENT_SERVICE_MISSING")
		if got := take(p, &p.reads); got != nil {
			t.Errorf("read: %q", got)
		}
	})
}

// A bundle that Envoy refused in one slice is tried again in the next.
func TestRefusedUntilTheSlice(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 10*time.Minute)
		old := p.running(first)
		p.refuse("upstream---bad", "")
		next := p.push(envoytest.World{"one": {"one.test": "bad"}}, second)
		p.wait(time.Minute)
		p.synced(old, 0, false)
		p.reported("AGENT_ENVOY_REJECTED")
		p.wait(time.Until(boundary.Add(5 * time.Second)))
		p.synced(next, 1, true)
	})
}

// in_sync says that Envoy runs the bundle, so it is false without one.
func TestSyncNeedsEnvoy(t *testing.T) {
	inPod(t, func(p *pod) {
		digest := p.running(first)
		p.envoyEnds()
		p.wait(2 * time.Minute)
		p.synced(digest, 0, false)
		p.metric("envoy_live 0")
		p.reported()
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.synced(digest, 0, true)
	})
}

// The store asks to wait when the agent reads for a new bundle. Nobody asks it
// before, neither for that bundle nor for another one.
func TestStoreWaitsForABundle(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.set(func() {
			p.store = func(w http.ResponseWriter, _ *http.Request) bool {
				w.Header().Set("Retry-After", "600")
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			}
		})
		take(p, &p.reads)
		p.push(second)
		p.wait(35 * time.Second)
		if got := take(p, &p.reads); len(got) != 1 {
			t.Fatalf("read: %q", got)
		}
		p.push(envoytest.World{"one": {"one.test": "tls-2"}})
		p.sync()
		p.wait(8 * time.Minute)
		if got := take(p, &p.reads); got != nil {
			t.Errorf("read: %q", got)
		}
	})
}

// A certificate goes from the store to Envoy. /status and the metrics say when it
// ends, also after a new one has come, which changes only its files.
func TestCertificate(t *testing.T) {
	inPod(t, func(p *pod) {
		p.credential = func(c *bundle.Credential) {
			c.Path, c.Format = "pair", bundle.FormatCertificate
			if c.ID == "pair/private-key" {
				c.Format = bundle.FormatPrivateKey
			}
		}
		pair := func(end time.Time) string {
			value, public := certificate(t, end)
			p.secret("pair", value)
			return public
		}
		check := func(certificate string, end time.Time) {
			t.Helper()
			if got := p.key("tls-1"); got != certificate {
				t.Errorf("Envoy has %q", got)
			}
			if s := p.status(); len(s.Certificates) != 1 || s.Certificates[0].ID != "pair/certificate" || !s.Certificates[0].NotAfter.Equal(end) {
				t.Errorf("%+v", s.Certificates)
			}
			p.metric(fmt.Sprintf(`certificate_expiry_timestamp_seconds{credential="pair/certificate"} %s`, strconv.FormatFloat(float64(end.Unix()), 'g', -1, 64)))
		}
		end := time.Date(2000, 3, 1, 0, 0, 0, 0, time.UTC)
		old := pair(end)
		p.pushWith(func(_ *bundle.Manifest, files map[string][]byte) {
			for i, part := range []string{"certificate", "private-key"} {
				path := fmt.Sprintf("envoy/sds/tls-%d.yaml", i+1)
				files[path] = bytes.ReplaceAll(files[path], []byte(bundle.Placeholder("secret")), []byte(bundle.Placeholder("pair/"+part)))
			}
		}, envoytest.World{"one": {"one.test": "tls-1", "two.test": "tls-2"}})
		p.start()
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(2 * time.Second)
		check(old, end)

		before := p.files()
		end = end.AddDate(0, 3, 0)
		next := pair(end)
		p.sync()
		p.wait(6 * time.Second)
		check(next, end)
		if got, want := p.changed(before), []string{"sds/tls-1.yaml", "sds/tls-2.yaml"}; !slices.Equal(got, want) {
			t.Errorf("written: %q", got)
		}
		p.reported()
	})
}

// certificate returns a value in the store with a certificate that ends at a time,
// and the certificate alone.
func certificate(t *testing.T, end time.Time) (value, certificate string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Unix(0, 0), NotAfter: end}
	der, err := x509.CreateCertificate(nil, c, c, public, private)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	data, err := json.Marshal(map[string]string{"certificate": certificate, "privateKey": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))})
	if err != nil {
		t.Fatal(err)
	}
	return string(data), certificate
}

// Envoy refuses one new value. The others come all the same, also in the next slice
// and after a restart, and the refused file is not written again.
func TestOneBadValue(t *testing.T) {
	inPod(t, func(p *pod) {
		time.Sleep(24*time.Hour - 3*time.Hour)
		p.secret("x2", "leak-x2")
		p.secret("x3", "leak-x3")
		w := envoytest.World{"one": {"one.test": "tls-1", "two.test": "tls-2", "three.test": "tls-3"}}
		next := maps.Clone(w)
		next["two"] = map[string]string{"four.test": "c"}
		digest := p.pushWith(named, w, next)
		p.start()
		p.wait(time.Second)
		p.envoyStarts()
		p.wait(2 * time.Second)
		p.refuse("tls-1", "leak-2")
		check := func(one, two, three string, slice int) {
			t.Helper()
			for name, want := range map[string]string{"tls-1": one, "tls-2": two, "tls-3": three} {
				if got := p.key(name); got != want {
					t.Errorf("%s: Envoy has %q, want %q", name, got, want)
				}
			}
			p.synced(digest, slice, true)
			missing := []string{}
			if one == "leak-1" {
				missing = []string{"secret"}
			}
			if s := p.status().Credentials; !slices.Equal(s.Missing, missing) {
				t.Errorf("%+v", s)
			}
		}
		p.secret("secret", "leak-2")
		p.secret("x2", "leak-y2")
		p.sync()
		p.wait(6 * time.Second)
		check("leak-1", "leak-y2", "leak-x3", 0)
		p.reported("AGENT_ENVOY_REJECTED")
		p.secret("x3", "leak-y3")
		p.wait(time.Hour)
		check("leak-1", "leak-y2", "leak-y3", 0)
		p.reported("AGENT_ENVOY_REJECTED")

		p.stop()
		p.start()
		p.wait(time.Minute)
		p.secret("x2", "leak-z2")
		p.wait(time.Hour)
		check("leak-1", "leak-z2", "leak-y3", 0)
		p.wait(time.Until(boundary.Add(5 * time.Second)))
		check("leak-1", "leak-z2", "leak-y3", 1)
		before := p.files()
		p.reported("AGENT_ENVOY_REJECTED", "AGENT_ENVOY_REJECTED", "AGENT_SLICE_REJECTED")
		p.wait(3 * time.Hour)
		if got := p.changed(before); got != nil {
			t.Errorf("written: %q", got)
		}
		p.reported()

		p.secret("secret", "leak-3")
		p.wait(17 * time.Minute)
		check("leak-3", "leak-z2", "leak-y3", 1)
		p.reported()
	})
}

// A file that nobody needs any more goes later if it cannot go now.
func TestCleansLater(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		digest := p.push(envoytest.World{"three": {"three.test": "b"}})
		p.sync()
		p.wait(5 * time.Second)
		p.synced(digest, 0, true)
		dir := p.root + apply.Generated + "/rds"
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		p.wait(5 * time.Minute)
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if _, there := p.files()["rds/one.yaml"]; !there {
			t.Fatal("the file is gone already")
		}
		p.says("AGENT_STORAGE", "rds/one.yaml")
		p.wait(2 * time.Minute)
		if _, there := p.files()["rds/one.yaml"]; there {
			t.Error("the file is still there")
		}
	})
}

// A bundle waits for Envoy, and the next one lacks a value. The agent still has the
// parts of the first one and can write it with a new value.
func TestPartsOfAWaitingBundle(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.envoyEnds()
		next := p.push(second)
		p.sync()
		p.wait(6 * time.Second)
		p.pushWith(named, envoytest.World{"one": {"one.test": "tls-2", "two.test": "tls-3"}})
		p.sync()
		p.wait(6 * time.Second)
		p.reported("AGENT_ENVOY_UNAVAILABLE", "AGENT_SECRET_STORE")
		p.secret("secret", "leak-2")
		p.wait(17 * time.Minute)
		p.envoyStarts()
		p.wait(5 * time.Second)
		p.synced(next, 0, false)
		p.runs(second)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// A store cannot stop the agent for longer than an hour.
func TestStoreWaitsForAnHour(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.set(func() {
			p.store = func(w http.ResponseWriter, _ *http.Request) bool {
				w.Header().Set("Retry-After", "86400")
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			}
		})
		p.sync()
		p.wait(5 * time.Second)
		p.seal(false)
		p.secret("secret", "leak-2")
		p.wait(50 * time.Minute)
		if got := p.key("tls-1"); got != "leak-1" {
			t.Errorf("Envoy has %q", got)
		}
		p.wait(15 * time.Minute)
		if got := p.key("tls-1"); got != "leak-2" {
			t.Errorf("Envoy has %q", got)
		}
	})
}

// Two values come late, one after the other. The log and the metrics name both.
func TestTwoLateValues(t *testing.T) {
	inPod(t, func(p *pod) {
		p.config["confirmTimeout"] = "10s"
		p.running(first)
		p.envoy.Ignore(func(path string) bool { return path == "sds/tls-1.yaml" })
		for i, value := range []string{"leak-2", "leak-3"} {
			p.secret("secret", value)
			p.sync()
			p.wait(14 * time.Minute)
			// Envoy ignores the way back, too, which is the same fault both times.
			want := []string{"AGENT_ENVOY_TIMEOUT", "AGENT_ENVOY_TIMEOUT"}
			p.reported(want[i:]...)
			p.metric(fmt.Sprintf(`apply_total{result="rejected"} %d`, i+1))
		}
	})
}

// The value of a file is lost, and the volume of Envoy takes nothing. The agent
// does not try it every second.
func TestLostAndFull(t *testing.T) {
	inPod(t, func(p *pod) {
		p.running(first)
		p.refuse("tls-1", "leak-2")
		p.secret("secret", "leak-2")
		p.sync()
		p.wait(6 * time.Second)
		p.stop()
		p.envoyEnds()
		dir := p.root + apply.Generated
		p.empty()
		if err := os.MkdirAll(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		p.start()
		p.wait(time.Hour)
		p.ready(false)
		if got := p.problems(); len(got) > 100 {
			t.Errorf("%d problems", len(got))
		}
		if err := os.Chmod(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		p.wait(6 * time.Minute)
		p.ready(true)
		p.envoyStarts()
		p.wait(5 * time.Second)
		if got, fault := p.envoy.Request("one.test"); got != "upstream---a" {
			t.Errorf("one.test: %q %s", got, fault)
		}
	})
}
