package version

import (
	"runtime/debug"
	"testing"
)

func TestRelease(t *testing.T) {
	for v, want := range map[string]string{
		"v1.4.0":                                    "1.4.0",
		"v1.4.0-rc.1":                               "1.4.0-rc.1",
		"v1.4.0+dirty":                              "",
		"v0.0.0-20261226101112-abcdefabcdef":        "",
		"v1.4.1-0.20261226101112-abcdefabcdef":      "",
		"v0.0.0-20261226101112-abcdefabcdef+dirty":  "",
		"v1.4.0-rc.1.0.20261226101112-abcdefabcdef": "",
		"(devel)": "",
		"":        "",
	} {
		if got, ok := release(&debug.BuildInfo{Main: debug.Module{Version: v, Sum: "v9.9.9"}}); got != want || ok != (want != "") {
			t.Errorf("%q: %q, %v, want %q", v, got, ok, want)
		}
	}
	if got, ok := release(nil); got != "" || ok {
		t.Errorf("without build info: %q, %v", got, ok)
	}
	if got := Phrase(); got != "this version of gwr" {
		t.Errorf("in a test: %q", got)
	}
}
