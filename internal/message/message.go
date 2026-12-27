// Package message says what a Bluetooth broadcast means, by the rules in
// messages/messages.tsv.
package message

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"

	"github.com/parvez/macwho/internal/db"
)

// The kinds of number a message can belong to.
const (
	Company = "company"
	Service = "service"
)

// Reported is the confidence of a rule that only one source has.
const Reported = "reported"

const apple = "004C"

// Rule matches a message that starts with Value, looking only at the bits set
// in Mask.
type Rule struct {
	Kind, ID                                  string
	Value, Mask                               []byte
	Type, Message, Status, Confidence, Source string
}

func fromFields(f []string) (Rule, error) {
	if len(f) != 9 {
		return Rule{}, fmt.Errorf("%d columns, want 9", len(f))
	}
	r := Rule{Kind: f[0], ID: f[1], Type: f[4], Message: f[5], Status: f[6], Confidence: f[7], Source: f[8]}
	var err1, err2 error
	r.Value, err1 = hex.DecodeString(f[2])
	r.Mask, err2 = hex.DecodeString(f[3])
	switch {
	case r.Kind != Company && r.Kind != Service:
		return r, fmt.Errorf("unknown kind %q", r.Kind)
	case !isNumber(r.ID):
		return r, fmt.Errorf("bad id %q", r.ID)
	case err1 != nil || err2 != nil || len(r.Value) == 0 || len(r.Value) != len(r.Mask):
		return r, fmt.Errorf("bad value %q or mask %q", f[2], f[3])
	case r.Type == "" && r.Message == "" && r.Status == "":
		return r, fmt.Errorf("no type, message or status")
	case !slices.Contains([]string{"documented", "confirmed", Reported}, r.Confidence):
		return r, fmt.Errorf("unknown confidence %q", r.Confidence)
	case !strings.HasPrefix(r.Source, "https://"):
		return r, fmt.Errorf("bad source %q", r.Source)
	}
	for i, m := range r.Mask {
		if r.Value[i]&^m != 0 {
			return r, fmt.Errorf("value %s has bits that mask %s ignores", f[2], f[3])
		}
	}
	return r, nil
}

func isNumber(s string) bool {
	return len(s) == 4 && strings.Trim(s, "0123456789ABCDEF") == ""
}

// String is the meaning in words, such as "AirTag, Owner nearby". The kind of
// message is only worth a mention when there is no status.
func (r Rule) String() string {
	s, rest := r.Type, r.Status
	if rest == "" {
		rest = r.Message
	}
	if s != "" && rest != "" {
		s += ", "
	}
	s += rest
	if r.Confidence == Reported {
		s += " (likely)"
	}
	return s
}

// Parse reads the list. Any bad line, or two rules that can both match a message
// without one being more exact, rejects all of it.
func Parse(r io.Reader) ([]Rule, error) {
	var rules []Rule
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule, err := fromFields(strings.Split(line, "\t"))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		for _, other := range rules {
			if unclear(rule, other) {
				return nil, fmt.Errorf("line %d: %s %X and %X can match the same message", n, rule.ID, other.Value, rule.Value)
			}
		}
		rules = append(rules, rule)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("no rules")
	}
	return rules, nil
}

// unclear reports two rules that can match one message while neither looks at
// everything that the other does.
func unclear(a, b Rule) bool {
	if a.Kind != b.Kind || a.ID != b.ID {
		return false
	}
	aMore, bMore := false, false
	for i := range max(len(a.Mask), len(b.Mask)) {
		var av, am, bv, bm byte
		if i < len(a.Mask) {
			av, am = a.Value[i], a.Mask[i]
		}
		if i < len(b.Mask) {
			bv, bm = b.Value[i], b.Mask[i]
		}
		if (av^bv)&am&bm != 0 {
			return false // no message fits both
		}
		aMore = aMore || am&^bm != 0
		bMore = bMore || bm&^am != 0
	}
	return aMore == bMore
}

// Entry is the rule as a line of the published list.
func (r Rule) Entry() db.Entry {
	return db.Entry{Prefix: r.ID, Registry: r.Kind, Name: strings.Join([]string{
		fmt.Sprintf("%X", r.Value), fmt.Sprintf("%X", r.Mask), r.Type, r.Message, r.Status, r.Confidence, r.Source}, "\t")}
}

