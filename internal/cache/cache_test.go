package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parvez/macwho/internal/db"
)

type server struct {
	data, version []byte
	companies     []byte
	services      []byte
	messages      []byte
	values, names []byte
	down          bool
	versions      int
	downloads     int
}

func (s *server) publish(name string) {
	s.data, _ = db.Encode([]db.Entry{{Prefix: "08EA40", Registry: "MA-L", Name: name}})
	sum := sha256.Sum256(s.data)
	s.version, _ = json.Marshal(db.Version{Format: db.Format, Count: 1, SHA256: hex.EncodeToString(sum[:])})
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.down {
		http.Error(w, "down", 500)
		return
	}
	switch r.URL.Path {
	case "/version.json":
		s.versions++
		w.Write(s.version)
	case "/vendors.tsv.gz":
		s.downloads++
		w.Write(s.data)
	case "/bluetooth-companies.tsv.gz":
		w.Write(s.companies)
	case "/bluetooth-services.tsv.gz":
		w.Write(s.services)
	case "/bluetooth-messages.tsv.gz":
		w.Write(s.messages)
	case "/bluetooth-values.tsv.gz":
		w.Write(s.values)
	case "/bluetooth-names.tsv.gz":
		w.Write(s.names)
	default:
		http.NotFound(w, r)
	}
}

func setup(t *testing.T) (*server, Options) {
	s := &server{}
	s.publish("Old Co")
	h := httptest.NewServer(s)
	t.Cleanup(h.Close)
	return s, Options{Dir: filepath.Join(t.TempDir(), "c"), BaseURL: h.URL, Client: h.Client(), Now: time.Now()}
}

func name(t *testing.T, o Options) (string, error) {
	t.Helper()
	d, err := Load(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return d.Index.Lookup("08EA40").Vendors[0], d.Stale
}

func TestDownloadOnceThenCheckDaily(t *testing.T) {
	s, o := setup(t)
	name(t, o)
	s.publish("New Co")
	o.Now = o.Now.Add(23 * time.Hour)
	if n, _ := name(t, o); n != "Old Co" || s.versions != 1 {
		t.Fatalf("%s after %d checks", n, s.versions)
	}
	o.Now = o.Now.Add(2 * time.Hour)
	if n, _ := name(t, o); n != "New Co" || s.downloads != 2 {
		t.Fatalf("%s after %d downloads", n, s.downloads)
	}
	o.Now = o.Now.Add(25 * time.Hour)
	name(t, o)
	if s.versions != 3 || s.downloads != 2 {
		t.Fatalf("unchanged list was downloaded again: %d/%d", s.versions, s.downloads)
	}
}

func TestForce(t *testing.T) {
	s, o := setup(t)
	name(t, o)
	s.publish("New Co")
	o.Force = true
	if n, _ := name(t, o); n != "New Co" {
		t.Fatal(n)
	}
}

func TestFailuresKeepTheOldList(t *testing.T) {
	for label, breakIt := range map[string]func(*server){
		"server down":  func(s *server) { s.down = true },
		"bad checksum": func(s *server) { s.publish("New Co"); s.data = s.data[:len(s.data)-4] },
		"new format":   func(s *server) { s.version = []byte(`{"format":99,"sha256":"x"}`) },
		"html":         func(s *server) { s.version = []byte("<html>") },
	} {
		s, o := setup(t)
		name(t, o)
		breakIt(s)
		o.Now = o.Now.Add(25 * time.Hour)
		n, stale := name(t, o)
		if n != "Old Co" || stale == nil {
			t.Errorf("%s: %s, %v", label, n, stale)
		}
		before := s.versions
		o.Now = o.Now.Add(time.Hour)
		name(t, o)
		if s.versions != before {
			t.Errorf("%s: retried within a day", label)
		}
	}
}

func TestNoData(t *testing.T) {
	s, o := setup(t)
	s.down = true
	if _, err := Load(context.Background(), o); err == nil {
		t.Fatal("want error with server down and no cache")
	}
	s.down = false
	o.Offline = true
	if _, err := Load(context.Background(), o); err == nil || s.versions != 0 {
		t.Fatal("offline with no cache must fail without asking the server")
	}
}

func TestDamagedCacheIsReplaced(t *testing.T) {
	_, o := setup(t)
	name(t, o)
	os.WriteFile(filepath.Join(o.Dir, "vendors.tsv.gz"), []byte("junk"), 0o644)
	if n, _ := name(t, o); n != "Old Co" {
		t.Fatal(n)
	}
}

func TestUnwritableCacheStillAnswers(t *testing.T) {
	_, o := setup(t)
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, nil, 0o644)
	o.Dir = filepath.Join(f, "c")
	if n, stale := name(t, o); n != "Old Co" || stale == nil {
		t.Fatal(n, stale)
	}
}

