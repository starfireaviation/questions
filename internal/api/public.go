package api

import (
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
)

const (
	defaultLimit = 50
	maxLimit     = 500
	defaultQuiz  = 10
	maxQuiz      = 100
	maxGrade     = 200
	passingScore = 70
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]any{
		"service": "Starfire Aviation questions",
		"version": s.Version,
		"docs":    "https://github.com/starfireaviation/questions/blob/main/docs/api.md",
		"openapi": "openapi.yaml",
		"endpoints": []string{
			"v1/certificates", "v1/certificates/{id}", "v1/acs", "v1/acs/{code}", "v1/questions",
			"v1/questions/{id}", "v1/questions/{id}/answers", "v1/quiz", "v1/grade", "v1/status",
		},
	}, maxAgeQuestions)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	type counts struct {
		Published int `json:"published"`
		Reviewed  int `json:"reviewed"`
	}
	out := struct {
		Version      string    `json:"version"`
		Questions    counts    `json:"questions"`
		LoadedAt     time.Time `json:"loadedAt"`
		Certificates int       `json:"certificates"`
	}{Version: s.Version, LoadedAt: s.Bank.Loaded().UTC(), Certificates: len(s.Catalog.Certificates)}
	yes := true
	if ix := s.Bank.Index(); ix != nil {
		out.Questions.Published = len(ix.Find(bank.Filter{Status: bank.Published}))
		out.Questions.Reviewed = len(ix.Find(bank.Filter{Status: bank.Published, Reviewed: &yes}))
	}
	writeJSON(w, r, out, noStore)
}

// ready returns the questions, or answers 503 when there are none yet.
func (s *Server) ready(w http.ResponseWriter) *bank.Index {
	ix := s.Bank.Index()
	if ix == nil {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "the questions haven't loaded yet")
	}
	return ix
}

type certificateView struct {
	*acs.Certificate
	Elements  int `json:"elements"`
	Questions int `json:"questions"`
}

func certView(c *acs.Certificate, ix *bank.Index) certificateView {
	return certificateView{c, len(c.Elements()), len(ix.Find(bank.Filter{Certificate: c.ID, Status: bank.Published}))}
}

func (s *Server) listCertificates(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	out := []certificateView{}
	for _, c := range s.Catalog.Certificates {
		out = append(out, certView(c, ix))
	}
	writeJSON(w, r, map[string]any{"certificates": out}, maxAgeQuestions)
}

type taskView struct {
	*acs.Task
	Elements  int `json:"elements"`
	Questions int `json:"questions"`
}

type areaView struct {
	*acs.Area
	Questions int        `json:"questions"`
	Tasks     []taskView `json:"tasks"`
}

func (s *Server) getCertificate(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	c := s.Catalog.Certificate(r.PathValue("id"))
	if c == nil {
		writeError(w, http.StatusNotFound, s.noCertificate(r.PathValue("id")))
		return
	}
	perTask := map[string]int{}
	for _, q := range ix.Find(bank.Filter{Certificate: c.ID, Status: bank.Published}) {
		perTask[s.Catalog.Element(q.ACSCode).Task.Code]++
	}
	areas := []areaView{}
	for _, a := range c.Areas {
		av := areaView{Area: a, Tasks: []taskView{}}
		for _, t := range a.Tasks {
			av.Tasks = append(av.Tasks, taskView{t, len(t.Elements), perTask[t.Code]})
			av.Questions += perTask[t.Code]
		}
		areas = append(areas, av)
	}
	writeJSON(w, r, struct {
		certificateView
		Areas []areaView `json:"areas"`
	}{certView(c, ix), areas}, maxAgeQuestions)
}

func (s *Server) noCertificate(id string) string {
	var ids []string
	for _, c := range s.Catalog.Certificates {
		ids = append(ids, c.ID)
	}
	return fmt.Sprintf("no certificate %q; there are %s", id, strings.Join(ids, ", "))
}

type titled struct {
	Code       string `json:"code"`
	Title      string `json:"title"`
	References string `json:"references,omitempty"`
}

type elementView struct {
	*acs.Element
	Area titled `json:"area"`
	Task titled `json:"task"`
}

func viewElement(e *acs.Element) elementView {
	return elementView{e, titled{Code: e.Area.Code, Title: e.Area.Title}, titled{e.Task.Code, e.Task.Title, e.Task.References}}
}

