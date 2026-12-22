// Package api serves the ACS catalog and its questions over HTTP. The public
// API is read-only (grading stores nothing) and sits behind
// https://api.starfireaviation.com/questions; Traefik strips the /questions
// prefix, so the service itself serves /v1/... The admin API is a second
// handler for a second port that is never routed.
package api

import (
	_ "embed"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
	"github.com/starfireaviation/questions/internal/generate"
	"github.com/starfireaviation/questions/internal/live"
	"github.com/starfireaviation/questions/internal/metrics"
)

//go:embed openapi.yaml
var openAPI []byte

// Server holds what the handlers need.
type Server struct {
	Catalog *acs.Catalog
	Bank    *live.Bank
	// Generator writes draft questions; nil when there is no API key.
	Generator *generate.Generator
	Metrics   *metrics.Registry
	Version   string
	Log       *slog.Logger
}

// Cache lifetimes. The catalog changes only with a release; questions can
// change at any time.
const (
	maxAgeCatalog   = 3600
	maxAgeQuestions = 60
)

// Handler returns the public routes.
func (s *Server) Handler() http.Handler {
	s.Metrics.Describe("questions_http_requests_total", "counter", "HTTP requests by route and status code.")
	s.Metrics.Describe("questions_graded_total", "counter", "Answers graded, by result.")
	s.Metrics.Describe("questions_bank_questions", "gauge", "Questions held, by status and whether a person has reviewed them.")
	s.Metrics.Describe("questions_bank_age_seconds", "gauge", "Seconds since the questions were last read from the database.")
	s.Metrics.Describe("questions_generated_total", "counter", "Generated questions, by result.")
	s.Metrics.Describe("questions_build_info", "gauge", "Always 1; the version label is the running version.")
	s.Metrics.OnCollect(s.collect)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, map[string]string{"status": "ok"}, noStore)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.Bank.Index() == nil {
			writeError(w, http.StatusServiceUnavailable, "the questions haven't loaded yet")
			return
		}
		writeJSON(w, r, map[string]string{"status": "ready"}, noStore)
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = s.Metrics.WriteTo(w)
	})
	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, r, openAPI, "application/yaml; charset=utf-8", maxAgeCatalog)
	})
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("GET /v1/certificates", s.listCertificates)
	mux.HandleFunc("GET /v1/certificates/{id}", s.getCertificate)
	mux.HandleFunc("GET /v1/acs", s.listACS)
	mux.HandleFunc("GET /v1/acs/{code}", s.getACS)
	mux.HandleFunc("GET /v1/questions", s.listQuestions)
	mux.HandleFunc("GET /v1/questions/{id}", s.getQuestion)
	mux.HandleFunc("GET /v1/questions/{id}/answers", s.getAnswers)
	mux.HandleFunc("GET /v1/quiz", s.quiz)
	mux.HandleFunc("POST /v1/grade", s.grade)
	mux.HandleFunc("OPTIONS /v1/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, If-None-Match")
		w.Header().Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", notFound)
	return s.observe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Any website may use the public API: it has no sign-in or cookies.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		mux.ServeHTTP(w, r)
	}))
}

// AdminHandler returns the admin routes. They have no sign-in: whoever can
// reach the port may use them.
func (s *Server) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/v1/questions", s.adminList)
	mux.HandleFunc("POST /admin/v1/questions", s.adminCreate)
	mux.HandleFunc("GET /admin/v1/questions/{id}", s.adminGet)
	mux.HandleFunc("PUT /admin/v1/questions/{id}", s.adminEdit)
	mux.HandleFunc("POST /admin/v1/questions/{id}/publish", s.adminPublish)
	mux.HandleFunc("POST /admin/v1/questions/{id}/retire", s.adminRetire)
	mux.HandleFunc("POST /admin/v1/generate", s.adminGenerate)
	mux.HandleFunc("GET /admin/v1/coverage", s.adminCoverage)
	mux.HandleFunc("GET /admin/v1/export", s.adminExport)
	mux.HandleFunc("POST /admin/v1/import", s.adminImport)
	mux.HandleFunc("/", notFound)
	// Someone with a port-forward open also has a browser: don't let a web
	// page they visit use it.
	return s.observe(http.NewCrossOriginProtection().Handler(mux))
}

func notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "no such endpoint; see /openapi.yaml")
}

// observe counts requests and logs failures.
func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" || route == "/" {
			route = "unmatched"
		}
		s.Metrics.Add("questions_http_requests_total", 1, "route", route, "code", strconv.Itoa(rec.status))
		level := slog.LevelDebug
		if rec.status >= 500 && r.URL.Path != "/readyz" {
			level = slog.LevelError
		}
		s.Log.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "took", time.Since(start))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) collect(m *metrics.Registry) {
	m.Set("questions_build_info", 1, "version", s.Version)
	ix := s.Bank.Index()
	if ix == nil {
		return
	}
	for _, st := range []bank.Status{bank.Draft, bank.Published, bank.Retired} {
		for _, reviewed := range []bool{true, false} {
			n := len(ix.Find(bank.Filter{Status: st, Reviewed: &reviewed}))
			m.Set("questions_bank_questions", float64(n), "status", string(st), "reviewed", strconv.FormatBool(reviewed))
		}
	}
	m.Set("questions_bank_age_seconds", time.Since(s.Bank.Loaded()).Seconds())
}
