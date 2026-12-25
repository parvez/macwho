package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// site serves the list that cached() wrote, and the client starts with nothing.
func site(t *testing.T) {
	cached(t)
	dir := os.Getenv("MACWHO_CACHE")
	s := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(s.Close)
	t.Setenv("MACWHO_URL", s.URL)
	t.Setenv("MACWHO_CACHE", filepath.Join(t.TempDir(), "c"))
	t.Setenv("MACWHO_QUIET", "")
	t.Setenv("MACWHO_NO_CHECK", "")
}

func lookup(t *testing.T, args ...string) (string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(append(args, "08EA40"), nil, &out, &errs); code != 0 {
		t.Fatalf("code %d: %s", code, errs.String())
	}
	return out.String(), errs.String()
}

// age makes the last check look old.
func age(t *testing.T) {
	os.WriteFile(filepath.Join(os.Getenv("MACWHO_CACHE"), "checked"), []byte("2000-01-01T00:00:00Z"), 0o644)
}

func TestNotice(t *testing.T) {
	site(t)
	out, errs := lookup(t)
	if out != "Plain Co\n" || !strings.Contains(errs, "checking") || !strings.Contains(errs, "--no-check") || !strings.Contains(errs, "--quiet") {
		t.Fatalf("out %q, notice %q", out, errs)
	}
	if _, errs = lookup(t); errs != "" {
		t.Fatalf("notice without a check: %q", errs)
	}
}

func TestQuiet(t *testing.T) {
	site(t)
	if _, errs := lookup(t, "--quiet"); errs != "" {
		t.Fatalf("--quiet: %q", errs)
	}
	age(t)
	t.Setenv("MACWHO_QUIET", "1")
	if _, errs := lookup(t); errs != "" {
		t.Fatalf("MACWHO_QUIET: %q", errs)
	}
}

func TestSkipCheck(t *testing.T) {
	site(t)
	lookup(t, "--quiet")
	age(t)
	if _, errs := lookup(t, "--no-check"); errs != "" {
		t.Fatalf("--no-check: %q", errs)
	}
	t.Setenv("MACWHO_NO_CHECK", "1")
	if _, errs := lookup(t); errs != "" {
		t.Fatalf("MACWHO_NO_CHECK: %q", errs)
	}
}
