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
	"github.com/parvez/macwho/internal/message"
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

// The Bluetooth SIG assigns the company IDs and services, and keeps the lists.
const sig = "https://bitbucket.org/bluetooth-SIG/public/raw/main/assigned_numbers/"

var (
	Companies = []Source{{db.Bluetooth, sig + "company_identifiers/company_identifiers.yaml", 3500}}
	Services  = []Source{
		{db.Member, sig + "uuids/member_uuids.yaml", 600},
		{db.Service, sig + "uuids/service_uuids.yaml", 60},
		{db.SDO, sig + "uuids/sdo_uuids.yaml", 10},
	}
	Names = []Source{
		{db.Appearance, sig + "core/appearance_values.yaml", 250},
		{db.ADType, sig + "core/ad_types.yaml", 40},
		{db.URIScheme, sig + "core/uri_schemes.yaml", 150},
	}
)

type Config struct {
	Dir     string
	Sources []Source
	// The Bluetooth lists. Without sources they are left out.
	Companies, Services, Names []Source
	// Messages is the file that says what broadcasts mean. Empty leaves it out.
	Messages string
	// Values is the file that says how to read the values in them.
	Values string
	Client *http.Client
	Now    time.Time
	// Warn is told why a Bluetooth list could not be updated.
	Warn func(error)
}

const (
	vendorsF   = "vendors.tsv.gz"
	companiesF = "bluetooth-companies.tsv.gz"
	servicesF  = "bluetooth-services.tsv.gz"
	namesF     = "bluetooth-names.tsv.gz"
	messagesF  = "bluetooth-messages.tsv.gz"
	valuesF    = "bluetooth-values.tsv.gz"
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
	// A few less is normal, also in a short list.
	if n*100 < before*98 && n+2 < before {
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

// bluetooth returns a new Bluetooth list, or nil data if it did not change.
func bluetooth(ctx context.Context, c Config, file string, sources []Source, prev *db.List) (*db.List, []byte, error) {
	old := map[string][]db.Entry{}
	last := ""
	if prev != nil {
		// If the saved file is missing or damaged, start over.
		if raw, err := os.ReadFile(filepath.Join(c.Dir, file)); err == nil {
			if entries, err := db.Decode(bytes.NewReader(raw)); err == nil {
				last = prev.SHA256
				for _, e := range entries {
					old[e.Registry] = append(old[e.Registry], e)
				}
			}
		}
	}
	var all []db.Entry
	for _, s := range sources {
		entries, _, err := fetch(ctx, c.Client, s, db.ParseYAML, db.Source{}, old[s.Registry])
		if err != nil {
			return nil, nil, err
		}
		all = append(all, entries...)
	}
	data, sum, err := encode(all)
	if err != nil {
		return nil, nil, err
	}
	if sum == last {
		return prev, nil, nil
	}
	return &db.List{Updated: c.Now.UTC().Format(time.RFC3339), Count: distinct(all), SHA256: sum}, data, nil
}

// parseMessages and parseValues check a file of this repo and return the lines
// to publish.
func parseMessages(r io.Reader) (out []db.Entry, err error) {
	rules, err := message.Parse(r)
	for _, rule := range rules {
		out = append(out, rule.Entry())
	}
	return out, err
}

func parseValues(r io.Reader) (out []db.Entry, err error) {
	fields, err := message.ParseFields(r)
	for _, f := range fields {
		out = append(out, f.Entry())
	}
	return out, err
}

// local makes the published copy of a file of this repo, or nothing if it is the
// same as the one there.
func local(c Config, path, file string, parse func(io.Reader) ([]db.Entry, error), prev *db.List) (*db.List, []byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	all, err := parse(f)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	data, sum, err := encode(all)
	if err != nil {
		return nil, nil, err
	}
	if prev != nil && prev.SHA256 == sum {
		if old, err := os.ReadFile(filepath.Join(c.Dir, file)); err == nil && bytes.Equal(old, data) {
			return prev, nil, nil
		}
	}
	return &db.List{Updated: c.Now.UTC().Format(time.RFC3339), Count: len(all), SHA256: sum}, data, nil
}

// addresses gets the IEEE registries, or no data if they are the same.
func addresses(ctx context.Context, c Config, prev db.Version, old map[string][]db.Entry) (db.Version, []byte, error) {
	var all []db.Entry
	sources := map[string]db.Source{}
	for _, s := range c.Sources {
		entries, seen, err := fetch(ctx, c.Client, s, db.ParseCSV, prev.Sources[s.Registry], old[s.Registry])
		if err != nil {
			return prev, nil, err
		}
		all = append(all, entries...)
		sources[s.Registry] = seen
	}
	data, sum, err := encode(all)
	if err != nil || sum == prev.SHA256 {
		return prev, nil, err
	}
	return db.Version{Format: db.Format, Updated: c.Now.UTC().Format(time.RFC3339), Count: distinct(all), SHA256: sum, Sources: sources, Bluetooth: prev.Bluetooth, Services: prev.Services, Names: prev.Names, Messages: prev.Messages, Values: prev.Values}, data, nil
}

// Run updates the files in c.Dir and reports whether the data changed. A
// list that is missing, unreadable or too small stays as it was, and the others
// still update. An IEEE list with that problem is also returned as an error.
func Run(ctx context.Context, c Config) (bool, error) {
	prev, old, err := load(c.Dir)
	if err != nil {
		return false, err
	}
	v, files := prev, map[string][]byte{}
	next, data, addrErr := addresses(ctx, c, prev, old)
	switch {
	case addrErr != nil && prev.SHA256 == "":
		return false, addrErr // nothing to keep yet
	case data != nil:
		v, files[vendorsF] = next, data
	}
	for _, l := range []struct {
		file    string
		sources []Source
		list    **db.List
	}{{companiesF, c.Companies, &v.Bluetooth}, {servicesF, c.Services, &v.Services}, {namesF, c.Names, &v.Names}} {
		if len(l.sources) == 0 {
			continue
		}
		list, data, err := bluetooth(ctx, c, l.file, l.sources, *l.list)
		switch {
		case err != nil && c.Warn != nil:
			c.Warn(err)
		case data != nil:
			*l.list = list
			files[l.file] = data
		}
	}
	for _, l := range []struct {
		path, file string
		parse      func(io.Reader) ([]db.Entry, error)
		list       **db.List
	}{{c.Messages, messagesF, parseMessages, &v.Messages}, {c.Values, valuesF, parseValues, &v.Values}} {
		if l.path == "" {
			continue
		}
		list, data, err := local(c, l.path, l.file, l.parse, *l.list)
		switch {
		case err != nil && c.Warn != nil:
			c.Warn(err)
		case data != nil:
			*l.list = list
			files[l.file] = data
		}
	}
	if len(files) == 0 {
		return false, addrErr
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
	return true, addrErr
}
