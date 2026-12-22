// Package acs holds the FAA Airman Certification Standards: what an applicant
// must know (K), the risks to manage (R) and the skills to show (S), as
// certificates, areas of operation, tasks and elements. The data is the set of
// ACS task indexes in data/, built into the binary.
package acs

import (
	"embed"
	"fmt"
	"regexp"
	"strings"
)

//go:embed data/*.md
var files embed.FS

// Certificate is one ACS document.
type Certificate struct {
	ID string `json:"id"`
	// Abbr is the group abbreviation the old Java service used (PVT, IFR...).
	Abbr     string  `json:"abbr,omitempty"`
	Name     string  `json:"name"`
	Document string  `json:"document"`
	Areas    []*Area `json:"-"`
}

// Area is an Area of Operation.
type Area struct {
	Code  string  `json:"code"`
	Title string  `json:"title"`
	Tasks []*Task `json:"-"`
}

// Task is one task of an area, with the references its answers come from.
type Task struct {
	Code       string     `json:"code"`
	Title      string     `json:"title"`
	References string     `json:"references,omitempty"`
	Elements   []*Element `json:"-"`
}

// Element is one thing to know, consider or do: what a question is about.
type Element struct {
	Code string `json:"code"`
	// Type is K (knowledge), R (risk management) or S (skill).
	Type string `json:"type"`
	Text string `json:"text"`
	// Parent is the element a sub-element (K1a) belongs to (K1).
	Parent string `json:"parent,omitempty"`
	// Certificates lists every certificate whose ACS has this code. The
	// Fundamentals of Instructing (FI) codes are in two.
	Certificates []string `json:"certificates"`

	Area *Area `json:"-"`
	Task *Task `json:"-"`
	// HasChildren says the text only introduces sub-elements ("..., including:").
	HasChildren bool `json:"hasChildren,omitempty"`
}

// Catalog is every certificate, with elements also found by code.
type Catalog struct {
	Certificates []*Certificate
	elements     map[string]*Element
}

// The certificates, in the order they are listed.
var sources = []struct{ file, id, abbr string }{
	{"ACS_Private_Airplane.md", "private", "PVT"},
	{"ACS_Instrument_Airplane.md", "instrument", "IFR"},
	{"ACS_Commercial_Airplane.md", "commercial", "COM"},
	{"ACS_CFI_Airplane.md", "cfi", "CFI"},
	{"ACS_ATP_Airplane.md", "atp", "ATP"},
	{"ACS_Remote_Pilot_sUAS.md", "remote-pilot", "RDP"},
	{"ACS_Aviation_Mechanic.md", "mechanic", ""},
	{"ACS_Sport_Pilot_CFI_Helicopter_SFC.md", "sport-cfi-helicopter", ""},
}

var (
	titleRE   = regexp.MustCompile(`^# (.+) — ACS Task Index \((.+)\)$`)
	areaRE    = regexp.MustCompile(`^## ([A-Z]{2}\.[IVXL]+) — (?:.*?Area of Operation )?(?:[^.]*?: )?[IVXL]+\. (.+)$`)
	taskRE    = regexp.MustCompile(`^### ([A-Z]{2}\.[IVXL]+\.[A-Z]) — Task [A-Z]\. (.+)$`)
	elementRE = regexp.MustCompile(`^ *- (([A-Z]{2}\.[IVXL]+\.[A-Z])\.([KRS])\d+([a-z]?)) \[[KRS]\] (.+)$`)
)

// Load parses the built-in indexes.
func Load() (*Catalog, error) {
	c := &Catalog{elements: map[string]*Element{}}
	for _, s := range sources {
		b, err := files.ReadFile("data/" + s.file)
		if err != nil {
			return nil, err
		}
		cert, err := c.parse(string(b), s.id)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.file, err)
		}
		cert.Abbr = s.abbr
		c.Certificates = append(c.Certificates, cert)
	}
	return c, nil
}

