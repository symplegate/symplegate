package gateway

import (
	"fmt"
	"io"

	"github.com/andreaseri/gatewright/internal/report"
)

// List is what gwr gateway list prints: the bundles of every gateway per
// environment (spec 011, List for the pipeline).
type List []Entry

// Entry is one bundle of a gateway in an environment, or the whole gateway
// without bundles.
type Entry struct {
	Gateway     string `json:"gateway"`
	Environment string `json:"environment"`
	Bundle      string `json:"bundle,omitempty"`
	// Hosts are those of the APIs of the bundle, sorted, each once.
	Hosts []string `json:"hosts"`
}

// WriteText writes one line per entry, without the hosts.
func (l List) WriteText(w io.Writer) error {
	for _, e := range l {
		line := e.Gateway + " " + e.Environment
		if e.Bundle != "" {
			line += " " + e.Bundle
		}
		if _, err := fmt.Fprintln(w, report.OneLine(line)); err != nil {
			return err
		}
	}
	return nil
}

// WriteJSON writes the entries as an array.
func (l List) WriteJSON(w io.Writer) error { return report.EncodeJSON(w, l) }