func (s *Server) listACS(w http.ResponseWriter, r *http.Request) {
	p := s.params(r, "certificate", "acs", "type", "q", "limit", "offset")
	cert, under, types := p.certificate(), p.acs(), p.types()
	text := strings.ToLower(strings.TrimSpace(p.get("q")))
	limit, offset := p.int("limit", defaultLimit, 1, maxLimit), p.int("offset", 0, 0, math.MaxInt32)
	if p.failed(w) {
		return
	}
	seen := map[string]bool{} // some elements are in two certificates' ACS
	all := []elementView{}
	for _, c := range s.Catalog.Certificates {
		if cert != "" && c.ID != cert {
			continue
		}
		for _, e := range c.Elements() {
			if seen[e.Code] ||
				len(types) > 0 && !slices.Contains(types, e.Type) ||
				len(under) > 0 && !slices.ContainsFunc(under, func(u string) bool { return acs.Under(e.Code, u) }) ||
				text != "" && !strings.Contains(strings.ToLower(e.Text+" "+e.Task.Title), text) {
				continue
			}
			seen[e.Code] = true
			all = append(all, viewElement(e))
		}
	}
	writeJSON(w, r, map[string]any{"total": len(all), "limit": limit, "offset": offset, "elements": page(all, limit, offset)}, maxAgeCatalog)
}

// getACS answers for an element, a task or an area: whatever the code names.
func (s *Server) getACS(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	code := acs.Canonical(r.PathValue("code"))
	questions := func() []string {
		ids := []string{}
		for _, q := range ix.Find(bank.Filter{Under: []string{code}, Status: bank.Published}) {
			ids = append(ids, q.ID)
		}
		return ids
	}
	if e := s.Catalog.Element(code); e != nil {
		writeJSON(w, r, struct {
			Level string `json:"level"`
			elementView
			Questions []string `json:"questions"`
		}{"element", viewElement(e), questions()}, maxAgeQuestions)
		return
	}
	for _, c := range s.Catalog.Certificates {
		for _, a := range c.Areas {
			if a.Code == code {
				tasks := []titled{}
				for _, t := range a.Tasks {
					tasks = append(tasks, titled{t.Code, t.Title, t.References})
				}
				writeJSON(w, r, struct {
					Level string `json:"level"`
					titled
					Tasks     []titled `json:"tasks"`
					Questions []string `json:"questions"`
				}{"area", titled{Code: a.Code, Title: a.Title}, tasks, questions()}, maxAgeQuestions)
				return
			}
			for _, t := range a.Tasks {
				if t.Code == code {
					writeJSON(w, r, struct {
						Level string `json:"level"`
						titled
						Area      titled         `json:"area"`
						Elements  []*acs.Element `json:"elements"`
						Questions []string       `json:"questions"`
					}{"task", titled{t.Code, t.Title, t.References}, titled{Code: a.Code, Title: a.Title}, t.Elements, questions()}, maxAgeQuestions)
					return
				}
			}
		}
	}
	writeError(w, http.StatusNotFound, fmt.Sprintf("no ACS code %q", r.PathValue("code")))
}

type choiceView struct {
	Choice string `json:"choice"`
	Text   string `json:"text"`
}

type solution struct {
	CorrectChoice string `json:"correctChoice"`
	Explanation   string `json:"explanation"`
	Reference     string `json:"reference"`
}

type questionView struct {
	ID           string       `json:"id"`
	ACSCode      string       `json:"acsCode"`
	Type         string       `json:"type"`
	Task         string       `json:"task"`
	Certificates []string     `json:"certificates"`
	Text         string       `json:"text"`
	Choices      []choiceView `json:"choices"`
	// Reviewed is whether a person has checked the question.
	Reviewed bool `json:"reviewed"`
	Retired  bool `json:"retired,omitempty"`
	*solution
}

func solve(q *bank.Question) *solution { return &solution{q.Correct(), q.Explanation, q.Reference} }

func (s *Server) viewQuestion(q *bank.Question, answers bool) questionView {
	e := s.Catalog.Element(q.ACSCode)
	v := questionView{
		ID: q.ID, ACSCode: e.Code, Type: e.Type, Task: e.Task.Title, Certificates: e.Certificates,
		Text: q.Text, Reviewed: q.ReviewedBy != "", Retired: q.Status == bank.Retired,
	}
	for _, a := range q.Answers {
		v.Choices = append(v.Choices, choiceView{a.Choice, a.Text})
	}
	if answers {
		v.solution = solve(q)
	}
	return v
}

