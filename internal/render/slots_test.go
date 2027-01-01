package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/symplegate/symplegate/internal/model"
	"github.com/symplegate/symplegate/internal/resolve"
	"github.com/symplegate/symplegate/internal/schema"
)

// readChains reads route chains: the ids of the request | those of the response,
// each in the order it runs. "!" marks a policy that cannot be split, "@x"
// another definition, "~" one that has no filter, "#" the limit of the
// clients and "%" another limit.
func readChains(texts ...string) []*resolve.Chain {
	definitions := map[string]*model.PolicyDefinition{}
	var out []*resolve.Chain
	for _, text := range texts {
		known := map[string]*resolve.Instance{}
		c := &resolve.Chain{}
		read := func(text, direction string) (list []*resolve.Instance) {
			for _, word := range strings.Fields(text) {
				word, whole := strings.CutSuffix(word, "!")
				word, feature := strings.CutSuffix(word, "~")
				word, clients := strings.CutSuffix(word, "#")
				word, limit := strings.CutSuffix(word, "%")
				id, _, _ := strings.Cut(word, "@")
				if known[id] == nil {
					if definitions[word] == nil {
						definitions[word] = &model.PolicyDefinition{}
					}
					i := &resolve.Instance{ID: id, Definition: definitions[word], Adapter: &schema.Adapter{Directions: []string{model.Request, model.Response}, Single: !whole}}
					switch {
					case feature:
						i.Adapter.Name = routeAdapter
					case clients:
						i.Adapter.Name = contractAdapter
					case limit:
						i.Adapter.Name = limitAdapter
					}
					known[id] = i
					c.Instances = append(c.Instances, i)
				}
				known[id].Directions = append(known[id].Directions, direction)
				list = append(list, known[id])
			}
			return list
		}
		request, response, _ := strings.Cut(text, "|")
		c.Request, c.Response = read(request, model.Request), read(response, model.Response)
		out = append(out, c)
	}
	return out
}

func partNames(parts []part) string {
	var out []string
	for _, p := range parts {
		out = append(out, p.name())
	}
	return strings.Join(out, " ")
}

