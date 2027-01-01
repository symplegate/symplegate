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
	if got := Phrase(); got != "this version of spg" {
		t.Errorf("in a test: %q", got)
	}
}

func TestLine(t *testing.T) {
	revision := debug.BuildSetting{Key: "vcs.revision", Value: "d61277a9"}
	for _, tt := range []struct {
		want string
		info *debug.BuildInfo
	}{
		{"spg v1.4.0", &debug.BuildInfo{Main: debug.Module{Version: "v1.4.0"}, Settings: []debug.BuildSetting{revision}}},
		{"spg v1.4.0-rc.1", &debug.BuildInfo{Main: debug.Module{Version: "v1.4.0-rc.1"}}},
		{"spg (no release) d61277a9", &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261226101112-abcdefabcdef"}, Settings: []debug.BuildSetting{revision, {Key: "vcs.modified", Value: "false"}}}},
		{"spg (no release) d61277a9 with changes", &debug.BuildInfo{Main: debug.Module{Version: "v1.4.0+dirty"}, Settings: []debug.BuildSetting{revision, {Key: "vcs.modified", Value: "true"}}}},
		{"spg (no release)", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}},
		{"spg (no release)", nil},
	} {
		if got := line("spg", tt.info); got != tt.want {
			t.Errorf("%q, want %q", got, tt.want)
		}
	}
	if got := Line("spg"); got != "spg (no release)" {
		t.Errorf("in a test: %q", got)
	}
}
