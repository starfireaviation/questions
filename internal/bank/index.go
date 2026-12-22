package bank

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/starfireaviation/questions/internal/acs"
)

// Index is a fixed set of questions arranged for lookup. It is replaced as a
// whole when the stored questions change, never edited.
type Index struct {
	cat  *acs.Catalog
	all  []*Question // by id
	byID map[string]*Question
}

// NewIndex arranges qs. Questions whose ACS element no longer exists (after an
// ACS revision) are left out and returned by id.
func NewIndex(cat *acs.Catalog, qs []Question) (ix *Index, orphans []string) {
	ix = &Index{cat: cat, byID: make(map[string]*Question, len(qs))}
	for i := range qs {
		q := &qs[i]
		if cat.Element(q.ACSCode) == nil {
			orphans = append(orphans, q.ID)
			continue
		}
		ix.all = append(ix.all, q)
		ix.byID[strings.ToUpper(q.ID)] = q
	}
	slices.SortFunc(ix.all, func(a, b *Question) int { return cmp.Compare(a.ID, b.ID) })
	return ix, orphans
}

// Get finds a question by id, in any case and any status.
func (ix *Index) Get(id string) *Question { return ix.byID[strings.ToUpper(id)] }

// Filter picks questions; empty fields match everything.
type Filter struct {
	// Certificate is a certificate id.
	Certificate string
	// Under holds ACS codes at any level; a question matches if it is at or
	// below any of them.
	Under []string
	// Types holds K, R and S.
	Types []string
	// Reviewed keeps only questions a person has (or hasn't) checked.
	Reviewed *bool
	Status   Status
}

// Find returns the matching questions by id.
func (ix *Index) Find(f Filter) []*Question {
	var out []*Question
	for _, q := range ix.all {
		e := ix.cat.Element(q.ACSCode)
		if f.Status != "" && q.Status != f.Status ||
			f.Certificate != "" && !slices.Contains(e.Certificates, f.Certificate) ||
			len(f.Types) > 0 && !slices.Contains(f.Types, e.Type) ||
			f.Reviewed != nil && *f.Reviewed != (q.ReviewedBy != "") ||
			len(f.Under) > 0 && !slices.ContainsFunc(f.Under, func(p string) bool { return acs.Under(e.Code, p) }) {
			continue
		}
		out = append(out, q)
	}
	return out
}

// Pick draws n of qs at random, spread across the ACS: one from each task in
// turn, so a task with many questions doesn't crowd out the rest. The same
// seed and questions give the same quiz.
func (ix *Index) Pick(qs []*Question, n int, seed uint64) []*Question {
	r := rand.New(rand.NewPCG(seed, 0x5ca1ab1e))
	groups := map[string][]*Question{}
	var tasks []string
	for _, q := range qs {
		t := ix.cat.Element(q.ACSCode).Task.Code
		if groups[t] == nil {
			tasks = append(tasks, t)
		}
		groups[t] = append(groups[t], q)
	}
	r.Shuffle(len(tasks), func(i, j int) { tasks[i], tasks[j] = tasks[j], tasks[i] })
	for _, t := range tasks {
		g := groups[t]
		r.Shuffle(len(g), func(i, j int) { g[i], g[j] = g[j], g[i] })
	}
	var out []*Question
	for round := 0; len(out) < min(n, len(qs)); round++ {
		for _, t := range tasks {
			if round < len(groups[t]) && len(out) < n {
				out = append(out, groups[t][round])
			}
		}
	}
	r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}
