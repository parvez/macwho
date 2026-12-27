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

func TestParseYAML(t *testing.T) {
	for name, c := range map[string]struct {
		in   string
		want []Entry
	}{
		"companies": {"company_identifiers:\n\n  - value: 0x1160\n    name: 'Example  Limited'\n\n  - value: 0x004c\n    name: \"Xi'an Co., Ltd.\"\n\n  - value: 0x0001\n    name: 'It''s # one: two'\n",
			[]Entry{{"1160", "R", "Example Limited"}, {"004C", "R", "Xi'an Co., Ltd."}, {"0001", "R", "It's # one: two"}}},
		"services": {"# note\n\nuuids:\n - uuid: 0x1800\n   name: GAP\n   id: org.bluetooth.service.gap\n - uuid: 0xFEFF\n   name: \"The \\\"A\\\" Co.\"\n - uuid: 0xFEFE\n   name: Draeger: Medical\n",
			[]Entry{{"1800", "R", "GAP"}, {"FEFF", "R", `The "A" Co.`}, {"FEFE", "R", "Draeger: Medical"}}},
		"appearances": {"appearance_values:\n - category: 0x001\n   name: Phone\n - category: 0x003\n   name: Watch\n   subcategory:\n    - value: 0x01\n      name: Sports Watch\n    - value: 0x3F\n      name: Last\n",
			[]Entry{{"0040", Appearance, "Phone"}, {"00C0", Appearance, "Watch"}, {"00C1", Appearance, "Sports Watch"}, {"00FF", Appearance, "Last"}}},
		"packet parts": {"ad_types:\n - value: 0x10\n   name: Device ID\n   reference: A, B: C\n - value: 0x10\n   name: Security\n   reference: D\n",
			[]Entry{{"0010", ADType, "Device ID"}, {"0010", ADType, "Security"}}},
		"links": {"uri_schemes:\n - value: 0x0016\n   name: \"http:\"\n",
			[]Entry{{"0016", URIScheme, "http:"}}},
	} {
		registry := c.want[0].Registry
		got, err := ParseYAML(strings.NewReader(c.in), registry)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	const head = "uuids:\n"
	for name, in := range map[string]string{
		"empty":         "",
		"error page":    "<html>",
		"no items":      head,
		"cut off":       head + " - uuid: 0x0001\n",
		"cut off name":  head + " - uuid: 0x0001\n   name: 'Exam",
		"no number":     head + "   name: A\n",
		"two numbers":   head + " - uuid: 0x0001\n - uuid: 0x0002\n",
		"bad number":    head + " - uuid: 0x00G1\n   name: A\n",
		"long number":   head + " - uuid: 0x00001\n   name: A\n",
		"no 0x":         head + " - uuid: 0001\n   name: A\n",
		"empty name":    head + " - uuid: 0x0001\n   name: ' '\n",
		"stray quote":   head + " - uuid: 0x0001\n   name: 'A'B'\n",
		"twice":         head + " - uuid: 0x0001\n   name: A\n - uuid: 0x0001\n   name: B\n",
		"unknown field": head + " - uuid: 0x0001\n   label: A\n",
	} {
		if got, err := ParseYAML(strings.NewReader(in), "R"); err == nil {
			t.Errorf("%s: want error, got %q", name, got)
		}
	}
}

func TestParseAppearancesRejects(t *testing.T) {
	const head = "appearance_values:\n - category: 0x003\n   name: Watch\n   subcategory:\n"
	for name, in := range map[string]string{
		"value too big":    head + "    - value: 0x40\n      name: A\n",
		"category too big": "appearance_values:\n - category: 0x400\n   name: A\n",
		"twice":            head + "    - value: 0x01\n      name: A\n    - value: 0x01\n      name: B\n",
		"cut off":          head + "    - value: 0x01\n",
	} {
		if got, err := ParseYAML(strings.NewReader(in), Appearance); err == nil {
			t.Errorf("%s: want error, got %q", name, got)
		}
	}
}
