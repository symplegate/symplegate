// Package config reads what the workload hands to the agent: its configuration
// and the bootstrap of Envoy (spec 004, Configuration).
package config

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/symplegate/symplegate/internal/bundle"
	"github.com/symplegate/symplegate/internal/bundle/sign"
	"github.com/symplegate/symplegate/internal/imageref"
	"github.com/symplegate/symplegate/internal/trust"
)

// Config is SPG_AGENT_CONFIG with its defaults. spg workload render writes
// it with the same type (spec 011, Agent configuration); a field that is
// zero is not written, so that the default of the agent applies.
type Config struct {
	Gateway     string `json:"gateway"`
	Environment string `json:"environment"`
	Envoy       struct {
		Version string `json:"version"`
	} `json:"envoy"`
	Bundle struct {
		Name         string   `json:"name,omitzero"`
		Repository   string   `json:"repository,omitzero"`
		Layout       string   `json:"layout,omitzero"`
		Tag          string   `json:"tag,omitzero"`
		PollInterval Duration `json:"pollInterval,omitzero"`
	} `json:"bundle"`
	Registry struct {
		AuthFile       string   `json:"authFile,omitzero"`
		AllowedSources []string `json:"allowedSources"`
	} `json:"registry"`
	CABundle    string      `json:"caBundle,omitzero"`
	Trust       Trust       `json:"trust,omitzero"`
	SecretStore SecretStore `json:"secretStore"`
	Credentials struct {
		RefreshInterval Duration `json:"refreshInterval,omitzero"`
	} `json:"credentials,omitzero"`
	ConfirmTimeout Duration `json:"confirmTimeout,omitzero"`
	Limits         struct {
		BundleBytes int64 `json:"bundleBytes,omitzero"`
		Files       int   `json:"files,omitzero"`
		WasmBytes   int64 `json:"wasmBytes,omitzero"`
	} `json:"limits,omitzero"`
	Listen      string `json:"listen,omitzero"`
	DrainListen string `json:"drainListen,omitzero"`
	// DrainTime is always written: 0s is a value of its own.
	DrainTime Duration `json:"drainTime"`
}

// Trust is the part of Environment.spec.trust that the agent gets (spec 007).
type Trust struct {
	Signers []Signer `json:"signers,omitzero"`
	Verify  struct {
		Bundle *Class `json:"bundle,omitzero"`
		Wasm   *Class `json:"wasm,omitzero"`
	} `json:"verify,omitzero"`
}

// Signer is an entry of trust.signers.
type Signer struct {
	Name      string `json:"name"`
	PublicKey string `json:"publicKey,omitzero"`
	// Keyless is only read: no release verifies such a signature yet.
	Keyless *Keyless `json:"keyless,omitzero"`
}

// Keyless is the identity of a keyless signer, with its trusted root
// embedded.
type Keyless struct {
	Issuer        string         `json:"issuer"`
	Subject       string         `json:"subject,omitzero"`
	SubjectRegexp string         `json:"subjectRegexp,omitzero"`
	TrustedRoot   jsontext.Value `json:"trustedRoot"`
}

// Class is an entry of trust.verify.
type Class struct {
	Mode    string   `json:"mode,omitzero"`
	Signers []string `json:"signers,omitzero"`
}

// SecretStore is Environment.spec.secretStore (spec 001).
type SecretStore struct {
	Type       string `json:"type"`
	Address    string `json:"address,omitzero"`
	Auth       *Auth  `json:"auth,omitzero"`
	PathPrefix string `json:"pathPrefix,omitzero"`
}

// Auth is how the agent logs in to Vault.
type Auth struct {
	Method string `json:"method"`
	Role   string `json:"role"`
	// Audience is for the workload, which asks for the token (spec 011).
	Audience string `json:"audience,omitzero"`
	Mount    string `json:"mount,omitzero"`
}

// Duration is a time as the resources write it, such as 30s, or 24h.
type Duration time.Duration

var duration = regexp.MustCompile(`^[0-9]+(ms|s|m|h)$`)

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) error {
	if !duration.Match(text) {
		return errDuration
	}
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return errDuration
	}
	*d = Duration(v)
	return nil
}

