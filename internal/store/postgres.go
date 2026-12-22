package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/starfireaviation/questions/internal/bank"
)

//go:embed schema.sql
var schema string

// startLock keeps two replicas starting together from both setting up the
// schema or the starter questions.
const startLock = 0x51_0e57

// connectTimeout bounds one attempt to connect. Without it, an attempt whose
// packets are dropped (a network rule not in place yet) hangs for minutes, and
// no other is made.
var connectTimeout = 5 * time.Second

const columns = `id, acs_code, text, answers, explanation, reference, status, source, reviewed_by, created_at, updated_at`

// Postgres is a Store in PostgreSQL.
type Postgres struct{ pool *pgxpool.Pool }

// OpenPostgres connects and brings the schema up to date.
func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not a PostgreSQL URL") // err may repeat the password
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.ConnectTimeout = connectTimeout
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	p := &Postgres{pool: pool}
	err = p.locked(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, schema)
		return err
	})
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return p, nil
}

func (p *Postgres) locked(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, startLock); err != nil {
			return err
		}
		return f(tx)
	})
}

func scan(row pgx.CollectableRow) (bank.Question, error) {
	var q bank.Question
	err := row.Scan(&q.ID, &q.ACSCode, &q.Text, &q.Answers, &q.Explanation, &q.Reference,
		&q.Status, &q.Source, &q.ReviewedBy, &q.CreatedAt, &q.UpdatedAt)
	q.CreatedAt, q.UpdatedAt = q.CreatedAt.UTC(), q.UpdatedAt.UTC()
	return q, err
}

// All implements Store.
func (p *Postgres) All(ctx context.Context) ([]bank.Question, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+columns+` FROM questions`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

const insert = `INSERT INTO questions (id, acs_code, text, answers, explanation, reference, status, source, reviewed_by)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`

func values(q bank.Question) []any {
	return []any{q.ID, q.ACSCode, q.Text, q.Answers, q.Explanation, q.Reference, q.Status, q.Source, q.ReviewedBy}
}

// Seed implements Store.
func (p *Postgres) Seed(ctx context.Context, qs []bank.Question) error {
	return p.locked(ctx, func(tx pgx.Tx) error {
		for _, q := range qs {
			_, err := tx.Exec(ctx, insert+`
				ON CONFLICT (id) DO UPDATE SET text = EXCLUDED.text, answers = EXCLUDED.answers,
					explanation = EXCLUDED.explanation, reference = EXCLUDED.reference, updated_at = now()
				WHERE NOT questions.edited
				  AND (questions.text, questions.answers, questions.explanation, questions.reference)
				      IS DISTINCT FROM (EXCLUDED.text, EXCLUDED.answers, EXCLUDED.explanation, EXCLUDED.reference)`,
				values(q)...)
			if err != nil {
				return fmt.Errorf("%s: %w", q.ID, err)
			}
		}
		return nil
	})
}

// Insert implements Store.
func (p *Postgres) Insert(ctx context.Context, qs []bank.Question) error {
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		for _, q := range qs {
			if _, err := tx.Exec(ctx, insert, values(q)...); err != nil {
				return fmt.Errorf("%s: %w", q.ID, err)
			}
		}
		return nil
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" { // unique_violation
		return ErrExists
	}
	return err
}

// Update implements Store.
func (p *Postgres) Update(ctx context.Context, id string, change func(*bank.Question) error) (bank.Question, error) {
	var q bank.Question
	err := pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM questions WHERE id = $1 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		q, err = pgx.CollectExactlyOneRow(rows, scan)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := change(&q); err != nil {
			return err
		}
		q.ID = id
		return tx.QueryRow(ctx, `UPDATE questions SET acs_code = $2, text = $3, answers = $4, explanation = $5,
				reference = $6, status = $7, source = $8, reviewed_by = $9, edited = true, updated_at = now()
			WHERE id = $1 RETURNING updated_at`, values(q)...).Scan(&q.UpdatedAt)
	})
	q.UpdatedAt = q.UpdatedAt.UTC()
	return q, err
}

// Close implements Store.
func (p *Postgres) Close() { p.pool.Close() }

// WaitForPostgres opens the database, retrying until wait has passed: in the
// cluster the service often starts before the database, or before its network
// rules, are ready.
func WaitForPostgres(ctx context.Context, url string, wait time.Duration, retry func(error)) (*Postgres, error) {
	deadline := time.Now().Add(wait)
	for {
		p, err := OpenPostgres(ctx, url)
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			return p, err
		}
		retry(err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
