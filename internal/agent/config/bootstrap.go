package config

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"go.yaml.in/yaml/v4"
)

// CheckBootstrap checks GWR_ENVOY_BOOTSTRAP, which the agent hands to Envoy as
// it is (spec 004, Configuration). The error quotes nothing of it.
func CheckBootstrap(text string) error {
	if text == "" {
		return errors.New("it is missing")
	}
	// Nothing would replace it: Envoy reads the file before any other.
	if strings.Contains(text, "${gwr:") {
		return errors.New("it contains a placeholder of a bundle")
	}
	l, err := yaml.NewLoader(bytes.NewReader([]byte(text)))
	if err != nil {
		return errors.New("it is not valid YAML")
	}
	var first, second yaml.Node
	switch err := l.Load(&first); {
	case errors.Is(err, io.EOF):
		return errors.New("it is empty")
	case err != nil:
		return errors.New("it is not valid YAML")
	case len(first.Content) != 1 || first.Content[0].Kind != yaml.MappingNode:
		return errors.New("it is no YAML mapping")
	case !errors.Is(l.Load(&second), io.EOF):
		return errors.New("it has more than one YAML document")
	}
	return nil
}
