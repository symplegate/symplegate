package trust

import "testing"

func TestCheckTrustedRoot(t *testing.T) {
	const ok = `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json;version=0.1", "certificateAuthorities": [{}]}`
	tests := []struct {
		name string
		data string
		want RootProblem
	}{
		{"valid", ok, RootOK},
		{"valid with whitespace", "\n  " + ok + "\n\n", RootOK},
		{"other media type version", `{"mediaType": "application/vnd.dev.sigstore.trustedroot.v0.2+json", "certificateAuthorities": [1]}`, RootOK},
		{"byte-order mark", "\ufeff" + ok, RootBOM},
		{"empty", "", RootJSON},
		{"yaml", "mediaType: application/vnd.dev.sigstore.trustedroot+json\ncertificateAuthorities: [x]\n", RootJSON},
		{"syntax error", `{"mediaType": "x",}`, RootJSON},
		{"duplicate key, last one right", `{"mediaType": "x", "mediaType": "application/vnd.dev.sigstore.trustedroot+json", "certificateAuthorities": [1]}`, RootDuplicateKey},
		{"duplicate key written with an escape", `{"mediaType": "application/vnd.dev.sigstore.trustedroot", "certificateAuthorities": [1], "a": {"b": 1, "\u0062": 2}}`, RootDuplicateKey},
		{"duplicate key in a list item", `{"mediaType": "application/vnd.dev.sigstore.trustedroot", "certificateAuthorities": [{"u": 1, "u": 1}]}`, RootDuplicateKey},
		{"value after the object", ok + ` {}`, RootTrailing},
		{"text after the object", ok + ` x`, RootJSON},
		{"not an object", `[` + ok + `]`, RootNotObject},
		{"media type missing", `{"certificateAuthorities": [1]}`, RootMediaType},
		{"media type not a string", `{"mediaType": 1, "certificateAuthorities": [1]}`, RootMediaType},
		{"media type in another letter case", `{"mediaType": "application/vnd.dev.sigstore.TrustedRoot+json", "certificateAuthorities": [1]}`, RootMediaType},
		{"media type key in another letter case", `{"MediaType": "application/vnd.dev.sigstore.trustedroot+json", "certificateAuthorities": [1]}`, RootMediaType},
		{"no authorities", `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json"}`, RootAuthorities},
		{"empty authorities", `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json", "certificateAuthorities": []}`, RootAuthorities},
		{"authorities not a list", `{"mediaType": "application/vnd.dev.sigstore.trustedroot+json", "certificateAuthorities": {}}`, RootAuthorities},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CheckTrustedRoot([]byte(tt.data)); got != tt.want {
				t.Errorf("CheckTrustedRoot = %d, want %d", got, tt.want)
			}
		})
	}
}
