package oasload

import (
	"strings"
	"testing"

	counted "github.com/symplegate/symplegate/third_party/regexp"
	"github.com/getkin/kin-openapi/openapi3"
)

// KinPattern rewrites a pattern as the library does before it compiles
// one: the copy then matches what the library would match, and fails to
// compile what it would fail to compile. The library rewrites \uXXXX only
// with upper-case digits.
func TestKinPattern(t *testing.T) {
	for _, p := range []string{`^caf\u00e9$`, `^caf\u00E9$`, `^caf\u00e9\u00E9$`, `\u004`, `\\u0041`, `[\u0041-\u005A]+`} {
		re, err := counted.Compile(KinPattern(p))
		for _, s := range []string{"café", "caféé", "cafe", "A", "Z", `\u0041`, `\A`} {
			want := (&openapi3.Schema{Type: &openapi3.Types{openapi3.TypeString}, Pattern: p}).VisitJSON(s)
			switch {
			case err != nil:
				if want == nil || !strings.Contains(want.Error(), "error parsing regexp") {
					t.Errorf("%#q: the copy does not compile it (%v), the library gives %v", p, err, want)
				}
			case re.MatchString(s) != (want == nil):
				t.Errorf("%#q on %q: the copy matches %v, the library gives %v", p, s, re.MatchString(s), want)
			}
		}
	}
}