func (c *Catalog) parse(text, id string) (*Certificate, error) {
	cert := &Certificate{ID: id}
	var area *Area
	var task *Task
	for i, line := range strings.Split(text, "\n") {
		bad := func(what string) error { return fmt.Errorf("line %d: %s: %q", i+1, what, line) }
		switch {
		case strings.HasPrefix(line, "# "):
			m := titleRE.FindStringSubmatch(line)
			if m == nil {
				return nil, bad("unreadable title")
			}
			cert.Name, cert.Document = m[1], m[2]
		case strings.HasPrefix(line, "## "):
			m := areaRE.FindStringSubmatch(line)
			if m == nil {
				return nil, bad("unreadable area")
			}
			area, task = &Area{Code: m[1], Title: m[2]}, nil
			cert.Areas = append(cert.Areas, area)
		case strings.HasPrefix(line, "### "):
			m := taskRE.FindStringSubmatch(line)
			if m == nil || area == nil {
				return nil, bad("unreadable task")
			}
			task = &Task{Code: m[1], Title: m[2]}
			area.Tasks = append(area.Tasks, task)
		case strings.HasPrefix(line, "References: ") && task != nil:
			task.References = strings.TrimRight(strings.TrimPrefix(line, "References: "), "; ")
		case strings.HasPrefix(strings.TrimLeft(line, " "), "- "):
			m := elementRE.FindStringSubmatch(line)
			if m == nil || task == nil || m[2] != task.Code {
				return nil, bad("unreadable element")
			}
			if strings.TrimSpace(m[5]) == "[Archived]" {
				continue // withdrawn by the FAA; the code is kept only as a gap
			}
			e := &Element{Code: m[1], Type: m[3], Text: m[5], Certificates: []string{id}, Area: area, Task: task}
			if seen := c.elements[e.Code]; seen != nil {
				seen.Certificates = append(seen.Certificates, id)
				task.Elements = append(task.Elements, seen)
				continue
			}
			if m[4] != "" {
				e.Parent = strings.TrimSuffix(e.Code, m[4])
				if p := c.elements[e.Parent]; p != nil {
					p.HasChildren = true
				}
			}
			c.elements[e.Code] = e
			task.Elements = append(task.Elements, e)
		}
	}
	if cert.Name == "" || len(cert.Areas) == 0 {
		return nil, fmt.Errorf("no title or no areas")
	}
	return cert, nil
}

// Element finds an element by its code, in any case.
func (c *Catalog) Element(code string) *Element { return c.elements[Canonical(code)] }

// Canonical writes a code the way the FAA does: PA.I.C.K2a. Only the letter
// that ends a sub-element is lower case.
func Canonical(code string) string {
	p := strings.Split(strings.ToUpper(strings.TrimSpace(code)), ".")
	if len(p) == 4 {
		if s := p[3]; len(s) > 2 && s[len(s)-1] >= 'A' && s[len(s)-1] <= 'Z' {
			p[3] = s[:len(s)-1] + strings.ToLower(s[len(s)-1:])
		}
	}
	return strings.Join(p, ".")
}

// Certificate finds a certificate by id or old group abbreviation, in any case.
func (c *Catalog) Certificate(id string) *Certificate {
	for _, x := range c.Certificates {
		if strings.EqualFold(x.ID, id) || (x.Abbr != "" && strings.EqualFold(x.Abbr, id)) {
			return x
		}
	}
	return nil
}

// Elements returns a certificate's elements in ACS order.
func (c *Certificate) Elements() []*Element {
	var out []*Element
	for _, a := range c.Areas {
		for _, t := range a.Tasks {
			out = append(out, t.Elements...)
		}
	}
	return out
}

// Under reports whether code is prefix itself or below it: PA.I is above
// PA.I.C.K2a but not PA.II.A.K1, and PA.I.C.K2 is above PA.I.C.K2a but not
// PA.I.C.K20.
func Under(code, prefix string) bool {
	rest, ok := strings.CutPrefix(code, prefix)
	if !ok {
		return false
	}
	if rest == "" || rest[0] == '.' {
		return true
	}
	return strings.Count(prefix, ".") == 3 && len(rest) == 1 && rest[0] >= 'a' && rest[0] <= 'z'
}
