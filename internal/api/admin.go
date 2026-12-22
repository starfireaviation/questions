package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
	"github.com/starfireaviation/questions/internal/generate"
	"github.com/starfireaviation/questions/internal/live"
	"github.com/starfireaviation/questions/internal/store"
)

func (s *Server) adminList(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	p := s.params(r, "status", "certificate", "acs", "type", "reviewed", "limit", "offset")
	f := bank.Filter{Status: bank.Status(p.get("status")), Certificate: p.certificate(), Under: p.acs(), Types: p.types(), Reviewed: p.bool("reviewed")}
	if !slices.Contains([]bank.Status{"", bank.Draft, bank.Published, bank.Retired}, f.Status) {
		p.fail("status must be draft, published or retired, not %q", f.Status)
	}
	limit, offset := p.int("limit", defaultLimit, 1, maxLimit), p.int("offset", 0, 0, math.MaxInt32)
	if p.failed(w) {
		return
	}
	all := ix.Find(f)
	qs := page(all, limit, offset)
	if qs == nil {
		qs = []*bank.Question{}
	}
	writeJSON(w, r, map[string]any{"total": len(all), "limit": limit, "offset": offset, "questions": qs}, noStore)
}

func (s *Server) adminGet(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	q := ix.Get(r.PathValue("id"))
	if q == nil {
		writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
		return
	}
	writeJSON(w, r, q, noStore)
}

// questionInput is a question as a person writes it; the service puts the
// answers in order.
type questionInput struct {
	ACSCode     string    `json:"acsCode"`
	Text        string    `json:"text"`
	Correct     string    `json:"correct"`
	Wrong       [2]string `json:"wrong"`
	Explanation string    `json:"explanation"`
	Reference   string    `json:"reference"`
}

func (in questionInput) apply(q *bank.Question) {
	q.Text, q.Explanation, q.Reference = strings.TrimSpace(in.Text), strings.TrimSpace(in.Explanation), strings.TrimSpace(in.Reference)
	q.Answers = bank.Arrange(q.ID, in.Correct, in.Wrong)
}

func (s *Server) adminCreate(w http.ResponseWriter, r *http.Request) {
	var in questionInput
	if !readJSON(w, r, 64<<10, &in) {
		return
	}
	code := acs.Canonical(in.ACSCode)
	b := make([]byte, 4)
	_, _ = rand.Read(b) // never fails
	q := bank.Question{ID: code + "-m" + hex.EncodeToString(b), ACSCode: code, Status: bank.Draft, Source: "manual"}
	in.apply(&q)
	if err := q.Validate(s.Catalog); err != nil {
		writeError(w, http.StatusBadRequest, oneLine(err))
		return
	}
	if err := s.Bank.Store.Insert(r.Context(), []bank.Question{q}); err != nil {
		s.storeError(w, err)
		return
	}
	s.changed(w, r, http.StatusCreated, q.ID)
}

// errRejected wraps a reason to leave a question as it is.
type errRejected struct{ error }

func (s *Server) adminUpdate(w http.ResponseWriter, r *http.Request, change func(*bank.Question) error) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	id := r.PathValue("id")
	if q := ix.Get(id); q != nil {
		id = q.ID // as it is stored, whatever case was sent
	}
	_, err := s.Bank.Store.Update(r.Context(), id, func(q *bank.Question) error {
		if err := change(q); err != nil {
			return errRejected{err}
		}
		if err := q.Validate(s.Catalog); err != nil {
			return errRejected{err}
		}
		return nil
	})
	if err != nil {
		s.storeError(w, err)
		return
	}
	s.changed(w, r, http.StatusOK, id)
}

func (s *Server) adminEdit(w http.ResponseWriter, r *http.Request) {
	var in questionInput
	if !readJSON(w, r, 64<<10, &in) {
		return
	}
	s.adminUpdate(w, r, func(q *bank.Question) error {
		if in.ACSCode != "" && acs.Canonical(in.ACSCode) != q.ACSCode {
			return errors.New("a question's acsCode can't be changed: retire it and create another")
		}
		in.apply(q)
		q.ReviewedBy = "" // what was reviewed is not what it says now
		return nil
	})
}

func (s *Server) adminPublish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ReviewedBy string `json:"reviewedBy"`
	}
	if !readJSON(w, r, 4<<10, &in) {
		return
	}
	by := strings.TrimSpace(in.ReviewedBy)
	if by == "" || len(by) > 200 {
		writeError(w, http.StatusBadRequest, "reviewedBy must name who checked the question")
		return
	}
	s.adminUpdate(w, r, func(q *bank.Question) error {
		q.Status, q.ReviewedBy = bank.Published, by
		return nil
	})
}

func (s *Server) adminRetire(w http.ResponseWriter, r *http.Request) {
	s.adminUpdate(w, r, func(q *bank.Question) error {
		q.Status = bank.Retired
		return nil
	})
}

