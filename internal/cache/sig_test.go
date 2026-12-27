package cache

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type sigServer struct {
	body  string
	down  bool
	calls int
}

func (s *sigServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.calls++
	if s.down {
		http.Error(w, "down", 503)
		return
	}
	fmt.Fprint(w, s.body)
}

func yaml(names ...string) string {
	s := "company_identifiers:\n"
	for i, n := range names {
		s += fmt.Sprintf("  - value: 0x%04X\n    name: '%s'\n", 0x4C+i, n)
	}
	return s
}

func withSIG(t *testing.T) (*server, *sigServer, Options) {
	s, o := setup(t)
	s.publishCompanies("Published")
	g := &sigServer{body: yaml("Direct", "Brand New")}
	h := httptest.NewServer(g)
	t.Cleanup(h.Close)
	old := sigMin
	sigMin = 1
	t.Cleanup(func() { sigMin = old })
	o.SIGURL, o.Companies = h.URL, true
	return s, g, o
}

func TestSIGNamesWin(t *testing.T) {
	_, g, o := withSIG(t)
	calls := 0
	o.OnCheck = func() { calls++ }
	for range 2 {
		d := load(t, o)
		if d.Companies["004C"] != "Direct" || d.Companies["004D"] != "Brand New" || d.SIGCount != 2 || d.SIGProblem != nil {
			t.Fatalf("%v, %v", d.Companies, d.SIGProblem)
		}
	}
	if g.calls != 1 || calls != 1 {
		t.Fatalf("%d downloads, %d notices", g.calls, calls)
	}
	g.body = yaml("Renamed")
	o.Now = o.Now.Add(25 * time.Hour)
	// A name that is gone from this list falls back to the published one, if any.
	if d := load(t, o); d.Companies["004C"] != "Renamed" || d.Companies["004D"] != "" || g.calls != 2 {
		t.Fatalf("%v after %d downloads", d.Companies, g.calls)
	}
}

func TestSIGOnlyWhenNeeded(t *testing.T) {
	_, g, o := withSIG(t)
	for name, change := range map[string]func(*Options){
		"an address": func(o *Options) { o.Companies = false },
		"turned off": func(o *Options) { o.SIGURL = "" },
		"no check":   func(o *Options) { o.NoCheck = true },
	} {
		p := o
		change(&p)
		if d := load(t, p); g.calls != 0 || d.Companies["004C"] != "Published" {
			t.Errorf("%s: %d downloads, %v", name, g.calls, d.Companies)
		}
	}
	o.Offline = true
	if d := load(t, o); g.calls != 0 || d.Companies["004C"] != "Published" {
		t.Errorf("offline: %d downloads, %v", g.calls, d.Companies)
	}
	// "macwho update" asks for everything.
	o.Offline, o.Companies, o.Force = false, false, true
	if d := load(t, o); g.calls != 1 || d.SIGCount != 2 {
		t.Errorf("update: %d downloads, %d companies", g.calls, d.SIGCount)
	}
	// Once saved, it is used without going online.
	o.Companies, o.Force, o.Offline = true, false, true
	if d := load(t, o); g.calls != 1 || d.Companies["004D"] != "Brand New" {
		t.Errorf("saved: %d downloads, %v", g.calls, d.Companies)
	}
}

func TestSIGFailures(t *testing.T) {
	for name, breakIt := range map[string]func(*sigServer){
		"down":    func(g *sigServer) { g.down = true },
		"page":    func(g *sigServer) { g.body = "<html>" },
		"cut off": func(g *sigServer) { g.body = "company_identifiers:\n  - value: 0x004C\n" },
		"small":   func(g *sigServer) { sigMin = 3 },
	} {
		_, g, o := withSIG(t)
		breakIt(g)
		for i := range 2 {
			d := load(t, o)
			if d.Companies["004C"] != "Published" || d.Stale != nil || (d.SIGProblem != nil) != (i == 0) || g.calls != 1 {
				t.Errorf("%s, try %d: %v, %v, %d downloads", name, i, d.Companies, d.SIGProblem, g.calls)
			}
		}
	}
	// A failure later on keeps the saved copy.
	_, g, o := withSIG(t)
	load(t, o)
	g.down = true
	o.Now = o.Now.Add(25 * time.Hour)
	if d := load(t, o); d.Companies["004D"] != "Brand New" || d.SIGProblem == nil {
		t.Errorf("%v, %v", d.Companies, d.SIGProblem)
	}
}
