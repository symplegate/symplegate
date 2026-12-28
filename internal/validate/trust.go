package validate

import (
	"maps"
	"slices"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
	"github.com/andreaseri/gatewright/internal/trust"
)

// The codes of the rules on an environment's trust (spec 001, Trust; spec
// 007). TRUST_ROOT_MISSING belongs to the rules on files.
var (
	codeTrustSignerInvalid   = finding.Define("TRUST_SIGNER_INVALID", finding.Error, "A signer in an environment's `trust` has a wrong key or subject, such as both or neither of `publicKey` and `keyless`, or it has the name of another signer.")
	codeTrustSignerUnknown   = finding.Define("TRUST_SIGNER_UNKNOWN", finding.Error, "A class under `trust.verify` names a signer that `trust.signers` does not define.")
	codeTrustSignersMissing  = finding.Define("TRUST_SIGNERS_MISSING", finding.Error, "A class under `trust.verify` asks for signatures but lists no signer.")
	codeTrustSignerUnused    = finding.Define("TRUST_SIGNER_UNUSED", finding.Warning, "No class under `trust.verify` lists the signer.")
	codeTrustClassUnverified = finding.Define("TRUST_CLASS_UNVERIFIED", finding.Warning, "A class under `trust.verify` asks for signatures that nothing in this release of gwr checks.")
)

// keyProblems are the messages of TRUST_SIGNER_INVALID for a publicKey.
var keyProblems = map[trust.KeyProblem]string{
	trust.NotOneBlock: "must be one PEM block of type PUBLIC KEY, with nothing but whitespace around it and no header lines",
	trust.KeyType:     "must hold an ECDSA P-256 or P-384 or an RSA public key",
	trust.RSASize:     "the RSA key must have at least 2048 bits",
	trust.RSAUnusable: "the RSA key must have an odd modulus and an odd exponent from 3 to 2147483647",
}

// regexpProblems are the messages of TRUST_SIGNER_INVALID for a
// subjectRegexp.
var regexpProblems = map[trust.RegexpProblem]string{
	trust.RegexpSyntax: "not a regular expression of Go's regexp syntax (RE2)",
	trust.RegexpAnchor: "must start with ^ and end with an unescaped $, and be anchored at both ends",
}

// trustRules checks the trust of every environment. Environments have no
// override, so the rules run once.
func trustRules(ix *index.Index, _ *index.RuleContext) []finding.Finding {
	var out []finding.Finding
	for _, name := range slices.Sorted(maps.Keys(ix.Environments)) {
		env := ix.Environments[name]
		if !env.Trust.Set() {
			continue // no trust, or SCHEMA reports it
		}
		t := env.Trust.V
		out = append(out, signerChecks(t, env.Units)...)
		out = append(out, classChecks(t, env.Units)...)
		out = append(out, unusedSigners(env.Trust.Node, t, env.Units)...)
	}
	return out
}

// knownSigners returns the signers that no SCHEMA finding leaves out.
func knownSigners(t *model.Trust) []*model.Signer {
	if !t.Signers.Set() {
		return nil
	}
	var out []*model.Signer
	for _, s := range t.Signers.V {
		if s != nil && !s.Unknown {
			out = append(out, s)
		}
	}
	return out
}

// signerChecks reports TRUST_SIGNER_INVALID: each clause that fails is one
// finding at its own position, also next to the finding for both key
// forms, and each later use of a name is one finding at its name, naming
// the first use. A signer that a SCHEMA finding leaves out takes part in
// none of these.
func signerChecks(t *model.Trust, units []finding.Unit) []finding.Finding {
	var out []finding.Finding
	first := map[string]*model.Signer{}
	for _, s := range knownSigners(t) {
		pk, kl := s.PublicKey, s.Keyless
		switch {
		case pk.Node != nil && kl.Node != nil:
			f := resolve.Later(resolve.Field{Name: "publicKey", Key: pk.Key, Value: pk.Node}, resolve.Field{Name: "keyless", Key: kl.Key, Value: kl.Node})
			out = append(out, at(codeTrustSignerInvalid, f.At(), units, "%s: has both publicKey and keyless; a signer has one of them", s.Path))
		case pk.Node == nil && kl.Node == nil:
			out = append(out, at(codeTrustSignerInvalid, s.Node.Content[0], units, "%s: needs publicKey or keyless", s.Path))
		}
		if pk.Set() {
			if p := trust.CheckPublicKey(pk.V); p != trust.None {
				out = append(out, at(codeTrustSignerInvalid, pk.Node, units, "%s: %s", pk.Path, keyProblems[p]))
			}
		}
		if kl.Set() {
			out = append(out, keylessChecks(kl, units)...)
		}
		if !s.SignerName.Set() {
			continue
		}
		if f, ok := first[s.SignerName.V]; ok {
			out = append(out, at(codeTrustSignerInvalid, s.SignerName.Node, units, "%s: signer %s is already defined at %s", s.SignerName.Path, quote(s.SignerName.V), f.Path))
		} else {
			first[s.SignerName.V] = s
		}
	}
	return out
}

