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
	"strings"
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

const twoCompanies = "company_identifiers:\n  - value: 0x004C\n    name: 'Apple, Inc.'\n  - value: 0x0006\n    name: 'Microsoft'\n"

// withCompanies adds a Bluetooth list to setup's IEEE one.
func withCompanies(t *testing.T, f, b *fake) (Config, *int, func() []db.Entry) {
	c, _ := setup(t, f)
	s := httptest.NewServer(b)
	t.Cleanup(s.Close)
	warnings := 0
	c.Companies = []Source{{Registry: db.Bluetooth, URL: s.URL, Min: 2}}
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
	f, b := &fake{rows: 100}, &fake{body: twoCompanies}
	c, warnings, saved := withCompanies(t, f, b)
	run(t, c, true)
	run(t, c, false)
	first := version(t, c)
	if len(saved()) != 2 || first.Bluetooth.Count != 2 || first.Count != 100 {
		t.Fatalf("%v, %+v", saved(), first)
	}
	// Each list changes on its own.
	c.Now = c.Now.Add(24 * time.Hour)
	b.body = strings.Replace(twoCompanies, "Apple, Inc.", "Apple", 1)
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
		"too few":    func(b *fake) { b.body = "company_identifiers:\n  - value: 0x004C\n    name: 'Apple'\n" },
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

// When IEEE does not answer, the old addresses stay and the rest still updates.
func TestAddressesFailButTheRestUpdates(t *testing.T) {
	f, b := &fake{rows: 100}, &fake{body: twoCompanies}
	c, _, saved := withCompanies(t, f, b)
	run(t, c, true)
	before := version(t, c)
	f.status = http.StatusNotFound
	b.body = strings.Replace(twoCompanies, "Apple, Inc.", "Apple", 1)
	changed, err := Run(context.Background(), c)
	if !changed || err == nil {
		t.Fatalf("changed %v, %v", changed, err)
	}
	v := version(t, c)
	if v.SHA256 != before.SHA256 || v.Count != 100 || v.Bluetooth.SHA256 == before.Bluetooth.SHA256 || len(saved()) != 2 {
		t.Fatalf("%+v", v)
	}
	if changed, err = Run(context.Background(), c); changed || err == nil {
		t.Fatalf("again: changed %v, %v", changed, err)
	}
}

func TestDamagedCompaniesAreReplaced(t *testing.T) {
	c, _, saved := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies})
	run(t, c, true)
	os.WriteFile(filepath.Join(c.Dir, "bluetooth-companies.tsv.gz"), []byte("junk"), 0o644)
	run(t, c, true)
	if len(saved()) != 2 {
		t.Fatal(saved())
	}
}

// The services come from several lists and are published as one.
func TestServices(t *testing.T) {
	c, warnings, _ := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies})
	member, standard := &fake{body: "uuids:\n - uuid: 0xFD5A\n   name: Samsung\n"}, &fake{body: "uuids:\n - uuid: 0x180D\n   name: Heart Rate\n   id: org.x\n"}
	for registry, f := range map[string]*fake{db.Member: member, db.Service: standard} {
		s := httptest.NewServer(f)
		t.Cleanup(s.Close)
		c.Services = append(c.Services, Source{Registry: registry, URL: s.URL, Min: 1})
	}
	saved := func() string {
		b, _ := os.ReadFile(filepath.Join(c.Dir, "bluetooth-services.tsv.gz"))
		es, _ := db.Decode(bytes.NewReader(b))
		return fmt.Sprint(es)
	}
	run(t, c, true)
	run(t, c, false)
	want := "[{180D Bluetooth service Heart Rate} {FD5A Bluetooth member Samsung}]"
	if v := version(t, c); saved() != want || v.Services.Count != 2 || v.Bluetooth.Count != 2 {
		t.Fatalf("%s, %+v", saved(), v)
	}
	// One broken list keeps all the services as they were.
	standard.status, member.body = 418, "uuids:\n - uuid: 0xFD5A\n   name: Changed\n"
	run(t, c, false)
	if saved() != want || *warnings != 1 {
		t.Fatalf("%s, %d warnings", saved(), *warnings)
	}
}

func TestSmallListMayLoseOne(t *testing.T) {
	list := func(n int) string {
		s := "company_identifiers:\n"
		for i := range n {
			s += fmt.Sprintf("  - value: 0x%04X\n    name: 'Co %d'\n", i, i)
		}
		return s
	}
	b := &fake{body: list(17)}
	c, warnings, saved := withCompanies(t, &fake{rows: 100}, b)
	run(t, c, true)
	b.body = list(16)
	run(t, c, true)
	b.body = list(8)
	run(t, c, false)
	if len(saved()) != 16 || *warnings != 1 {
		t.Fatalf("%d entries, %d warnings", len(saved()), *warnings)
	}
}

// The other names are a list of their own, and nothing is written when all the
// lists are the same as before.
func TestNames(t *testing.T) {
	c, _, _ := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies})
	s := httptest.NewServer(&fake{body: "appearance_values:\n - category: 0x001\n   name: Phone\n"})
	t.Cleanup(s.Close)
	c.Names = []Source{{Registry: db.Appearance, URL: s.URL, Min: 1}}
	run(t, c, true)
	first := version(t, c)
	if first.Names == nil || first.Names.Count != 1 || first.Services != nil {
		t.Fatalf("%+v", first)
	}
	c.Now = c.Now.Add(24 * time.Hour)
	run(t, c, false)
	if v := version(t, c); *v.Names != *first.Names || *v.Bluetooth != *first.Bluetooth || v.Updated != first.Updated {
		t.Fatalf("%+v", v)
	}
}

func TestMessages(t *testing.T) {
	c, warnings, _ := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies})
	c.Messages = filepath.Join(t.TempDir(), "messages.tsv")
	save := func(body string) { os.WriteFile(c.Messages, []byte(body), 0o644) }
	const rule = "company\t004C\t12\tFF\tTag\t\t\treported\thttps://x\n"
	save("# note\n" + rule)
	run(t, c, true)
	first := version(t, c)
	if first.Messages == nil || first.Messages.Count != 1 {
		t.Fatalf("%+v", first)
	}
	c.Now = c.Now.Add(24 * time.Hour)
	save("# another note\n" + rule)
	run(t, c, false)
	save("junk\n")
	run(t, c, false)
	if v := version(t, c); *v.Messages != *first.Messages || *warnings != 1 {
		t.Fatalf("%+v, %d warnings", v, *warnings)
	}
	os.Remove(filepath.Join(c.Dir, "bluetooth-messages.tsv.gz"))
	save(rule)
	run(t, c, true)
	if _, err := os.Stat(filepath.Join(c.Dir, "bluetooth-messages.tsv.gz")); err != nil {
		t.Fatal(err)
	}
}

func TestValues(t *testing.T) {
	c, warnings, _ := withCompanies(t, &fake{rows: 100}, &fake{body: twoCompanies})
	c.Values = filepath.Join(t.TempDir(), "values.tsv")
	save := func(body string) { os.WriteFile(c.Values, []byte(body), 0o644) }
	save("company\t004C\t12\tFF\tBattery\t1\t1\tnumber\t1\t%\t\thttps://x\n")
	run(t, c, true)
	first := version(t, c)
	if first.Values == nil || first.Values.Count != 1 || first.Messages != nil {
		t.Fatalf("%+v", first)
	}
	save("junk\n")
	run(t, c, false)
	if v := version(t, c); *v.Values != *first.Values || *warnings != 1 {
		t.Fatalf("%+v, %d warnings", v, *warnings)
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
