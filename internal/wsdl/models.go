package wsdl

import (
	"encoding/xml"
	"math/bits"
)

// The library expands a leaf of a content model under two or more nested
// repeats with counts into about the product of their counts (tested,
// 2026-12-28). It folds a particle that a group holds alone into one repeat
// where that keeps the language, but only at the root of a content model and
// for the particles of a root it compiles directly; below, it keeps every
// repeat. The scan follows these rules of v0.7.8 (content_model_compiler.go)
// bottom up, so the estimate of the peak can count what the library builds
// (design 3.11).

// occurs is the range of minOccurs and maxOccurs of a particle.
type occurs struct {
	min, max  uint64
	unbounded bool
}

var once = occurs{min: 1, max: 1}

func (o occurs) exactlyOne() bool { return o == once }

func (o occurs) absent() bool { return o.max == 0 && !o.unbounded }

func (o occurs) repeats() bool { return o.unbounded || o.max > 1 }

// counted reports whether the library keeps a counter for the repeat
// (repeatNeedsCounter).
func (o occurs) counted() bool { return o.min > 1 || !o.unbounded && o.max > 1 }

// bound is the count of a counted repeat: its maximum, or without one its
// minimum.
func (o occurs) bound() float64 {
	if o.unbounded {
		return float64(o.min)
	}
	return float64(o.max)
}

// lifted returns the range of a particle lifted out of a group that holds
// only it, and false where the library keeps both repeats
// (flattenedOccurrence).
func lifted(group, particle occurs) (occurs, bool) {
	keeps := group.exactlyOne() || particle.min == 0 || particle.exactlyOne() ||
		particle.unbounded && (group.min > 0 || particle.min == 1) ||
		!group.unbounded && group.min == group.max
	if !keeps {
		return occurs{}, false
	}
	if group.absent() || particle.absent() {
		return occurs{}, true
	}
	hi, lo := bits.Mul64(group.min, particle.min)
	if hi != 0 {
		return occurs{}, false
	}
	if group.unbounded || particle.unbounded {
		return occurs{min: lo, unbounded: true}, true
	}
	hi, m := bits.Mul64(group.max, particle.max)
	if hi != 0 {
		return occurs{}, false
	}
	return occurs{min: lo, max: m}, true
}

// leaves counts the leaves of a content model by the counted repeats around
// them: those under none, the products of those under one, and the
// products of those under two or more, which the library expands.
type leaves struct{ none, one, more float64 }

func (s leaves) plus(t leaves) leaves { return leaves{s.none + t.none, s.one + t.one, s.more + t.more} }

// under returns the leaves of s inside a repeat.
func (s leaves) under(o occurs) leaves {
	if !o.counted() {
		return s
	}
	b := o.bound()
	return leaves{one: times(b, s.none), more: times(b, s.one+s.more)}
}

// times multiplies, with nothing times an infinite count as nothing.
func times(a, b float64) float64 {
	if a == 0 || b == 0 {
		return 0
	}
	return a * b
}

// groupUse is an xs:group ref with the counted repeats around it in its
// content model: none, one, or two and more, and the product of their
// counts.
type groupUse struct {
	name    xml.Name
	depth   uint8
	product float64
}

func (u *groupUse) under(o occurs) {
	if !o.counted() {
		return
	}
	if u.depth == 0 {
		u.product = 1
	}
	u.product = times(u.product, o.bound())
	u.depth = min(u.depth+1, 2)
}

// of returns the leaves of a group's content at the place of its use.
func (u groupUse) of(g leaves) leaves {
	switch u.depth {
	case 0:
		return g
	case 1:
		return leaves{one: times(u.product, g.none), more: times(u.product, g.one+g.more)}
	default:
		return leaves{more: times(u.product, g.none+g.one+g.more)}
	}
}

// particleKind tells a leaf, a group reference and the three model groups
// apart.
type particleKind uint8

const (
	leafParticle  particleKind = iota // xs:element or xs:any
	groupParticle                     // xs:group ref
	sequenceGroup
	choiceGroup
	allGroup
)

// link is the kind and the range of a particle.
type link struct {
	kind particleKind
	occ  occurs
}

// direct is what the library's direct compilation asks of the particles of
// a model group: whether each is a leaf once lifted, and whether any is
// optional or repeats.
type direct struct {
	leaves, variable, repeats bool
}

// takes reports whether the library compiles a model group of a kind and a
// range directly, without counters for its particles (compileDirectModel).
func (d direct) takes(kind particleKind, o occurs) bool {
	return d.leaves && !(kind == sequenceGroup && o.repeats() && d.variable) &&
		!(kind == choiceGroup && o.repeats() && d.repeats)
}

