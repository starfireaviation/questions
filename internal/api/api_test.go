package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
	"github.com/starfireaviation/questions/internal/generate"
	"github.com/starfireaviation/questions/internal/live"
	"github.com/starfireaviation/questions/internal/metrics"
	"github.com/starfireaviation/questions/internal/store"
)

type fixture struct {
	t             *testing.T
	s             *Server
	public, admin http.Handler
}

func setup(t *testing.T) *fixture {
	t.Helper()
	cat, err := acs.Load()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := bank.Seed(cat)
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewMemory()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := &live.Bank{Catalog: cat, Store: st, Log: log}
	if err := errors.Join(st.Seed(context.Background(), seed), b.Refresh(context.Background())); err != nil {
		t.Fatal(err)
	}
	s := &Server{Catalog: cat, Bank: b, Metrics: metrics.New(), Version: "test", Log: log}
	return &fixture{t, s, s.Handler(), s.AdminHandler()}
}

func (f *fixture) do(h http.Handler, method, url, body string, want int) map[string]any {
	f.t.Helper()
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s: %d, want %d: %s", method, url, w.Code, want, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		f.t.Fatalf("%s %s: %v: %s", method, url, err, w.Body)
	}
	return out
}

func (f *fixture) get(url string, want int) map[string]any {
	f.t.Helper()
	return f.do(f.public, "GET", url, "", want)
}

func TestCatalog(t *testing.T) {
	f := setup(t)
	if n := len(f.get("/v1/certificates", 200)["certificates"].([]any)); n != 8 {
		t.Errorf("%d certificates, want 8", n)
	}
	c := f.get("/v1/certificates/pvt", 200)
	if c["id"] != "private" || c["questions"].(float64) != 63 {
		t.Errorf("certificate: %v %v", c["id"], c["questions"])
	}
	sum := 0.0
	for _, a := range c["areas"].([]any) {
		sum += a.(map[string]any)["questions"].(float64)
	}
	if sum != 63 {
		t.Errorf("the areas have %v questions, want 63", sum)
	}
	for code, level := range map[string]string{"pa.i": "area", "PA.I.C": "task", "pa.i.c.k2A": "element"} {
		if got := f.get("/v1/acs/"+code, 200)["level"]; got != level {
			t.Errorf("%s is a %v, want %s", code, got, level)
		}
	}
	f.get("/v1/acs/PA.I.Z", 404)
	f.get("/v1/certificates/astronaut", 404)
	all := f.get("/v1/acs?certificate=private&acs=PA.I.A&type=K&limit=2", 200)
	if len(all["elements"].([]any)) != 2 || all["total"].(float64) <= 2 {
		t.Errorf("elements: %v", all)
	}
	if n := f.get("/v1/acs?q=wake+turbulence", 200)["total"].(float64); n == 0 {
		t.Error("the text search finds nothing")
	}
}

func TestQuestionsHideAnswers(t *testing.T) {
	f := setup(t)
	for _, url := range []string{"/v1/questions?limit=500", "/v1/questions/PA.I.A.K1-01", "/v1/quiz?count=100"} {
		b, _ := json.Marshal(f.get(url, 200))
		for _, leak := range []string{`"correct`, `"explanation"`, `"reference"`} {
			if strings.Contains(string(b), leak) {
				t.Errorf("%s gives away %q", url, leak)
			}
		}
	}
	if q := f.get("/v1/questions/pa.i.a.k1-01?answers=true", 200); q["correctChoice"] == nil || q["reviewed"] != false {
		t.Errorf("question with answers: %v", q)
	}
	if a := f.get("/v1/questions/PA.I.A.K1-01/answers", 200); len(a["answers"].([]any)) != 3 {
		t.Errorf("answers: %v", a)
	}
	past := f.get("/v1/questions?offset=1000000", 200)
	if past["questions"] == nil || past["total"].(float64) != 87 {
		t.Errorf("a page past the end: %v", past)
	}
	f.get("/v1/questions?reviewed=maybe", 400)
	f.get("/v1/questions?certificat=private", 400)
	f.get("/v1/questions?limit=0", 400)
}

