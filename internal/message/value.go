package message

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/parvez/macwho/internal/db"
)

// bthome is the kind of a Field that is one of BTHome's readings, whose ID is
// the object ID.
const bthome = "bthome"

// Field says where a value is in a message and how to read it, by a line of
// messages/values.tsv.
type Field struct {
	Kind, ID    string
	Value, Mask []byte // which messages have it, as in Rule
	Name        string
	// Length 0 means up to the end or, in a BTHome reading, that the first byte
	// is the length.
	Start, Length int
	Format        string
	Factor        float64
	Places        int
	Unit          string
	// Words replace numbers. An empty one means that there is no value.
	Words  map[uint64]string
	Source string
	row    []string
}

// Value is something a message says, such as Battery and Medium.
type Value struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

var numeric = []string{"number", "signed", "duration"}

func fieldFrom(f []string) (Field, error) {
	if len(f) != 12 {
		return Field{}, fmt.Errorf("%d columns, want 12", len(f))
	}
	out := Field{Kind: f[0], ID: f[1], Name: f[4], Format: f[7], Unit: f[9], Source: f[11], row: slices.Clone(f)}
	var errs [6]error
	out.Value, errs[0] = hex.DecodeString(f[2])
	out.Mask, errs[1] = hex.DecodeString(f[3])
	number := func(s string, err *error) (n int) {
		if s != "" {
			n, *err = strconv.Atoi(s)
		}
		return n
	}
	out.Start, out.Length = number(f[5], &errs[2]), number(f[6], &errs[3])
	base := strings.TrimSuffix(out.Format, "-be")
	if slices.Contains(numeric, base) {
		factor, places, given := strings.Cut(f[8], ":")
		out.Factor, errs[4] = strconv.ParseFloat(factor, 64)
		if _, decimals, ok := strings.Cut(factor, "."); ok {
			out.Places = len(decimals)
		}
		if given {
			out.Places = number(places, &errs[5])
		}
	}
	if f[10] != "" && out.Format != "fixed" {
		out.Words = map[uint64]string{}
		for _, w := range strings.Split(f[10], "|") {
			n, word, ok := strings.Cut(w, "=")
			key, err := strconv.ParseUint(n, 10, 64)
			if !ok || err != nil {
				return out, fmt.Errorf("bad word %q", w)
			}
			out.Words[key] = word
		}
	}
	for _, err := range errs {
		if err != nil {
			return out, err
		}
	}
	reading := out.Kind == bthome
	known := slices.Contains([]string{"fixed", "uuid", "hex", "text", "time", "version", "steps", "command", "eddystone-link", "bthome"}, out.Format) ||
		slices.Contains(numeric, base)
	switch {
	case out.Kind != Company && out.Kind != Service && !reading:
		return out, fmt.Errorf("unknown kind %q", out.Kind)
	case !isNumber(out.ID):
		return out, fmt.Errorf("bad id %q", out.ID)
	case len(out.Value) != len(out.Mask) || (len(out.Value) == 0) != reading:
		return out, fmt.Errorf("bad value %q or mask %q", f[2], f[3])
	case !known:
		return out, fmt.Errorf("unknown format %q", out.Format)
	case reading && slices.Contains([]string{"fixed", "eddystone-link", "bthome"}, out.Format):
		return out, fmt.Errorf("%s can't be a reading", out.Format)
	case (out.Name == "") != (out.Format == "bthome"):
		return out, fmt.Errorf("bad name %q", out.Name)
	case out.Format == "fixed" && f[10] == "":
		return out, fmt.Errorf("no words")
	case out.Start < 0 || out.Length < 0 || out.Places < 0:
		return out, fmt.Errorf("bad start, length or factor")
	case slices.Contains(numeric, base) && (out.Length < 1 || out.Length > 4 || out.Factor <= 0):
		return out, fmt.Errorf("a number needs a length of 1 to 4 and a factor")
	case out.Format == "time" && out.Length != 4 || out.Format == "steps" && out.Length != 2 || out.Format == "uuid" && out.Length != 16:
		return out, fmt.Errorf("bad length %d", out.Length)
	case !strings.HasPrefix(out.Source, "https://"):
		return out, fmt.Errorf("bad source %q", out.Source)
	}
	for i, m := range out.Mask {
		if out.Value[i]&^m != 0 {
			return out, fmt.Errorf("value %s has bits that mask %s ignores", f[2], f[3])
		}
	}
	return out, nil
}

// ParseFields reads the list. Any bad line rejects all of it.
func ParseFields(r io.Reader) ([]Field, error) {
	var out []Field
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f, err := fieldFrom(strings.Split(line, "\t"))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		key := strings.Join(f.row[:5], "\t")
		if f.Kind == bthome {
			key = f.Kind + f.ID
		}
		if seen[key] {
			return nil, fmt.Errorf("line %d: %s %s is there twice", n, f.ID, f.Name)
		}
		seen[key] = true
		out = append(out, f)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no values")
	}
	return out, nil
}

// Entry is the field as a line of the published list.
func (f Field) Entry() db.Entry {
	return db.Entry{Prefix: f.ID, Registry: f.Kind, Name: strings.Join(f.row[2:], "\t")}
}

// FieldFromEntry reads what Entry wrote.
func FieldFromEntry(e db.Entry) (Field, error) {
	return fieldFrom(append([]string{e.Registry, e.Prefix}, strings.Split(e.Name, "\t")...))
}

