// Command questions serves knowledge test questions built on the FAA's Airman
// Certification Standards for Starfire Aviation's ground school.
//
//	questions                 serve the public and admin APIs
//	questions generate ...    write draft questions in bulk
//	questions -version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/api"
	"github.com/starfireaviation/questions/internal/bank"
	"github.com/starfireaviation/questions/internal/config"
	"github.com/starfireaviation/questions/internal/generate"
	"github.com/starfireaviation/questions/internal/live"
	"github.com/starfireaviation/questions/internal/metrics"
	"github.com/starfireaviation/questions/internal/store"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if len(os.Args) > 1 && os.Args[1] == "generate" {
		err = runGenerate(ctx, os.Args[2:], os.Stdout)
	} else {
		err = serve(ctx, stop)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "questions:", err)
		os.Exit(1)
	}
}

// open loads the catalog and connects to the store, waiting for a database
// that is still starting.
func open(ctx context.Context, cfg config.Config, logger *slog.Logger) (*live.Bank, error) {
	cat, err := acs.Load()
	if err != nil {
		return nil, fmt.Errorf("ACS catalog: %w", err)
	}
	seed, err := bank.Seed(cat)
	if err != nil {
		return nil, fmt.Errorf("starter questions: %w", err)
	}
	var st store.Store
	if cfg.DatabaseURL == "" {
		logger.Warn("DATABASE_URL is not set: questions are kept in memory and changes are lost on exit")
		st = store.NewMemory()
	} else if st, err = store.WaitForPostgres(ctx, cfg.DatabaseURL, 2*time.Minute, func(err error) {
		logger.Warn("waiting for the database", "error", err)
	}); err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := st.Seed(ctx, seed); err != nil {
		st.Close()
		return nil, fmt.Errorf("storing the starter questions: %w", err)
	}
	b := &live.Bank{Catalog: cat, Store: st, Log: logger}
	if err := b.Refresh(ctx); err != nil {
		st.Close()
		return nil, fmt.Errorf("reading the questions: %w", err)
	}
	return b, nil
}

func generator(cfg config.Config, cat *acs.Catalog) *generate.Generator {
	if cfg.AnthropicAPIKey == "" {
		return nil
	}
	return &generate.Generator{Catalog: cat, Asker: generate.NewClaude(cfg.AnthropicAPIKey, cfg.Model, cfg.Effort)}
}

func serve(ctx context.Context, stop func()) error {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if flag.NArg() > 0 {
		return fmt.Errorf("unknown command %q", flag.Arg(0))
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	logger := newLogger(cfg)
	logger.Info("starting", "version", version, "generation", cfg.AnthropicAPIKey != "")
	b, err := open(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer b.Store.Close()
	refreshed := make(chan struct{})
	go func() {
		b.Run(ctx, cfg.RefreshInterval)
		close(refreshed)
	}()

	s := &api.Server{Catalog: b.Catalog, Bank: b, Generator: generator(cfg, b.Catalog), Metrics: metrics.New(), Version: version, Log: logger}
	public := &http.Server{
		Addr: cfg.Addr, Handler: s.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	admin := &http.Server{
		Addr: cfg.AdminAddr, Handler: s.AdminHandler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute,
		WriteTimeout: 15 * time.Minute, // generating questions takes minutes
		IdleTimeout:  2 * time.Minute,
	}
	failed := make(chan error, 2)
	for name, srv := range map[string]*http.Server{"public": public, "admin": admin} {
		go func() {
			logger.Info("listening", "api", name, "addr", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("%s API: %w", name, err)
			}
		}()
	}
	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = errors.Join(err, public.Shutdown(sctx), admin.Shutdown(sctx))
	<-refreshed
	return err
}

func runGenerate(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	cert := fs.String("certificate", "", "certificate id, such as private (required)")
	under := fs.String("acs", "", "only these ACS codes and what is below them, separated by commas")
	types := fs.String("type", "K,R", "element types: K, R, S")
	want := fs.Int("count", 1, "how many questions each element should have, drafts and published together")
	limit := fs.Int("limit", 10, "stop after this many elements")
	dry := fs.Bool("dry-run", false, "list the elements without writing anything")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	if *want < 1 || *want > generate.MaxPerCall {
		return fmt.Errorf("-count must be from 1 to %d", generate.MaxPerCall)
	}
	b, err := open(ctx, cfg, newLogger(cfg))
	if err != nil {
		return err
	}
	defer b.Store.Close()
	c := b.Catalog.Certificate(*cert)
	if c == nil {
		return fmt.Errorf("-certificate: there is no certificate %q", *cert)
	}
	g := generator(cfg, b.Catalog)
	if g == nil && !*dry {
		return errors.New("ANTHROPIC_API_KEY is not set")
	}
	var codes []string
	for x := range strings.SplitSeq(*under, ",") {
		if x = strings.TrimSpace(x); x != "" {
			codes = append(codes, acs.Canonical(x))
		}
	}
	done, kept, rejected := 0, 0, 0
	for _, e := range api.Wanted(c, codes, strings.Split(strings.ToUpper(*types), ",")) {
		have := 0
		for _, q := range b.Index().Find(bank.Filter{Under: []string{e.Code}}) {
			if q.Status != bank.Retired {
				have++
			}
		}
		if have >= *want {
			continue
		}
		if done == *limit {
			break
		}
		done++
		if *dry {
			fmt.Fprintf(out, "%s: has %d, would write %d: %s\n", e.Code, have, *want-have, e.Text)
			continue
		}
		res, err := b.Generate(ctx, g, e.Code, *want-have)
		if err != nil {
			return fmt.Errorf("%s: %w (%d questions were stored before this)", e.Code, err, kept)
		}
		for _, q := range res.Questions {
			fmt.Fprintf(out, "%s: %s\n", q.ID, q.Text)
		}
		for _, x := range res.Rejected {
			fmt.Fprintf(out, "%s: rejected: %s (%s)\n", e.Code, x.Text, x.Reason)
		}
		kept, rejected = kept+len(res.Questions), rejected+len(res.Rejected)
	}
	fmt.Fprintf(out, "%d elements, %d drafts stored, %d rejected\n", done, kept, rejected)
	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}
