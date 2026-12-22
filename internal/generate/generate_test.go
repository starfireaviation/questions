package generate

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
)

// fakeClaude answers like the Messages API: the first request gets three
// questions, and later ones a check of the question in the request.
func fakeClaude(t *testing.T, requests *[]map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
		}
		*requests = append(*requests, req)
		answer := `{"questions":[
			{"question":"Good?","correct_answer":"right","wrong_answer_1":"w1","wrong_answer_2":"w2","explanation":"e","reference":"14 CFR 61.57"},
			{"question":"Disputed?","correct_answer":"right","wrong_answer_1":"w1","wrong_answer_2":"w2","explanation":"e","reference":"14 CFR 61.57"},
			{"question":"Repeats a choice?","correct_answer":"same","wrong_answer_1":"same","wrong_answer_2":"w2","explanation":"e","reference":"14 CFR 61.57"}]}`
		if len(*requests) > 1 {
			user := string(body)
			want := "right"
			if strings.Contains(user, "Disputed?") {
				want = "w1"
			}
			choice := "none"
			for _, l := range []string{"A", "B", "C"} {
				if strings.Contains(user, l+". "+want+`\n`) {
					choice = l
				}
			}
			answer = `{"choice":"` + choice + `","sound":true,"reason":"because"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": "m", "stop_reason": "end_turn",
			"content": []any{map[string]any{"type": "text", "text": answer}},
			"usage":   map[string]any{"input_tokens": 1, "output_tokens": 1},
		})
	}))
}

func TestGenerate(t *testing.T) {
	cat, err := acs.Load()
	if err != nil {
		t.Fatal(err)
	}
	var requests []map[string]any
	srv := fakeClaude(t, &requests)
	defer srv.Close()
	g := &Generator{Catalog: cat, Asker: NewClaude("test", "claude-opus-5-6", "medium", option.WithBaseURL(srv.URL))}

	res, err := g.Generate(context.Background(), cat.Element("PA.I.C.K2a"), 3, []string{"An old question?"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Questions) != 1 || len(res.Rejected) != 2 {
		t.Fatalf("kept %d and rejected %d, want 1 and 2: %+v", len(res.Questions), len(res.Rejected), res)
	}
	q := res.Questions[0]
	if q.Status != bank.Draft || q.Source != "claude-opus-5-6" || q.ReviewedBy != "" || !strings.HasPrefix(q.ID, "PA.I.C.K2a-g") {
		t.Errorf("question: %+v", q)
	}
	first, _ := json.Marshal(requests[0])
	for _, want := range []string{"Weather Information", "Airport Observations", "Acceptable weather products", "An old question?", `"effort":"medium"`, `"json_schema"`, `"fallbacks":"default"`} {
		if !strings.Contains(string(first), want) {
			t.Errorf("the writer's request lacks %q", want)
		}
	}
	// The checker must not be told which answer is meant to be right.
	second, _ := json.Marshal(requests[1]["messages"])
	if strings.Contains(strings.ToLower(string(second)), "correct") {
		t.Errorf("the checker is told the answer: %s", second)
	}
}

func TestAskErrors(t *testing.T) {
	for name, x := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"bad key":  {401, `{"type":"error","error":{"type":"authentication_error","message":"no"}}`, "ANTHROPIC_API_KEY"},
		"cut off":  {200, `{"type":"message","role":"assistant","content":[],"stop_reason":"max_tokens"}`, "max_tokens"},
		"not JSON": {200, `{"type":"message","role":"assistant","content":[{"type":"text","text":"Sorry"}],"stop_reason":"end_turn"}`, "JSON"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(x.status)
			_, _ = io.WriteString(w, x.body)
		}))
		var out checked
		err := NewClaude("k", "m", "low", option.WithBaseURL(srv.URL), option.WithMaxRetries(0)).Ask(context.Background(), "s", "u", checkerSchema, &out)
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: %v, want it to mention %q", name, err, x.want)
		}
	}
}
