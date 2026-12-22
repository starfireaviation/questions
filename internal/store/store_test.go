package store

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
)

// The same behavior is expected of both stores. PostgreSQL is tested when
// TEST_DATABASE_URL names a database that may be wiped (CI, make test-db).
func TestStores(t *testing.T) {
	t.Run("memory", func(t *testing.T) { testStore(t, NewMemory()) })
	t.Run("postgres", func(t *testing.T) {
		url := os.Getenv("TEST_DATABASE_URL")
		if url == "" {
			t.Skip("TEST_DATABASE_URL is not set")
		}
		ctx := context.Background()
		p, err := OpenPostgres(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if _, err := p.pool.Exec(ctx, `TRUNCATE questions`); err != nil {
			t.Fatal(err)
		}
		// Two replicas starting at once.
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				q, err := OpenPostgres(ctx, url)
				if err != nil {
					t.Error(err)
					return
				}
				q.Close()
			})
		}
		wg.Wait()
		testStore(t, p)
	})
}

func testStore(t *testing.T, s Store) {
	ctx := context.Background()
	cat, err := acs.Load()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := bank.Seed(cat)
	if err != nil {
		t.Fatal(err)
	}
	get := func(id string) bank.Question {
		t.Helper()
		qs, err := s.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range qs {
			if q.ID == id {
				return q
			}
		}
		t.Fatalf("%s is not stored", id)
		return bank.Question{}
	}

	for range 2 { // seeding again changes nothing
		if err := s.Seed(ctx, seed); err != nil {
			t.Fatal(err)
		}
	}
	if qs, _ := s.All(ctx); len(qs) != len(seed) {
		t.Fatalf("%d stored, want %d", len(qs), len(seed))
	}
	a, b := seed[0].ID, seed[1].ID
	if got := get(a); got.Correct() != seed[0].Correct() || len(got.Answers) != 3 || got.CreatedAt.IsZero() {
		t.Errorf("read back %+v", got)
	}

	// An edited question keeps its edit when a release changes the seed; one
	// nobody edited follows the seed.
	if _, err := s.Update(ctx, a, func(q *bank.Question) error { q.Text, q.ReviewedBy = "edited", "Brian"; return nil }); err != nil {
		t.Fatal(err)
	}
	seed[0].Text, seed[1].Text = "new seed", "new seed"
	if err := s.Seed(ctx, seed); err != nil {
		t.Fatal(err)
	}
	if q := get(a); q.Text != "edited" || q.ReviewedBy != "Brian" {
		t.Errorf("the seed overwrote an edit: %+v", q)
	}
	if q := get(b); q.Text != "new seed" {
		t.Errorf("the seed wasn't updated: %q", q.Text)
	}

	// Errors, and that a refused change leaves the question alone.
	if _, err := s.Update(ctx, "nope", func(*bank.Question) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("Update of a missing id: %v", err)
	}
	no := errors.New("no")
	if _, err := s.Update(ctx, b, func(q *bank.Question) error { q.Text = "x"; return no }); !errors.Is(err, no) {
		t.Errorf("Update refused: %v", err)
	}
	if q := get(b); q.Text != "new seed" {
		t.Error("a refused change was stored")
	}
	fresh := seed[2]
	fresh.ID = "fresh"
	if err := s.Insert(ctx, []bank.Question{fresh, seed[3]}); !errors.Is(err, ErrExists) {
		t.Errorf("Insert of an existing id: %v", err)
	}
	if qs, _ := s.All(ctx); len(qs) != len(seed) {
		t.Error("a failed Insert stored some of its questions")
	}
	if err := s.Insert(ctx, []bank.Question{fresh}); err != nil {
		t.Error(err)
	}
}
