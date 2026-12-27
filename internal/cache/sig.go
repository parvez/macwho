package cache

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/parvez/macwho/internal/db"
)

// SIGURL is the company list at its source, the Bluetooth SIG. It has new
// companies some weeks before the published list does.
const SIGURL = "https://bitbucket.org/bluetooth-SIG/public/raw/main/assigned_numbers/company_identifiers/company_identifiers.yaml"

const (
	sigF      = "sig-companies.yaml"
	sigCheckF = "sig-checked"
)

// sigMin is the fewest companies a real download can have.
var sigMin = 3500

func parseSIG(raw []byte) (map[string]string, error) {
	entries, err := db.ParseCompaniesYAML(bytes.NewReader(raw), "Bluetooth SIG")
	if err != nil {
		return nil, err
	}
	if len(entries) < sigMin {
		return nil, fmt.Errorf("Bluetooth SIG: only %d companies, expected at least %d", len(entries), sigMin)
	}
	m := make(map[string]string, len(entries))
	for _, e := range entries {
		m[e.Prefix] = e.Name
	}
	return m, nil
}

// addSIG puts the names from the Bluetooth SIG over the published ones. It is
// only downloaded when a company ID is looked up or an update is asked for, and
// without it the published names still work.
func addSIG(ctx context.Context, o Options, d *Data, notice func()) {
	if o.SIGURL == "" || (!o.Companies && !o.Force) {
		return
	}
	var names map[string]string
	if raw, err := os.ReadFile(filepath.Join(o.Dir, sigF)); err == nil {
		names, _ = parseSIG(raw)
	}
	if !o.Offline && (o.Force || (!o.NoCheck && !recent(o, sigCheckF))) {
		notice()
		raw, err := getURL(ctx, o, o.SIGURL)
		var latest map[string]string
		if err == nil {
			latest, err = parseSIG(raw)
		}
		if err == nil {
			names, err = latest, write(o.Dir, sigF, raw)
		}
		d.SIGProblem = err
		// As in Load: a failure waits a day too, and this is best effort.
		_ = write(o.Dir, sigCheckF, []byte(o.Now.UTC().Format(time.RFC3339)))
	}
	if names == nil {
		return
	}
	d.SIGCount = len(names)
	all := maps.Clone(d.Companies)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, names)
	d.Companies = all
}