// keylessChecks checks a keyless signer's subject forms.
func keylessChecks(kl model.Value[*model.Keyless], units []finding.Unit) []finding.Finding {
	var out []finding.Finding
	k := kl.V
	sub, re := k.Subject, k.SubjectRegexp
	switch {
	case sub.Node != nil && re.Node != nil:
		f := resolve.Later(resolve.Field{Name: "subject", Key: sub.Key, Value: sub.Node}, resolve.Field{Name: "subjectRegexp", Key: re.Key, Value: re.Node})
		out = append(out, at(codeTrustSignerInvalid, f.At(), units, "%s: has both subject and subjectRegexp; a keyless signer has one of them", kl.Path))
	case sub.Node == nil && re.Node == nil:
		out = append(out, at(codeTrustSignerInvalid, kl.Key, units, "%s: needs subject or subjectRegexp", kl.Path))
	}
	if sub.Set() && sub.V == "" {
		out = append(out, at(codeTrustSignerInvalid, sub.Node, units, "%s: must not be empty", sub.Path))
	}
	if re.Set() {
		if p := trust.CheckSubjectRegexp(re.V); p != trust.RegexpOK {
			out = append(out, at(codeTrustSignerInvalid, re.Node, units, "%s: %s", re.Path, regexpProblems[p]))
		}
	}
	return out
}

// targets returns the names a class may list: the name of every signer
// that can be read, also of one that a SCHEMA finding leaves out. A signer
// whose name cannot be read is no target.
func targets(t *model.Trust) map[string]bool {
	out := map[string]bool{}
	for _, s := range t.Signers.V {
		if s == nil {
			continue
		}
		if name, ok := s.SignerName.Node.Text(); ok {
			out[name] = true
		}
	}
	return out
}

// classChecks reports each item of a known class's signers that names no
// signer (TRUST_SIGNER_UNKNOWN), in every class, also with mode: off, and
// skipped when trust.signers is unknown. A class whose mode is enforce or
// warn, also by default, gets two more checks, skipped when the mode is
// unknown: whether it has signers (TRUST_SIGNERS_MISSING), at the class key
// if signers is missing and at the list if it is empty, skipped when signers
// is unknown; and whether this release verifies it (TRUST_CLASS_UNVERIFIED),
// a warning at the class key.
func classChecks(t *model.Trust, units []finding.Unit) []finding.Finding {
	var out []finding.Finding
	names := targets(t)
	signersKnown := t.Signers.Node == nil || t.Signers.Set()
	for _, c := range sortedValues(t.Verify) {
		if c == nil || c.Unknown {
			continue
		}
		if c.Signers.Set() && signersKnown {
			for _, it := range c.Signers.V {
				if !it.Set() || names[it.V] {
					continue
				}
				if model.ValidName(it.V) {
					out = append(out, at(codeTrustSignerUnknown, it.Node, units, "%s: signer %s is not in trust.signers", it.Path, quote(it.V)))
				} else {
					out = append(out, at(codeTrustSignerUnknown, it.Node, units, "%s: names no signer of trust.signers", it.Path))
				}
			}
		}
		mode := "enforce"
		if c.Mode.Node != nil {
			if !c.Mode.Set() {
				continue
			}
			mode = c.Mode.V
		}
		if mode == "off" {
			continue
		}
		if !trust.Verified(c.Key.Value) {
			out = append(out, at(codeTrustClassUnverified, c.Key, units, "%s: nothing in this release verifies this class; set mode: off until a release does", c.Path))
		}
		switch {
		case c.Signers.Node == nil:
			out = append(out, at(codeTrustSignersMissing, c.Key, units, "%s: signers is missing; mode %s needs at least one signer", c.Path, mode))
		case c.Signers.Set() && len(c.Signers.V) == 0:
			out = append(out, at(codeTrustSignersMissing, c.Signers.Node, units, "%s: lists no signer; mode %s needs at least one", c.Signers.Path, mode))
		}
	}
	return out
}

// unusedSigners warns about each known signer that no class lists, at the
// value of its name, whatever the class's mode. The names in a class that
// a SCHEMA finding leaves out count as uses as written, and so does every
// string in a list below an unknown key of trust or of a class, such as
// verfy or signer. It is skipped when trust.verify, a class, its signers or
// one of their items is not of its type, because what it lists is then
// unknown.
func unusedSigners(node *source.Node, t *model.Trust, units []finding.Unit) []finding.Finding {
	if t.Verify.Node != nil && t.Verify.Node.Kind != source.Mapping {
		return nil
	}
	used := map[string]bool{}
	listedBelowUnknownKeys(node, used, "signers", "verify")
	for _, c := range t.Verify.V {
		if c == nil || c.Node == nil || c.Node.Kind != source.Mapping {
			return nil
		}
		listedBelowUnknownKeys(c.Node, used, "signers", "mode")
		list := c.Signers.Node
		if list == nil {
			continue
		}
		if list.Kind != source.Sequence {
			return nil
		}
		for _, it := range list.Content {
			name, ok := it.Text()
			if !ok {
				return nil
			}
			used[name] = true
		}
	}
	var out []finding.Finding
	for _, s := range knownSigners(t) {
		if s.SignerName.Set() && !used[s.SignerName.V] {
			out = append(out, at(codeTrustSignerUnused, s.SignerName.Node, units, "%s: signer %s is listed by no class under verify", s.SignerName.Path, quote(s.SignerName.V)))
		}
	}
	return out
}

// listedBelowUnknownKeys adds to used every string in a list below a key
// of the mapping m that is not one of known.
func listedBelowUnknownKeys(m *source.Node, used map[string]bool, known ...string) {
	if m == nil || m.Kind != source.Mapping {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !slices.Contains(known, m.Content[i].Value) {
			listedBelow(m.Content[i+1], false, used)
		}
	}
}

// listedBelow adds to used every string in a list at or below n; inList
// says whether n is an item of a list.
func listedBelow(n *source.Node, inList bool, used map[string]bool) {
	if name, ok := n.Text(); ok && inList {
		used[name] = true
	}
	switch n.Kind {
	case source.Sequence:
		for _, it := range n.Content {
			listedBelow(it, true, used)
		}
	case source.Mapping:
		for i := 1; i < len(n.Content); i += 2 {
			listedBelow(n.Content[i], false, used)
		}
	}
}
