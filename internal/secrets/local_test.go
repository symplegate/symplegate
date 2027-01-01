//go:build unix

package secrets

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/symplegate/symplegate/internal/bundle"
)

// files returns a reader for a directory with files; the text of a path that
// ends with / makes a directory.
func files(t *testing.T, all map[string]string) (*Reader, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range all {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(Options{Type: "file", PathPrefix: dir})
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func TestFiles(t *testing.T) {
	object := `{"sha256": "` + hashA + `"}`
	r, dir := files(t, map[string]string{
		"sales/app": object + "\n", "sales/bad": "x", "sales/list": "[]", "sales/null": "null", "sales/twice": `{"a": 1, "a": 2}`, "sales/latin": "{\"a\": \"\xfc\"}", "sales/empty": "",
		"sales/long": `{"a": "` + strings.Repeat("a", maxValue) + `"}`, "sales/most": object + strings.Repeat(" ", maxValue-len(object)),
		"dir/both/sha256": hashA + "\n", "dir/both/sha256Previous": hashB, "dir/both/other": "\xff",
		"dir/empty/": "", "dir/other/README": "x",
		"dir/value/value":     "a\n\n",
		"dir/windows/value":   "a\r\n",
		"dir/latin/value":     "\xfc",
		"dir/long/value":      strings.Repeat("a", maxValue+1),
		"dir/directory/value": "", "dir/nested/value/x": "",
	})
	if err := syscall.Mkfifo(filepath.Join(dir, "sales/pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	const bad = "is malformed: it is no JSON object in UTF-8"
	for path, want := range map[string]string{
		"sales/app": "[" + hashA + "]", "sales/most": "[" + hashA + "]", "dir/both": "[" + hashA + " " + hashB + "]",
		"sales/bad": bad, "sales/list": bad, "sales/null": bad, "sales/twice": bad, "sales/latin": bad, "sales/empty": bad,
		"sales/long": "is malformed: it has more than 1 MiB", "dir/long": "is malformed: it has more than 1 MiB",
		"sales/pipe": "is malformed: it is no regular file", "dir/nested": "is malformed: it is no regular file",
		"dir/latin": "is malformed: the file value is not in UTF-8",
		"none":      "is missing", "sales/none": "is missing", "sales/app/x": "is missing", "dir/empty": "is missing", "dir/other": "is missing", strings.Repeat("a", 300): "is missing",
		"dir/value": "is malformed: sha256 is missing",
	} {
		if got := result(mustRead(t, r, nil, client(path)), client(path)); !strings.HasSuffix(got, want) {
			t.Errorf("%.20s: got %s, want %s", path, got, want)
		}
	}
	for path, want := range map[string]string{"dir/value": "a\n", "dir/windows": "a"} {
		c := bundle.Credential{Path: path, Format: bundle.FormatString}
		if got := result(mustRead(t, r, nil, c), c); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestFilesFail(t *testing.T) {
	r, dir := files(t, map[string]string{"a": `{"sha256": "` + hashA + `"}`, "closed/b": "", "directory/sha256": ""})
	fails := func(want string, credentials ...bundle.Credential) {
		t.Helper()
		if v, err := r.Read(t.Context(), credentials, nil, nil); v != nil || err == nil || err.Text != want || strings.Contains(err.Text, dir) {
			t.Errorf("got %v, %v, want %s", v, err, want)
		}
	}
	fails(`the bundle pins the version 2 of "a", and only a store of the type vault has versions`, client("a"), pinned("a", 2))
	fails(`the store knows none of the 2 paths of the bundle, such as "x"; check secretStore.pathPrefix, and that a mount of Vault has KV version 2`, client("y"), client("x"))
	if os.Getuid() != 0 {
		for path, mode := range map[string]os.FileMode{"a": 0, "closed": 0, "directory/sha256": 0} {
			if err := os.Chmod(filepath.Join(dir, path), mode); err != nil {
				t.Fatal(err)
			}
		}
		fails(`"a" cannot be read: permission denied`, client("a"))
		fails(`"closed/b" cannot be read: permission denied`, client("closed/b"))
		fails(`"directory" cannot be read: permission denied`, client("directory"))
		if err := os.Chmod(filepath.Join(dir, "closed"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		fails("secretStore.pathPrefix is no directory that can be read: permission denied", client("a"))
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r.store = directory(t.TempDir())
	if got := result(mustRead(t, r, nil, client("a")), client("a")); got != `the value at "a" is missing` {
		t.Errorf("an empty directory: %s", got)
	}
	r.store = directory(filepath.Join(dir, "none"))
	fails("secretStore.pathPrefix is no directory that can be read: no such file or directory", client("a"))
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "pipe"} {
		r.store = directory(filepath.Join(dir, name))
		if _, err := r.Read(t.Context(), []bundle.Credential{client("a")}, nil, nil); err == nil || !strings.HasPrefix(err.Text, "secretStore.pathPrefix is no directory that can be read: ") {
			t.Errorf("%s as the directory: %v", name, err)
		}
	}
}

// Something in a volume that is neither a file nor a directory is the fault of
// one value, not of the store.
func TestSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "spg") // the path of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r, err := Open(Options{Type: "file", PathPrefix: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := result(mustRead(t, r, nil, client("a")), client("a")); got != `the value at "a" is malformed: it is no regular file` {
		t.Error(got)
	}
}

// secret writes a state of a Secret as the kubelet does: the keys are links into
// ..data, which is a link to the state, and the state of before goes at the end.
func secret(dir, state string, keys map[string]string) error {
	before, _ := os.Readlink(filepath.Join(dir, "..data"))
	for name, text := range keys {
		path := filepath.Join(dir, state, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return err
		}
		first, _, _ := strings.Cut(name, "/")
		_ = os.Symlink("..data/"+first, filepath.Join(dir, first))
	}
	tmp := filepath.Join(dir, "..data_tmp")
	if err := os.Symlink(state, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, "..data")); err != nil || before == "" {
		return err
	}
	return os.RemoveAll(filepath.Join(dir, before))
}

// All keys of a mounted Secret come from one state of it, wherever it is
// mounted.
func TestMountedSecret(t *testing.T) {
	for name, tt := range map[string]struct{ mount, keys string }{
		"at the path": {"sales/app", ""}, "at the prefix": {"", "sales/app/"}, "between them": {"sales", "app/"},
	} {
		t.Run(name, func(t *testing.T) {
			r, dir := files(t, nil)
			dir = filepath.Join(dir, tt.mount)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			write := func(i int) error {
				keys := map[string]string{tt.keys + "sha256": hashA}
				if i%2 == 1 {
					keys = map[string]string{tt.keys + "sha256": hashB, tt.keys + "sha256Previous": hashA}
				}
				return secret(dir, fmt.Sprintf("..%d", i), keys)
			}
			if err := write(0); err != nil {
				t.Fatal(err)
			}
			stop, stopped := make(chan struct{}), make(chan error)
			go func() {
				for i := 1; ; i++ {
					select {
					case <-stop:
						stopped <- nil
						return
					case <-time.After(time.Millisecond):
					}
					if err := write(i); err != nil {
						stopped <- err
						return
					}
				}
			}()
			seen := map[string]int{}
			for start := time.Now(); time.Since(start) < time.Second; {
				seen[result(mustRead(t, r, nil, client("sales/app")), client("sales/app"))]++
			}
			close(stop)
			if err := <-stopped; err != nil {
				t.Fatal(err)
			}
			if len(seen) != 2 || seen["["+hashA+"]"] == 0 || seen["["+hashB+" "+hashA+"]"] == 0 {
				t.Errorf("got %v", seen)
			}

			if err := os.Remove(filepath.Join(dir, "..data")); err != nil {
				t.Fatal(err)
			}
			if got := result(mustRead(t, r, nil, client("sales/app")), client("sales/app")); got != `the value at "sales/app" is missing` {
				t.Error(got)
			}
		})
	}
}

// A directory can have the names of a Secret of the type kubernetes.io/tls.
func TestTLSSecret(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf, private := issue(t, key.Public(), nil), pkcs8(t, key)
	object, err := json.Marshal(map[string]string{"certificate": leaf, "privateKey": private})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := files(t, map[string]string{
		"object": string(object), "tls/tls.crt": leaf, "tls/tls.key": private, "tls/ca.crt": "x",
		"both/certificate": leaf, "both/tls.crt": "x", "both/privateKey": private, "both/tls.key": "x",
		"half/tls.crt": leaf, "ca/ca.crt": leaf,
	})
	for _, format := range []string{bundle.FormatCertificate, bundle.FormatPrivateKey} {
		get := func(path string) string {
			c := bundle.Credential{Path: path, Format: format}
			return result(mustRead(t, r, nil, c), c)
		}
		want := get("object")
		if !strings.HasPrefix(want, "-----BEGIN ") {
			t.Fatal(want)
		}
		for path, want := range map[string]string{"tls": want, "both": want, "half": `the value at "half" is malformed: privateKey is missing`, "ca": `the value at "ca" is missing`} {
			if got := get(path); got != want {
				t.Errorf("%s of %s: got %s", format, path, got)
			}
		}
	}
}

// A file that is replaced can seem to be missing.
func TestSecondLook(t *testing.T) {
	r, dir := files(t, map[string]string{"b": `{"sha256": "` + hashA + `"}`})
	synctest.Test(t, func(t *testing.T) {
		go func() {
			time.Sleep(99 * time.Millisecond)
			_ = os.WriteFile(filepath.Join(dir, "a"), []byte(`{"sha256": "`+hashB+`"}`), 0o600)
		}()
		start := time.Now()
		v := mustRead(t, r, nil, client("a"), client("b"), client("c"))
		if got := result(v, client("a")) + result(v, client("b")) + result(v, client("c")); got != "["+hashB+"]["+hashA+`]the value at "c" is missing` {
			t.Error(got)
		}
		if took := time.Since(start); took != 100*time.Millisecond {
			t.Errorf("took %s", took)
		}
		start = time.Now()
		mustRead(t, r, nil, client("a"))
		if took := time.Since(start); took != 0 {
			t.Errorf("without a missing value it took %s", took)
		}
	})
}

func TestEnvironment(t *testing.T) {
	for path, want := range map[string]string{"sales/orders/app-1": "SPG_CREDENTIAL_SALES_ORDERS_APP_1", "A.b c~": "SPG_CREDENTIAL_A_B_C_", "az/AZ/09": "SPG_CREDENTIAL_AZ_AZ_09"} {
		if got := Variable(path); got != want {
			t.Errorf("%s: got %s", path, got)
		}
	}
	r, err := Open(Options{Type: "env"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPG_CREDENTIAL_A_B_C", `{"sha256": "`+hashA+`"}`)
	t.Setenv("SPG_CREDENTIAL_EMPTY", "")
	const same = ` is malformed: the paths ["a-b/c" "a/b-c"] have the same variable SPG_CREDENTIAL_A_B_C`
	for _, tt := range []struct {
		paths []string
		want  string
	}{
		{[]string{"a/b/c"}, "[" + hashA + "]"},
		{[]string{"a/b/c", "a/b/c", "x"}, "[" + hashA + "]"},
		{[]string{"empty"}, `the value at "empty" is malformed: it is no JSON object in UTF-8`},
		{[]string{"x", "y"}, `the value at "x" is missing`}, // an environment without variables is no wrong place
		{[]string{"a/b-c", "a-b/c"}, `the value at "a/b-c"` + same},
		{[]string{"a-b/c", "a/b-c", "x"}, `the value at "a-b/c"` + same},
	} {
		var all []bundle.Credential
		for _, p := range tt.paths {
			all = append(all, client(p))
		}
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			if got := result(mustRead(t, r, nil, all...), all[0]); got != tt.want {
				t.Errorf("%q: got %s, want %s", tt.paths, got, tt.want)
			}
			if time.Since(start) != 0 {
				t.Errorf("%q: only files are looked for twice", tt.paths)
			}
		})
	}
	if r.Warning() != nil {
		t.Error(r.Warning())
	}
}
