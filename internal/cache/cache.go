// Package cache keeps a local copy of the vendor list and refreshes it.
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
	every   = 24 * time.Hour
	maxSize = 100 << 20
	dataF   = "vendors.tsv.gz"
	verF    = "version.json"
	checkF  = "checked"
)

type Options struct {
	Dir, BaseURL   string
	Offline, Force bool
	Now            time.Time
	Client         *http.Client
	// NoCheck uses the saved list without looking for a newer one.
	NoCheck bool
	// OnCheck, if set, runs just before going online.
	OnCheck func()
}

// Data is the loaded list. Stale says why it could not be refreshed or saved.
type Data struct {
	Index   *db.Index
	Version db.Version
	Stale   error
}

func parse(version, data []byte) (*Data, error) {
	var v db.Version
	if err := json.Unmarshal(version, &v); err != nil {
		return nil, fmt.Errorf("version.json: %w", err)
	}
	if v.Format != db.Format {
		return nil, fmt.Errorf("list format %d needs a newer macwho", v.Format)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != v.SHA256 {
		return nil, errors.New("checksum does not match")
	}
	entries, err := db.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return &Data{Index: db.NewIndex(entries), Version: v}, nil
}

func read(dir string) *Data {
	v, err1 := os.ReadFile(filepath.Join(dir, verF))
	b, err2 := os.ReadFile(filepath.Join(dir, dataF))
	if err1 != nil || err2 != nil {
		return nil
	}
	d, err := parse(v, b)
	if err != nil {
		return nil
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

func recent(o Options) bool {
	b, err := os.ReadFile(filepath.Join(o.Dir, checkF))
	if err != nil {
		return false
	}
	t, err := time.Parse(time.RFC3339, string(b))
	// A time in the future means the clock moved, so check again.
	return err == nil && !t.After(o.Now) && o.Now.Sub(t) < every
}

// refresh returns the current list, saving it if it is new.
func refresh(ctx context.Context, o Options, old *Data) (*Data, error) {
	ver, err := get(ctx, o, verF)
	if err != nil {
		return nil, err
	}
	var v db.Version
	if err := json.Unmarshal(ver, &v); err != nil {
		return nil, fmt.Errorf("version.json: %w", err)
	}
	if old != nil && v.SHA256 == old.Version.SHA256 {
		return old, nil
	}
	data, err := get(ctx, o, dataF)
	if err != nil {
		return nil, err
	}
	d, err := parse(ver, data)
	if err != nil {
		return nil, err
	}
	d.Stale = errors.Join(write(o.Dir, dataF, data), write(o.Dir, verF, ver))
	return d, nil
}

// Load returns the list, checking for a newer one at most once a day.
func Load(ctx context.Context, o Options) (*Data, error) {
	old := read(o.Dir)
	if o.Offline || (!o.Force && old != nil && (o.NoCheck || recent(o))) {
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
