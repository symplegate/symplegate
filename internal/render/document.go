package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// This file builds the JSON document that a custom policy receives (spec 003,
// Custom policies).

// filesDir is the directory in which the agent writes the files that configs
// name.
const filesDir = "/etc/gwr/files/"

// document returns the document of a filter.
func (b *builder) document(in input) string {
	d := in.instance.Definition
	config := b.plain(in.config, in.api.Group.Path)
	if config == nil {
		config = map[string]any{} // the definition takes no configuration
	}
	context := map[string]any{
		"gateway": b.gateway.ID.Name, "environment": b.environment.ID.Name,
		"group": in.api.Group.Path, "api": apiRef(in.api),
		"definition": versioned(d), "id": in.id, "directions": in.directions,
		"logLevel": gateway.LogLevel(b.gateway, d.ID.Name),
	}
	out := map[string]any{"config": config, "context": context}
	if i := d.Implementation.V; i.Type.V == model.TypeExtProc {
		// What the service does itself in the place of Envoy.
		context["timeoutMs"], context["onFailure"] = timeoutOf(d).Milliseconds(), i.OnFailure.V
		if slices.Contains(in.directions, model.Request) && needs(d, "requestBody") {
			context["maxRequestBytes"], _ = SizeLimit(in.chain)
		}
		if slices.Contains(in.directions, model.Response) && needs(d, "responseBody") {
			context["maxResponseBytes"] = defaultMaxBytes
		}
	}
	if needs(d, "contracts") {
		out["contracts"] = b.contracts(in.api, needs(d, "credentialHashes"))
	}
	return compact(out)
}

// versioned returns the name of a definition with its version.
func versioned(d *model.PolicyDefinition) string { return d.ID.Name + "@" + d.ID.Version }

// needs reports whether a definition lists an entry of needs.
func needs(d *model.PolicyDefinition, entry string) bool {
	return slices.ContainsFunc(d.Implementation.V.Needs.V, func(v model.Value[string]) bool { return v.V == entry })
}

// contracts returns those of an API. A client that is not known, which is
// possible only in a preview, is left out and thereby denied.
func (b *builder) contracts(a *resolve.API, hashes bool) []any {
	out := []any{}
	for _, c := range a.Contracts {
		if !c.ClientKnown {
			continue
		}
		x := map[string]any{"client": c.Client.V, "clientId": c.ClientID, "plan": c.Plan.V, "status": "active"}
		if c.Suspended.V {
			x["status"] = "suspended"
		}
		if hashes {
			x["secretHashes"] = b.clientHashes(c.Client.V)
		}
		out = append(out, x)
	}
	return out
}

// metadata returns a document as a value of gRPC metadata, which Envoy reads
// as a format: without the second %, a text such as %CEL(…)% would end its
// process.
func metadata(document string) string { return strings.ReplaceAll(document, "%", "%%") }

// plain returns a merged value with the path of every file on the gateway,
// below those of a group, a placeholder for every credential and all digits
// of the numbers.
func (b *builder) plain(v *resolve.Value, group string) any {
	if v.File != "" {
		at := b.file(v)
		if at == "" && b.err == nil {
			b.err = errors.New("internal error: a policy needs a file that was not read")
		}
		return filesDir + group + "/" + at
	}
	if v.Credential() {
		path, _ := v.Props["credential"].Node.Text()
		return b.credential(path)
	}
	switch out := v.Plain().(type) {
	case map[string]any:
		for name, p := range v.Props {
			out[name] = b.plain(p, group)
		}
		return out
	case []any:
		for i, item := range v.Items {
			out[i] = b.plain(item, group)
		}
		return out
	default:
		if n, ok := v.Node.Number(); ok {
			return json.Number(source.Decimal(n))
		}
		return out
	}
}

// compact returns a value as JSON without spaces, with the keys of every map
// sorted by their bytes, and in the printable characters of ASCII only: the
// metadata of gRPC takes no others.
func compact(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err) // v holds nothing but what JSON knows
	}
	var out strings.Builder
	for _, r := range strings.TrimSuffix(buf.String(), "\n") {
		if r >= ' ' && r <= '~' {
			out.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&out, `\u%04x`, unit)
		}
	}
	return out.String()
}
