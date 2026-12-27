package message

import (
	"os"
	"strings"
	"testing"
)

func list(t *testing.T) []Rule {
	t.Helper()
	f, err := os.Open("../../messages/messages.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rules, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func explain(rules []Rule, parts []Part) string {
	var out []string
	for _, p := range parts {
		for _, data := range p.Messages() {
			if r, ok := Match(rules, p.Kind, p.ID, data); ok {
				out = append(out, r.String())
			} else {
				out = append(out, "unknown")
			}
		}
	}
	return strings.Join(out, "; ")
}

func TestExamples(t *testing.T) {
	rules := list(t)
	raw, err := os.ReadFile("../../messages/examples.tsv")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		parts, ok := ParseInput(f[0])
		if got := explain(rules, parts); !ok || got != f[1] {
			t.Errorf("%s: %q, want %q", f[0], got, f[1])
		}
		n++
	}
	if n < 20 {
		t.Fatalf("only %d examples", n)
	}
}

// Every rule has to win for some message, or it is never used.
func TestEveryRuleIsUsed(t *testing.T) {
	rules := list(t)
	for _, r := range rules {
		if got, _ := Match(rules, r.Kind, r.ID, r.Value); got.String() != r.String() {
			t.Errorf("%s %X: %s, want %s", r.ID, r.Value, got, r)
		}
		back, err := FromEntry(r.Entry())
		if err != nil || back.Entry() != r.Entry() {
			t.Errorf("%s %X does not survive publishing: %v", r.ID, r.Value, err)
		}
	}
}

func TestParseRejects(t *testing.T) {
	const good = "company\t004C\t1202\tFFFF\tA\t\t\treported\thttps://x"
	if _, err := Parse(strings.NewReader("# note\n\n" + good + "\n")); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"empty":          "# note\n",
		"columns":        "company\t004C\t12\tFF\tA\n",
		"kind":           strings.Replace(good, "company", "maker", 1),
		"id":             strings.Replace(good, "004C", "4C", 1),
		"length":         strings.Replace(good, "FFFF", "FF", 1),
		"hex":            strings.Replace(good, "1202", "12zz", 1),
		"ignored bits":   strings.Replace(good, "FFFF", "FF00", 1),
		"no meaning":     strings.Replace(good, "\tA\t", "\t\t", 1),
		"confidence":     strings.Replace(good, "reported", "sure", 1),
		"no source":      strings.Replace(good, "https://x", "", 1),
		"twice":          good + "\n" + good,
		"neither wins":   "company\t004C\t1200\tFF00\tA\t\t\treported\thttps://x\ncompany\t004C\t0002\t00FF\tB\t\t\treported\thttps://x",
		"one bad of two": good + "\nx",
	} {
		if _, err := Parse(strings.NewReader(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseInputRejects(t *testing.T) {
	for _, s := range []string{"", "0x004C", "0x004C:", "0x004C:1", "0x004C:zz", "0x1004C:12", "x:12", "service:FD5A", "service:XYZ:12",
		"08:EA:40:12:34:56", "packet:", "packet:zz", "packet:00", "packet:09FF4C00", "004C:1202"} {
		if parts, ok := ParseInput(s); ok {
			t.Errorf("%q: %v", s, parts)
		}
	}
}

func FuzzParseInput(f *testing.F) {
	f.Add("packet:07FF4C0012021003")
	f.Add("0x004C:1202")
	f.Fuzz(func(t *testing.T, s string) {
		parts, _ := ParseInput(s)
		for _, p := range parts {
			p.Messages()
		}
	})
}
