package message

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/parvez/macwho/internal/db"
)

func fieldList(t testing.TB) []Field {
	t.Helper()
	f, err := os.Open("../../messages/values.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fields, err := ParseFields(f)
	if err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestValueExamples(t *testing.T) {
	fields := fieldList(t)
	raw, err := os.ReadFile("../../messages/values-examples.tsv")
	if err != nil {
		t.Fatal(err)
	}
	formats := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		input, want, _ := strings.Cut(line, "\t")
		want, _, _ = strings.Cut(want, "\t")
		parts, ok := ParseInput(input)
		var got []string
		for _, p := range parts {
			for _, data := range p.Messages() {
				for _, v := range Values(fields, p.Kind, p.ID, data) {
					got = append(got, v.Name+": "+v.Value)
				}
			}
		}
		if text := strings.Join(got, "; "); !ok || text != want {
			t.Errorf("%s: %q, want %q", input, text, want)
		}
		for _, f := range fields {
			formats[f.Format] = formats[f.Format] || strings.Contains(want, f.Name+": ")
		}
	}
	for format, used := range formats {
		if !used && format != "bthome" {
			t.Errorf("no example for %s", format)
		}
	}
}

func TestFieldsSurvivePublishing(t *testing.T) {
	for _, f := range fieldList(t) {
		back, err := FieldFromEntry(f.Entry())
		if err != nil || !reflect.DeepEqual(back, f) {
			t.Errorf("%s %s: %v", f.ID, f.Name, err)
		}
	}
}

func TestParseFieldsRejects(t *testing.T) {
	const good = "company\t004C\t12\tFF\tA\t1\t2\tnumber\t0.1\tV\t0=|1=B\thttps://x"
	const reading = "bthome\t0001\t\t\tA\t\t1\tnumber\t1\t\t\thttps://x"
	if _, err := ParseFields(strings.NewReader("# note\n\n" + good + "\n" + reading + "\n")); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"empty":           "# note\n",
		"columns":         "company\t004C\n",
		"kind":            strings.Replace(good, "company", "maker", 1),
		"id":              strings.Replace(good, "004C", "4C", 1),
		"mask":            strings.Replace(good, "FF", "FFFF", 1),
		"ignored bits":    strings.Replace(good, "FF", "F0", 1),
		"no name":         strings.Replace(good, "\tA\t", "\t\t", 1),
		"start":           strings.Replace(good, "\t1\t2\t", "\tx\t2\t", 1),
		"length":          strings.Replace(good, "\t1\t2\t", "\t1\t9\t", 1),
		"format":          strings.Replace(good, "number", "roman", 1),
		"factor":          strings.Replace(good, "0.1", "x", 1),
		"words":           strings.Replace(good, "1=B", "B", 1),
		"no source":       strings.Replace(good, "https://x", "", 1),
		"twice":           good + "\n" + good,
		"reading twice":   reading + "\n" + strings.Replace(reading, "\tA\t", "\tB\t", 1),
		"reading matches": strings.Replace(reading, "\t\t\tA", "\t01\tFF\tA", 1),
		"nested":          strings.Replace(reading, "number", "bthome", 1),
	} {
		if _, err := ParseFields(strings.NewReader(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPacket(t *testing.T) {
	names := Names{
		Companies: map[string]db.Entry{"004C": {Name: "Apple, Inc."}},
		Services:  map[string]db.Entry{"180D": {Name: "Heart Rate"}, "FEED": {Name: "Tile, Inc."}},
		Others: map[string]map[string]string{
			db.ADType:     {"0001": "Flags", "0009": "Complete Local Name"},
			db.Appearance: {"0040": "Phone"},
		},
	}
	for input, want := range map[string]string{
		"packet:020106":                               "0x01 Flags: Discoverable, Bluetooth Low Energy only",
		"packet: 07 ff 4c 00 12 02 10 03":             "0xFF : Apple, Inc. (0x004C): 12021003",
		"packet:05FF34120102":                         "0xFF : 0x1234: 0102",
		"packet:0409486921":                           "0x09 Complete Local Name: Hi!",
		"packet:04091B5B41":                           "0x09 Complete Local Name: [A",
		"packet:020AF9":                               "0x0A : -7 dBm",
		"packet:0319410002":                           "0x19 : Phone",
		"packet:0319FF7F":                             "0x19 : FF7F",
		"packet:05030D18EDFE":                         "0x03 : Heart Rate (180D), Tile, Inc. (FEED)",
		"packet:0416EDFE02":                           "0x16 : Tile, Inc. (FEED): 02",
		"packet:0316EDFE":                             "0x16 : Tile, Inc. (FEED)",
		"packet:1107FB349B5F80000080001000000D180000": "0x07 : Heart Rate (180D)",
		"packet:110778563412785634127856341278563412": "0x07 : 12345678-1234-5678-1234-567812345678",
		"packet:020106" + "09FF4C00":                  "0x01 Flags: Discoverable, Bluetooth Low Energy only; 0xFF : 4C00 (cut short)",
		"packet:0201000000":                           "0x01 Flags: 00",
		"packet:zz":                                   "",
		"0x004C:12021003":                             "",
	} {
		var got []string
		for _, p := range Packet(input, names) {
			got = append(got, p.Type+" "+p.Name+": "+p.Value)
		}
		if text := strings.Join(got, "; "); text != want {
			t.Errorf("%s: %q, want %q", input, text, want)
		}
	}
}

func FuzzValues(f *testing.F) {
	fields := fieldList(f)
	f.Add("service:FCD2:4002CA0903BF13")
	f.Add("service:FEAA:1012016578616D706C6507")
	f.Add("packet:020106")
	f.Fuzz(func(t *testing.T, s string) {
		parts, _ := ParseInput(s)
		for _, p := range parts {
			for _, data := range p.Messages() {
				Values(fields, p.Kind, p.ID, data)
			}
		}
		Packet(s, Names{})
	})
}