func TestSequence(t *testing.T) {
	for _, c := range []struct{ name, chain, want string }{
		{"none is split", "a b | b a", "a b"},
		{"one is split", "hm log | hm log", "log/response hm log/request"},
		{"around one that cannot be split", "cors! log | cors! log", "log/response cors log/request"},
		{"several", "cors! jwt hm log trace | hm cors! trace log", "log/response trace/response cors jwt hm log/request trace/request"},
		{"the first that differs stays whole", "a b c d | b a d c", "c/response d/response a b c/request d/request"},
		{"one direction only", "a cors! | cors!", "a cors"},
		{"request before response between whole ones", "a w b | x w y", "a y w b x"},
		{"response only", "| x y", "y x"},
		{"a route feature has no filter", "a r~ b |", "a b"},
		{"empty", "|", ""},
	} {
		if got := partNames(sequence(readChains(c.chain)[0])); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAssign(t *testing.T) {
	for _, c := range []struct {
		name string
		// routes has the default route first, and want its slots and those of
		// each route.
		routes, want []string
	}{
		{"swapped", []string{"a b |", "b a |"}, []string{"a b -", "- b a"}},
		{"moved", []string{"a b c |", "b c a |"}, []string{"a b c -", "- b c a"}},
		{"replaced", []string{"a b c |", "a x c |"}, []string{"a b - c", "a - x c"}},
		{"new slots of two routes", []string{"a b |", "a p b |", "a q b |"}, []string{"a - - b", "a p - b", "a - q b"}},
		{"empty default route", []string{"|", "a b |", "c |"}, []string{"- - -", "a b -", "- - c"}},
		{"dropped", []string{"con jwt crl oas aud |", "con jwt crl oas rl aud |", "con crl oas aud |"}, []string{"con jwt crl oas - aud", "con jwt crl oas rl aud", "con - crl oas - aud"}},
		{"another definition", []string{"x@1 |", "x@2 |"}, []string{"x -", "- x"}},
		{"split on one route", []string{"hm log | log hm", "hm log | hm log"}, []string{"- hm log -", "log/response hm - log/request"}},
		{"no policies", []string{"|"}, []string{""}},
		{"one order for all", []string{"con lim |", "con acl |", "con acl lim |"}, []string{"con - lim", "con acl -", "con acl lim"}},
		{"one order for all, without the default route", []string{"|", "lim |", "acl |", "acl lim |"}, []string{"- -", "- lim", "acl -", "acl lim"}},
		{"a circle", []string{"|", "a b |", "b c |", "c a |"}, []string{"- - - -", "a b - -", "- b c -", "- - c a"}},
		{"counters stay", []string{"lim% a clients# |", "clients# a lim% |"}, []string{"lim a clients - -", "- - clients a lim"}},
		{"another limit stays", []string{"lim% a |", "a lim% |"}, []string{"- lim a", "a lim -"}},
		{"no order between two directions", []string{"p | q", "x p | x q", "p x | q x"}, []string{"q - p - -", "q x p - -", "- - p x q"}},
		{"a circle through both directions", []string{"w z | w y", "z w | y w"}, []string{"y w z - -", "- - z w y"}},
	} {
		chains := readChains(c.routes...)
		var parts [][]part
		for _, r := range append(chains[1:], chains[0]) {
			parts = append(parts, sequence(r))
		}
		count, at := assign(parts)
		rows := make([]string, len(parts))
		for i, slots := range at {
			row := slices.Repeat([]string{"-"}, count)
			for k, slot := range slots {
				row[slot] = parts[i][k].name()
			}
			rows[i] = strings.Join(row, " ")
		}
		if got := append(rows[len(rows)-1:], rows[:len(rows)-1]...); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A policy that cannot be split has to run in both directions, and two of them
// clash whatever their order (spec 003, acceptance criterion 4).
func TestClashes(t *testing.T) {
	for text, want := range map[string][]string{
		"a b! | b! a":         nil,
		"a b! | a b!":         nil,
		"a | a":               nil,
		"a! | ":               {"a"},
		"a b | a b!":          nil,
		"a! b! | b! a!":       {"b a"},
		"a! b! | a! b!":       {"b a"},
		"b! x a! | a! b! x":   {"a b"},
		"a! b! c! | c! a! b!": {"b a", "c a", "c b"},
		"a! b! | b!":          {"a", "b a"},
		"x a! | a! y! x":      {"y", "y a"},
	} {
		chain := readChains(text)[0]
		for _, i := range chain.Instances {
			if !i.Adapter.Single {
				i.Adapter.Name = corsAdapter
			}
		}
		var got []string
		for _, c := range Clashes(&resolve.API{Chains: []*resolve.Chain{chain}}) {
			ids := c.Later.ID
			if c.First != nil {
				ids += " " + c.First.ID
			}
			got = append(got, ids)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
		if got := orderable(chain); got != (len(want) == 0) {
			t.Errorf("%s: orderable is %t", text, got)
		}
	}
}

// Two policies with a filter that cannot be split are a conflict for every
// such filter. Otherwise a chain without a clash could have no order.
func TestUnsplittable(t *testing.T) {
	found := 0
	for _, name := range schema.Filters() {
		i := &resolve.Instance{Adapter: schema.AdapterOf(model.TypeEnvoy, name)}
		if !unsplittable(i) {
			continue
		}
		if found++; len(fieldsOf(i)) == 0 {
			t.Errorf("two policies with %s in one chain are no conflict", name)
		}
	}
	if found == 0 {
		t.Error("no filter needs both directions")
	}
}

func TestSlotCount(t *testing.T) {
	for needed, want := range map[int]int{0: 32, 32: 32, 33: 40, 40: 40, 41: 48} {
		if got := slotCount(needed); got != want {
			t.Errorf("%d for %d, want %d", got, needed, want)
		}
	}
	long := strings.Repeat("a", 199)
	sum := sha256.Sum256([]byte(long + "---40"))
	hash := hex.EncodeToString(sum[:6])
	for _, c := range []struct {
		path string
		n    int
		want string
	}{{"sales/orders", 32, "sales--orders"}, {"sales/orders", 40, "sales--orders---40"}, {long, 32, long}, {long, 40, long[:187] + "-" + hash}} {
		if got := groupRoutesName(c.path, c.n); got != c.want {
			t.Errorf("%q for %d slots, want %q", got, c.n, c.want)
		}
	}
}

// align finds what a search through all common subsequences finds.
func TestAlign(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 20000 {
		a, b := make([]int, r.IntN(8)), r.Perm(6)[:r.IntN(7)]
		for i := range a {
			a[i] = r.IntN(6)
		}
		var best []int
		size := -1
		var walk func(from int, at []int, n int)
		walk = func(from int, at []int, n int) {
			j := len(at)
			if j < len(b) {
				walk(from, append(slices.Clone(at), -1), n)
				for i := from; i < len(a); i++ {
					if a[i] == b[j] {
						walk(i+1, append(slices.Clone(at), i), n+1)
					}
				}
				return
			}
			better := n > size
			for k := 0; n == size && k < len(at); k++ {
				if at[k] != best[k] {
					better = best[k] < 0 || at[k] >= 0 && at[k] < best[k]
					break
				}
			}
			if better {
				best, size = at, n
			}
		}
		walk(0, []int{}, 0)
		if got := align(a, b); !slices.Equal(got, best) {
			t.Fatalf("align(%v, %v) = %v, want %v", a, b, got, best)
		}
	}
}

// randomAPI returns the route chains of an API, the default route last, as
// resolution would build them: policies with phases, and routes that drop,
// move, replace and add some.
func randomAPI(r *rand.Rand) []*resolve.Chain {
	type policy struct {
		word                    string
		request, response, rank int // the phases, -1 for not in this direction
	}
	var base []policy
	whole := r.IntN(9) // the policy that cannot be split, if the chain has it
	for i := range r.IntN(9) {
		p := policy{fmt.Sprint("p", i), r.IntN(5), r.IntN(3), i * 10}
		switch n := r.IntN(8); {
		case i == whole:
			p.word += "!"
		case n < 2:
			p.request = -1
		case n < 5:
			p.response = -1
		}
		if i == 3 && p.response < 0 {
			p.word += "#"
		}
		base = append(base, p)
	}
	write := func(ps []policy) string {
		order := func(phase func(policy) int, backwards bool) string {
			in := without(ps, func(p policy) bool { return phase(p) < 0 })
			slices.SortFunc(in, func(a, b policy) int {
				if backwards {
					a.rank, b.rank = b.rank, a.rank
				}
				return (phase(a)-phase(b))*1000 + a.rank - b.rank
			})
			var out []string
			for _, p := range in {
				out = append(out, p.word)
			}
			return strings.Join(out, " ")
		}
		return order(func(p policy) int { return p.request }, false) + "|" + order(func(p policy) int { return p.response }, true)
	}
	var out []string
	for range r.IntN(5) {
		own := slices.Clone(base)
		for i := range own {
			switch r.IntN(12) {
			case 0:
				own[i].request, own[i].response = -1, -1
			case 1:
				own[i].rank = 200 + i
			case 2:
				id, whole := strings.CutSuffix(own[i].word, "!")
				own[i].word, own[i].rank = id+"@2", 300+i
				if whole {
					own[i].word += "!"
				}
			case 3:
				if own[i].request >= 0 {
					own[i].request = r.IntN(5)
				}
			}
		}
		for i := range r.IntN(3) {
			own = append(own, policy{fmt.Sprint("r", r.IntN(4)+4*i), r.IntN(5), r.IntN(4) - 1, 400 + i})
		}
		out = append(out, write(own))
	}
	return readChains(append(out, write(base))...)
}

// splits is the reference for sequence: the fewest instances to split so that
// one list gives the order of both directions, more than there are if no
// choice does.
func splits(c *resolve.Chain) int {
	response := slices.Clone(c.Response)
	slices.Reverse(response)
	a := without(c.Request, func(i *resolve.Instance) bool { return !slices.Contains(response, i) })
	fewest := len(a) + 1
	for choice := range 1 << len(a) {
		var x []*resolve.Instance
		possible := true
		for k, i := range a {
			if choice>>k&1 == 0 {
				x = append(x, i)
			} else {
				possible = possible && i.Adapter.Single
			}
		}
		y := without(response, func(i *resolve.Instance) bool { return !slices.Contains(x, i) })
		if possible && slices.Equal(x, y) {
			fewest = min(fewest, len(a)-len(x))
		}
	}
	return fewest
}

// For random chains the sequence splits as few policies as possible, and no
// route uses a slot twice.
func TestRandomChains(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	split, around, several := 0, 0, 0
	for range 20000 {
		var parts [][]part
		chains := randomAPI(r)
		for _, c := range chains {
			if !orderable(c) {
				t.Fatalf("%s: a chain with one policy that cannot be split has a clash", describe(c))
			}
			fewest, s := splits(c), sequence(c)
			halves := 0
			for _, p := range s {
				if p.direction != "" {
					halves++
				}
				if p.direction != "" && !p.instance.Adapter.Single {
					t.Fatalf("%s: %s is split", describe(c), p.name())
				}
			}
			if halves != 2*fewest {
				t.Fatalf("%s: %s splits %d, possible with %d", describe(c), partNames(s), halves/2, fewest)
			}
			split += fewest
			if fewest > 0 && slices.ContainsFunc(c.Instances, unsplittable) {
				around++
			}
			parts = append(parts, s)
		}
		count, at := assign(parts)
		slotsOf := map[slotKey]map[int]bool{}
		order := map[slotKey]map[slotKey]bool{} // what stands behind a filter on any route
		for i, slots := range at {
			for k, slot := range slots {
				key := parts[i][k].key()
				if slotsOf[key] == nil {
					slotsOf[key], order[key] = map[int]bool{}, map[slotKey]bool{}
				}
				slotsOf[key][slot] = true
				for _, p := range parts[i][k+1:] {
					if ordered(parts[i][k], p) {
						order[key][p.key()] = true
					}
				}
				if len(slotsOf[key]) > 1 && parts[i][k].instance.Adapter.Name == contractAdapter {
					t.Fatalf("the limit %s of the clients has several slots", key.id)
				}
			}
		}
		if len(slotsOf) < count {
			if several++; !contradicts(order) {
				t.Fatalf("%d slots for %d filters without a contradiction: %s", count, len(slotsOf), describe(chains...))
			}
		}
		used := map[int]slotKey{}
		for i, slots := range at {
			for k, slot := range slots {
				for j, earlier := range slots[:k] {
					if slot == earlier || slot >= count || slot < earlier && ordered(parts[i][j], parts[i][k]) {
						t.Fatalf("slots %v of %d for %s", slots, count, partNames(parts[i]))
					}
				}
				if key, ok := used[slot]; ok && key != parts[i][k].key() {
					t.Fatalf("slot %d holds %v and %v", slot, key, parts[i][k].key())
				}
				used[slot] = parts[i][k].key()
			}
		}
		if len(used) != count {
			t.Fatalf("%d of %d slots are used", len(used), count)
		}
	}
	if split < 1000 || around < 1000 || several < 1000 {
		t.Errorf("only %d splits, %d chains with splits around a policy that cannot be split and %d contradictions", split, around, several)
	}
}

// contradicts reports whether no single list has all filters in the order
// that is given.
func contradicts(after map[slotKey]map[slotKey]bool) bool {
	after = maps.Clone(after)
	for len(after) > 0 {
		last := 0
		for key, behind := range after {
			if !slices.ContainsFunc(slices.Collect(maps.Keys(behind)), func(k slotKey) bool { return after[k] != nil }) {
				delete(after, key)
				last++
			}
		}
		if last == 0 {
			return true
		}
	}
	return false
}

func describe(chains ...*resolve.Chain) string {
	var out []string
	for _, c := range chains {
		for _, list := range [][]*resolve.Instance{c.Request, c.Response} {
			for _, i := range list {
				out = append(out, i.ID)
			}
			out = append(out, "|")
		}
	}
	return strings.Join(out, " ")
}
