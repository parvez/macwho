package syncer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parvez/macwho/internal/db"
)

type fake struct {
	rows, status int
	body         string
	etag         string
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.etag != "" && r.Header.Get("If-None-Match") == f.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	w.Header().Set("ETag", f.etag)
	if f.body != "" {
		fmt.Fprint(w, f.body)
		return
	}
	fmt.Fprintln(w, "Registry,Assignment,Organization Name,Organization Address")
	for i := range f.rows {
		fmt.Fprintf(w, "MA-L,%06X,Co %d,x\n", i, i)
	}
}

func setup(t *testing.T, f *fake) (Config, func() []byte) {
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	c := Config{Dir: t.TempDir(), Sources: []Source{{Registry: "MA-L", URL: s.URL, Min: 50}}, Client: s.Client(), Now: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)}
	return c, func() []byte {
		b, _ := os.ReadFile(filepath.Join(c.Dir, "vendors.tsv.gz"))
		return b
	}
}

func run(t *testing.T, c Config, want bool) {
	t.Helper()
	changed, err := Run(context.Background(), c)
	if err != nil || changed != want {
		t.Fatalf("Run = %v, %v; want %v", changed, err, want)
	}
}

func TestFirstRunThenUnchanged(t *testing.T) {
	for _, etag := range []string{"", `"v1"`} {
		f := &fake{rows: 100, etag: etag}
		c, data := setup(t, f)
		run(t, c, true)
		es, err := db.Decode(bytes.NewReader(data()))
		if err != nil || len(es) != 100 {
			t.Fatalf("%d entries, %v", len(es), err)
		}
		run(t, c, false)
	}
}

func TestChange(t *testing.T) {
	f := &fake{rows: 100, etag: `"v1"`}
	c, data := setup(t, f)
	run(t, c, true)
	f.rows, f.etag = 99, `"v2"`
	run(t, c, true)
	if es, _ := db.Decode(bytes.NewReader(data())); len(es) != 99 {
		t.Fatalf("%d entries", len(es))
	}
}

func TestBadDownloadKeepsOldData(t *testing.T) {
	for name, breakIt := range map[string]func(*fake){
		"shrunk":     func(f *fake) { f.rows = 97 },
		"error page": func(f *fake) { f.body = "<html>busy</html>" },
		"status":     func(f *fake) { f.status = 418 },
	} {
		f := &fake{rows: 100}
		c, data := setup(t, f)
		run(t, c, true)
		old := data()
		breakIt(f)
		if _, err := Run(context.Background(), c); err == nil {
			t.Errorf("%s: want error", name)
		}
		if !bytes.Equal(old, data()) {
			t.Errorf("%s: data was overwritten", name)
		}
	}
}

func TestFirstRunBelowFloor(t *testing.T) {
	c, data := setup(t, &fake{rows: 10})
	if _, err := Run(context.Background(), c); err == nil || data() != nil {
		t.Fatalf("want rejection, got %v", err)
	}
}

const twoCompanies = `[{"code":76,"name":"Apple, Inc."},{"code":6,"name":"Microsoft"}]`

// withCompanies adds a Bluetooth list to setup's IEEE one.
func withCompanies(t *testing.T, f, b *fake) (Config, *int, func() []db.Entry) {
	c, _ := setup(t, f)
	s := httptest.NewServer(b)
	t.Cleanup(s.Close)
	warnings := 0
	c.Companies = Source{Registry: db.Bluetooth, URL: s.URL, Min: 2}
	c.Warn = func(error) { warnings++ }
	return c, &warnings, func() []db.Entry {
		b, _ := os.ReadFile(filepath.Join(c.Dir, "bluetooth-companies.tsv.gz"))
		es, _ := db.Decode(bytes.NewReader(b))
		return es
	}
}

