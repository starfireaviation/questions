// Package live keeps the questions in memory, up to date with the store. The
// API answers from memory, so it stays up while the database is down.
package live

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
	"github.com/starfireaviation/questions/internal/generate"
	"github.com/starfireaviation/questions/internal/store"
)

// Bank is the current questions and the store behind them.
type Bank struct {
	Catalog *acs.Catalog
	Store   store.Store
	Log     *slog.Logger

	mu       sync.Mutex // one refresh at a time, so an older read can't replace a newer one
	index    atomic.Pointer[bank.Index]
	loaded   atomic.Int64 // unix time of the last successful read
	orphaned int
}

// Index returns the current questions, or nil before the first Refresh.
func (b *Bank) Index() *bank.Index { return b.index.Load() }

// Loaded is when the store was last read successfully.
func (b *Bank) Loaded() time.Time {
	if t := b.loaded.Load(); t != 0 {
		return time.Unix(t, 0)
	}
	return time.Time{}
}

// Refresh rereads the store.
func (b *Bank) Refresh(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	qs, err := b.Store.All(ctx)
	if err != nil {
		return err
	}
	ix, orphans := bank.NewIndex(b.Catalog, qs)
	if len(orphans) != b.orphaned {
		b.Log.Warn("questions left out: their ACS code is not in the catalog", "count", len(orphans), "ids", orphans[:min(len(orphans), 20)])
		b.orphaned = len(orphans)
	}
	b.index.Store(ix)
	b.loaded.Store(time.Now().Unix())
	return nil
}

// Run refreshes every interval until ctx ends.
func (b *Bank) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := b.Refresh(rctx)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil && !failing:
			b.Log.Error("can't read the questions; serving the last ones read", "error", err)
		case err == nil && failing:
			b.Log.Info("reading the questions works again")
		}
		failing = err != nil
	}
}

// ErrElement is returned by Generate for a code questions can't be written for.
var ErrElement = errors.New("not an ACS element questions are written for")

// Generate writes up to n draft questions about an ACS element and stores
// them.
func (b *Bank) Generate(ctx context.Context, g *generate.Generator, code string, n int) (generate.Result, error) {
	e := b.Catalog.Element(code)
	if e == nil {
		return generate.Result{}, fmt.Errorf("%w: %q is not in the catalog", ErrElement, code)
	}
	if e.HasChildren {
		return generate.Result{}, fmt.Errorf("%w: %s has parts (%sa, ...); choose one of them", ErrElement, e.Code, e.Code)
	}
	var existing []string
	for _, q := range b.Index().Find(bank.Filter{Under: []string{e.Code}}) {
		existing = append(existing, q.Text)
	}
	res, err := g.Generate(ctx, e, n, existing)
	if err != nil || len(res.Questions) == 0 {
		return res, err
	}
	if err := b.Store.Insert(ctx, res.Questions); err != nil {
		return res, err
	}
	return res, b.Refresh(ctx)
}