func TestQuizAndGrade(t *testing.T) {
	f := setup(t)
	first, _ := json.Marshal(f.get("/v1/quiz?certificate=private&count=10&seed=7", 200))
	again, _ := json.Marshal(f.get("/v1/quiz?certificate=private&count=10&seed=7", 200))
	if string(first) != string(again) {
		t.Error("the same seed gives another quiz")
	}
	f.get("/v1/quiz?certificate=mechanic", 404)

	quiz := f.get("/v1/quiz?certificate=private&count=10", 200)["questions"].([]any)
	var answers []string
	for i, q := range quiz {
		id := q.(map[string]any)["id"].(string)
		choice := f.s.Bank.Index().Get(id).Correct()
		if i < 3 { // three wrong of ten: exactly the passing score
			choice = map[string]string{"A": "B", "B": "C", "C": ""}[choice]
		}
		answers = append(answers, `{"id":"`+id+`","choice":"`+strings.ToLower(choice)+`"}`)
	}
	g := f.do(f.public, "POST", "/v1/grade", `{"answers":[`+strings.Join(answers, ",")+`]}`, 200)
	if g["correct"].(float64) != 7 || g["percent"].(float64) != 70 || g["passed"] != true || len(g["weakTasks"].([]any)) == 0 {
		t.Errorf("grade: %v", g)
	}
	for body, want := range map[string]int{
		`{"answers":[]}`: 400,
		`{"answers":[{"id":"nope","choice":"A"}]}`:                                                    400,
		`{"answers":[{"id":"PA.I.A.K1-01","choice":"D"}]}`:                                            400,
		`{"answers":[{"id":"PA.I.A.K1-01","choice":"A"},{"id":"pa.i.a.k1-01","choice":"B"}]}`:         400,
		`{"answers":[{"id":"PA.I.A.K1-01","choice":"A"}]} extra`:                                      400,
		`{"answers":[{"id":"PA.I.A.K1-01","choice":"A","pad":"` + strings.Repeat("x", 70000) + `"}]}`: 413,
	} {
		f.do(f.public, "POST", "/v1/grade", body, want)
	}
	r := httptest.NewRequest("POST", "/v1/grade", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	f.public.ServeHTTP(w, r)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("no content type: %d, want 415", w.Code)
	}
}

func TestCaching(t *testing.T) {
	f := setup(t)
	ask := func(url, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", url, nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		f.public.ServeHTTP(w, r)
		return w
	}
	w := ask("/v1/questions", "")
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("ETag") == "" {
		t.Errorf("headers: %v", w.Header())
	}
	if again := ask("/v1/questions", w.Header().Get("ETag")); again.Code != 304 || again.Body.Len() != 0 {
		t.Errorf("same ETag: %d with %d bytes", again.Code, again.Body.Len())
	}
	if cc := ask("/v1/quiz", "").Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("a random quiz is cached: %q", cc)
	}
}

const newQuestion = `{"acsCode":"pa.i.a.k1","text":"T?","correct":"yes","wrong":["no","maybe"],"explanation":"E","reference":"14 CFR 61.57"}`

func TestAdminLifecycle(t *testing.T) {
	f := setup(t)
	q := f.do(f.admin, "POST", "/admin/v1/questions", newQuestion, 201)
	id := q["id"].(string)
	if q["status"] != "draft" || !strings.HasPrefix(id, "PA.I.A.K1-m") {
		t.Fatalf("created: %v", q)
	}
	path := "/admin/v1/questions/" + id
	grade := `{"answers":[{"id":"` + id + `","choice":"A"}]}`
	f.get("/v1/questions/"+id, 404) // drafts aren't public
	f.do(f.public, "POST", "/v1/grade", grade, 400)

	f.do(f.admin, "POST", path+"/publish", `{"reviewedBy":" "}`, 400)
	f.do(f.admin, "POST", path+"/publish", `{"reviewedBy":"CFI"}`, 200)
	if q := f.get("/v1/questions/"+id, 200); q["reviewed"] != true {
		t.Errorf("published: %v", q)
	}
	if n := f.get("/v1/questions?reviewed=true", 200)["total"].(float64); n != 1 {
		t.Errorf("%v reviewed questions, want 1", n)
	}

	f.do(f.admin, "PUT", path, strings.Replace(newQuestion, "T?", "Changed?", 1), 200)
	if q := f.get("/v1/questions/"+id, 200); q["reviewed"] != false || q["text"] != "Changed?" {
		t.Errorf("an edit must clear the review: %v", q)
	}
	f.do(f.admin, "PUT", path, strings.Replace(newQuestion, "k1", "k2", 1), 400)
	f.do(f.admin, "PUT", path, strings.Replace(newQuestion, "maybe", "NO", 1), 400)

	f.do(f.admin, "POST", path+"/retire", "", 200)
	if n := f.get("/v1/questions?acs=PA.I.A.K1", 200)["total"].(float64); n != 2 {
		t.Errorf("%v questions listed after retiring, want the 2 starters", n)
	}
	if q := f.get("/v1/questions/"+id, 200); q["retired"] != true {
		t.Errorf("retired: %v", q)
	}
	f.do(f.public, "POST", "/v1/grade", grade, 200)
	f.do(f.admin, "POST", "/admin/v1/questions/nope/retire", "", 404)
	f.do(f.admin, "GET", "/admin/v1/questions?status=odd", "", 400)
	if n := f.do(f.admin, "GET", "/admin/v1/questions?status=retired", "", 200)["total"].(float64); n != 1 {
		t.Errorf("%v retired, want 1", n)
	}
}

