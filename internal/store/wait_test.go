package store

import (
	"context"
	"net"
	"testing"
	"time"
)

// A database that takes the connection and never answers must not use up the
// whole wait in one attempt.
func TestWaitForPostgresRetriesWhenItHangs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	old := connectTimeout
	connectTimeout = 100 * time.Millisecond
	defer func() { connectTimeout = old }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	retries := 0
	_, err = WaitForPostgres(ctx, "postgres://q@"+ln.Addr().String()+"/q?sslmode=disable", time.Minute, func(error) {
		if retries++; retries == 2 {
			cancel()
		}
	})
	if err == nil || retries != 2 {
		t.Errorf("%d retries, error %v; want 2 retries", retries, err)
	}
}
