package db

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

const hdr = "Registry,Assignment,Organization Name,Organization Address\n"

func TestParseCSV(t *testing.T) {
	in := "\ufeff" + hdr + "MA-L,08EA40,\"Shenzhen Bilian, \"\"Co\"\"\",\"addr\nline2\"\nMA-L,AABBCC,\"Tab\there\nand line\",x\nMA-L,080030,A,x\nMA-L,080030,B,x\n"
	got, err := ParseCSV(strings.NewReader(in), "MA-L")
	want := []Entry{{"08EA40", "MA-L", `Shenzhen Bilian, "Co"`}, {"AABBCC", "MA-L", "Tab here and line"}, {"080030", "MA-L", "A"}, {"080030", "MA-L", "B"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestParseCSVRejects(t *testing.T) {
	for name, in := range map[string]string{
		"error page":     "<html><body>503</body></html>",
		"empty":          "",
		"header only":    hdr,
		"wrong registry": hdr + "MA-M,0123456,A,x\n",
		"wrong length":   hdr + "MA-L,0123456,A,x\n",
		"not hex":        hdr + "MA-L,08EAZZ,A,x\n",
		"truncated":      hdr + "MA-L,08EA40,\"Cut off",
	} {
		if _, err := ParseCSV(strings.NewReader(in), "MA-L"); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestEncodeDecode(t *testing.T) {
	in := []Entry{{"BBBBBB", "MA-L", "Two, \"quoted\""}, {"AAAAAA", "MA-L", "Café 中文"}}
	a, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Encode([]Entry{in[1], in[0]})
	if !bytes.Equal(a, b) {
		t.Error("same entries in another order gave different bytes")
	}
	got, err := Decode(bytes.NewReader(a))
	if err != nil || !reflect.DeepEqual(got, []Entry{in[1], in[0]}) {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Decode(bytes.NewReader(a[:len(a)-6])); err == nil {
		t.Error("truncated data decoded")
	}
}

func TestLookup(t *testing.T) {
	ix := NewIndex([]Entry{
		{"08EA40", "MA-L", "Plain Co"},
		{"080030", "MA-L", "B"}, {"080030", "MA-L", "A"},
		{"70B3D5", "MA-L", "IEEE Registration Authority"},
		{"70B3D5001", "MA-S", "Small One"}, {"70B3D5002", "MA-S", "Small Two"},
		{"001BC5", "MA-L", "IEEE Registration Authority"},
		{"001BC5001", "IAB", "Old Block"},
		{"2C16DB", "MA-L", "IEEE Registration Authority"},
		{"2C16DB1", "MA-M", "Medium One"},
	})
	cases := []struct {
		hex, prefix string
		vendors     []string
		shared      int
	}{
		{"08EA40", "08EA40", []string{"Plain Co"}, 0},
		{"08EA40FFFFFF", "08EA40", []string{"Plain Co"}, 0},
		{"080030", "080030", []string{"A", "B"}, 0},
		{"70B3D5", "", nil, 2},
		{"70B3D50", "", nil, 2},
		{"70B3D5002ABC", "70B3D5002", []string{"Small Two"}, 0},
		{"70B3D5999ABC", "", nil, 0},
		{"001BC5001000", "001BC5001", []string{"Old Block"}, 0},
		{"2C16DB1ABCDE", "2C16DB1", []string{"Medium One"}, 0},
		{"2C16DB", "", nil, 1},
		{"123456", "", nil, 0},
	}
	for _, c := range cases {
		r := ix.Lookup(c.hex)
		if r.Prefix != c.prefix || !reflect.DeepEqual(r.Vendors, c.vendors) || len(r.Shared) != c.shared {
			t.Errorf("Lookup(%s) = %+v", c.hex, r)
		}
	}
}

func TestParseCompanies(t *testing.T) {
	got, err := ParseCompanies(strings.NewReader(`[{"code":0,"name":"First"},{"code":76,"name":"Apple,  Inc. "}]`), Bluetooth)
	want := []Entry{{"0000", Bluetooth, "First"}, {"004C", Bluetooth, "Apple, Inc."}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
	for name, in := range map[string]string{
		"error page": "<html>",
		"cut off":    `[{"code":1,"name":"A"},`,
		"empty":      "[]",
		"no code":    `[{"name":"A"}]`,
		"no name":    `[{"code":1,"name":" "}]`,
		"too big":    `[{"code":65536,"name":"A"}]`,
		"negative":   `[{"code":-1,"name":"A"}]`,
		"twice":      `[{"code":1,"name":"A"},{"code":1,"name":"B"}]`,
	} {
		if _, err := ParseCompanies(strings.NewReader(in), Bluetooth); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestParseCompaniesYAML(t *testing.T) {
	in := "# note\ncompany_identifiers:\n\n  - value: 0x1160\n    name: 'Example  Limited'\n\n  - value: 0x004c\n    name: \"Xi'an Co., Ltd.\"\n\n  - value: 0x0001\n    name: 'It''s # one: two'\n"
	got, err := ParseCompaniesYAML(strings.NewReader(in), "SIG")
	want := []Entry{{"1160", "SIG", "Example Limited"}, {"004C", "SIG", "Xi'an Co., Ltd."}, {"0001", "SIG", "It's # one: two"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, %v", got, err)
	}
	const head = "company_identifiers:\n"
	for name, in := range map[string]string{
		"empty":         "",
		"error page":    "<html>",
		"no companies":  head,
		"cut off":       head + "  - value: 0x0001\n",
		"cut off name":  head + "  - value: 0x0001\n    name: 'Exam",
		"no value":      head + "    name: 'A'\n",
		"two values":    head + "  - value: 0x0001\n  - value: 0x0002\n",
		"bad value":     head + "  - value: 0x00G1\n    name: 'A'\n",
		"long value":    head + "  - value: 0x00001\n    name: 'A'\n",
		"empty name":    head + "  - value: 0x0001\n    name: ' '\n",
		"no quotes":     head + "  - value: 0x0001\n    name: A\n",
		"stray quote":   head + "  - value: 0x0001\n    name: 'A'B'\n",
		"twice":         head + "  - value: 0x0001\n    name: 'A'\n  - value: 0x0001\n    name: 'B'\n",
		"unknown field": head + "  - value: 0x0001\n    label: 'A'\n",
	} {
		if got, err := ParseCompaniesYAML(strings.NewReader(in), "SIG"); err == nil {
			t.Errorf("%s: want error, got %q", name, got)
		}
	}
}
