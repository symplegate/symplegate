package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/andreaseri/gatewright/internal/canonical"
)

// typePrefix stands in front of the name of a message type in a type URL.
const typePrefix = "type.googleapis.com/"

// Encode returns the files as canonical YAML. The errors hold no text of the
// Protobuf library, which varies it between builds.
func (s *State) Encode() (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, file := range slices.Sorted(maps.Keys(s.Files)) {
		list := []any{}
		for _, r := range s.Files[file] {
			t, err := tree(r)
			if err != nil {
				return nil, fmt.Errorf("internal error: envoy/%s: resource %s cannot be written", file, r.GetName())
			}
			t["@type"] = typePrefix + string(r.ProtoReflect().Descriptor().FullName())
			list = append(list, t)
		}
		data, err := canonical.YAML(map[string]any{"resources": list})
		if err != nil {
			return nil, fmt.Errorf("internal error: envoy/%s: %w", file, err)
		}
		out[file] = data
	}
	return out, nil
}

// tree returns the JSON form of a message, with the field names of the proto
// files. The library varies the text of the JSON on purpose, but not what it
// says.
func tree(m proto.Message) (map[string]any, error) {
	data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var out map[string]any
	return out, d.Decode(&out)
}

// pack checks a message and puts it into an Any, for a resource of a file.
// Checking the resource does not look into it.
func (b *builder) pack(file, resource string, m message) *anypb.Any {
	if err := m.ValidateAll(); err != nil {
		b.fail(file, resource, "breaks a rule of Envoy's API at "+string(m.ProtoReflect().Descriptor().Name())+"."+fieldOf(err))
	}
	out := &anypb.Any{}
	if err := anypb.MarshalFrom(out, m, proto.MarshalOptions{Deterministic: true}); err != nil {
		b.fail(file, resource, "holds a "+string(m.ProtoReflect().Descriptor().Name())+" that cannot be written")
	}
	return out
}

// fieldOf returns the path of the first field that an error of ValidateAll is
// about.
func fieldOf(err error) string {
	var path []string
	for err != nil {
		if all, ok := err.(interface{ AllErrors() []error }); ok {
			err = all.AllErrors()[0]
			continue
		}
		at, ok := err.(interface {
			Field() string
			Cause() error
		})
		if !ok {
			break
		}
		path = append(path, at.Field())
		err = at.Cause()
	}
	return strings.Join(path, ".")
}
