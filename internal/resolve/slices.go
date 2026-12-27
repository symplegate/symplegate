package resolve

import (
	"slices"
	"time"

	"github.com/andreaseri/gatewright/internal/index"
	"github.com/andreaseri/gatewright/internal/model"
)

// Boundary is an instant from which on the resolved model of an environment
// may be another one (spec 002, Time slices).
type Boundary struct {
	At time.Time
	// Chains are the APIs whose route chains may change: those of an
	// exemption that expires and those that are gone from then on. Contracts
	// are the APIs with a contract that expires.
	Chains, Contracts map[*model.API]bool
}

// expiry returns the instant at which a date is over: the following midnight
// UTC. It is false for a date that is missing or invalid, and after the year
// 9999, which has no form in RFC 3339.
func expiry(v model.Value[string]) (time.Time, bool) {
	date, err := time.Parse(time.DateOnly, v.V)
	if err != nil {
		return time.Time{}, false
	}
	at := date.AddDate(0, 0, 1)
	return at, at.Year() <= 9999
}

// Sunset returns the instant from which on an API is gone.
func Sunset(a *model.API) (time.Time, bool) {
	l := a.Lifecycle.V
	if l == nil || l.AfterSunset.V != "gone" {
		return time.Time{}, false
	}
	return expiry(l.Sunset)
}

// Boundaries returns the boundaries of the environment after a date, in
// ascending order. An API that is not Resolvable forms none.
func (r *Resolver) Boundaries(after time.Time) []Boundary {
	byTime := map[time.Time]*Boundary{}
	at := func(v time.Time, ok bool) *Boundary {
		if !ok || !v.After(after) {
			return &Boundary{Chains: map[*model.API]bool{}, Contracts: map[*model.API]bool{}} // none
		}
		b := byTime[v]
		if b == nil {
			b = &Boundary{At: v, Chains: map[*model.API]bool{}, Contracts: map[*model.API]bool{}}
			byTime[v] = b
		}
		return b
	}
	resolved := map[*model.API]bool{}
	for _, g := range r.ix.Groups {
		for _, a := range g.APIs.V {
			if Resolvable(r.ix, g, a) {
				resolved[a] = true
				at(Sunset(a)).Chains[a] = true
			}
		}
	}
	for _, x := range r.exemptions {
		if a := r.api(x.Path, x.API); resolved[a] && x.Effect && x.In(r.ix.Env) {
			at(expiry(x.Expires)).Chains[a] = true
		}
	}
	for _, c := range r.ix.Contracts {
		if a := r.ContractAPI(c); resolved[a] {
			at(expiry(c.Expires)).Contracts[a] = true
		}
	}
	out := make([]Boundary, 0, len(byTime))
	for _, b := range byTime {
		out = append(out, *b)
	}
	slices.SortFunc(out, func(a, b Boundary) int { return a.At.Compare(b.At) })
	return out
}

// Slice is the resolved model of an environment from one boundary to the
// next. Until is zero in the last one.
type Slice struct {
	From, Until time.Time
	APIs        []*API
}

// Slices resolves APIs that are Resolvable at a date and at every boundary
// after it. A boundary resolves again only what it may change; the slices
// share the rest.
func (r *Resolver) Slices(at time.Time, apis ...*API) []*Slice {
	first := &Slice{From: at}
	for _, x := range apis {
		a := r.API(x.Group, x.API, at)
		a.Plans, a.Contracts = r.plansOf(a.API), r.contractsOf(a, at)
		first.APIs = append(first.APIs, a)
	}
	out := []*Slice{first}
	for _, b := range r.Boundaries(at) {
		last := out[len(out)-1]
		last.Until = b.At
		next := &Slice{From: b.At, APIs: slices.Clone(last.APIs)}
		for i, a := range last.APIs {
			x := r.Next(a, b)
			if x != a || b.Contracts[a.API] {
				changed := *x
				changed.Plans, changed.Contracts = a.Plans, r.contractsOf(x, b.At)
				next.APIs[i] = &changed
			}
		}
		out = append(out, next)
	}
	return out
}

func (r *Resolver) contractsOf(a *API, at time.Time) []*Contract {
	if a.Gone {
		return nil
	}
	return r.contractsAt(a.API, at)
}

// Next returns an API as it is resolved at the next boundary, without its
// contracts: the same if the boundary cannot change its route chains.
func (r *Resolver) Next(a *API, b Boundary) *API {
	if !b.Chains[a.API] {
		return a
	}
	return r.API(a.Group, a.API, b.At)
}

// api returns an API that exists in the environment, or nil.
func (r *Resolver) api(path, name string) *model.API {
	g, st := r.ix.Group(path)
	if st != index.Found || index.APIIn(g, name) != index.Found {
		return nil
	}
	if a := g.APIs.V[name]; a.In(r.ix.Env) {
		return a
	}
	return nil
}
