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
		{"01:00:5e:00:00:01", 1, "group address, or a random Bluetooth address\n"},
		{"4B:4C:0D:49:4D:C5", 1, "group address, or a random Bluetooth address\n"},
		{"001122", 1, "unknown\n"},
		{"70B3D5", 1, "shared prefix, type more digits:\n  70B3D5001  Small One\n"},
		{"08EA40 001122", 1, "08EA40\tPlain Co\n001122\tunknown\n"},
		{"nonsense", 2, ""},
	} {
		var out, errs bytes.Buffer
		code := run(append(strings.Fields(c.args), "--offline"), nil, &out, &errs)
		if code != c.code || out.String() != c.out {
			t.Errorf("%s: code %d, out %q, err %q", c.args, code, out.String(), errs.String())
		}
	}
}

func TestJSON(t *testing.T) {
	cached(t)
	var out, errs bytes.Buffer
	code := run([]string{"08EA40", "--json", "--offline"}, nil, &out, &errs)
	want := `{"input":"08EA40","prefix":"08EA40","registry":"MA-L","vendor":"Plain Co","vendors":["Plain Co"],"randomized":false,"group":false,"shared":[]}` + "\n"
	if code != 0 || out.String() != want {
		t.Fatalf("%d %s %s", code, out.String(), errs.String())
	}
}

func TestUsageAndNoData(t *testing.T) {
	t.Setenv("MACWHO_CACHE", t.TempDir())
	var out, errs bytes.Buffer
	if c := run(nil, nil, &out, &errs); c != 2 {
		t.Error("no arguments:", c)
	}
	if c := run([]string{"--bogus"}, nil, &out, &errs); c != 2 {
		t.Error("unknown flag:", c)
	}
	if c := run([]string{"08EA40", "--offline"}, nil, &out, &errs); c != 3 {
		t.Error("no data:", c)
	}
}

func TestPiped(t *testing.T) {
	cached(t)
	for _, c := range []struct {
		name, in string
		code     int
		out      string
	}{
		{"mac arp", "? (192.168.1.1) at 8:ea:40:1:2:3 on en0 ifscope [ethernet]\n? (192.168.1.9) at (incomplete) on en0\n", 0, "8:ea:40:1:2:3\tPlain Co\n"},
		{"windows arp", "  192.168.1.1    08-ea-40-01-02-03   dynamic\r\n", 0, "08-ea-40-01-02-03\tPlain Co\n"},
		{"list of prefixes", "08EA40\n001122\n", 1, "08EA40\tPlain Co\n001122\tunknown\n"},
		{"nothing to find", "hello\n", 2, ""},
		{"empty", "", 2, ""},
	} {
		var out, errs bytes.Buffer
		code := run([]string{"--offline"}, strings.NewReader(c.in), &out, &errs)
		if code != c.code || out.String() != c.out {
			t.Errorf("%s: code %d, out %q, err %q", c.name, code, out.String(), errs.String())
		}
		if c.code == 2 && !strings.Contains(errs.String(), "no MAC address") {
			t.Errorf("%s: err %q", c.name, errs.String())
		}
	}
}

// A script's own input must not be read when addresses are given.
func TestArgumentsWinOverPipe(t *testing.T) {
	cached(t)
	in := strings.NewReader("02:60:8c:00:00:01\n")
	var out, errs bytes.Buffer
	if c := run([]string{"08EA40", "--offline"}, in, &out, &errs); c != 0 || out.String() != "Plain Co\n" || in.Len() != 18 {
		t.Fatalf("code %d, out %q, left %d", c, out.String(), in.Len())
	}
}

