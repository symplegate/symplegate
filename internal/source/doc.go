// Package source reads YAML into a tree in which every node knows its file,
// line and column. It is the only package of the validate pipeline that
// imports the YAML library.
//
// Until the loader exists, the package holds the tests that pin the behaviour
// of go.yaml.in/yaml/v4 on which spec 001 depends.
package source
