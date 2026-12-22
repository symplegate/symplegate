// Package schema compiles the JSON Schemas of the resource kinds and the
// configSchema of policy definitions. It is the only package that imports the
// JSON Schema library.
//
// Until the schemas exist, the package holds the tests that pin the behaviour
// of github.com/santhosh-tekuri/jsonschema/v6 on which spec 001 depends.
package schema
