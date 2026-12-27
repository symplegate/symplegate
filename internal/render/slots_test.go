package render

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/andreaseri/gatewright/internal/model"
	"github.com/andreaseri/gatewright/internal/resolve"
	"github.com/andreaseri/gatewright/internal/schema"
)

// readChains reads route chains: the ids of the request | those of the response,
// each in the order it runs. "!" marks a policy that cannot be split, "@x"
// another definition, and "~" one that has no filter.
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
				id, _, _ := strings.Cut(word, "@")
				if known[id] == nil {
					if definitions[word] == nil {
						definitions[word] = &model.PolicyDefinition{}
					}
					i := &resolve.Instance{ID: id, Definition: definitions[word], Adapter: &schema.Adapter{Directions: []string{model.Request, model.Response}, Single: !whole}}
					if feature {
						i.Adapter.Name = "gwr.route"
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
		{"two that cannot be split", "a! b! | b! a!", "a b"},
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

// A policy that cannot be split and runs in one direction clashes on its own,
// not with others as well.
func TestClashes(t *testing.T) {
	for text, want := range map[string][]string{
		"a! b! | b! a!":         nil,
		"a! b! | a! b!":         {"b a"},
		"a b! | a b!":           nil,
		"a! b! | b!":            {"a"},
		"b! a! | b!":            {"a"},
		"a! b! c! | a! b! c!":   {"b a", "c a", "c b"},
		"x a! b! | x~ b! a! y!": {"y"},
	} {
		var got []string
		for _, c := range orderClashes(readChains(text)[0]) {
			ids := c.Later.ID
			if c.First != nil {
				ids += " " + c.First.ID
			}
			got = append(got, ids)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", text, got, want)
		}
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
	for i := range r.IntN(9) {
		p := policy{fmt.Sprint("p", i), r.IntN(5), r.IntN(3), i * 10}
		switch r.IntN(8) {
		case 0, 1:
			p.request = -1
		case 2, 3, 4:
			p.response = -1
		case 5:
			p.word += "!"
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

// splits is the reference for sequence and Clashes: the fewest instances to
// split so that one list gives the order of both directions, false if no
// choice does.
func splits(c *resolve.Chain) (fewest int, ok bool) {
	response := slices.Clone(c.Response)
	slices.Reverse(response)
	a := without(c.Request, func(i *resolve.Instance) bool { return !slices.Contains(response, i) })
	fewest = len(a) + 1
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
	return fewest, fewest <= len(a)
}

// For random chains the sequence splits as few policies as possible and
// exists exactly if a search finds one, and no route uses a slot twice.
func TestRandomChains(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	split, impossible := 0, 0
	for range 20000 {
		var parts [][]part
		for _, c := range randomAPI(r) {
			fewest, ok := splits(c)
			if clashes := len(orderClashes(c)) > 0; clashes == ok {
				t.Fatalf("%s: a search finds an order: %v, clashes: %v", describe(c), ok, clashes)
			}
			if !ok {
				impossible++
				continue
			}
			s := sequence(c)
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
			parts = append(parts, s)
		}
		if len(parts) == 0 {
			continue
		}
		count, at := assign(parts)
		used := map[int]slotKey{}
		for i, slots := range at {
			for k, slot := range slots {
				if k > 0 && slot <= slots[k-1] || slot >= count {
					t.Fatalf("slots %v of %d for %s", slots, count, partNames(parts[i]))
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
	if split < 1000 || impossible < 100 {
		t.Errorf("only %d splits and %d impossible chains", split, impossible)
	}
}

func describe(c *resolve.Chain) string {
	var out []string
	for _, list := range [][]*resolve.Instance{c.Request, c.Response} {
		for _, i := range list {
			out = append(out, i.ID)
		}
		out = append(out, "|")
	}
	return strings.Join(out, " ")
}
