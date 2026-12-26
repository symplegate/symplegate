package version

import (
	"runtime/debug"
	"testing"
)

func TestPhrase(t *testing.T) {
	const none = "this version of gwr"
	for v, want := range map[string]string{
		"v1.4.0":                                    "gwr v1.4.0",
		"v1.4.0-rc.1":                               "gwr v1.4.0-rc.1",
		"v1.4.0+dirty":                              none,
		"v0.0.0-20261226101112-abcdefabcdef":        none,
		"v1.4.1-0.20261226101112-abcdefabcdef":      none,
		"v0.0.0-20261226101112-abcdefabcdef+dirty":  none,
		"v1.4.0-rc.1.0.20261226101112-abcdefabcdef": none,
		"(devel)": none,
		"":        none,
	} {
		if got := phrase(&debug.BuildInfo{Main: debug.Module{Version: v, Sum: "v9.9.9"}}); got != want {
			t.Errorf("%q: %q, want %q", v, got, want)
		}
	}
	if got := phrase(nil); got != none {
		t.Errorf("without build info: %q, want %q", got, none)
	}
	if got := Phrase(); got != none {
		t.Errorf("in a test: %q, want %q", got, none)
	}
}
