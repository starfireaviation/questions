package bank

import (
	"strings"
	"testing"

	"github.com/starfireaviation/questions/internal/acs"
)

func load(t *testing.T) (*acs.Catalog, []Question) {
	t.Helper()
	cat, err := acs.Load()
	if err != nil {
		t.Fatal(err)
	}
	qs, err := Seed(cat)
	if err != nil {
		t.Fatal(err)
	}
	return cat, qs
}

func TestSeed(t *testing.T) {
	_, qs := load(t)
	letters := map[string]int{}
	for _, q := range qs {
		letters[q.Correct()]++
	}
	t.Logf("%d questions, correct choices %v", len(qs), letters)
	for _, l := range []string{"A", "B", "C"} {
		if n := letters[l]; n < len(qs)/5 || n > len(qs)/2 {
			t.Errorf("choice %s is correct %d times of %d: not evenly spread", l, n, len(qs))
		}
	}
}

func TestValidate(t *testing.T) {
	cat, qs := load(t)
	for name, x := range map[string]struct {
		change func(*Question)
		want   string
	}{
		"unknown code": {func(q *Question) { q.ACSCode = "PA.I.A.K99" }, "not an ACS element"},
		"no reference": {func(q *Question) { q.Reference = " " }, "reference is empty"},
		"two correct": {func(q *Question) {
			for i := range q.Answers {
				q.Answers[i].Correct = true
			}
		}, "exactly 1"},
		"repeated":    {func(q *Question) { q.Answers[1].Text = strings.ToUpper(q.Answers[0].Text) }, "repeats"},
		"two answers": {func(q *Question) { q.Answers = q.Answers[:2] }, "3 answers"},
		"bad status":  {func(q *Question) { q.Status = "live" }, "status"},
	} {
		q := qs[0]
		q.Answers = append([]Answer{}, q.Answers...)
		x.change(&q)
		if err := q.Validate(cat); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: got %v, want %q", name, err, x.want)
		}
	}
}

func TestFindAndPick(t *testing.T) {
	cat, qs := load(t)
	qs[0].Status = Draft
	orphan := qs[1]
	orphan.ID, orphan.ACSCode = "gone", "PA.I.Z.K1"
	ix, orphans := NewIndex(cat, append(qs, orphan))
	if len(orphans) != 1 || orphans[0] != "gone" {
		t.Errorf("orphans = %v", orphans)
	}
	got := ix.Find(Filter{Certificate: "private", Under: []string{"PA.I.H"}, Status: Published})
	if len(got) == 0 {
		t.Fatal("no human factors questions")
	}
	for _, q := range got {
		if !strings.HasPrefix(q.ACSCode, "PA.I.H.") || q.Status != Published {
			t.Errorf("unexpected %s (%s)", q.ID, q.Status)
		}
	}
	yes := true
	if n := len(ix.Find(Filter{Reviewed: &yes})); n != 0 {
		t.Errorf("%d reviewed questions, want none", n)
	}

	all := ix.Find(Filter{Certificate: "private", Status: Published})
	a, b := ix.Pick(all, 10, 7), ix.Pick(ix.Find(Filter{Certificate: "private", Status: Published}), 10, 7)
	tasks, ids := map[string]bool{}, map[string]bool{}
	for i := range a {
		if a[i].ID != b[i].ID {
			t.Fatal("the same seed gave a different quiz")
		}
		tasks[cat.Element(a[i].ACSCode).Task.Code], ids[a[i].ID] = true, true
	}
	if len(a) != 10 || len(ids) != 10 || len(tasks) < 10 {
		t.Errorf("%d questions, %d distinct, from %d tasks", len(a), len(ids), len(tasks))
	}
	if n := len(ix.Pick(all, 1000, 1)); n != len(all) {
		t.Errorf("asked for more than there are: got %d of %d", n, len(all))
	}
}
