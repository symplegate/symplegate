package bundle

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestEncodeAndDecode(t *testing.T) {
	version := int64(8)
	m := &Manifest{
		FormatVersion: 1, Gateway: "main", Environment: "prod", Generator: Generator{Name: "gwr"}, Agent: Agent{"0.1.0"}, Envoy: Envoy{"1.40.2"},
		ReferenceTime: "2027-06-01T00:00:00Z",
		Files:         []File{{"files/billing/@73129ce64f94/preise-ü.yaml", TypeData, "0a"}},
		Credentials:   []Credential{{ID: "sales.app", Path: "sales/app", Version: &version, Format: FormatHashes}},
		Schedule:      []Entry{{Slice: 1, At: "2027-08-01T00:00:00Z"}},
	}
	const want = `{"agent":{"minVersion":"0.1.0"},"artifacts":[],"credentials":[{"files":[],"format":"sha256-hex-list","id":"sales.app","path":"sales/app","version":8}],` +
		`"environment":"prod","envoy":{"version":"1.40.2"},"files":[{"path":"files/billing/@73129ce64f94/preise-\u00fc.yaml","sha256":"0a","type":"data"}],` +
		`"formatVersion":1,"gateway":"main","generator":{"name":"gwr"},"partial":false,"referenceTime":"2027-06-01T00:00:00Z",` +
		`"schedule":[{"at":"2027-08-01T00:00:00Z","files":[],"remove":[],"slice":1}],"services":[],"signature":{"required":false}}`
	if got := string(m.Encode()); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if m.Artifacts != nil || m.Schedule[0].Files != nil {
		t.Error("Encode changes the manifest")
	}
	again, unknown, err := Decode([]byte(want))
	if err != nil || len(unknown) > 0 || string(again.Encode()) != want {
		t.Errorf("read back: %v, unknown %v\n%s", err, unknown, again.Encode())
	}
	m.Bundle, m.Revision, m.Generator.Version = "finance", "3f2c1ab9e0d4", "1.4.0-rc.1"
	m.Status = &Status{Mode: "warn"}
	got := string(m.Encode())
	for _, part := range []string{`"bundle":"finance"`, `"revision":"3f2c1ab9e0d4"`, `"generator":{"name":"gwr","version":"1.4.0-rc.1"}`, `"status":{"mode":"warn","signers":[]}`} {
		if !strings.Contains(got, part) {
			t.Errorf("%s is missing in %s", part, got)
		}
	}
}

func TestDecode(t *testing.T) {
	m, unknown, err := Decode([]byte(`{"x":1,"formatVersion":1,"gateway":"main","Gateway":"other","agent":{"minVersion":"0.2.0","y":{}},"files":[{"path":"a","z":1},{"path":"b","z":1}],"status":null}`))
	if err != nil || m.Gateway != "main" || m.Agent.MinVersion != "0.2.0" || len(m.Files) != 2 || m.Status != nil {
		t.Errorf("%v: %+v", err, m)
	}
	if want := []string{"Gateway", "agent.y", "files.z", "x"}; !slices.Equal(unknown, want) {
		t.Errorf("unknown %v, want %v", unknown, want)
	}
	if m, unknown, err := Decode([]byte(`{"formatVersion":1,"Gateway":"other"}`)); err != nil || m.Gateway != "" || !slices.Equal(unknown, []string{"Gateway"}) {
		t.Errorf("%v: %+v, unknown %v", err, m, unknown)
	}
	for data, want := range map[string]string{
		``:                                    "no valid JSON",
		`{"formatVersion":1`:                  "no valid JSON",
		`{"formatVersion":1} {`:               "no valid JSON",
		`[]`:                                  "formatVersion must be 1",
		`{}`:                                  "formatVersion must be 1",
		`{"FormatVersion":1}`:                 "formatVersion must be 1",
		`{"formatVersion":2,"gateway":1}`:     "formatVersion must be 1",
		`{"formatVersion":1,"gateway":1}`:     "gateway has a value of another type",
		`{"formatVersion":1,"files":{}}`:      "files has a value of another type",
		`{"formatVersion":1,"agent":"0.1.0"}`: "agent has a value of another type",
	} {
		if m, _, err := Decode([]byte(data)); err == nil || err.Error() != want || m != nil {
			t.Errorf("%s: %v, want %s", data, err, want)
		}
	}
	// The object, two names, a number and a list are five of them.
	for n, want := range map[int]string{maxValues - 5: "", maxValues - 4: "it has more than 1000000 names and values"} {
		_, _, err := Decode([]byte(`{"formatVersion":1,"x":[` + strings.Repeat("0,", n-1) + `0]}`))
		if got := fmt.Sprint(err); got != cmp.Or(want, "<nil>") {
			t.Errorf("%d values: %s", n, got)
		}
	}
}