var errDuration = errors.New("must be a whole number of ms, s, m or h, such as 30s")

// MarshalText implements encoding.TextMarshaler: the time in the largest
// unit that holds it exactly.
func (d Duration) MarshalText() ([]byte, error) {
	v := time.Duration(d)
	switch {
	case v < 0:
		return nil, errDuration
	case v == 0:
		return []byte("0s"), nil
	}
	for _, u := range []struct {
		unit   time.Duration
		suffix string
	}{{time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}, {time.Millisecond, "ms"}} {
		if v%u.unit == 0 {
			return []byte(strconv.FormatInt(int64(v/u.unit), 10) + u.suffix), nil
		}
	}
	return nil, errDuration
}

// wasmBytes is the default for the size of one module.
const wasmBytes = 32 << 20

// noNull refuses null in the place of any value: it would take a default away,
// or a whole class of trust.
var noNull = json.WithUnmarshalers(json.UnmarshalFromFunc(func(d *jsontext.Decoder, _ any) error {
	if d.PeekKind() == 'n' {
		return errNull
	}
	return errors.ErrUnsupported
}))

var errNull = errors.New("must not be null")

// Read reads the configuration. The error names the first field that cannot be
// read, or else every one that breaks a rule, and quotes no value.
func Read(text string) (*Config, error) {
	c := &Config{Listen: ":8081", DrainListen: ":8082"}
	c.Bundle.PollInterval = Duration(30 * time.Second)
	c.Credentials.RefreshInterval = Duration(15 * time.Minute)
	c.ConfirmTimeout = Duration(2 * time.Minute)
	c.DrainTime = Duration(30 * time.Second)
	c.Limits.BundleBytes, c.Limits.Files, c.Limits.WasmBytes = bundle.MaxBytes, bundle.MaxFiles, wasmBytes
	if text == "" {
		return nil, errors.New("it is missing")
	}
	// The agent is never older than the spg that writes the configuration, so
	// a field that it does not know is a mistake.
	if err := json.Unmarshal([]byte(text), c, json.RejectUnknownMembers(true), noNull); err != nil {
		return nil, unreadable(err)
	}
	c.Bundle.Tag = cmp.Or(c.Bundle.Tag, c.Environment)
	if a := c.SecretStore.Auth; a != nil {
		a.Mount = cmp.Or(a.Mount, "kubernetes")
	}
	var k checks
	c.check(&k)
	if len(k) > 0 {
		return nil, errors.New(strings.Join(k, "; "))
	}
	return c, nil
}

// unreadable puts an error of encoding/json into words, with the place in the
// configuration as the fields of the spec are written.
func unreadable(err error) error {
	var (
		meaning *json.SemanticError
		syntax  *jsontext.SyntacticError
	)
	at := func(p jsontext.Pointer) string {
		if p == "" {
			return ""
		}
		return strings.Join(slices.Collect(p.Tokens()), ".") + ": "
	}
	switch {
	case errors.As(err, &syntax):
		return errors.New(at(syntax.JSONPointer) + "it is not valid JSON: " + syntax.Err.Error())
	case errors.As(err, &meaning) && errors.Is(meaning.Err, json.ErrUnknownName):
		return errors.New(at(meaning.JSONPointer) + "this version of the agent does not know the field")
	case errors.As(err, &meaning) && (errors.Is(meaning.Err, errDuration) || errors.Is(meaning.Err, errNull)):
		return errors.New(at(meaning.JSONPointer) + meaning.Err.Error())
	case errors.As(err, &meaning):
		return errors.New(at(meaning.JSONPointer) + "it has a value of another type")
	}
	return errors.New("it cannot be read")
}

// checks collects what is wrong.
type checks []string

// that adds a text about a field unless ok.
func (k *checks) that(ok bool, field, text string, args ...any) {
	if !ok {
		*k = append(*k, field+": "+fmt.Sprintf(text, args...))
	}
}

func (k *checks) between(d Duration, low, high time.Duration, field string) {
	k.that(time.Duration(d) >= low && time.Duration(d) <= high, field, "must be from %s to %s", short(low), short(high))
}

