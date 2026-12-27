package render

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/andreaseri/gatewright/internal/resolve"
)

// ingressName is the name of the public listener and of its routes. No group
// can have it, because no segment of a group path holds "--".
const ingressName = "gwr---ingress"

// maxName is the length below which a name stays as it is: file names are
// limited to 255 bytes.
const maxName = 200

// groupName returns the name of the listener and of the routes of a group.
func groupName(path string) string { return resourceName(path) }

// resourceName joins the parts of a name; group paths among them are written
// with "--" between their segments (spec 003, Names).
func resourceName(parts ...string) string {
	full := strings.ReplaceAll(strings.Join(parts, "---"), "/", "--")
	if len(full) < maxName {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	return full[:187] + "-" + hex.EncodeToString(sum[:6])
}

// apiRef writes an API as resources refer to it.
func apiRef(a *resolve.API) string { return a.Group.Path + ":" + a.API.Name }
