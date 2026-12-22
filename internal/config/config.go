// Package config reads the service's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// Config holds every setting the service needs at startup.
type Config struct {
	// Addr is the public API's listen address.
	Addr string
	// AdminAddr is the admin API's. It has no sign-in of its own: it must only
	// be reachable by people who can already reach the cluster.
	AdminAddr string
	// DatabaseURL is PostgreSQL's; empty keeps questions in memory, for
	// development.
	DatabaseURL string
	// RefreshInterval is how often each replica rereads the questions, to pick
	// up changes made through another one.
	RefreshInterval time.Duration
	// AnthropicAPIKey turns on question generation.
	AnthropicAPIKey string
	Model           string
	Effort          string
	LogLevel        slog.Level
	// LogFormat is "json" (production) or "text" (local development).
	LogFormat string
}

// Load builds a Config from getenv (normally os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	get := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	var errs []error
	cfg := Config{
		Addr:            get("ADDR", ":8080"),
		AdminAddr:       get("ADMIN_ADDR", "127.0.0.1:8081"),
		DatabaseURL:     get("DATABASE_URL", ""),
		AnthropicAPIKey: get("ANTHROPIC_API_KEY", ""),
		Model:           get("MODEL", "claude-opus-5-6"),
		Effort:          strings.ToLower(get("EFFORT", "medium")),
		LogFormat:       strings.ToLower(get("LOG_FORMAT", "json")),
	}
	d, err := time.ParseDuration(get("REFRESH_INTERVAL", "30s"))
	if err != nil {
		errs = append(errs, fmt.Errorf("REFRESH_INTERVAL: %w", err))
	} else if d < time.Second {
		errs = append(errs, fmt.Errorf("REFRESH_INTERVAL: %s is below the minimum of 1s", d))
	}
	cfg.RefreshInterval = d
	if err := cfg.LogLevel.UnmarshalText([]byte(get("LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	if cfg.LogFormat != "json" && cfg.LogFormat != "text" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT: %q is not json or text", cfg.LogFormat))
	}
	if !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, cfg.Effort) {
		errs = append(errs, fmt.Errorf("EFFORT: %q is not low, medium, high, xhigh or max", cfg.Effort))
	}
	return cfg, errors.Join(errs...)
}
