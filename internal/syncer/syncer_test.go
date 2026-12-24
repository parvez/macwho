package syncer

import (
	"bytes"
	"context"
	"fmt"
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
