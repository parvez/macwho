// Package cache keeps a local copy of the lists and refreshes them.
package cache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parvez/macwho/internal/db"
	"github.com/parvez/macwho/internal/message"
)

const (
	every      = 24 * time.Hour
	soon       = time.Hour
	maxSize    = 100 << 20
	dataF      = "vendors.tsv.gz"
	companiesF = "bluetooth-companies.tsv.gz"
	servicesF  = "bluetooth-services.tsv.gz"
	messagesF  = "bluetooth-messages.tsv.gz"
	valuesF    = "bluetooth-values.tsv.gz"
	namesF     = "bluetooth-names.tsv.gz"
	verF       = "version.json"
	checkF     = "checked"
)

type Options struct {
	Dir, BaseURL   string
	Offline, Force bool
	Now            time.Time
	Client         *http.Client
	// NoCheck uses the saved list without looking for a newer one.
	NoCheck bool
	// These say that a Bluetooth list is needed, so go online if it was never
	// saved, as after updating from a macwho that did not have it.
	Companies, Services, Messages bool
	// Details says that the lists of values and names would help. Without them
	// it looks for new lists sooner, but not every time: they may not be there.
	Details bool
	// OnCheck, if set, runs just before going online.
	OnCheck func()
}

// Data is the loaded lists. Stale says why they could not be refreshed or saved.
type Data struct {
	Index *db.Index
	// The Bluetooth companies and services by number (4 uppercase hex digits).
	// Each is nil when that list is missing.
	Companies, Services map[string]db.Entry
	// What Bluetooth broadcasts mean, or nil when that list is missing.
	Messages []message.Rule
	// The values in broadcasts, and names by registry and number. They may be
	// missing.
	Values  []message.Field
	Names   map[string]map[string]string
	Version db.Version
	Stale   error
}

func parseVersion(raw []byte) (db.Version, error) {
	var v db.Version
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("version.json: %w", err)
	}
	if v.Format != db.Format {
		return v, fmt.Errorf("list format %d needs a newer macwho", v.Format)
	}
	return v, nil
}

func decode(data []byte, want string) ([]db.Entry, error) {
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return nil, errors.New("checksum does not match")
	}
	return db.Decode(bytes.NewReader(data))
}

func byNumber(entries []db.Entry) map[string]db.Entry {
	m := make(map[string]db.Entry, len(entries))
	for _, e := range entries {
		m[e.Prefix] = e
	}
	return m
}

// rules leaves out what this version does not understand, so that the list can
// get new kinds of rules.
func rules(entries []db.Entry) []message.Rule {
	out := []message.Rule{}
	for _, e := range entries {
		if r, err := message.FromEntry(e); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func fields(entries []db.Entry) []message.Field {
	out := []message.Field{}
	for _, e := range entries {
		if f, err := message.FieldFromEntry(e); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// byRegistry joins the names of a number that has more than one meaning.
func byRegistry(entries []db.Entry) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, e := range entries {
		if out[e.Registry] == nil {
			out[e.Registry] = map[string]string{}
		}
		if other := out[e.Registry][e.Prefix]; other != "" {
			e.Name = other + " or " + e.Name
		}
		out[e.Registry][e.Prefix] = e.Name
	}
	return out
}

// part is one of the Bluetooth lists: its file, its place in version.json and
// how to keep its entries in Data.
type part struct {
	file string
	list **db.List
	set  func([]db.Entry)
	copy func(from *Data)
}

func (d *Data) parts() []part {
	return []part{
		{companiesF, &d.Version.Bluetooth,
			func(e []db.Entry) { d.Companies = byNumber(e) }, func(from *Data) { d.Companies = from.Companies }},
		{servicesF, &d.Version.Services,
			func(e []db.Entry) { d.Services = byNumber(e) }, func(from *Data) { d.Services = from.Services }},
		{messagesF, &d.Version.Messages,
			func(e []db.Entry) { d.Messages = rules(e) }, func(from *Data) { d.Messages = from.Messages }},
		{valuesF, &d.Version.Values,
			func(e []db.Entry) { d.Values = fields(e) }, func(from *Data) { d.Values = from.Values }},
		{namesF, &d.Version.Names,
			func(e []db.Entry) { d.Names = byRegistry(e) }, func(from *Data) { d.Names = from.Names }},
	}
}

// fill decodes a Bluetooth list into Data.
func (p part) fill(data []byte) error {
	entries, err := decode(data, (*p.list).SHA256)
	if err != nil {
		return fmt.Errorf("Bluetooth list: %w", err)
	}
	p.set(entries)
	return nil
}

func read(dir string) *Data {
	v, err1 := os.ReadFile(filepath.Join(dir, verF))
	b, err2 := os.ReadFile(filepath.Join(dir, dataF))
	if err1 != nil || err2 != nil {
		return nil
	}
	ver, err := parseVersion(v)
	if err != nil {
		return nil
	}
	entries, err := decode(b, ver.SHA256)
	if err != nil {
		return nil
	}
	d := &Data{Index: db.NewIndex(entries), Version: ver}
	for _, p := range d.parts() {
		if *p.list == nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, p.file))
		if err != nil || p.fill(b) != nil {
			*p.list = nil // missing or damaged: download it again
		}
	}
	return d
}

// write replaces a file in one step, so readers never see half of it.
func write(dir, name string, body []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	// os.Chmod, unlike File.Chmod on older Go, also works on Windows.
	if err = errors.Join(err, f.Close(), os.Chmod(f.Name(), 0o644)); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

func get(ctx context.Context, o Options, name string) ([]byte, error) {
	url := strings.TrimRight(o.BaseURL, "/") + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Keep the bytes as published, so the checksum can be compared.
	req.Header.Set("Accept-Encoding", "identity")
	res, err := o.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: server said %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, maxSize))
}