// Values reads all values in a message.
func Values(fields []Field, kind, id string, data []byte) []Value {
	var found []Field
	for _, f := range fields {
		if f.Kind == kind && f.ID == id && f.Kind != bthome && (Rule{Value: f.Value, Mask: f.Mask}).matches(data) {
			found = append(found, f)
		}
	}
	slices.SortStableFunc(found, func(a, b Field) int { return a.Start - b.Start })
	var out []Value
	for _, f := range found {
		end := f.Start + f.Length
		if f.Length == 0 {
			end = len(data)
		}
		if f.Start > len(data) || end > len(data) {
			continue // cut short
		}
		if f.Format == "bthome" {
			out = append(out, readings(fields, data[f.Start:])...)
		} else if text := f.read(data[f.Start:end]); text != "" {
			out = append(out, Value{f.Name, text})
		}
	}
	return out
}

// readings are BTHome's: an object ID and its data, over and over. Nothing after
// an unknown one can be read, because its length isn't known.
func readings(fields []Field, data []byte) []Value {
	var out []Value
	for len(data) > 0 {
		id := fmt.Sprintf("%04X", data[0])
		i := slices.IndexFunc(fields, func(f Field) bool { return f.Kind == bthome && f.ID == id })
		data = data[1:]
		if i < 0 {
			break
		}
		f, n := fields[i], fields[i].Length
		if n == 0 {
			if len(data) == 0 {
				break
			}
			n = int(data[0])
			if f.Format == "command" {
				n = n&0x1F + 1
			}
			data = data[1:]
		}
		if n > len(data) {
			break
		}
		if text := f.read(data[:n]); text != "" {
			out = append(out, Value{f.Name, text})
		}
		data = data[n:]
	}
	return out
}

func (f Field) read(data []byte) string {
	if f.Format == "fixed" {
		return f.row[10]
	}
	if len(data) == 0 {
		return ""
	}
	base, big := strings.CutSuffix(f.Format, "-be")
	switch base {
	case "hex":
		return fmt.Sprintf("%X", data)
	case "uuid":
		return fmt.Sprintf("%X-%X-%X-%X-%X", data[:4], data[4:6], data[6:8], data[8:10], data[10:])
	case "text":
		return printable(data)
	case "eddystone-link":
		return link(data)
	case "version":
		var parts []string
		for _, b := range slices.Backward(data) {
			parts = append(parts, strconv.Itoa(int(b)))
		}
		return strings.Join(parts, ".")
	case "steps", "command":
		word, ok := f.Words[uint64(data[0])]
		if !ok {
			word = strconv.Itoa(int(data[0]))
		}
		if word != "" && len(data) == 2 {
			word += fmt.Sprintf(", steps: %d", data[1])
		}
		return word
	}
	var n uint64
	for i := range data {
		b := data[i]
		if !big {
			b = data[len(data)-1-i]
		}
		n = n<<8 | uint64(b)
	}
	if word, ok := f.Words[n]; ok {
		return word
	}
	if base == "time" {
		return time.Unix(int64(n), 0).UTC().Format("2006-01-02 15:04:05 UTC")
	}
	value := float64(n)
	if base == "signed" && n>>(8*len(data)-1) == 1 {
		value -= math.Pow(2, float64(8*len(data)))
	}
	if base == "duration" {
		return duration(int64(value * f.Factor))
	}
	text := decimal(value*f.Factor, f.Places)
	if f.Unit == "%" || f.Unit == "°" || f.Unit == "" {
		return text + f.Unit
	}
	return text + " " + f.Unit
}

// decimal rounds halves away from zero, and leaves out zeros at the end. The web
// page does the same, so that both give the same text.
func decimal(v float64, places int) string {
	scale := math.Pow(10, float64(places))
	n := int64(math.Floor(math.Abs(v)*scale + 0.5 + 1e-6))
	s := strconv.FormatInt(n/int64(scale), 10)
	if rest := strings.TrimRight(fmt.Sprintf("%0*d", places, n%int64(scale)), "0"); places > 0 && rest != "" {
		s += "." + rest
	}
	if v < 0 && n != 0 {
		s = "-" + s
	}
	return s
}

// duration gives the two largest units.
func duration(seconds int64) string {
	var parts []string
	for _, u := range []struct {
		name string
		size int64
	}{{"d", 86400}, {"h", 3600}, {"min", 60}, {"s", 1}} {
		if n := seconds / u.size; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, u.name))
		} else if len(parts) > 0 {
			break
		}
		seconds %= u.size
		if len(parts) == 2 {
			break
		}
	}
	if len(parts) == 0 {
		return "0 s"
	}
	return strings.Join(parts, " ")
}

// printable is text without what could upset a terminal, or hex if it isn't text.
func printable(data []byte) string {
	if !utf8.Valid(data) {
		return fmt.Sprintf("%X", data)
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !strconv.IsPrint(r) {
			return -1
		}
		return r
	}, string(data)))
}

// How Eddystone shortens links.
var (
	starts = []string{"http://www.", "https://www.", "http://", "https://"}
	ends   = []string{".com/", ".org/", ".edu/", ".net/", ".info/", ".biz/", ".gov/", ".com", ".org", ".edu", ".net", ".info", ".biz", ".gov"}
)

func link(data []byte) string {
	if int(data[0]) >= len(starts) {
		return ""
	}
	s := starts[data[0]]
	for _, b := range data[1:] {
		switch {
		case int(b) < len(ends):
			s += ends[b]
		case b > 0x20 && b < 0x7F:
			s += string(rune(b))
		default:
			return "" // not allowed in a link
		}
	}
	return s
}
