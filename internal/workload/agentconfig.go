package workload

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/andreaseri/gatewright/internal/agent/config"
	"github.com/andreaseri/gatewright/internal/canonical"
	"github.com/andreaseri/gatewright/internal/gateway"
	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/source"
)

// authFile is where the agent finds the credentials of the registry.
const authFile = registryPath + "/config.json"

// The classes of trust that the agent gets (spec 011, Agent configuration).
var agentClasses = []string{"bundle", "wasm"}

// agentConfig returns GWR_AGENT_CONFIG as JSON on one line (spec 011, Agent
// configuration), after the agent has read it as it will.
func agentConfig(in Input, drain int64) (string, []part, error) {
	g := in.Gateway
	c := &config.Config{Gateway: g.ID.Name, Environment: in.Index.Env}
	version, ok := gateway.EnvoyVersion(g.Envoy.V.Image.V)
	if !ok {
		return "", nil, errors.New("the tag of envoy.image is no version")
	}
	c.Envoy.Version = version
	repository := strings.TrimSuffix(g.Bundle.V.Repository.V, "/")
	if g.HasBundle {
		c.Bundle.Name = g.BundleName
		repository += "/" + g.BundleName
	}
	if in.compose().Layout.Set() {
		_, name := layout(in)
		c.Bundle.Layout = bundlePath + "/" + name
	} else {
		c.Bundle.Repository = repository
	}
	if in.Compose {
		// Nothing drains Envoy there, and on Linux every process of the
		// machine reaches the ports of a container at its address.
		c.DrainListen = "127.0.0.1:" + strconv.Itoa(drainPort)
	}
	a := g.Agent.V
	var err error
	if c.Bundle.PollInterval, err = interval(a.PollInterval, "30s"); err != nil {
		return "", nil, err
	}
	if c.Credentials.RefreshInterval, err = interval(a.CredentialRefreshInterval, "15m"); err != nil {
		return "", nil, err
	}
	var parts []part
	if in.kubernetes().RegistrySecret.Set() || in.compose().RegistryAuthFile.Set() {
		c.Registry.AuthFile = authFile
	}
	c.Registry.AllowedSources = []string{repository}
	for _, s := range g.Bundle.V.AllowedSources.V {
		c.Registry.AllowedSources = append(c.Registry.AllowedSources, s.V)
	}
	c.Registry.AllowedSources = unique(c.Registry.AllowedSources)
	if a.CA.Set() {
		data, ok := in.File(a.CA.Node)
		if !ok {
			return "", nil, errors.New("the file of agent.ca cannot be read")
		}
		c.CABundle = string(data)
		parts = append(parts, part{a.CA.Node, a.CA.Path, len(data)})
	}
	var signers []part
	if c.Trust, signers, err = agentTrust(in); err != nil {
		return "", nil, err
	}
	parts = append(parts, signers...)
	c.SecretStore = secretStore(in.Environment.SecretStore.V)
	c.DrainTime = config.Duration(time.Duration(drain) * time.Second)
	data, err := jsonv2.Marshal(c)
	if err != nil {
		return "", nil, fmt.Errorf("the configuration of the agent cannot be written: %w", err)
	}
	text := visible.Replace(string(data))
	if _, err := config.Read(text); err != nil {
		return "", nil, errors.New("the agent would refuse its configuration: " + err.Error())
	}
	return text, parts, nil
}

// part is a value whose text or file goes into the configuration of the
// agent, with the number of its bytes.
type part struct {
	node  *source.Node
	path  string
	bytes int
}

// interval reads a time of the gateway, or its default.
func interval(v model.Value[string], fallback string) (config.Duration, error) {
	text := fallback
	if v.Set() {
		text = v.V
	}
	var d config.Duration
	if err := d.UnmarshalText([]byte(text)); err != nil {
		return 0, fmt.Errorf("%s %q cannot be read", v.Path, text)
	}
	return d, nil
}

// agentTrust copies the classes bundle and wasm of the environment's trust
// with the signers that they name, in the order of trust.signers, and embeds
// the trusted roots of the keyless ones (spec 007, Trust).
func agentTrust(in Input) (config.Trust, []part, error) {
	var out config.Trust
	var parts []part
	t := in.Environment.Trust.V
	if t == nil {
		return out, nil, nil
	}
	named := map[string]bool{}
	for _, class := range agentClasses {
		v, ok := t.Verify.V[class]
		if !ok || v == nil {
			continue
		}
		c := &config.Class{Mode: v.Mode.V}
		for _, s := range v.Signers.V {
			c.Signers = append(c.Signers, s.V)
			named[s.V] = true
		}
		switch class {
		case "bundle":
			out.Verify.Bundle = c
		case "wasm":
			out.Verify.Wasm = c
		}
	}
	for _, s := range t.Signers.V {
		name := s.SignerName.V
		if !named[name] || slices.ContainsFunc(out.Signers, func(x config.Signer) bool { return x.Name == name }) {
			continue
		}
		signer := config.Signer{Name: name, PublicKey: s.PublicKey.V}
		if s.PublicKey.Set() {
			parts = append(parts, part{s.PublicKey.Node, s.PublicKey.Path, len(s.PublicKey.V)})
		}
		if k := s.Keyless.V; s.Keyless.Set() {
			root, err := trustedRoot(in, k)
			if err != nil {
				return out, nil, err
			}
			parts = append(parts, part{k.TrustedRoot.Node, k.TrustedRoot.Path, len(root)})
			signer.Keyless = &config.Keyless{Issuer: k.Issuer.V, Subject: k.Subject.V, SubjectRegexp: k.SubjectRegexp.V, TrustedRoot: root}
		}
		out.Signers = append(out.Signers, signer)
	}
	return out, parts, nil
}

// trustedRoot returns the trusted root of a keyless signer as canonical
// JSON.
func trustedRoot(in Input, k *model.Keyless) (jsontext.Value, error) {
	data, ok := in.File(k.TrustedRoot.Node)
	if !ok {
		return nil, errors.New("the trusted root of a keyless signer cannot be read")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var tree any
	if err := d.Decode(&tree); err != nil {
		return nil, errors.New("the trusted root of a keyless signer is not JSON")
	}
	return jsontext.Value(canonical.JSON(tree)), nil
}

// secretStore copies the secret store of the environment.
func secretStore(s *model.SecretStore) config.SecretStore {
	out := config.SecretStore{Type: s.Type.V, Address: s.Address.V, PathPrefix: s.PathPrefix.V}
	if a := s.Auth.V; s.Auth.Set() {
		out.Auth = &config.Auth{Method: a.Method.V, Role: a.Role.V, Audience: a.Audience.V, Mount: a.Mount.V}
	}
	return out
}
