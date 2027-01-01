package bundle

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/registry/registrytest"
)

func TestEncodeAndDecode(t *testing.T) {
	version := int64(8)
	m := &Manifest{
		FormatVersion: 1, Gateway: "main", Environment: "prod", Generator: Generator{Name: "spg"}, Agent: Agent{"0.1.0"}, Envoy: Envoy{"1.40.2"},
		ReferenceTime: "2027-06-01T00:00:00Z",
		Files:         []File{{"files/billing/@73129ce64f94/preise-ü.yaml", TypeData, "0a"}},
		Credentials:   []Credential{{ID: "sales.app", Path: "sales/app", Version: &version, Format: FormatHashes}},
		Schedule:      []Entry{{Slice: 1, At: "2027-08-01T00:00:00Z"}},
	}
	const want = `{"agent":{"minVersion":"0.1.0"},"artifacts":[],"credentials":[{"files":[],"format":"sha256-hex-list","id":"sales.app","path":"sales/app","version":8}],` +
		`"environment":"prod","envoy":{"version":"1.40.2"},"files":[{"path":"files/billing/@73129ce64f94/preise-\u00fc.yaml","sha256":"0a","type":"data"}],` +
		`"formatVersion":1,"gateway":"main","generator":{"name":"spg"},"partial":false,"referenceTime":"2027-06-01T00:00:00Z",` +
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
	for _, part := range []string{`"bundle":"finance"`, `"revision":"3f2c1ab9e0d4"`, `"generator":{"name":"spg","version":"1.4.0-rc.1"}`, `"status":{"mode":"warn","signers":[]}`} {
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
	// A list that is null, one without entries, and unknown fields that stand twice.
	if m, unknown, err := Decode([]byte(`{"files":null,"services":[],"x":1,"x":[],"credentials":[{"id":"a","files":["b","c"]},{"files":null}],"schedule":[{"remove":["d"]}],"formatVersion":1}`)); err != nil || !slices.Equal(unknown, []string{"x"}) ||
		len(m.Files)+len(m.Services) != 0 || len(m.Credentials) != 2 || !slices.Equal(m.Credentials[0].Files, []string{"b", "c"}) || m.Credentials[1].Files != nil || !slices.Equal(m.Schedule[0].Remove, []string{"d"}) {
		t.Errorf("%v: %+v, unknown %v", err, m, unknown)
	}
	if m, _, err := Decode([]byte(`{"partial":true,"signature":{"required":null},"status":null,"credentials":[{"version":7},{"version":null}],"schedule":[{"slice":2}],"formatVersion":1}`)); err != nil ||
		!m.Partial || m.Signature.Required || m.Status != nil || m.Credentials[0].Version == nil || *m.Credentials[0].Version != 7 || m.Credentials[1].Version != nil || m.Schedule[0].Slice != 2 {
		t.Errorf("%v: %+v", err, m)
	}
	for data, want := range map[string]string{
		``:                      "no valid JSON",
		`{"formatVersion":1`:    "no valid JSON",
		`{"formatVersion":1} {`: "no valid JSON",
		`{"formatVersion":1}{}`: "no valid JSON",
		`{"formatVersion":1}]`:  "no valid JSON",
		"{\"formatVersion\":1,\"gateway\":\"\xff\"}":                            "no valid JSON",
		"{\"formatVersion\":1,\"\xff\":1}":                                      "no valid JSON",
		`{"formatVersion":1,"gateway":"\ud800"}`:                                "no valid JSON",
		`[]`:                                                                    "formatVersion must be 1",
		`{}`:                                                                    "formatVersion must be 1",
		`{"FormatVersion":1}`:                                                   "formatVersion must be 1",
		`{"formatVersion":2,"gateway":1}`:                                       "formatVersion must be 1",
		`{"formatVersion":1,"gateway":1}`:                                       "gateway has a value of another type",
		`{"formatVersion":1,"files":{}}`:                                        "files has a value of another type",
		`{"formatVersion":1,"agent":"0.1.0"}`:                                   "agent has a value of another type",
		`{"formatVersion":1,"credentials":[{},{"files":[1]}]}`:                  "credentials.1.files.0 has a value of another type",
		`{"formatVersion":1,"partial":1}`:                                       "partial has a value of another type",
		`{"formatVersion":1,"gateway":true}`:                                    "gateway has a value of another type",
		`{"formatVersion":1,"credentials":[{"version":"1"}]}`:                   "credentials.0.version has a value of another type",
		`{"formatVersion":1,"credentials":[{"version":1.5}]}`:                   "credentials.0.version has a value of another type",
		`{"formatVersion":1,"credentials":[{"version":9223372036854775808}]}`:   "credentials.0.version has a value of another type",
		`{"formatVersion":1,"gateway":[1]}`:                                     "gateway has a value of another type",
		`{"formatVersion":1,"gateway":{"x":1}}`:                                 "gateway has a value of another type",
		`{"formatVersion":2,"formatVersion":1}`:                                 "formatVersion stands twice",
		`{"formatVersion":1,"agent":{"minVersion":"1","y":1,"minVersion":"2"}}`: "agent.minVersion stands twice",
		`{"formatVersion":1,"files":[{"path":"a"},{"path":"a","path":"b"}]}`:    "files.path stands twice",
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
	// Only the start of a long name counts.
	name := strings.Repeat("a", 300)
	if _, unknown, err := Decode([]byte(`{"formatVersion":1,"` + name + `":1,"envoy":{"` + name + `\u0061":1}}`)); err != nil || !slices.Equal(unknown, []string{name[:199] + "...", "envoy." + name[:199] + "..."}) {
		t.Errorf("%v, unknown %q", err, unknown)
	}
	// A name that stands twice does not end the count.
	if _, _, err := Decode([]byte(`{"y":0,"y":0,"x":[` + strings.Repeat("0,", maxValues) + `0]}`)); err == nil || !strings.HasPrefix(err.Error(), "it has more than") {
		t.Error(err)
	}
}

// Whoever pushes a bundle chooses the shape of its manifest. None of these needs
// more than the 128 MiB that Go has in the container of the agent (spec 004,
// Memory), no matter when the garbage collector comes.
func TestDecodeMemory(t *testing.T) {
	list := func(entry string, n int) string { return "[" + strings.Repeat(entry+",", n-1) + entry + "]" }
	var names strings.Builder
	for i := range maxValues/2 - 10 {
		fmt.Fprintf(&names, `"%026d":0,`, i)
	}
	for name, fields := range map[string]string{
		"entries":            `"credentials":` + list("{}", maxValues-10),
		"entries of entries": `"schedule":[{"files":` + list("{}", maxValues-10) + "}]",
		"lists":              `"credentials":` + list(`{"files":[""]}`, maxValues/4-10),
		"unknown fields":     names.String() + `"x":0`,
		"an unknown field":   `"credentials":` + list(`{"x":0}`, maxValues/3-10),
		"a long value":       `"gateway":"` + strings.Repeat("a", MaxManifest-50) + `"`,
		"a long name":        `"envoy":{"` + strings.Repeat("\x7f", MaxManifest-50) + `":0}`,
		"entries and a name": `"credentials":` + list("{}", maxValues-20) + `,"` + strings.Repeat("a", MaxManifest-3*maxValues) + `":0`,
		"entries and a path": `"credentials":` + list("{}", maxValues-20) + `,"files":[{"path":"` + strings.Repeat("a", MaxManifest-3*maxValues) + `"}]`,
	} {
		data := []byte(`{"formatVersion":1,` + fields + "}")
		if len(data) > MaxManifest {
			t.Errorf("%s: %d bytes", name, len(data))
		}
		var err error
		if used := registrytest.Allocated(func() { _, _, err = Decode(data) }); err != nil || used > 128<<20 {
			t.Errorf("%s: %v with %d MiB", name, err, used>>20)
		}
	}
}
