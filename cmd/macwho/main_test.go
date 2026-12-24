package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parvez/macwho/internal/db"
)

func cached(t *testing.T) {
	dir := t.TempDir()
	data, _ := db.Encode([]db.Entry{
		{Prefix: "08EA40", Registry: "MA-L", Name: "Plain Co"},
		{Prefix: "02608C", Registry: "MA-L", Name: "Local Bit Co"},
		{Prefix: "70B3D5001", Registry: "MA-S", Name: "Small One"},
	})
	sum := sha256.Sum256(data)
	v, _ := json.Marshal(db.Version{Format: db.Format, Count: 3, SHA256: hex.EncodeToString(sum[:])})
	os.WriteFile(filepath.Join(dir, "vendors.tsv.gz"), data, 0o644)
	os.WriteFile(filepath.Join(dir, "version.json"), v, 0o644)
	t.Setenv("MACWHO_CACHE", dir)
}

func TestOutput(t *testing.T) {
	cached(t)
	for _, c := range []struct {
		args string
		code int
		out  string
	}{
		{"08:ea:40:01:02:03", 0, "Plain Co\n"},
		{"02:60:8c:00:00:01", 0, "Local Bit Co\n"},
		{"da:a1:19:00:00:00", 1, "randomized address\n"},
		{"01:00:5e:00:00:01", 1, "group address\n"},
		{"001122", 1, "unknown\n"},
		{"70B3D5", 1, "shared prefix, type more digits:\n  70B3D5001  Small One\n"},
		{"08EA40 001122", 1, "08EA40\tPlain Co\n001122\tunknown\n"},
		{"nonsense", 2, ""},
	} {
		var out, errs bytes.Buffer
		code := run(append(strings.Fields(c.args), "--offline"), &out, &errs)
		if code != c.code || out.String() != c.out {
			t.Errorf("%s: code %d, out %q, err %q", c.args, code, out.String(), errs.String())
		}
	}
}

func TestJSON(t *testing.T) {
	cached(t)
	var out, errs bytes.Buffer
	code := run([]string{"08EA40", "--json", "--offline"}, &out, &errs)
	want := `{"input":"08EA40","prefix":"08EA40","registry":"MA-L","vendor":"Plain Co","vendors":["Plain Co"],"randomized":false,"group":false,"shared":[]}` + "\n"
	if code != 0 || out.String() != want {
		t.Fatalf("%d %s %s", code, out.String(), errs.String())
	}
}

func TestUsageAndNoData(t *testing.T) {
	t.Setenv("MACWHO_CACHE", t.TempDir())
	var out, errs bytes.Buffer
	if c := run(nil, &out, &errs); c != 2 {
		t.Error("no arguments:", c)
	}
	if c := run([]string{"--bogus"}, &out, &errs); c != 2 {
		t.Error("unknown flag:", c)
	}
	if c := run([]string{"08EA40", "--offline"}, &out, &errs); c != 3 {
		t.Error("no data:", c)
	}
}
