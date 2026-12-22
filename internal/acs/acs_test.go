package acs

import "testing"

func TestLoad(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Certificates) != 8 {
		t.Fatalf("got %d certificates, want 8", len(c.Certificates))
	}
	for _, cert := range c.Certificates {
		n := len(cert.Elements())
		t.Logf("%-22s %-18s %d areas, %d elements", cert.ID, cert.Document, len(cert.Areas), n)
		if n < 100 {
			t.Errorf("%s: only %d elements", cert.ID, n)
		}
		for _, a := range cert.Areas {
			if a.Title == "" || len(a.Tasks) == 0 {
				t.Errorf("%s: area %s has no title or tasks", cert.ID, a.Code)
			}
		}
	}

	e := c.Element("pa.i.c.k2A")
	if e == nil {
		t.Fatal("PA.I.C.K2a not found")
	}
	if e.Code != "PA.I.C.K2a" || e.Parent != "PA.I.C.K2" || e.Task.Title != "Weather Information" || e.Area.Title != "Preflight Preparation" {
		t.Errorf("wrong element: %+v task %+v area %+v", e, e.Task, e.Area)
	}
	if !c.Element("PA.I.C.K2").HasChildren {
		t.Error("PA.I.C.K2 should have children")
	}
	if c.Element("PA.IX.C.K1a") != nil {
		t.Error("archived element PA.IX.C.K1a should be left out")
	}
	if got := c.Element("FI.I.A.K1").Certificates; len(got) != 2 {
		t.Errorf("FI.I.A.K1 is in %v, want two certificates", got)
	}
	if c.Certificate("pvt") != c.Certificate("private") || c.Certificate("") != nil {
		t.Error("certificate lookup by abbreviation")
	}
}

func TestUnder(t *testing.T) {
	for _, x := range []struct {
		code, prefix string
		want         bool
	}{
		{"PA.I.C.K2a", "PA.I", true},
		{"PA.II.A.K1", "PA.I", false},
		{"PA.I.C.K2a", "PA.I.C.K2", true},
		{"UA.I.B.K21a", "UA.I.B.K2", false},
		{"UA.I.B.K20", "UA.I.B.K2", false},
		{"PA.I.C.K2a", "PA.I.C.K2a", true},
		{"PA.I.C.K2a", "PA", true},
	} {
		if got := Under(x.code, x.prefix); got != x.want {
			t.Errorf("Under(%s, %s) = %v", x.code, x.prefix, got)
		}
	}
}
