package files

import (
	"errors"
	"fmt"

	"github.com/andreaseri/gatewright/internal/bundle"
	"github.com/andreaseri/gatewright/internal/canonical"
)

// Final returns the content of a file for Envoy as the agent writes it, and its
// version_info (spec 004, Final content). value returns what stands in the place
// of the placeholder with an id, or false if that is not known.
func Final(rendered []byte, value func(id string) (any, bool)) (data []byte, version string, err error) {
	ok, unknown := true, []string(nil)
	get := func(id string) any {
		v, known := value(id)
		if !known {
			unknown = append(unknown, id)
		}
		return v
	}
	data, err = canonical.Replace(rendered, func(text string) (any, bool) {
		if !bundle.Reserved(text) {
			return nil, false
		}
		v, known := bundle.Replace(text, get)
		ok = ok && known
		return v, known
	})
	if len(unknown) > 0 {
		return nil, "", fmt.Errorf("the value of the credential %q is not known", unknown[0])
	}
	if err != nil || !ok {
		// bundle.Check has read every placeholder of the file before.
		return nil, "", errors.New("the file is not in canonical form")
	}
	version = "v-" + bundle.Digest(data)[:16]
	// The key comes after resources, the only other one.
	return append(data, `"version_info": "`+version+"\"\n"...), version, nil
}