func recent(o Options, limit time.Duration) bool {
	b, err := os.ReadFile(filepath.Join(o.Dir, checkF))
	if err != nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, string(b))
	// A time in the future means the clock moved, so check again.
	return err == nil && !t.After(o.Now) && o.Now.Sub(t) < limit
}

// refresh returns the current lists, saving those that are new.
func refresh(ctx context.Context, o Options, old *Data) (*Data, error) {
	ver, err := get(ctx, o, verF)
	if err != nil {
		return nil, err
	}
	v, err := parseVersion(ver)
	if err != nil {
		return nil, err
	}
	d := &Data{Version: v}
	files := map[string][]byte{}
	if old != nil && v.SHA256 == old.Version.SHA256 {
		d.Index = old.Index
	} else {
		data, err := get(ctx, o, dataF)
		if err != nil {
			return nil, err
		}
		entries, err := decode(data, v.SHA256)
		if err != nil {
			return nil, err
		}
		d.Index, files[dataF] = db.NewIndex(entries), data
	}

	var problem error
	if old == nil {
		old = &Data{}
	}
	had := old.parts()
	for i, p := range d.parts() {
		if *p.list == nil {
			continue
		}
		have := *had[i].list
		if have != nil && have.SHA256 == (*p.list).SHA256 {
			p.copy(old)
			continue
		}
		data, err := get(ctx, o, p.file)
		if err == nil {
			err = p.fill(data)
		}
		if err == nil {
			files[p.file] = data
			continue
		}
		// Addresses still work. Describe the list we have, not the new one.
		problem = errors.Join(problem, err)
		*p.list = have
		p.copy(old)
	}
	if problem != nil {
		if ver, err = json.Marshal(d.Version); err != nil {
			return nil, err
		}
	}

	if len(files) > 0 {
		for name, body := range files {
			problem = errors.Join(problem, write(o.Dir, name, body))
		}
		problem = errors.Join(problem, write(o.Dir, verF, ver))
	}
	d.Stale = problem
	return d, nil
}

// Load returns the lists, checking for newer ones at most once a day.
func Load(ctx context.Context, o Options) (*Data, error) {
	old := read(o.Dir)
	missing := old != nil && (o.Companies && old.Companies == nil || o.Services && old.Services == nil || o.Messages && old.Messages == nil)
	limit := every
	if old != nil && o.Details && (old.Values == nil || old.Names == nil) {
		limit = soon
	}
	if o.Offline || (!o.Force && old != nil && !missing && (o.NoCheck || recent(o, limit))) {
		if old == nil {
			return nil, errors.New("no saved list; run once without --offline")
		}
		return old, nil
	}
	if o.OnCheck != nil {
		o.OnCheck()
	}
	d, err := refresh(ctx, o, old)
	// Best effort: without it the only cost is checking again next time.
	_ = write(o.Dir, checkF, []byte(o.Now.UTC().Format(time.RFC3339)))
	if err == nil {
		return d, nil
	}
	if old == nil {
		return nil, err
	}
	old.Stale = err
	return old, nil
}
