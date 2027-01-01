package render_test

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
)

// TestValidatorFiles sends messages with a DOCTYPE that names files, URLs
// and an entity to the WSDL validator (spec 010, acceptance criterion 9).
// Each is refused, the validator opens no file in the pack of the document,
// in its working directory or anywhere else that the messages name, looks up
// no host name and opens no connection.
func TestValidatorFiles(t *testing.T) {
	needValidators(t)
	shipments := serve(t, nil)
	repo := catalog(t, platform(t)).group("shipping", `  apis:
    shipments:
      wsdl: files/shipments.wsdl
      wsdlVersion: 1.0.0
      host: shipments.example.com
      upstream: http://shipments.internal
      policies: [ { ref: spg-wsdl-validation@1 } ]
`)
	repo["groups/shipping/files/shipments.wsdl"] = repoFile(t, "internal/wsdl/testdata/check/shipments/svc.wsdl")

	// Files that a DOCTYPE could name: in the working directory of the
	// service, in the pack of its document, below it, and elsewhere.
	sentinel := func(dir string, names ...string) {
		for _, name := range names {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`<!ENTITY e "sentinel">`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	work, elsewhere := t.TempDir(), "/tmp/spg-sentinel"
	sentinel(work, "svc.wsdl", "x.dtd")
	sentinel(elsewhere, "e.txt")
	t.Cleanup(func() { os.RemoveAll(elsewhere) })
	if err := os.Chmod(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	hosts, err := os.ReadFile("/etc/hosts")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/etc/hosts", append(hosts, "127.0.0.2 sentinel.test\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile("/etc/hosts", hosts, 0o644) })
	var pack string
	g := startValidators(t, setup{repo: repo, validators: []string{"wsdl"}, backends: map[string]*backend{"shipments.internal": shipments},
		written: func(g *gateway) {
			g.open(work)
			g.validator("wsdl").dir = work
			pack = filepath.Dir(g.onDisk("shipping", "shipments.wsdl")[0])
			sentinel(pack, "x.dtd", "e.txt", "sub/x.dtd")
		}})
	v := g.validator("wsdl")

	// Servers that count the connections that reach them, at an address and
	// at a host name.
	listen := func(address string) (int, *atomic.Int64) {
		l, err := net.Listen("tcp", address+":0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		var accepted atomic.Int64
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				accepted.Add(1)
				c.Close()
			}
		}()
		return l.Addr().(*net.TCPAddr).Port, &accepted
	}
	local, toLocal := listen("127.0.0.1")
	named, toNamed := listen("127.0.0.2")

	// The preload opened every file of the pack to find the document. The
	// polls after it list the pack without opening a file, unless its files
	// change. Once a poll has listed it after the load, the watch begins.
	g.eventually("the document is loaded", func() bool { return v.metric("spg_proc_documents", map[string]string{"state": "loaded"}) == 1 })
	w := watch(t)
	w.add(pack, syscall.IN_ACCESS)
	w.await("a poll lists the pack", 0, func(e event) bool { return e.path == pack && e.isDir() })
	w.tree(pack, syscall.IN_OPEN)
	for _, path := range []string{work, elsewhere, "/etc/hosts", "/etc/resolv.conf", "/etc/nsswitch.conf", "/etc/host.conf", "/etc/gai.conf"} {
		if _, err := os.Stat(path); err == nil {
			w.add(path, syscall.IN_OPEN)
		}
	}
	mark := w.mark()

	var ids []string
	for _, version := range []int{11, 12} {
		envelope := soapEnvelope(version, "", "", "&e;")
		for what, doctype := range map[string]string{
			"an address":                      `<!DOCTYPE s:Envelope SYSTEM "http://127.0.0.1:` + strconv.Itoa(local) + `/x.dtd">`,
			"a host name":                     `<!DOCTYPE s:Envelope SYSTEM "http://sentinel.test:` + strconv.Itoa(named) + `/x.dtd">`,
			"an entity of a file":             `<!DOCTYPE s:Envelope [<!ENTITY e SYSTEM "file://` + elsewhere + `/e.txt">]>`,
			"a file in the pack":              `<!DOCTYPE s:Envelope SYSTEM "x.dtd">`,
			"a file below the pack":           `<!DOCTYPE s:Envelope SYSTEM "sub/x.dtd">`,
			"a file in the working directory": `<!DOCTYPE s:Envelope SYSTEM "svc.wsdl">`,
		} {
			r := g.send(request{method: "POST", host: "shipments.example.com", path: "/shop", headers: [][2]string{{"content-type", soapType(version)}},
				body: []byte(doctype + envelope)})
			r.refused(t, what+" (SOAP "+strconv.Itoa(version)+")", 400, "request_invalid", "doctype")
			ids = append(ids, r.id)
		}
	}
	v.verdicts(ids...)

	if n, m := toLocal.Load(), toNamed.Load(); n+m > 0 {
		t.Errorf("connections: %d to the address, %d to the host name", n, m)
	}
	for _, e := range w.upToNow(mark) {
		if e.mask&syscall.IN_OPEN != 0 && !e.isDir() {
			t.Errorf("a file was opened: %s", e.path)
		}
	}
	shipments.untouched(t, ids...)
	g.noneDropped()
}
