// Package syncer turns the IEEE and Bluetooth lists into the published data files.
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
	"time"

	"github.com/parvez/macwho/internal/db"
)

// Source is one list. Min is the fewest entries a real download can have.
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

// Bluetooth are the company IDs. The Bluetooth SIG assigns them; this copy has a
// license that allows publishing it again (web/bluetooth-companies.LICENSE.txt).
var Bluetooth = Source{db.Bluetooth, "https://raw.githubusercontent.com/NordicSemiconductor/bluetooth-numbers-database/master/v1/company_ids.json", 3500}

type Config struct {
	Dir     string
	Sources []Source
	// Companies is the Bluetooth list. Without a URL it is left out.
	Companies Source
	Client    *http.Client
	Now       time.Time
	// Warn is told why the Bluetooth list could not be updated.
	Warn func(error)
}

const (
	vendorsF   = "vendors.tsv.gz"
	companiesF = "bluetooth-companies.tsv.gz"
	versionF   = "version.json"
)

const maxList = 100 << 20

func load(dir string) (db.Version, map[string][]db.Entry, error) {
	var v db.Version
	old := map[string][]db.Entry{}
	raw, err := os.ReadFile(filepath.Join(dir, versionF))
	if errors.Is(err, fs.ErrNotExist) {
		return v, old, nil
	}
	if err != nil {
		return v, old, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, old, fmt.Errorf("old version.json: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, vendorsF))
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

// waits are the pauses before trying a download again.
var waits = []time.Duration{15 * time.Second, time.Minute}

// send tries up to 3 times if the server can't be reached or is busy. Any other
// answer would not change by asking again.
func send(ctx context.Context, c *http.Client, req *http.Request) (*http.Response, error) {
	for try := 0; ; try++ {
		res, err := c.Do(req)
		busy := err != nil || res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests
		if !busy || try == len(waits) {
			return res, err
		}
		if err == nil {
			res.Body.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waits[try]):
		}
	}
}

type parser func(io.Reader, string) ([]db.Entry, error)

func download(ctx context.Context, c *http.Client, s Source, parse parser, prev db.Source, old []db.Entry) ([]db.Entry, db.Source, error) {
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
	res, err := send(ctx, c, req)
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
	entries, err := parse(io.LimitReader(res.Body, maxList), s.Registry)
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

// fetch downloads a list and rejects one that cannot be right.
func fetch(ctx context.Context, c *http.Client, s Source, parse parser, prev db.Source, old []db.Entry) ([]db.Entry, db.Source, error) {
	entries, seen, err := download(ctx, c, s, parse, prev, old)
	if err != nil {
		return nil, prev, err
	}
	n, before := distinct(entries), distinct(old)
	if n < s.Min {
		return nil, prev, fmt.Errorf("%s: only %d entries, expected at least %d", s.Registry, n, s.Min)
	}
	if n*100 < before*98 {
		return nil, prev, fmt.Errorf("%s: fell from %d to %d entries", s.Registry, before, n)
	}
	return entries, seen, nil
}

func encode(entries []db.Entry) ([]byte, string, error) {
	data, err := db.Encode(entries)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

// companies returns the new Bluetooth list, or nil data if it did not change.
func companies(ctx context.Context, c Config, prev *db.List) (*db.List, []byte, error) {
	var last db.List
	var old []db.Entry
	if prev != nil {
		// If the saved file is missing or damaged, start over.
		if raw, err := os.ReadFile(filepath.Join(c.Dir, companiesF)); err == nil {
			if old, err = db.Decode(bytes.NewReader(raw)); err == nil {
				last = *prev
			}
		}
	}
	entries, seen, err := fetch(ctx, c.Client, c.Companies, db.ParseCompanies, last.Source, old)
	if err != nil {
		return nil, nil, err
	}
	data, sum, err := encode(entries)
	if err != nil {
		return nil, nil, err
	}
	if sum == last.SHA256 {
		return prev, nil, nil
	}
	return &db.List{Updated: c.Now.UTC().Format(time.RFC3339), Count: distinct(entries), SHA256: sum, Source: seen}, data, nil
}

// Run updates the files in c.Dir and reports whether the data changed. An IEEE
// list that is missing, unreadable or too small leaves the old files alone. The
// same problem with the Bluetooth list only leaves that list alone.
func Run(ctx context.Context, c Config) (bool, error) {
	prev, old, err := load(c.Dir)
	if err != nil {
		return false, err
	}
	var all []db.Entry
	sources := map[string]db.Source{}
	for _, s := range c.Sources {
		entries, seen, err := fetch(ctx, c.Client, s, db.ParseCSV, prev.Sources[s.Registry], old[s.Registry])
		if err != nil {
			return false, err
		}
		all = append(all, entries...)
		sources[s.Registry] = seen
	}
	data, sum, err := encode(all)
	if err != nil {
		return false, err
	}
	v, files := prev, map[string][]byte{}
	if sum != prev.SHA256 {
		v = db.Version{Format: db.Format, Updated: c.Now.UTC().Format(time.RFC3339), Count: distinct(all), SHA256: sum, Sources: sources, Bluetooth: prev.Bluetooth}
		files[vendorsF] = data
	}
	if c.Companies.URL != "" {
		list, data, err := companies(ctx, c, prev.Bluetooth)
		switch {
		case err != nil && c.Warn != nil:
			c.Warn(err)
		case data != nil:
			v.Bluetooth = list
			files[companiesF] = data
		}
	}
	if len(files) == 0 {
		return false, nil
	}
	meta, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return false, err
	}
	files[versionF] = append(meta, '\n')
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(c.Dir, name), body, 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}