// short writes a time as the configuration does, 24h and not 24h0m0s.
func short(d time.Duration) string {
	s := d.String()
	for _, end := range []string{"m0s", "h0m"} {
		if strings.HasSuffix(s, end) {
			s = s[:len(s)-2]
		}
	}
	return s
}

// name is the name pattern of spec 001.
var name = regexp.MustCompile(`^[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?$`)

const badName = "must be a name of lower-case letters, digits and hyphens, at most 63 characters"

func (c *Config) check(k *checks) {
	k.that(name.MatchString(c.Gateway), "gateway", badName)
	k.that(name.MatchString(c.Environment), "environment", badName)
	v := "v" + c.Envoy.Version
	k.that(semver.IsValid(v) && semver.Canonical(v) == v && semver.Prerelease(v) == "", "envoy.version", "must be a version such as 1.40.2")

	b := &c.Bundle
	k.that(b.Name == "" || name.MatchString(b.Name), "bundle.name", badName)
	k.that((b.Repository == "") != (b.Layout == ""), "bundle", "needs either repository or layout")
	k.that(b.Repository == "" || imageref.Valid(b.Repository), "bundle.repository", "must be a repository with its host, such as registry.example.com/gateway/bundles/main")
	k.that(imageref.ValidTag(b.Tag) || c.Environment == "", "bundle.tag", "is no tag of a registry")
	k.between(b.PollInterval, 5*time.Second, 24*time.Hour, "bundle.pollInterval")

	k.that(len(c.Registry.AllowedSources) > 0, "registry.allowedSources", "must list repositories")
	for i, s := range c.Registry.AllowedSources {
		// With a segment more, a host alone has the form of a repository, and
		// with a host in front a repository without one.
		s = strings.TrimSuffix(s, "/") + "/x"
		k.that(imageref.Valid(s) || imageref.Valid("localhost/"+s), fmt.Sprintf("registry.allowedSources.%d", i), "must be a repository or a host, without a scheme, a tag or a wildcard")
	}
	k.that(c.CABundle == "" || trust.CheckCertificates([]byte(c.CABundle)) == trust.CertificatesOK, "caBundle", "must be certificates in PEM")
	c.Trust.check(k)
	c.SecretStore.check(k)
	k.between(c.Credentials.RefreshInterval, time.Minute, 24*time.Hour, "credentials.refreshInterval")
	k.between(c.ConfirmTimeout, time.Second, 24*time.Hour, "confirmTimeout")
	k.that(time.Duration(c.DrainTime)%time.Second == 0, "drainTime", "must be whole seconds, as for Envoy")
	k.between(c.DrainTime, 0, 24*time.Hour, "drainTime")

	const positive, below = "must be greater than 0", "must be less than %d"
	k.that(c.Limits.BundleBytes > 0, "limits.bundleBytes", positive)
	k.that(c.Limits.Files > 0, "limits.files", positive)
	k.that(c.Limits.WasmBytes > 0, "limits.wasmBytes", positive)
	// Whoever checks a limit adds to it: one byte, or 8 KiB for each file.
	k.that(c.Limits.BundleBytes < 1<<62, "limits.bundleBytes", below, int64(1<<62))
	k.that(c.Limits.Files < math.MaxInt32, "limits.files", below, math.MaxInt32)
	k.that(c.Limits.WasmBytes < math.MaxInt64, "limits.wasmBytes", below, math.MaxInt64)

	k.that(address(c.Listen), "listen", "must be an address with a port, such as :8081")
	k.that(address(c.DrainListen), "drainListen", "must be an address with a port, such as :8082")
	k.that(c.Listen != c.DrainListen, "drainListen", "must differ from listen")
}

// address reports whether the agent can listen on a text. Port 0 is any free
// one, for tests.
func address(s string) bool {
	_, port, err := net.SplitHostPort(s)
	if err != nil {
		return false
	}
	_, err = strconv.ParseUint(port, 10, 16)
	return err == nil
}