// FromEntry reads what Entry wrote.
func FromEntry(e db.Entry) (Rule, error) {
	return fromFields(append([]string{e.Registry, e.Prefix}, strings.Split(e.Name, "\t")...))
}

func (r Rule) matches(data []byte) bool {
	for i, m := range r.Mask {
		if m == 0 {
			continue // also fits when there is no data
		}
		if i >= len(data) || data[i]&m != r.Value[i] {
			return false
		}
	}
	return true
}

// Match returns the most exact rule for a message.
func Match(rules []Rule, kind, id string, data []byte) (Rule, bool) {
	var best Rule
	most := -1
	for _, r := range rules {
		if r.Kind != kind || r.ID != id || !r.matches(data) {
			continue
		}
		n := 0
		for _, m := range r.Mask {
			n += bits.OnesCount8(m)
		}
		if n > most {
			best, most = r, n
		}
	}
	return best, most >= 0
}

// Part is what a broadcast says under one company or service.
type Part struct {
	Kind, ID string
	Data     []byte
}

// Messages splits the data. Apple puts several messages in one, each with a
// type, a length and that many bytes.
func (p Part) Messages() [][]byte {
	if p.Kind != Company || p.ID != apple || len(p.Data) < 2 {
		return [][]byte{p.Data}
	}
	var out [][]byte
	for d := p.Data; len(d) >= 2; {
		end := min(2+int(d[1]), len(d))
		out = append(out, d[:end])
		d = d[end:]
	}
	return out
}

// ParseInput reads 0x004C:12021003 (the data of a company), service:FEED:0200
// (the data of a service) or packet:07ff4c0012021003 (a whole raw packet).
func ParseInput(s string) ([]Part, bool) {
	in := strings.ToUpper(strings.TrimSpace(s))
	if raw, ok := strings.CutPrefix(in, "PACKET:"); ok {
		data, ok := bytesOf(raw)
		parts := split(data)
		return parts, ok && len(parts) > 0
	}
	kind := Service
	rest, ok := strings.CutPrefix(in, "SERVICE:")
	if ok {
		rest = strings.TrimPrefix(strings.TrimSpace(rest), "0X")
	} else if rest, ok = strings.CutPrefix(in, "0X"); ok {
		kind = Company
	}
	id, raw, found := strings.Cut(rest, ":")
	data, good := bytesOf(raw)
	if !ok || !found || !good || len(data) == 0 || id == "" || len(id) > 4 {
		return nil, false
	}
	id = strings.Repeat("0", 4-len(id)) + id
	return []Part{{kind, id, data}}, isNumber(id)
}

// bytesOf reads hex the way apps show it, so spaces and a 0x in front are fine.
func bytesOf(s string) ([]byte, bool) {
	s = strings.TrimPrefix(strings.ReplaceAll(s, " ", ""), "0X")
	data, err := hex.DecodeString(s)
	return data, err == nil
}

// split takes the companies and services out of a raw packet, which is made of
// a length, a type and data, over and over.
func split(raw []byte) []Part {
	var out []Part
	var listed []string
	number := func(b []byte) string { return fmt.Sprintf("%02X%02X", b[1], b[0]) }
	for len(raw) > 1 && raw[0] > 0 {
		end := 1 + int(raw[0])
		if end > len(raw) {
			break // cut short
		}
		kind, data := raw[1], raw[2:end]
		raw = raw[end:]
		switch {
		case kind == 0xFF && len(data) >= 2:
			out = append(out, Part{Company, number(data), data[2:]})
		case kind == 0x16 && len(data) >= 2:
			out = append(out, Part{Service, number(data), data[2:]})
		case kind == 0x02 || kind == 0x03:
			for ; len(data) >= 2; data = data[2:] {
				listed = append(listed, number(data))
			}
		}
	}
	// A service can be listed without data.
	for _, id := range listed {
		if !slices.ContainsFunc(out, func(p Part) bool { return p.Kind == Service && p.ID == id }) {
			out = append(out, Part{Service, id, nil})
		}
	}
	return out
}
