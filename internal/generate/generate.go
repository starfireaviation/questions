// Package generate writes draft questions with Claude, from what an ACS
// element says an applicant must know. A second request then answers each
// question without being told which choice is meant to be correct; a question
// where the two disagree is thrown away. What is left is still only a draft
// until a person has reviewed it.
package generate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/starfireaviation/questions/internal/acs"
	"github.com/starfireaviation/questions/internal/bank"
)

// Asker sends one request to a model and decodes its JSON answer into out.
type Asker interface {
	Ask(ctx context.Context, system, user string, schema map[string]any, out any) error
	Model() string
}

// Rejected is a question that was written but not kept.
type Rejected struct {
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// Result is what one call to Generate produced. The questions are drafts and
// not stored yet.
type Result struct {
	Questions []bank.Question `json:"questions"`
	Rejected  []Rejected      `json:"rejected"`
}

// Generator writes questions.
type Generator struct {
	Catalog *acs.Catalog
	Asker   Asker
}

// MaxPerCall is the most questions one call may ask for.
const MaxPerCall = 5

const writerPrompt = `You write questions for FAA airman knowledge test preparation. Each question is about one element of the Airman Certification Standards (ACS). The ACS says what must be known, not the answer: take the answer from the task's listed references (14 CFR, the AIM, FAA handbooks and advisory circulars).

Each question:
- tests one idea from the element, with a short, realistic scenario when that makes the question better;
- can be answered from the text alone, with no chart, figure or supplement;
- has one answer that is clearly correct and two that are clearly wrong but that a student who half knows the subject would choose;
- has choices of similar length and form, with no "all of the above" or "none of the above";
- has an explanation of one to three sentences that says why the answer is right and, where useful, what the wrong choices confuse it with. Do not refer to choices by letter: they are shuffled later;
- names its source precisely, such as "14 CFR 91.155(a)" or "AIM 7-1". For a handbook give its number, such as "FAA-H-8083-25", without a page or chapter unless you are certain of it.

Accuracy matters most. Use the rules in force today and never invent a number, limit or citation. If you can't write as many questions as asked for while being certain of every fact in them, write fewer.`

const checkerPrompt = `You check questions for FAA airman knowledge test preparation before a person reviews them. Work out the answer yourself from the current regulations, the AIM and FAA handbooks, then compare it with the choices.

Mark a question as sound only if exactly one choice is correct under the rules in force today, the others are wrong, and the cited source covers the subject. Otherwise say briefly what is wrong with it.`

func object(props map[string]any) map[string]any {
	required := make([]string, 0, len(props))
	for k := range props {
		required = append(required, k)
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var (
	str          = map[string]any{"type": "string"}
	writerSchema = object(map[string]any{"questions": map[string]any{"type": "array", "items": object(map[string]any{
		"question": str, "correct_answer": str, "wrong_answer_1": str, "wrong_answer_2": str, "explanation": str, "reference": str,
	})}})
	checkerSchema = object(map[string]any{
		"choice": map[string]any{"type": "string", "enum": []string{"A", "B", "C", "none"}},
		"sound":  map[string]any{"type": "boolean"},
		"reason": str,
	})
)

type written struct {
	Questions []struct {
		Question    string `json:"question"`
		Correct     string `json:"correct_answer"`
		Wrong1      string `json:"wrong_answer_1"`
		Wrong2      string `json:"wrong_answer_2"`
		Explanation string `json:"explanation"`
		Reference   string `json:"reference"`
	} `json:"questions"`
}

type checked struct {
	Choice string `json:"choice"`
	Sound  bool   `json:"sound"`
	Reason string `json:"reason"`
}

// Generate writes up to n draft questions about e. existing holds the text of
// the questions e already has, so that they aren't repeated.
func (g *Generator) Generate(ctx context.Context, e *acs.Element, n int, existing []string) (Result, error) {
	res := Result{Questions: []bank.Question{}, Rejected: []Rejected{}}
	if n < 1 || n > MaxPerCall {
		return res, fmt.Errorf("count must be from 1 to %d", MaxPerCall)
	}
	var w written
	if err := g.Asker.Ask(ctx, writerPrompt, g.brief(e, n, existing), writerSchema, &w); err != nil {
		return res, fmt.Errorf("writing questions: %w", err)
	}
	for i, x := range w.Questions {
		if i == n {
			break
		}
		id := newID(e.Code)
		q := bank.Question{
			ID: id, ACSCode: e.Code, Text: strings.TrimSpace(x.Question),
			Answers:     bank.Arrange(id, x.Correct, [2]string{x.Wrong1, x.Wrong2}),
			Explanation: strings.TrimSpace(x.Explanation), Reference: strings.TrimSpace(x.Reference),
			Status: bank.Draft, Source: g.Asker.Model(),
		}
		if err := q.Validate(g.Catalog); err != nil {
			res.Rejected = append(res.Rejected, Rejected{q.Text, err.Error()})
			continue
		}
		var c checked
		if err := g.Asker.Ask(ctx, checkerPrompt, forChecker(e, q), checkerSchema, &c); err != nil {
			return res, fmt.Errorf("checking a question: %w", err)
		}
		switch {
		case c.Choice != q.Correct():
			res.Rejected = append(res.Rejected, Rejected{q.Text, fmt.Sprintf("written with %s as correct, but checked as %s: %s", q.Correct(), c.Choice, c.Reason)})
		case !c.Sound:
			res.Rejected = append(res.Rejected, Rejected{q.Text, c.Reason})
		default:
			res.Questions = append(res.Questions, q)
		}
	}
	return res, nil
}

func (g *Generator) brief(e *acs.Element, n int, existing []string) string {
	var b strings.Builder
	var names []string
	for _, id := range e.Certificates {
		c := g.Catalog.Certificate(id)
		names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.Document))
	}
	kind := map[string]string{
		"K": "Knowledge: ask what the applicant must know.",
		"R": "Risk management: ask how to recognize, assess or reduce the risk.",
		"S": "Skill: ask how the task is done correctly.",
	}[e.Type]
	fmt.Fprintf(&b, "Write %d question(s).\n\nCertificate: %s\nArea of Operation: %s\nTask: %s\nReferences: %s\nElement %s: ",
		n, strings.Join(names, "; "), e.Area.Title, e.Task.Title, orElse(e.Task.References, "the FAA handbooks and 14 CFR parts for this certificate"), e.Code)
	if p := g.Catalog.Element(e.Parent); e.Parent != "" && p != nil {
		b.WriteString(p.Text + " ")
	}
	fmt.Fprintf(&b, "%s\nType: %s\n", e.Text, kind)
	if len(existing) > 0 {
		b.WriteString("\nThis element already has these questions. Ask about something else:\n")
		for _, t := range existing {
			b.WriteString("- " + t + "\n")
		}
	}
	return b.String()
}

func forChecker(e *acs.Element, q bank.Question) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Subject: %s, %s\n\nQuestion: %s\n", e.Task.Title, e.Text, q.Text)
	for _, a := range q.Answers {
		fmt.Fprintf(&b, "%s. %s\n", a.Choice, a.Text)
	}
	fmt.Fprintf(&b, "\nCited source: %s\n", q.Reference)
	return b.String()
}