func (t *Trust) check(k *checks) {
	seen := map[string]bool{}
	for i, s := range t.Signers {
		at := fmt.Sprintf("trust.signers.%d", i)
		k.that(name.MatchString(s.Name), at+".name", badName)
		k.that(!seen[s.Name], at+".name", "is there twice")
		k.that((s.PublicKey == "") != (s.Keyless == nil), at, "needs either publicKey or keyless")
		k.that(s.PublicKey == "" || trust.CheckPublicKey(s.PublicKey) == trust.None, at+".publicKey", "must be a public key in PEM that spec 007 allows")
		seen[s.Name] = true
	}
	t.Verify.Bundle.check(k, "trust.verify.bundle", seen)
	t.Verify.Wasm.check(k, "trust.verify.wasm", seen)
}

func (c *Class) check(k *checks, field string, signers map[string]bool) {
	if c == nil {
		return
	}
	k.that(slices.Contains([]string{"", "enforce", "warn", "off"}, c.Mode), field+".mode", "must be enforce, warn or off")
	k.that(c.Mode == "off" || len(c.Signers) > 0, field+".signers", "must list a signer")
	for i, s := range c.Signers {
		k.that(signers[s], fmt.Sprintf("%s.signers.%d", field, i), "names no signer of trust.signers")
	}
}

// Bundles returns what the environment demands of the signature of a bundle.
func (t *Trust) Bundles() sign.Class {
	c := t.Verify.Bundle
	if c == nil {
		return sign.Class{Mode: "off"}
	}
	out := sign.Class{Mode: c.Mode}
	for _, s := range t.Signers {
		switch {
		case !slices.Contains(c.Signers, s.Name):
		case s.PublicKey == "":
			out.Keyless = append(out.Keyless, s.Name)
		default:
			signer, err := sign.NewSigner(s.Name, s.PublicKey)
			if err != nil {
				panic(err) // check has looked at the key
			}
			out.Signers = append(out.Signers, signer)
		}
	}
	return out
}

func (s *SecretStore) check(k *checks) {
	vault := s.Type == "vault"
	switch s.Type {
	case "vault":
		k.that(bundle.ValidCredentialPath(s.PathPrefix), "secretStore.pathPrefix", "must be a path with the mount first, such as kv/gateway")
	case "file":
		path, ok := strings.CutPrefix(s.PathPrefix, "/")
		k.that(ok && bundle.ValidCredentialPath(path), "secretStore.pathPrefix", "must be the absolute path of a directory")
	case "env":
		k.that(s.PathPrefix == "", "secretStore.pathPrefix", "is not allowed with the type env")
	default:
		k.that(false, "secretStore.type", "must be vault, file or env")
		return
	}
	k.that(vault || s.Address == "", "secretStore.address", "is allowed only with the type vault")
	k.that(vault || s.Auth == nil, "secretStore.auth", "is allowed only with the type vault")
	if !vault {
		return
	}
	u, err := url.Parse(s.Address)
	k.that(err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "", "secretStore.address", "must be an http or https URL")
	k.that(s.Auth != nil && s.Auth.Method == "kubernetes", "secretStore.auth.method", "must be kubernetes")
	k.that(s.Auth != nil && s.Auth.Role != "", "secretStore.auth.role", "is required")
	k.that(s.Auth == nil || bundle.ValidCredentialPath(s.Auth.Mount), "secretStore.auth.mount", "must be the path of a mount, such as kubernetes")
}

// Allowed reports whether an image or a repository lies in one of the allowed
// sources (spec 011, Sources).
func (c *Config) Allowed(image string) bool {
	return slices.ContainsFunc(c.Registry.AllowedSources, func(source string) bool {
		return imageref.Covers(source, imageref.Repository(image))
	})
}

// Unused says which parts of the configuration this version does not use yet,
// though somebody may rely on them.
func (c *Config) Unused() []string {
	var out []string
	if w := c.Trust.Verify.Wasm; w != nil && w.Mode != "off" {
		out = append(out, "trust.verify.wasm: this version of the agent does not verify the signatures of modules")
	}
	if b := c.Trust.Bundles(); b.Mode != "off" && len(b.Keyless) > 0 {
		out = append(out, "trust.verify.bundle: this version of the agent cannot verify the keyless signers "+strings.Join(b.Keyless, ", "))
	}
	return out
}