func (s *Server) viewQuestions(qs []*bank.Question, answers bool) []questionView {
	out := []questionView{}
	for _, q := range qs {
		out = append(out, s.viewQuestion(q, answers))
	}
	return out
}

func (s *Server) listQuestions(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	p := s.params(r, "certificate", "acs", "type", "reviewed", "answers", "limit", "offset")
	f := bank.Filter{Certificate: p.certificate(), Under: p.acs(), Types: p.types(), Reviewed: p.bool("reviewed"), Status: bank.Published}
	answers := p.bool("answers")
	limit, offset := p.int("limit", defaultLimit, 1, maxLimit), p.int("offset", 0, 0, math.MaxInt32)
	if p.failed(w) {
		return
	}
	all := ix.Find(f)
	writeJSON(w, r, map[string]any{
		"total": len(all), "limit": limit, "offset": offset,
		"questions": s.viewQuestions(page(all, limit, offset), answers != nil && *answers),
	}, maxAgeQuestions)
}

// question finds the one named in the path, or answers 404. Drafts are only
// for the admin API.
func (s *Server) question(w http.ResponseWriter, r *http.Request) *bank.Question {
	ix := s.ready(w)
	if ix == nil {
		return nil
	}
	q := ix.Get(r.PathValue("id"))
	if q == nil || q.Status == bank.Draft {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no question %q", r.PathValue("id")))
		return nil
	}
	return q
}

func (s *Server) getQuestion(w http.ResponseWriter, r *http.Request) {
	p := s.params(r, "answers")
	answers := p.bool("answers")
	if p.failed(w) {
		return
	}
	if q := s.question(w, r); q != nil {
		writeJSON(w, r, s.viewQuestion(q, answers != nil && *answers), maxAgeQuestions)
	}
}

func (s *Server) getAnswers(w http.ResponseWriter, r *http.Request) {
	q := s.question(w, r)
	if q == nil {
		return
	}
	writeJSON(w, r, struct {
		ID      string        `json:"id"`
		Answers []bank.Answer `json:"answers"`
		*solution
	}{q.ID, q.Answers, solve(q)}, maxAgeQuestions)
}

func (s *Server) quiz(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	p := s.params(r, "certificate", "acs", "type", "reviewed", "count", "seed")
	f := bank.Filter{Certificate: p.certificate(), Under: p.acs(), Types: p.types(), Reviewed: p.bool("reviewed"), Status: bank.Published}
	count := p.int("count", defaultQuiz, 1, maxQuiz)
	maxAge := noStore
	seed := int(rand.Uint32() >> 1)
	if p.get("seed") != "" {
		seed, maxAge = p.int("seed", 0, 0, math.MaxInt32), maxAgeQuestions
	}
	if p.failed(w) {
		return
	}
	qs := ix.Pick(ix.Find(f), count, uint64(seed))
	if len(qs) == 0 {
		writeError(w, http.StatusNotFound, "there are no questions for that yet")
		return
	}
	writeJSON(w, r, map[string]any{"seed": seed, "count": len(qs), "questions": s.viewQuestions(qs, false)}, maxAge)
}

