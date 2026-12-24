package mac

import "testing"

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
