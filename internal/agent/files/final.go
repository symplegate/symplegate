package files

import (
	"errors"
	"fmt"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/canonical"
)

// Final returns the content of a file for Envoy as the agent writes it, and its
// version_info (spec 004, Final content). value returns what stands in the place
// of the placeholder with an id, or false if that is not known, which is an error
// of the type Unknown.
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
		return nil, "", &Unknown{unknown[0]}
	}
	if err != nil || !ok {
		// bundle.Check has read every placeholder of the file before.
		return nil, "", errors.New("the file is not in canonical form")
	}
	data, version = Versioned(data)
	return data, version, nil
}

// Versioned returns a file for Envoy with its version_info.
func Versioned(data []byte) ([]byte, string) {
	version := "v-" + bundle.Digest(data)[:16]
	// The key comes after resources, the only other one.
	return append(data, `"version_info": "`+version+"\"\n"...), version
}

// Unknown means that nobody knows what stands in the place of a placeholder.
type Unknown struct{ Credential string }

func (u *Unknown) Error() string {
	return fmt.Sprintf("the value of the credential %q is not known", u.Credential)
}
