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
