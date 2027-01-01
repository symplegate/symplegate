package workload

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/symplegate/symplegate/internal/index"
	"github.com/symplegate/symplegate/internal/model"
)

// maxName is the length of a label of Kubernetes, the most that a name may
// have (spec 011, Several bundles).
const maxName = 63

// shortened returns a name of more than 63 characters cut to 50 and extended
// by "-" and the first 12 hex characters of the SHA-256 of the full name, as
// spec 003 shortens names; a shorter one stays as it is.
func shortened(full string) string {
	if len(full) <= maxName {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	return full[:maxName-13] + "-" + hex.EncodeToString(sum[:6])
}

// sortedDefinitions returns every definition, by name and then by version.
func sortedDefinitions(ix *index.Index) []*model.PolicyDefinition {
	var out []*model.PolicyDefinition
	for _, name := range slices.Sorted(maps.Keys(ix.Definitions)) {
		out = append(out, ix.Definitions[name]...) // sorted by version
	}
	return out
}

// Memory writes a number of bytes as a quantity of Kubernetes, in the
// largest binary unit that holds it exactly.
func Memory(bytes int64) string {
	for _, u := range []struct {
		suffix string
		shift  uint
	}{{"Ei", 60}, {"Pi", 50}, {"Ti", 40}, {"Gi", 30}, {"Mi", 20}, {"Ki", 10}} {
		if bytes != 0 && bytes%(1<<u.shift) == 0 {
			return strconv.FormatInt(bytes>>u.shift, 10) + u.suffix
		}
	}
	return strconv.FormatInt(bytes, 10)
}

// CPU writes thousandths of a CPU as a quantity of Kubernetes: whole CPUs,
// or a number with m.
func CPU(millicores int64) string {
	if millicores%1000 == 0 {
		return strconv.FormatInt(millicores/1000, 10)
	}
	return strconv.FormatInt(millicores, 10) + "m"
}

// numbers replaces every json.Number of a generic tree by an int64 or a
// float64, so that YAML writes it as a number.
func numbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = numbers(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = numbers(item)
		}
		return out
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	}
	return v
}

// escape doubles every $, so that Kubernetes, which expands $(NAME) and turns
// $$ into $ in environment variables and arguments, passes the text on as it
// is (spec 011, Agent configuration, Dollar signs).
func escape(s string) string { return strings.ReplaceAll(s, "$", "$$") }

// visible writes the characters of a JSON text that YAML takes only with an
// escape as \u escapes of JSON. toYaml of Helm gives nothing at all for a
// value that holds one, and a chart would lose its init containers without a
// word (spec 011, Agent configuration).
var visible = func() *strings.Replacer {
	var pairs []string
	add := func(r rune) { pairs = append(pairs, string(r), fmt.Sprintf(`\u%04x`, r)) }
	for r := rune(0x7f); r <= 0x9f; r++ {
		add(r)
	}
	add(0xfffe)
	add(0xffff)
	return strings.NewReplacer(pairs...)
}()

// maxEnv is the most bytes that Linux takes for one environment variable,
// NAME=value with the zero byte at its end.
const maxEnv = 128 << 10

// FitsEnv reports whether an environment variable of this name can have the
// value in a container (WORKLOAD_ENV_SIZE).
func FitsEnv(name, value string) bool { return len(name)+1+len(value)+1 <= maxEnv }