// particle is a particle of a content model that the scan has read.
type particle struct {
	link
	content leaves // what it holds, before its own range
	uses    int    // the index of its first group reference in shape.groups
	// alone are the particles below it of which each is the only particle
	// of the one above, innermost first; bottom holds what the innermost
	// holds, and direct is about its particles, or about the particle's own
	// if alone is empty.
	alone  []link
	bottom leaves
	direct direct
}

// lift follows the particles that p holds alone, as the library's
// executionParticle does, while lifting keeps the language. It returns the
// range of the lifted particle and the index in p.alone of the one it
// stands for, or len(p.alone) for p itself.
func (p *particle) lift() (occurs, int) {
	o, kind := p.occ, p.kind
	for i := len(p.alone) - 1; i >= 0; i-- {
		if kind != sequenceGroup && kind != choiceGroup {
			return o, i + 1
		}
		m, ok := lifted(o, p.alone[i].occ)
		if !ok {
			return o, i + 1
		}
		o, kind = m, p.alone[i].kind
	}
	return o, 0
}

// kindAt is the kind of the particle at an index that lift returns.
func (p *particle) kindAt(i int) particleKind {
	if i == len(p.alone) {
		return p.kind
	}
	return p.alone[i].kind
}

// contentAt is what the particle at an index that lift returns holds.
func (p *particle) contentAt(i int) leaves {
	if len(p.alone) == 0 {
		return p.content
	}
	c := p.bottom
	for j := 0; j < i; j++ {
		c = c.under(p.alone[j].occ)
	}
	return c
}

// directAt is what direct compilation asks of the particles of the particle
// at an index that lift returns.
func (p *particle) directAt(i int) direct {
	if i == 0 {
		return p.direct
	}
	below := particle{link: p.alone[i-1], alone: p.alone[:i-1], bottom: p.bottom}
	return below.asDirect()
}

// asDirect is what direct compilation asks of p as a particle of a group.
func (p *particle) asDirect() direct {
	q, i := p.lift()
	return direct{
		leaves:   p.kindAt(i) == leafParticle,
		variable: !q.exactlyOne() && !q.absent(),
		repeats:  q.repeats(),
	}
}

// rootUnits returns the product units that the library builds for the leaves
// of a complex type whose content model is root (compileContentModel).
func rootUnits(root *particle) float64 {
	if root.kind == allGroup {
		return 0
	}
	o, i := root.occ, len(root.alone)
	if i > 0 {
		// The root holds one particle: the library lifts it out of the
		// particles it holds alone, then out of the root.
		child := particle{link: root.alone[i-1], content: root.contentAt(i - 1), alone: root.alone[:i-1], bottom: root.bottom, direct: root.direct}
		q, j := child.lift()
		m, ok := lifted(root.occ, q)
		if !ok {
			// The root keeps its range and holds the lifted particle.
			if child.kindAt(j) == leafParticle && child.asDirect().takes(root.kind, root.occ) {
				return 0
			}
			return child.contentAt(j).under(q).under(root.occ).more
		}
		o, i = m, j
	}
	kind := root.kindAt(i)
	if kind == leafParticle || kind == groupParticle {
		// One element, or a group whose uses count on their own.
		return 0
	}
	if root.directAt(i).takes(kind, o) {
		return 0
	}
	return root.contentAt(i).under(o).more
}

// model is a model group that the scan is in.
type model struct {
	link
	depth   int
	n       int      // the particles read so far
	first   particle // the first of them
	content leaves
	uses    int
	direct  direct
}

// add adds a particle that the group holds, with its range applied to what
// it holds and to its group references.
func (m *model) add(p particle, groups []groupUse) {
	m.content = m.content.plus(p.content.under(p.occ))
	for i := p.uses; i < len(groups); i++ {
		groups[i].under(p.occ)
	}
	d := p.asDirect()
	if m.n == 0 {
		m.direct = d
		m.first = p
	} else {
		m.direct = direct{leaves: m.direct.leaves && d.leaves, variable: m.direct.variable || d.variable, repeats: m.direct.repeats || d.repeats}
		m.first = particle{}
	}
	m.n++
}

// end returns the group as a particle.
func (m *model) end() particle {
	p := particle{link: m.link, content: m.content, uses: m.uses, direct: m.direct}
	if m.n == 1 {
		f := m.first
		p.alone = append(f.alone, f.link)
		p.bottom = f.bottom
		if len(f.alone) == 0 {
			p.bottom = f.content
		}
		p.direct = f.direct
	}
	if m.n == 0 {
		p.direct = direct{leaves: true}
	}
	return p
}
