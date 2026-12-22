// Package bank holds the questions: what one is, the checks it must pass, the
// starter set built into the binary, and an in-memory index that the API
// answers from.
package bank

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"github.com/starfireaviation/questions/internal/acs"
)

// Status is where a question is in its life.
type Status string

// Only published questions are served in lists and quizzes. A retired one can
// still be looked up and graded, so a quiz begun before it was retired works.
const (
	Draft     Status = "draft"
	Published Status = "published"
	Retired   Status = "retired"
)

// SourceSeed marks the starter questions built into the binary.
const SourceSeed = "seed"

// Answer is one choice of a question.
type Answer struct {
	Choice  string `json:"choice"`
	Text    string `json:"text"`
	Correct bool   `json:"correct"`
}

// Question is a multiple-choice question about one ACS element, in the FAA
// knowledge test's form: three choices, one of them correct.
type Question struct {
	ID          string   `json:"id"`
	ACSCode     string   `json:"acsCode"`
	Text        string   `json:"text"`
	Answers     []Answer `json:"answers"`
	Explanation string   `json:"explanation"`
	Reference   string   `json:"reference"`
	Status      Status   `json:"status"`
	// Source is "seed", "manual", or the model that wrote it.
	Source string `json:"source"`
	// ReviewedBy is who checked it; empty until a person has.
	ReviewedBy string    `json:"reviewedBy,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Correct returns the letter of the correct choice.
func (q *Question) Correct() string {
	for _, a := range q.Answers {
		if a.Correct {
			return a.Choice
		}
	}
	return ""
}

// Validate checks a question before it is stored.
func (q *Question) Validate(cat *acs.Catalog) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if q.ID == "" {
		fail("id is empty")
	}
	if cat.Element(q.ACSCode) == nil {
		fail("acsCode %q is not an ACS element", q.ACSCode)
	}
	for name, v := range map[string]string{"text": q.Text, "explanation": q.Explanation, "reference": q.Reference} {
		if strings.TrimSpace(v) == "" {
			fail("%s is empty", name)
		} else if len(v) > 4000 {
			fail("%s is longer than 4000 bytes", name)
		}
	}
	if len(q.Answers) != 3 {
		fail("there must be 3 answers, not %d", len(q.Answers))
	}
	correct, seen := 0, map[string]bool{}
	for i, a := range q.Answers {
		if want := string(rune('A' + i)); a.Choice != want {
			fail("answer %d has choice %q, want %q", i+1, a.Choice, want)
		}
		key := strings.ToLower(strings.TrimSpace(a.Text))
		if key == "" || len(a.Text) > 1000 {
			fail("answer %s is empty or longer than 1000 bytes", a.Choice)
		}
		if seen[key] {
			fail("answer %s repeats another", a.Choice)
		}
		seen[key] = true
		if a.Correct {
			correct++
		}
	}
	if correct != 1 {
		fail("exactly 1 answer must be correct, not %d", correct)
	}
	if !slices.Contains([]Status{Draft, Published, Retired}, q.Status) {
		fail("status %q is not draft, published or retired", q.Status)
	}
	return errors.Join(errs...)
}

// Arrange turns a correct answer and two wrong ones into choices A to C, with
// the correct one in a place fixed by key. The same key always gives the same
// order, and over many questions each letter is correct equally often.
func Arrange(key, correct string, wrong [2]string) []Answer {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	n := h.Sum32()
	n ^= n >> 15 // spread the last characters into the low bits
	place := int(n % 3)
	texts := []string{wrong[0], wrong[1]}
	texts = slices.Insert(texts, place, correct)
	out := make([]Answer, 3)
	for i, t := range texts {
		out[i] = Answer{Choice: string(rune('A' + i)), Text: strings.TrimSpace(t), Correct: i == place}
	}
	return out
}

//go:embed seed/*.json
var seedFiles embed.FS

type seedQuestion struct {
	Code        string    `json:"code"`
	N           int       `json:"n"`
	Question    string    `json:"question"`
	Answer      string    `json:"answer"`
	Distractors [2]string `json:"distractors"`
	Explanation string    `json:"explanation"`
	Reference   string    `json:"reference"`
}

// Seed returns the starter questions, published but not yet reviewed by a
// person. Their ids are the ACS code and a number: PA.I.A.K1-01.
func Seed(cat *acs.Catalog) ([]Question, error) {
	entries, err := seedFiles.ReadDir("seed")
	if err != nil {
		return nil, err
	}
	var out []Question
	seen := map[string]bool{}
	for _, f := range entries {
		b, err := seedFiles.ReadFile("seed/" + f.Name())
		if err != nil {
			return nil, err
		}
		var qs []seedQuestion
		if err := json.Unmarshal(b, &qs); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		for _, s := range qs {
			id := fmt.Sprintf("%s-%02d", s.Code, s.N)
			q := Question{
				ID: id, ACSCode: s.Code, Text: s.Question,
				Answers:     Arrange(id, s.Answer, s.Distractors),
				Explanation: s.Explanation, Reference: s.Reference,
				Status: Published, Source: SourceSeed,
			}
			if err := q.Validate(cat); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", f.Name(), id, err)
			}
			if seen[id] {
				return nil, fmt.Errorf("%s: %s is there twice", f.Name(), id)
			}
			seen[id] = true
			out = append(out, q)
		}
	}
	return out, nil
}