// A host that labels the .gz file as compressed transfer must not make the
// client unpack it before the checksum is compared.
func TestServerLabelsGzipAsEncoding(t *testing.T) {
	s, o := setup(t)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/vendors.tsv.gz" {
			w.Header().Set("Content-Encoding", "gzip")
		}
		s.ServeHTTP(w, r)
	}))
	t.Cleanup(h.Close)
	o.BaseURL, o.Client = h.URL, h.Client()
	if n, stale := name(t, o); n != "Old Co" || stale != nil {
		t.Fatal(n, stale)
	}
}

func TestOnCheckRunsOnlyWhenGoingOnline(t *testing.T) {
	_, o := setup(t)
	calls := 0
	o.OnCheck = func() { calls++ }
	name(t, o) // first download
	name(t, o) // checked a moment ago
	o.Now = o.Now.Add(25 * time.Hour)
	name(t, o)
	o.Offline = true
	name(t, o)
	if calls != 2 {
		t.Fatalf("OnCheck ran %d times, want 2", calls)
	}
}

func TestNoCheck(t *testing.T) {
	s, o := setup(t)
	o.NoCheck = true
	name(t, o) // with nothing saved it still has to download
	s.publish("New Co")
	o.Now = o.Now.Add(25 * time.Hour)
	if n, _ := name(t, o); n != "Old Co" || s.versions != 1 {
		t.Fatalf("%s after %d checks", n, s.versions)
	}
	o.Force = true // "macwho update" was asked for, so it checks
	if n, _ := name(t, o); n != "New Co" {
		t.Fatal(n)
	}
}

// publishCompanies adds a Bluetooth list to what publish made.
func (s *server) publishCompanies(name string) {
	s.companies, _ = db.Encode([]db.Entry{{Prefix: "004C", Registry: db.Bluetooth, Name: name}})
	sum := sha256.Sum256(s.companies)
	var v db.Version
	json.Unmarshal(s.version, &v)
	v.Bluetooth = &db.List{Count: 1, SHA256: hex.EncodeToString(sum[:])}
	s.version, _ = json.Marshal(v)
}

