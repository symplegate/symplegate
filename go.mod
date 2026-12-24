module github.com/andreaseri/gatewright

go 1.26.0

require (
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.0.9
	go.yaml.in/yaml/v4 v4.0.0
	golang.org/x/mod v0.44.0
	golang.org/x/text v0.14.0
)

require github.com/inconshreveable/mousetrap v1.1.0 // indirect

// A copy with one change: see third_party/README.md.
replace github.com/santhosh-tekuri/jsonschema/v6 => ./third_party/jsonschema
