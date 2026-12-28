package sign

import (
	"context"
	"fmt"
	"strings"
)

// Class is what an environment demands of the signatures of one class of
// artifacts (spec 007, Trust configuration). gwr takes it from the Environment,
// the agent from its own configuration.
type Class struct {
	Mode    string // enforce, warn or off; "" is enforce
	Signers []Signer
	// Keyless are the names of the signers that this release cannot verify.
	Keyless []string
}

// Problem says why an artifact has no valid signature.
type Problem struct {
	Text string
	// Err is why the source did not give the signatures, a reason that Text
	// leaves out: only the source can put it into words without a secret.
	Err error
	// Checked says how many signatures were looked at, 0 if there is none.
	Checked int
	// Refused is false under warn: the artifact is used all the same.
	Refused bool
}

// Check looks for a signature of an artifact and returns nil if the artifact
// has what the class demands. name is what the text calls the artifact. An error
// means that the source did not give the signatures, so nothing is known. Under
// warn that is a problem like any other, because warn never blocks.
func (c Class) Check(ctx context.Context, src Source, name, digest string) (*Problem, error) {
	if c.Mode == "off" {
		return nil, nil
	}
	found, err := Find(ctx, src, digest, c.Signers)
	switch {
	case err != nil && c.Mode == "warn":
		return &Problem{Text: "the signatures of " + name + " cannot be read", Err: err}, nil
	case err != nil || found.Signer != "":
		return nil, err
	}
	var names []string
	for _, s := range c.Signers {
		names = append(names, s.Name)
	}
	by := strings.Join(append(names, c.Keyless...), " or ")
	p := &Problem{Checked: found.Checked, Refused: c.Mode != "warn"}
	if found.Checked == 0 {
		p.Text = fmt.Sprintf("%s has no signature; it needs one from %s for %s", name, by, digest)
	} else {
		p.Text = fmt.Sprintf("%s has no valid signature from %s; checked %d, the newest: %v", name, by, found.Checked, found.Err)
	}
	if len(c.Keyless) > 0 {
		p.Text += "; keyless signers cannot be verified yet: " + strings.Join(c.Keyless, ", ")
	}
	return p, nil
}