func (s *Server) grade(w http.ResponseWriter, r *http.Request) {
	ix := s.ready(w)
	if ix == nil {
		return
	}
	var in struct {
		Answers []struct {
			ID     string `json:"id"`
			Choice string `json:"choice"`
		} `json:"answers"`
	}
	if !readJSON(w, r, 64<<10, &in) {
		return
	}
	if len(in.Answers) == 0 || len(in.Answers) > maxGrade {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("send from 1 to %d answers", maxGrade))
		return
	}
	type result struct {
		ID      string `json:"id"`
		ACSCode string `json:"acsCode"`
		Choice  string `json:"choice"`
		Correct bool   `json:"correct"`
		*solution
	}
	type weak struct {
		Code   string `json:"code"`
		Title  string `json:"title"`
		Missed int    `json:"missed"`
		Asked  int    `json:"asked"`
	}
	results, seen := []result{}, map[string]bool{}
	tasks, order := map[string]*weak{}, []string{}
	correct := 0
	for i, a := range in.Answers {
		q := ix.Get(a.ID)
		choice := strings.ToUpper(strings.TrimSpace(a.Choice))
		switch {
		case q == nil || q.Status == bank.Draft:
			writeError(w, http.StatusBadRequest, fmt.Sprintf("answer %d: no question %q", i+1, a.ID))
			return
		case seen[q.ID]:
			writeError(w, http.StatusBadRequest, fmt.Sprintf("answer %d: %s is answered twice", i+1, q.ID))
			return
		case choice != "" && choice != "A" && choice != "B" && choice != "C":
			writeError(w, http.StatusBadRequest, fmt.Sprintf(`answer %d: choice must be A, B or C, or "" for no answer`, i+1))
			return
		}
		seen[q.ID] = true
		e := s.Catalog.Element(q.ACSCode)
		t := tasks[e.Task.Code]
		if t == nil {
			t = &weak{Code: e.Task.Code, Title: e.Task.Title}
			tasks[e.Task.Code] = t
			order = append(order, e.Task.Code)
		}
		t.Asked++
		ok := choice == q.Correct()
		if ok {
			correct++
		} else {
			t.Missed++
		}
		results = append(results, result{q.ID, q.ACSCode, choice, ok, solve(q)})
	}
	weakest := []weak{}
	for _, c := range order {
		if tasks[c].Missed > 0 {
			weakest = append(weakest, *tasks[c])
		}
	}
	slices.SortStableFunc(weakest, func(a, b weak) int { return b.Missed - a.Missed })
	s.Metrics.Add("questions_graded_total", float64(correct), "result", "correct")
	s.Metrics.Add("questions_graded_total", float64(len(results)-correct), "result", "wrong")
	writeJSON(w, r, map[string]any{
		"total": len(results), "correct": correct,
		"percent": math.Floor(1000*float64(correct)/float64(len(results))) / 10,
		"passed":  100*correct >= passingScore*len(results),
		"results": results, "weakTasks": weakest,
	}, noStore)
}

func page[T any](all []T, limit, offset int) []T {
	start := min(offset, len(all))
	return all[start:min(start+limit, len(all))]
}

// params reads the query string, collecting what is wrong with it. A name it
// doesn't know is an error, so a misspelled filter isn't silently ignored.
type params struct {
	s    *Server
	v    url.Values
	errs []string
}

func (s *Server) params(r *http.Request, known ...string) *params {
	p := &params{s: s, v: r.URL.Query()}
	for k := range p.v {
		if !slices.Contains(known, k) {
			p.fail("there is no parameter %q; there are %s", k, strings.Join(known, ", "))
		}
	}
	return p
}

func (p *params) fail(format string, a ...any) { p.errs = append(p.errs, fmt.Sprintf(format, a...)) }

func (p *params) failed(w http.ResponseWriter) bool {
	if len(p.errs) == 0 {
		return false
	}
	slices.Sort(p.errs)
	writeError(w, http.StatusBadRequest, strings.Join(p.errs, "; "))
	return true
}

func (p *params) get(k string) string { return p.v.Get(k) }

// list reads a parameter that may be repeated or hold commas.
func (p *params) list(k string) []string {
	var out []string
	for _, v := range p.v[k] {
		for x := range strings.SplitSeq(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
	}
	return out
}

func (p *params) certificate() string {
	v := p.get("certificate")
	if v == "" {
		return ""
	}
	c := p.s.Catalog.Certificate(v)
	if c == nil {
		p.fail("%s", p.s.noCertificate(v))
		return ""
	}
	return c.ID
}

func (p *params) acs() []string {
	var out []string
	for _, c := range p.list("acs") {
		out = append(out, acs.Canonical(c))
	}
	return out
}

func (p *params) types() []string {
	var out []string
	for _, t := range p.list("type") {
		t = strings.ToUpper(t)
		if t != "K" && t != "R" && t != "S" {
			p.fail("type must be K, R or S, not %q", t)
		}
		out = append(out, t)
	}
	return out
}

func (p *params) bool(k string) *bool {
	v := p.get(k)
	if v == "" {
		return nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		p.fail("%s must be true or false, not %q", k, v)
	}
	return &b
}

func (p *params) int(k string, def, low, high int) int {
	v := p.get(k)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < low || n > high {
		p.fail("%s must be a whole number from %d to %d, not %q", k, low, high, v)
		return def
	}
	return n
}
