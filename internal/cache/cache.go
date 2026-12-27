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
)

const (
	every      = 24 * time.Hour
	maxSize    = 100 << 20
	dataF      = "vendors.tsv.gz"
	companiesF = "bluetooth-companies.tsv.gz"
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
	// Companies says that the Bluetooth list is needed, so go online if it was
	// never saved, as after updating from a macwho that did not have it.
	Companies bool
	// SIGURL is where to get the Bluetooth SIG's own list, or empty not to.
	SIGURL string
	// OnCheck, if set, runs just before going online.
	OnCheck func()
}

// Data is the loaded lists. Stale says why they could not be refreshed or saved.
type Data struct {
	Index *db.Index
	// Companies has the names by Bluetooth company ID (4 uppercase hex digits).
	// It is nil when that list is missing.
	Companies map[string]string
	// SIGCount is how many of them the Bluetooth SIG's own list has, and
	// SIGProblem why that list could not be refreshed or saved.
	SIGCount   int
	SIGProblem error
	Version    db.Version
	Stale      error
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

func names(data []byte, want string) (map[string]string, error) {
	entries, err := decode(data, want)
	if err != nil {
		return nil, fmt.Errorf("Bluetooth list: %w", err)
	}
	m := make(map[string]string, len(entries))
	for _, e := range entries {
		m[e.Prefix] = e.Name
	}
	return m, nil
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
	if ver.Bluetooth != nil {
		if b, err := os.ReadFile(filepath.Join(dir, companiesF)); err == nil {
			d.Companies, _ = names(b, ver.Bluetooth.SHA256)
		}
		if d.Companies == nil {
			d.Version.Bluetooth = nil // missing or damaged: download it again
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
	return getURL(ctx, o, strings.TrimRight(o.BaseURL, "/")+"/"+name)
}

func getURL(ctx context.Context, o Options, url string) ([]byte, error) {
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

func recent(o Options, stamp string) bool {
	b, err := os.ReadFile(filepath.Join(o.Dir, stamp))
	if err != nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, string(b))
	// A time in the future means the clock moved, so check again.
	return err == nil && !t.After(o.Now) && o.Now.Sub(t) < every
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
	var saved *db.List
	if old != nil {
		d.Companies, saved = old.Companies, old.Version.Bluetooth
	}
	if v.Bluetooth != nil && (saved == nil || v.Bluetooth.SHA256 != saved.SHA256) {
		data, err := get(ctx, o, companiesF)
		var m map[string]string
		if err == nil {
			m, err = names(data, v.Bluetooth.SHA256)
		}
		if err == nil {
			d.Companies, files[companiesF] = m, data
		} else {
			// Addresses still work. Describe the list we have, not the new one.
			problem, d.Version.Bluetooth = err, saved
			if ver, err = json.Marshal(d.Version); err != nil {
				return nil, err
			}
		}
	} else if v.Bluetooth == nil {
		d.Companies = nil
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
	told := false
	notice := func() {
		if !told && o.OnCheck != nil {
			o.OnCheck()
		}
		told = true
	}
	d, err := loadPublished(ctx, o, notice)
	if err != nil {
		return nil, err
	}
	addSIG(ctx, o, d, notice)
	return d, nil
}

func loadPublished(ctx context.Context, o Options, notice func()) (*Data, error) {
	old := read(o.Dir)
	missing := o.Companies && old != nil && old.Companies == nil
	if o.Offline || (!o.Force && old != nil && !missing && (o.NoCheck || recent(o, checkF))) {
		if old == nil {
			return nil, errors.New("no saved list; run once without --offline")
		}
		return old, nil
	}
	notice()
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