func TestAdminIsNotPublic(t *testing.T) {
	f := setup(t)
	f.get("/admin/v1/questions", 404)
	f.do(f.public, "POST", "/admin/v1/questions", newQuestion, 404)
	r := httptest.NewRequest("POST", "/admin/v1/questions/PA.I.A.K1-01/retire", nil)
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	f.admin.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("another site's page can use the admin API: %d", w.Code)
	}
}

func TestExportImport(t *testing.T) {
	f := setup(t)
	f.do(f.admin, "POST", "/admin/v1/questions", newQuestion, 201)
	f.do(f.admin, "POST", "/admin/v1/questions/PA.I.A.K1-01/publish", `{"reviewedBy":"CFI"}`, 200)
	export, _ := json.Marshal(f.do(f.admin, "GET", "/admin/v1/export", "", 200))

	other := setup(t)
	got := other.do(other.admin, "POST", "/admin/v1/import", string(export), 200)
	if got["added"].(float64) != 1 || got["updated"].(float64) != 1 || got["unchanged"].(float64) != 86 {
		t.Errorf("import: %v", got)
	}
	if q := other.get("/v1/questions/PA.I.A.K1-01", 200); q["reviewed"] != true {
		t.Error("the review was lost")
	}
}

type fakeAsker struct{ err error }

func (fakeAsker) Model() string { return "fake" }
func (a fakeAsker) Ask(_ context.Context, _, user string, _ map[string]any, out any) error {
	if a.err != nil {
		return a.err
	}
	answer := `{"questions":[{"question":"Q?","correct_answer":"right","wrong_answer_1":"x","wrong_answer_2":"y","explanation":"E","reference":"R"}]}`
	if m := regexp.MustCompile(`([ABC])\. right`).FindStringSubmatch(user); m != nil {
		answer = `{"choice":"` + m[1] + `","sound":true,"reason":""}`
	}
	return json.Unmarshal([]byte(answer), out)
}

func TestGenerate(t *testing.T) {
	f := setup(t)
	f.do(f.admin, "POST", "/admin/v1/generate", `{"code":"PA.I.A.K1","count":1}`, 503)
	f.s.Generator = &generate.Generator{Catalog: f.s.Catalog, Asker: fakeAsker{}}
	res := f.do(f.admin, "POST", "/admin/v1/generate", `{"code":"PA.I.C.K2a","count":1}`, 200)
	id := res["questions"].([]any)[0].(map[string]any)["id"].(string)
	f.do(f.admin, "GET", "/admin/v1/questions/"+id, "", 200)
	f.get("/v1/questions/"+id, 404)
	f.do(f.admin, "POST", "/admin/v1/generate", `{"code":"PA.I.C.K2","count":1}`, 400) // only introduces its parts
	f.do(f.admin, "POST", "/admin/v1/generate", `{"code":"PA.I.A.K1","count":6}`, 400)
	f.s.Generator.Asker = fakeAsker{errors.New("down")}
	f.do(f.admin, "POST", "/admin/v1/generate", `{"code":"PA.I.A.K1","count":1}`, 502)
}

func TestCoverage(t *testing.T) {
	f := setup(t)
	c := f.do(f.admin, "GET", "/admin/v1/coverage?certificate=private", "", 200)
	if n := c["covered"].(float64); n < 40 || n >= c["elements"].(float64) {
		t.Errorf("coverage: %v of %v", n, c["elements"])
	}
	f.do(f.admin, "GET", "/admin/v1/coverage", "", 400)
}

func TestNotLoaded(t *testing.T) {
	f := setup(t)
	f.s.Bank = &live.Bank{Catalog: f.s.Catalog, Store: store.NewMemory(), Log: f.s.Log}
	f.get("/readyz", 503)
	f.get("/healthz", 200)
	f.get("/v1/questions", 503)
}

// TestOpenAPI checks that the public routes and the description list the same
// paths.
func TestOpenAPI(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, m := range regexp.MustCompile(`"(?:GET|POST) (/v1/[^"]*|/healthz)"`).FindAllStringSubmatch(string(src), -1) {
		routes[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^  (/\S+):$`).FindAllStringSubmatch(string(openAPI), -1) {
		if !routes[m[1]] {
			t.Errorf("openapi.yaml has %s, which isn't a route", m[1])
		}
		delete(routes, m[1])
	}
	for r := range routes {
		t.Errorf("openapi.yaml lacks %s", r)
	}
}
