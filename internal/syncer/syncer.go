// Package syncer turns the IEEE lists into the published data files.
package syncer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/parvez/macwho/internal/db"
)

// Source is one IEEE list. Min is the fewest entries a real download can have.
type Source struct {
	Registry, URL string
	Min           int
}

// IEEE are the lists to publish.
var IEEE = []Source{
	{"MA-L", "https://standards-oui.ieee.org/oui/oui.csv", 30000},
	{"MA-M", "https://standards-oui.ieee.org/oui28/mam.csv", 4000},
	{"MA-S", "https://standards-oui.ieee.org/oui36/oui36.csv", 4000},
	{"IAB", "https://standards-oui.ieee.org/iab/iab.csv", 4000},
}

type Config struct {
	Dir     string
	Sources []Source
	Client  *http.Client
	Now     time.Time
}

const maxList = 100 << 20

func load(dir string) (db.Version, map[string][]db.Entry, error) {
	var v db.Version
	old := map[string][]db.Entry{}
	raw, err := os.ReadFile(filepath.Join(dir, "version.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return v, old, nil
	}
	if err != nil {
		return v, old, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, old, fmt.Errorf("old version.json: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "vendors.tsv.gz"))
	if err != nil {
		return v, old, err
	}
	entries, err := db.Decode(bytes.NewReader(data))
	if err != nil {
		return v, old, fmt.Errorf("old data: %w", err)
	}
	for _, e := range entries {
		old[e.Registry] = append(old[e.Registry], e)
	}
	return v, old, nil
}

func fetch(ctx context.Context, c *http.Client, s Source, prev db.Source, old []db.Entry) ([]db.Entry, db.Source, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, prev, err
	}
	req.Header.Set("User-Agent", "macwho-sync (+https://github.com/parvez/macwho)")
	if len(old) > 0 {
		if prev.ETag != "" {
			req.Header.Set("If-None-Match", prev.ETag)
		}
		if prev.LastModified != "" {
			req.Header.Set("If-Modified-Since", prev.LastModified)
		}
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, prev, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && len(old) > 0 {
		return old, prev, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, prev, fmt.Errorf("%s: server said %s", s.Registry, res.Status)
	}
	entries, err := db.ParseCSV(io.LimitReader(res.Body, maxList), s.Registry)
	if err != nil {
		return nil, prev, err
	}
	return entries, db.Source{ETag: res.Header.Get("ETag"), LastModified: res.Header.Get("Last-Modified")}, nil
}

func distinct(es []db.Entry) int {
	seen := map[db.Entry]bool{}
	for _, e := range es {
		seen[e] = true
	}
	return len(seen)
}

// Run updates the files in c.Dir and reports whether the data changed. A list
// that is missing, unreadable or too small leaves the old files alone.
func Run(ctx context.Context, c Config) (bool, error) {
	prev, old, err := load(c.Dir)
	if err != nil {
		return false, err
	}
	var all []db.Entry
	sources := map[string]db.Source{}
	for _, s := range c.Sources {
		entries, seen, err := fetch(ctx, c.Client, s, prev.Sources[s.Registry], old[s.Registry])
		if err != nil {
			return false, err
		}
		n, before := distinct(entries), distinct(old[s.Registry])
		if n < s.Min {
			return false, fmt.Errorf("%s: only %d entries, expected at least %d", s.Registry, n, s.Min)
		}
		if n*100 < before*98 {
			return false, fmt.Errorf("%s: fell from %d to %d entries", s.Registry, before, n)
		}
		all = append(all, entries...)
		sources[s.Registry] = seen
	}
	data, err := db.Encode(all)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	v := db.Version{Format: db.Format, Updated: c.Now.UTC().Format(time.RFC3339), Count: distinct(all), SHA256: hex.EncodeToString(sum[:]), Sources: sources}
	if v.SHA256 == prev.SHA256 {
		return false, nil
	}
	meta, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return false, err
	}
	for _, f := range []struct {
		name string
		body []byte
	}{{"vendors.tsv.gz", data}, {"version.json", append(slices.Clip(meta), '\n')}} {
		if err := os.WriteFile(filepath.Join(c.Dir, f.name), f.body, 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}