func orElse(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// newID makes an id that can't clash with a starter question's (PA.I.A.K1-01).
func newID(code string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b) // never fails
	return code + "-g" + hex.EncodeToString(b)
}

// Claude is an Asker that uses the Claude API.
type Claude struct {
	client anthropic.Client
	model  string
	effort string
}

// NewClaude returns an Asker for model. opts are for tests.
func NewClaude(apiKey, model, effort string, opts ...option.RequestOption) *Claude {
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Claude{client: anthropic.NewClient(opts...), model: model, effort: effort}
}

// Model implements Asker.
func (c *Claude) Model() string { return c.model }

// Ask implements Asker.
func (c *Claude) Ask(ctx context.Context, system, user string, schema map[string]any, out any) error {
	msg, err := c.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffort(c.effort),
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		// If a safety check declines a request, another model answers it.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	})
	if err != nil {
		var api *anthropic.Error
		if errors.As(err, &api) {
			switch api.StatusCode {
			case 401, 403:
				return errors.New("the Claude API refused the key in ANTHROPIC_API_KEY")
			case 429:
				return errors.New("the Claude API's rate or spend limit was reached; try again later")
			}
		}
		return err
	}
	if msg.StopReason != anthropic.BetaStopReasonEndTurn {
		return fmt.Errorf("the model stopped early (%s)", msg.StopReason)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	if err := json.Unmarshal([]byte(text.String()), out); err != nil {
		return fmt.Errorf("the model's answer isn't the JSON asked for: %w", err)
	}
	return nil
}
