package store

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/starfireaviation/questions/internal/bank"
)

// Memory is a Store that forgets everything when the process ends.
type Memory struct {
	mu     sync.Mutex
	qs     map[string]bank.Question
	edited map[string]bool
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{qs: map[string]bank.Question{}, edited: map[string]bool{}}
}

func clone(q bank.Question) bank.Question {
	q.Answers = slices.Clone(q.Answers)
	return q
}

// All implements Store.
func (m *Memory) All(context.Context) ([]bank.Question, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]bank.Question, 0, len(m.qs))
	for _, q := range m.qs {
		out = append(out, clone(q))
	}
	return out, nil
}

// Seed implements Store.
func (m *Memory) Seed(_ context.Context, qs []bank.Question) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, q := range qs {
		if !m.edited[q.ID] {
			m.put(q)
		}
	}
	return nil
}

// Insert implements Store.
func (m *Memory) Insert(_ context.Context, qs []bank.Question) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, q := range qs {
		if _, ok := m.qs[q.ID]; ok {
			return ErrExists
		}
	}
	for _, q := range qs {
		m.put(q)
	}
	return nil
}

func (m *Memory) put(q bank.Question) {
	now := time.Now().UTC()
	q.CreatedAt, q.UpdatedAt = now, now
	m.qs[q.ID] = clone(q)
}

// Update implements Store.
func (m *Memory) Update(_ context.Context, id string, change func(*bank.Question) error) (bank.Question, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored, ok := m.qs[id]
	if !ok {
		return bank.Question{}, ErrNotFound
	}
	q := clone(stored)
	if err := change(&q); err != nil {
		return bank.Question{}, err
	}
	q.ID, q.CreatedAt, q.UpdatedAt = id, stored.CreatedAt, time.Now().UTC()
	m.qs[id], m.edited[id] = clone(q), true
	return q, nil
}

// Close implements Store.
func (m *Memory) Close() {}
