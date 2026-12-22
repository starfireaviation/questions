// Package store keeps the questions: in PostgreSQL, or in memory for tests and
// development.
package store

import (
	"context"
	"errors"

	"github.com/starfireaviation/questions/internal/bank"
)

var (
	// ErrNotFound is returned by Update for an id that isn't stored.
	ErrNotFound = errors.New("no such question")
	// ErrExists is returned by Insert for an id that is already stored.
	ErrExists = errors.New("a question with that id already exists")
)

// Store is what the service needs from its storage. Every question given to it
// has already passed Validate.
type Store interface {
	// All returns every question, whatever its status.
	All(ctx context.Context) ([]bank.Question, error)
	// Seed adds the starter questions and brings ones already there up to
	// date, except those someone has changed since.
	Seed(ctx context.Context, qs []bank.Question) error
	// Insert adds new questions, all or none.
	Insert(ctx context.Context, qs []bank.Question) error
	// Update changes one question in a single step: change gets the stored
	// question and edits it, or returns an error to leave it alone.
	Update(ctx context.Context, id string, change func(*bank.Question) error) (bank.Question, error)
	Close()
}
