package mac

import (
	"slices"
	"testing"
)

func TestParseFormats(t *testing.T) {
	for _, in := range []string{"08:EA:40:01:02:03", "08-ea-40-01-02-03", "08ea.4001.0203", "08EA40010203", "8:ea:40:1:2:3", " 08:ea:40:01:02:03\n"} {
		a, err := Parse(in)
		if err != nil || a.Hex != "08EA40010203" {
			t.Errorf("Parse(%q) = %q, %v", in, a.Hex, err)
		}
	}
	for in, want := range map[string]string{"08EA40": "08EA40", "08:ea:40": "08EA40", "08EA401": "08EA401"} {
		a, err := Parse(in)
		if err != nil || a.Hex != want {
			t.Errorf("Parse(%q) = %q, %v", in, a.Hex, err)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{"", "08EA4", "zz:zz:zz", "08EA400102030", "08:ea:40:01:02:03:04", "08:ea-40", "08::40", "123:45:67", "hello"} {
		if a, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) = %q, want error", in, a.Hex)
		}
	}
}

func TestFlags(t *testing.T) {
	for in, want := range map[string][2]bool{
		"DA:A1:19:00:00:00": {true, false},
		"01:00:5E:00:00:01": {false, true},
		"08:EA:40:00:00:00": {false, false},
		"FF:FF:FF:FF:FF:FF": {true, true},
	} {
		a, _ := Parse(in)
		if got := [2]bool{a.Randomized(), a.Group()}; got != want {
			t.Errorf("%s: randomized,group = %v, want %v", in, got, want)
		}
	}
}

func TestFind(t *testing.T) {
	for in, want := range map[string][]string{
		"? (10.0.0.1) at 8:ea:40:1:2:3 on en0":               {"8:ea:40:1:2:3"},
		"08:ea:40:01:02:03 > ff:ff:ff:ff:ff:ff, ethertype":   {"08:ea:40:01:02:03", "ff:ff:ff:ff:ff:ff"},
		`{"mac":"08:EA:40:01:02:03","ip":"10.0.0.1"}`:        {"08:EA:40:01:02:03"},
		"Internet 10.0.0.1 5 08ea.4001.0203 ARPA":            {"08ea.4001.0203"},
		"It is 08-ea-40-01-02-03.":                           {"08-ea-40-01-02-03"},
		" 08EA40 \r\n\n08:ea:40\n":                           {"08EA40", "08:ea:40"},
		"at 12:34:56 on 2026-12-25 from 192.168.1.1":         nil,
		"inet6 fe80::1 2001:db8:0:1:2:3:4:5 1:2:3:4:5:6:7:8": nil,
		"commit 08ea40 added 123456789012 bytes":             nil,
		"hello":                                              nil,
	} {
		if got := Find(in); !slices.Equal(got, want) {
			t.Errorf("Find(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseCompany(t *testing.T) {
	for in, want := range map[string]string{"0x004C": "004C", "0x4c": "004C", " 0X0 ": "0000", "0xFFFF": "FFFF"} {
		if got, ok := ParseCompany(in); !ok || got != want {
			t.Errorf("%q = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "0x", "004C", "76", "0x004C0", "0x00G0", "08EA40", "0x0x1"} {
		if got, ok := ParseCompany(in); ok {
			t.Errorf("%q = %q, want no match", in, got)
		}
	}
}

// Linux prints flags such as 0x2 next to addresses. They are not company IDs.
func TestFindCompany(t *testing.T) {
	got := Find("0x004C\nservice:FD5A\n192.168.1.1 0x1 0x2 08:ea:40:01:02:03 * eth0\n")
	if len(got) != 3 || got[0] != "0x004C" || got[1] != "service:FD5A" || got[2] != "08:ea:40:01:02:03" {
		t.Fatalf("%q", got)
	}
}

func TestParseService(t *testing.T) {
	for in, want := range map[string]string{
		"service:FD5A": "FD5A", " Service: 0xfd5a ": "FD5A", "service:f": "000F",
		"0000fd5a-0000-1000-8000-00805f9b34fb":         "FD5A",
		"service:0000180D-0000-1000-8000-00805F9B34FB": "180D",
	} {
		if got, ok := ParseService(in); !ok || got != want {
			t.Errorf("%q = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "service:", "FD5A", "0xFD5A", "service:FD5A0", "service:xyz", "service:0x",
		"6e400001-b5a3-f393-e0a9-e50e24dcca9e", "0001fd5a-0000-1000-8000-00805f9b34fb", "fd5a-0000-1000-8000-00805f9b34fb"} {
		if got, ok := ParseService(in); ok {
			t.Errorf("%q = %q, want no match", in, got)
		}
	}
}