func version(t *testing.T, c Config) db.Version {
	t.Helper()
	v, _, err := load(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCompanies(t *testing.T) {
	f, b := &fake{rows: 100}, &fake{body: twoCompanies, etag: `"b1"`}
	c, warnings, saved := withCompanies(t, f, b)
	run(t, c, true)
	run(t, c, false)
	first := version(t, c)
	if len(saved()) != 2 || first.Bluetooth.Count != 2 || first.Count != 100 {
		t.Fatalf("%v, %+v", saved(), first)
	}
	// Each list changes on its own.
	c.Now = c.Now.Add(24 * time.Hour)
	b.body, b.etag = `[{"code":76,"name":"Apple"},{"code":6,"name":"Microsoft"}]`, `"b2"`
	run(t, c, true)
	v := version(t, c)
	if v.SHA256 != first.SHA256 || v.Updated != first.Updated || v.Bluetooth.SHA256 == first.Bluetooth.SHA256 || v.Bluetooth.Updated == first.Updated {
		t.Fatalf("%+v", v)
	}
	f.rows = 101
	run(t, c, true)
	if w := version(t, c); w.Count != 101 || *w.Bluetooth != *v.Bluetooth || *warnings != 0 {
		t.Fatalf("%+v, %d warnings", w, *warnings)
	}
}

// A problem with the Bluetooth list must not hold back the IEEE ones.
func TestBadCompaniesOnlyWarn(t *testing.T) {
	for name, breakIt := range map[string]func(*fake){
		"status":     func(b *fake) { b.status = 418 },
		"error page": func(b *fake) { b.body = "<html>" },
		"too few":    func(b *fake) { b.body = `[{"code":76,"name":"Apple"}]` },
	} {
		f, b := &fake{rows: 100}, &fake{body: twoCompanies}
		c, warnings, saved := withCompanies(t, f, b)
		run(t, c, true)
		breakIt(b)
		f.rows = 101
		run(t, c, true)
		if v := version(t, c); v.Count != 101 || v.Bluetooth == nil || len(saved()) != 2 || *warnings != 1 {
			t.Errorf("%s: %+v, %v, %d warnings", name, v, saved(), *warnings)
		}
	}
	c, warnings, _ := withCompanies(t, &fake{rows: 100}, &fake{status: 418})
	run(t, c, true)
	if v := version(t, c); v.Bluetooth != nil || *warnings != 1 {
		t.Errorf("first run: %+v, %d warnings", v, *warnings)
	}
}

func TestDamagedCompaniesAreReplaced(t *testing.T) {
	c, _, saved := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies, etag: `"b1"`})
	run(t, c, true)
	os.WriteFile(filepath.Join(c.Dir, "bluetooth-companies.tsv.gz"), []byte("junk"), 0o644)
	run(t, c, true)
	if len(saved()) != 2 {
		t.Fatal(saved())
	}
}

// flaky fails a number of times before it hands over to next.
type flaky struct {
	fails, status, calls int
	next                 http.Handler
}

func (f *flaky) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls++
	if f.calls > f.fails {
		f.next.ServeHTTP(w, r)
		return
	}
	if f.status == 0 {
		panic(http.ErrAbortHandler) // drops the connection
	}
	w.WriteHeader(f.status)
}

func TestRetry(t *testing.T) {
	old := waits
	waits = []time.Duration{0, 0}
	t.Cleanup(func() { waits = old })
	for _, c := range []struct {
		name                 string
		fails, status, calls int
		ok                   bool
	}{
		{"dropped twice", 2, 0, 3, true},
		{"busy once", 1, 503, 2, true},
		{"too many requests", 1, 429, 2, true},
		{"down", 9, 503, 3, false},
		{"unreachable", 9, 0, 3, false},
		{"not found", 9, 404, 1, false},
	} {
		f := &flaky{fails: c.fails, status: c.status, next: &fake{rows: 100}}
		cfg, data := setup(t, &fake{rows: 100})
		s := httptest.NewServer(f)
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		t.Cleanup(s.Close)
		cfg.Sources[0].URL = s.URL
		// Without this the client itself repeats some dropped requests.
		cfg.Client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		_, err := Run(context.Background(), cfg)
		if (err == nil) != c.ok || f.calls != c.calls || (data() != nil) != c.ok {
			t.Errorf("%s: %d calls, %v", c.name, f.calls, err)
		}
	}
}
