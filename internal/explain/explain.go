// Package explain writes what gwr explain shows (spec 002, Command): the
// route chains of an API as resolution computes them, or the APIs that a
// binding matches, as text or as JSON.
package explain

import (
	"time"

	"github.com/andreaseri/gatewright/internal/finding"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/source"
)

// Knowledge is what the checks of a configuration know of a config and
// resolution does not.
type Knowledge interface {
	// Path returns the path of a file from the working directory, given the
	// value that names it from the file that holds the value.
	Path(n *source.Node) string
	// Credential reports whether a value is a credential where a resource
	// holds it, and Credentials returns the locations of the credentials in a
	// merged config of a definition; both also for what only another version
	// of the definition marks.
	Credential(n *source.Node) bool
	Credentials(definition string, config any) [][]string
}

// API is what gwr explain shows of an API.
type API struct {
	// Name is <group-path>:<api>.
	Name string
	// One is true if a method and a path choose one route chain, and Every
	// if every slice is shown instead of the first one with its changes.
	One, Every bool
	// Environments are the chosen ones, sorted by name.
	Environments []*Environment
	Findings     []finding.Finding
	Knowledge    Knowledge
}

// State says what there is to show of an API in an environment.
type State int

const (
	// Resolved is an API with its route chains.
	Resolved State = iota
	// Missing is an API that does not exist in the environment.
	Missing
	// Unresolved is an API that an error leaves out.
	Unresolved
)

// Environment is an API in one environment.
type Environment struct {
	Name  string
	State State
	// Slices are those of the environment from the reference date on.
	Slices []*Slice
	// Descriptions are those of the label definitions, by label.
	Descriptions map[string]string
	// Resolver is the one that resolved the API, nil if none did.
	Resolver *resolve.Resolver
}

// Slice is an API in one time slice.
type Slice struct {
	// Until is zero in the last slice.
	From, Until time.Time
	// API is nil unless the API is resolved. Chains are the shown ones of its
	// route chains, in the order of the resolved model.
	API    *resolve.API
	Chains []*resolve.Chain
}

// Binding is what gwr explain --binding shows.
type Binding struct {
	// Name is the full name of the binding, and Group true for one of a
	// group.
	Name  string
	Group bool
	// Reason is "" for a binding that is left out.
	Reason       string
	Environments []Matches
	Findings     []finding.Finding
}

// Matches are the APIs that a binding matches in an environment, sorted, if
// they are Known.
type Matches struct {
	Environment string
	Known       bool
	APIs        []string
}
