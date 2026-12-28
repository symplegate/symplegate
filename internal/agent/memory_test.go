package agent

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestMemoryLimit(t *testing.T) {
	before := cgroups
	defer func() { cgroups = before }()
	for _, c := range []struct {
		one, two, variable string
		want               int64
	}{
		{"335544320\n", "", "", 128 << 20},
		{"", "536870912\n", "", 320 << 20},
		{"104857600\n", "", "", 64 << 20},
		{"max\n", "", "", math.MaxInt64},
		{"", "9223372036854771712\n", "", 9223372036854771712 - 192<<20},
		{"0\n", "", "", math.MaxInt64},
		{"99999999999999999999\n", "", "", math.MaxInt64},
		{"", "", "", math.MaxInt64},
		{"268435456\n", "", "200MiB", -1},
	} {
		dir := t.TempDir()
		cgroups = []string{filepath.Join(dir, "one"), filepath.Join(dir, "two")}
		for i, content := range []string{c.one, c.two} {
			if content != "" {
				if err := os.WriteFile(cgroups[i], []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if got := MemoryLimit(c.variable); got != c.want {
			t.Errorf("%q %q %q: %d, want %d", c.one, c.two, c.variable, got, c.want)
		}
	}
}