func (s *Server) adminGenerate(w http.ResponseWriter, r *http.Request) {
	if s.ready(w) == nil {
		return
	}
	if s.Generator == nil {
		writeError(w, http.StatusServiceUnavailable, "generation is off: ANTHROPIC_API_KEY is not set")
		return
	}
	var in struct {
		Code  string `json:"code"`
		Count int    `json:"count"`
	}
	if !readJSON(w, r, 4<<10, &in) {
		return
	}
	if in.Count < 1 || in.Count > generate.MaxPerCall {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("count must be from 1 to %d", generate.MaxPerCall))
		return
	}
	res, err := s.Bank.Generate(r.Context(), s.Generator, in.Code, in.Count)
	switch {
	case errors.Is(err, live.ErrElement):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		s.Log.Error("generating questions", "code", in.Code, "error", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.Metrics.Add("questions_generated_total", float64(len(res.Questions)), "result", "kept")
	s.Metrics.Add("questions_generated_total", float64(len(res.Rejected)), "result", "rejected")
	writeJSON(w, r, res, noStore)
}

func (s *Server) adminCoverage(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	p := s.params(r, "certificate", "acs", "type")
	cert, under, types := p.certificate(), p.acs(), p.types()
	if cert == "" && len(p.errs) == 0 {
		p.fail("certificate is required")
	}
	if p.failed(w) {
		return
	}
	if len(types) == 0 {
		types = []string{"K", "R"}
	}
	type task struct {
		Code     string   `json:"code"`
		Title    string   `json:"title"`
		Elements int      `json:"elements"`
		Covered  int      `json:"covered"`
		Missing  []string `json:"missing"`
	}
	has := map[string]bool{}
	for _, q := range ix.Find(bank.Filter{Certificate: cert, Status: bank.Published}) {
		has[q.ACSCode] = true
	}
	tasks, byCode := []*task{}, map[string]*task{}
	elements, covered := 0, 0
	for _, e := range Wanted(s.Catalog.Certificate(cert), under, types) {
		t := byCode[e.Task.Code]
		if t == nil {
			t = &task{Code: e.Task.Code, Title: e.Task.Title, Missing: []string{}}
			byCode[e.Task.Code] = t
			tasks = append(tasks, t)
		}
		t.Elements++
		elements++
		if has[e.Code] {
			t.Covered++
			covered++
		} else {
			t.Missing = append(t.Missing, e.Code)
		}
	}
	writeJSON(w, r, map[string]any{"certificate": cert, "types": types, "elements": elements, "covered": covered, "tasks": tasks}, noStore)
}

// Wanted returns a certificate's elements that should have questions: those
// of the given types at or below any of the given codes, leaving out ones that
// only introduce a list of parts.
func Wanted(c *acs.Certificate, under, types []string) []*acs.Element {
	var out []*acs.Element
	for _, e := range c.Elements() {
		if e.HasChildren || !slices.Contains(types, e.Type) ||
			len(under) > 0 && !slices.ContainsFunc(under, func(u string) bool { return acs.Under(e.Code, u) }) {
			continue
		}
		out = append(out, e)
	}
	return out
}

type exportBody struct {
	Questions []bank.Question `json:"questions"`
}

func (s *Server) adminExport(w http.ResponseWriter, r *http.Request) {
	qs, err := s.Bank.Store.All(r.Context())
	if err != nil {
		s.storeError(w, err)
		return
	}
	slices.SortFunc(qs, func(a, b bank.Question) int { return strings.Compare(a.ID, b.ID) })
	w.Header().Set("Content-Disposition", `attachment; filename="questions.json"`)
	writeJSON(w, r, exportBody{qs}, noStore)
}

// adminImport puts back an export: it adds what is missing and overwrites what
// is there. Questions not in the export are left alone.
func (s *Server) adminImport(w http.ResponseWriter, r *http.Request) {
	var in exportBody
	if !readJSON(w, r, 64<<20, &in) {
		return
	}
	seen := map[string]bool{}
	for _, q := range in.Questions {
		if err := q.Validate(s.Catalog); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s: %s", q.ID, oneLine(err)))
			return
		}
		if seen[q.ID] {
			writeError(w, http.StatusBadRequest, q.ID+" is there twice")
			return
		}
		seen[q.ID] = true
	}
	var missing []bank.Question
	updated, unchanged := 0, 0
	errSame := errors.New("already the same")
	for _, q := range in.Questions {
		_, err := s.Bank.Store.Update(r.Context(), q.ID, func(old *bank.Question) error {
			created := old.CreatedAt
			q.CreatedAt, q.UpdatedAt = old.CreatedAt, old.UpdatedAt
			if reflect.DeepEqual(q, *old) {
				return errSame // writing it would mark a starter question as edited
			}
			*old = q
			old.CreatedAt = created
			return nil
		})
		switch {
		case errors.Is(err, store.ErrNotFound):
			missing = append(missing, q)
		case errors.Is(err, errSame):
			unchanged++
		case err != nil:
			s.storeError(w, err)
			return
		default:
			updated++
		}
	}
	if len(missing) > 0 {
		if err := s.Bank.Store.Insert(r.Context(), missing); err != nil {
			s.storeError(w, err)
			return
		}
	}
	if err := s.Bank.Refresh(r.Context()); err != nil {
		s.storeError(w, err)
		return
	}
	writeJSON(w, r, map[string]int{"added": len(missing), "updated": updated, "unchanged": unchanged}, noStore)
}

// changed rereads the questions, so this replica serves the change at once,
// and answers with the question as it is now.
func (s *Server) changed(w http.ResponseWriter, r *http.Request, status int, id string) {
	if err := s.Bank.Refresh(r.Context()); err != nil {
		s.storeError(w, err)
		return
	}
	if status == http.StatusCreated {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", "/admin/v1/questions/"+id)
		w.WriteHeader(status)
	}
	writeJSON(w, r, s.Bank.Index().Get(id), noStore)
}

func (s *Server) storeError(w http.ResponseWriter, err error) {
	var rejected errRejected
	switch {
	case errors.As(err, &rejected):
		writeError(w, http.StatusBadRequest, oneLine(rejected.error))
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, err.Error())
	default:
		s.Log.Error("the database failed", "error", err)
		writeError(w, http.StatusInternalServerError, "the database can't be reached or refused the change; see the log")
	}
}

func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", "; ") }