func TestCompany(t *testing.T) {
	cached(t)
	var out, errs bytes.Buffer
	if c := run([]string{"0x004C", "--offline"}, nil, &out, &errs); c != 3 || !strings.Contains(errs.String(), "--offline") {
		t.Fatalf("no list: %d %q", c, errs.String())
	}
	dir := os.Getenv("MACWHO_CACHE")
	data, _ := db.Encode([]db.Entry{{Prefix: "004C", Registry: db.Bluetooth, Name: "Apple, Inc."}})
	sum := sha256.Sum256(data)
	var v db.Version
	raw, _ := os.ReadFile(filepath.Join(dir, "version.json"))
	json.Unmarshal(raw, &v)
	v.Bluetooth = &db.List{Count: 1, SHA256: hex.EncodeToString(sum[:])}
	services, _ := db.Encode([]db.Entry{
		{Prefix: "FD5A", Registry: db.Member, Name: "Samsung"},
		{Prefix: "180D", Registry: db.Service, Name: "Heart Rate"},
		{Prefix: "FFF6", Registry: db.SDO, Name: "Matter"},
	})
	sum = sha256.Sum256(services)
	v.Services = &db.List{Count: 3, SHA256: hex.EncodeToString(sum[:])}
	raw, _ = json.Marshal(v)
	os.WriteFile(filepath.Join(dir, "version.json"), raw, 0o644)
	os.WriteFile(filepath.Join(dir, "bluetooth-companies.tsv.gz"), data, 0o644)
	os.WriteFile(filepath.Join(dir, "bluetooth-services.tsv.gz"), services, 0o644)
	for _, c := range []struct {
		args string
		code int
		out  string
	}{
		{"0x004C", 0, "Apple, Inc.\n"},
		{"0x4c", 0, "Apple, Inc.\n"},
		{"0x0003", 1, "unknown\n"},
		{"0x4C 08EA40", 0, "0x4C\tApple, Inc.\n08EA40\tPlain Co\n"},
		{"0x4C --json", 0, `{"input":"0x4C","prefix":"0x004C","registry":"Bluetooth","vendor":"Apple, Inc.","vendors":["Apple, Inc."],"randomized":false,"group":false,"shared":[]}` + "\n"},
		{"0x12345", 2, ""},
		{"service:fd5a", 0, "Samsung\n"},
		{"service:180D", 0, "standard service: Heart Rate\n"},
		{"0000fff6-0000-1000-8000-00805f9b34fb", 0, "standard service: Matter\n"},
		{"service:0001", 1, "unknown\n"},
		{"service:FD5A 0x4C 08EA40", 0, "service:FD5A\tSamsung\n0x4C\tApple, Inc.\n08EA40\tPlain Co\n"},
		{"service:180D --json", 0, `{"input":"service:180D","prefix":"0x180D","registry":"Bluetooth service","vendor":"","vendors":[],"service":"Heart Rate","randomized":false,"group":false,"shared":[]}` + "\n"},
	} {
		var out, errs bytes.Buffer
		code := run(append(strings.Fields(c.args), "--offline"), nil, &out, &errs)
		if code != c.code || out.String() != c.out {
			t.Errorf("%s: code %d, out %q, err %q", c.args, code, out.String(), errs.String())
		}
	}
}