func load(t *testing.T, o Options) *Data {
	t.Helper()
	d, err := Load(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A copy saved before the Bluetooth list existed has to get it when it is
// needed, without waiting a day, and without downloading the big list again.
func TestCompaniesAfterUpgrade(t *testing.T) {
	s, o := setup(t)
	load(t, o)
	s.publishCompanies("Apple")
	if d := load(t, o); d.Companies != nil || s.versions != 1 {
		t.Fatalf("an address asked the server: %d", s.versions)
	}
	o.Companies = true
	o.Offline = true
	if d := load(t, o); d.Companies != nil || s.versions != 1 {
		t.Fatal("offline asked the server")
	}
	o.Offline = false
	for range 2 {
		if d := load(t, o); d.Companies["004C"].Name != "Apple" || d.Stale != nil {
			t.Fatalf("%v, %v", d.Companies, d.Stale)
		}
	}
	if s.versions != 2 || s.downloads != 1 {
		t.Fatalf("%d checks, %d downloads", s.versions, s.downloads)
	}
}

func TestBadCompaniesKeepTheOldOnes(t *testing.T) {
	s, o := setup(t)
	s.publishCompanies("Old")
	load(t, o)
	s.publish("New Co")
	s.publishCompanies("New")
	good := s.companies
	s.companies = []byte("junk")
	o.Now = o.Now.Add(25 * time.Hour)
	d := load(t, o)
	if d.Index.Lookup("08EA40").Vendors[0] != "New Co" || d.Companies["004C"].Name != "Old" || d.Stale == nil {
		t.Fatalf("%v, %v", d.Companies, d.Stale)
	}
	// Both are saved in a state that can be read, and the next check repairs it.
	if d := load(t, o); d.Index.Lookup("08EA40").Vendors[0] != "New Co" || d.Companies["004C"].Name != "Old" {
		t.Fatalf("saved: %v", d.Companies)
	}
	s.companies = good
	o.Now = o.Now.Add(25 * time.Hour)
	if d := load(t, o); d.Companies["004C"].Name != "New" || d.Stale != nil {
		t.Fatalf("%v, %v", d.Companies, d.Stale)
	}
}

// Someone who has the companies but not the services gets those when needed.
func TestServicesAfterUpgrade(t *testing.T) {
	s, o := setup(t)
	s.publishCompanies("Apple")
	load(t, o)
	s.services, _ = db.Encode([]db.Entry{{Prefix: "FD5A", Registry: db.Member, Name: "Samsung"}})
	sum := sha256.Sum256(s.services)
	var v db.Version
	json.Unmarshal(s.version, &v)
	v.Services = &db.List{Count: 1, SHA256: hex.EncodeToString(sum[:])}
	s.version, _ = json.Marshal(v)
	o.Companies = true
	if d := load(t, o); d.Services != nil || s.versions != 1 {
		t.Fatalf("a company lookup asked the server: %d", s.versions)
	}
	o.Services = true
	for range 2 {
		d := load(t, o)
		if d.Services["FD5A"].Name != "Samsung" || d.Companies["004C"].Name != "Apple" || d.Stale != nil {
			t.Fatalf("%v, %v, %v", d.Services, d.Companies, d.Stale)
		}
	}
	if s.versions != 2 || s.downloads != 1 {
		t.Fatalf("%d checks, %d downloads", s.versions, s.downloads)
	}
}

func TestMessagesAfterUpgrade(t *testing.T) {
	s, o := setup(t)
	s.publishCompanies("Apple")
	load(t, o)
	s.messages, _ = db.Encode([]db.Entry{
		{Prefix: "004C", Registry: "company", Name: "12\tFF\tTag\t\t\treported\thttps://x"},
		{Prefix: "004C", Registry: "something new", Name: "12\tFF\tTag\t\t\treported\thttps://x"},
	})
	sum := sha256.Sum256(s.messages)
	var v db.Version
	json.Unmarshal(s.version, &v)
	v.Messages = &db.List{Count: 2, SHA256: hex.EncodeToString(sum[:])}
	s.version, _ = json.Marshal(v)
	o.Messages = true
	for range 2 {
		// A rule that this version does not know is left out.
		d := load(t, o)
		if len(d.Messages) != 1 || d.Messages[0].Type != "Tag" || d.Companies["004C"].Name != "Apple" || d.Stale != nil {
			t.Fatalf("%v, %v, %v", d.Messages, d.Companies, d.Stale)
		}
	}
	if s.versions != 2 || s.downloads != 1 {
		t.Fatalf("%d checks, %d downloads", s.versions, s.downloads)
	}
}

// The lists of values and names are not always there, so macwho asks for them
// sooner than once a day, but not every time.
func TestDetailsAfterUpgrade(t *testing.T) {
	s, o := setup(t)
	load(t, o)
	o.Details = true
	load(t, o)
	if s.versions != 1 {
		t.Fatalf("%d checks", s.versions)
	}
	s.values, _ = db.Encode([]db.Entry{
		{Prefix: "004C", Registry: "company", Name: "12\tFF\tBattery\t1\t1\tnumber\t1\t%\t\thttps://x"},
		{Prefix: "004C", Registry: "company", Name: "12\tFF\tBattery\t1\t1\tsomething new\t1\t%\t\thttps://x"},
	})
	s.names, _ = db.Encode([]db.Entry{
		{Prefix: "0010", Registry: db.ADType, Name: "A"}, {Prefix: "0010", Registry: db.ADType, Name: "B"}})
	var v db.Version
	json.Unmarshal(s.version, &v)
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	v.Values = &db.List{Count: 2, SHA256: sum(s.values)}
	v.Names = &db.List{Count: 2, SHA256: sum(s.names)}
	s.version, _ = json.Marshal(v)
	o.Now = o.Now.Add(2 * time.Hour)
	for range 2 {
		d := load(t, o)
		if len(d.Values) != 1 || d.Values[0].Name != "Battery" || d.Names[db.ADType]["0010"] != "A or B" || d.Stale != nil {
			t.Fatalf("%v, %v, %v", d.Values, d.Names, d.Stale)
		}
	}
	if s.versions != 2 {
		t.Fatalf("%d checks", s.versions)
	}
}