func TestBroadcast(t *testing.T) {
	cached(t)
	var out, errs bytes.Buffer
	if c := run([]string{"0x004C:12021003", "--offline"}, nil, &out, &errs); c != 3 {
		t.Fatalf("no list: %d %q", c, errs.String())
	}
	dir := os.Getenv("MACWHO_CACHE")
	var v db.Version
	raw, _ := os.ReadFile(filepath.Join(dir, "version.json"))
	json.Unmarshal(raw, &v)
	save := func(file string, entries ...db.Entry) *db.List {
		data, _ := db.Encode(entries)
		os.WriteFile(filepath.Join(dir, file), data, 0o644)
		sum := sha256.Sum256(data)
		return &db.List{Count: len(entries), SHA256: hex.EncodeToString(sum[:])}
	}
	v.Bluetooth = save("bluetooth-companies.tsv.gz", db.Entry{Prefix: "004C", Registry: db.Bluetooth, Name: "Apple, Inc."})
	v.Services = save("bluetooth-services.tsv.gz",
		db.Entry{Prefix: "FEED", Registry: db.Member, Name: "Tile, Inc."}, db.Entry{Prefix: "180D", Registry: db.Service, Name: "Heart Rate"})
	v.Messages = save("bluetooth-messages.tsv.gz",
		db.Entry{Prefix: "004C", Registry: "company", Name: "1202\tFFFF\tAirTag\tFind My\tOwner nearby\tconfirmed\thttps://x"},
		db.Entry{Prefix: "FEED", Registry: "service", Name: "02\tFF\tTile\t\t\treported\thttps://x"})
	v.Values = save("bluetooth-values.tsv.gz",
		db.Entry{Prefix: "FEED", Registry: "service", Name: "0201\tFFFF\tBattery\t2\t1\tnumber\t1\t%\t\thttps://x"})
	v.Names = save("bluetooth-names.tsv.gz", db.Entry{Prefix: "0016", Registry: db.ADType, Name: "Service Data"})
	raw, _ = json.Marshal(v)
	os.WriteFile(filepath.Join(dir, "version.json"), raw, 0o644)

	for _, c := range []struct {
		args []string
		in   string
		code int
		out  string
	}{
		{[]string{"service:FEED:020132"}, "", 0, "Tile, Inc.: Tile (likely) [Battery: 50%]\n"},
		{[]string{"--json", "packet:0616EDFE020132"}, "", 0,
			`{"input":"packet:0616EDFE020132","prefix":"","registry":"","vendor":"Tile, Inc.","vendors":["Tile, Inc."],"randomized":false,"group":false,"shared":[],` +
				`"messages":[{"id":"service:FEED","registry":"Bluetooth member","name":"Tile, Inc.","data":"020132","type":"Tile","message":"","status":"","confidence":"reported","source":"https://x","values":[{"name":"Battery","value":"50%"}]}],` +
				`"packet":[{"type":"0x16","name":"Service Data","value":"Tile, Inc. (FEED): 020132"}]}` + "\n"},
		{[]string{"0x004C:12021003"}, "", 0, "Apple, Inc.: AirTag, Owner nearby\n"},
		{[]string{"0x004C:0100"}, "", 1, "Apple, Inc.: unknown message\n"},
		{[]string{"0x1234:0100"}, "", 1, "0x1234: unknown message\n"},
		{[]string{"service:FEED:0200"}, "", 0, "Tile, Inc.: Tile (likely)\n"},
		{[]string{"packet:03030D1807FF4C0012021003"}, "", 0, "Apple, Inc.: AirTag, Owner nearby\nHeart Rate: standard service\n"},
		{[]string{"packet:03030D1807FF4C0012021003", "0x004C"}, "", 0,
			"packet:03030D1807FF4C0012021003\tApple, Inc.: AirTag, Owner nearby; Heart Rate: standard service\n0x004C\tApple, Inc.\n"},
		{nil, "packet:07FF4C0012021003\nservice:FEED:0200\n", 0,
			"packet:07FF4C0012021003\tApple, Inc.: AirTag, Owner nearby\nservice:FEED:0200\tTile, Inc.: Tile (likely)\n"},
		{[]string{"--json", "0x004C:12021003"}, "", 0,
			`{"input":"0x004C:12021003","prefix":"","registry":"","vendor":"Apple, Inc.","vendors":["Apple, Inc."],"randomized":false,"group":false,"shared":[],` +
				`"messages":[{"id":"0x004C","registry":"Bluetooth","name":"Apple, Inc.","data":"12021003","type":"AirTag","message":"Find My","status":"Owner nearby","confidence":"confirmed","source":"https://x"}]}` + "\n"},
	} {
		out.Reset()
		errs.Reset()
		code := run(append(c.args, "--offline"), strings.NewReader(c.in), &out, &errs)
		if code != c.code || out.String() != c.out {
			t.Errorf("%v: code %d, out %q, err %q", c.args, code, out.String(), errs.String())
		}
	}
}
