// Package db holds the vendor list: its file format and prefix lookup.
package db

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Format is the version of the published files.
const Format = 1

// Lengths is the number of hex digits in a block of each IEEE registry.
var Lengths = map[string]int{"MA-L": 6, "MA-M": 7, "MA-S": 9, "IAB": 9}

// parent owns the large blocks that IEEE splits into smaller ones.
const parent = "IEEE Registration Authority"

// The registry names of the Bluetooth lists. Their numbers are 4 hex digits, are
// in files of their own and have nothing to do with addresses.
const (
	Bluetooth = "Bluetooth"         // company IDs
	Member    = "Bluetooth member"  // services that belong to one company
	Service   = "Bluetooth service" // standard services, named by what they do
	SDO       = "Bluetooth SDO"     // services of standards organizations

	// These help to read what a device broadcasts.
	Appearance = "Bluetooth appearance" // kinds of device
	ADType     = "Bluetooth AD type"    // parts of a packet
	URIScheme  = "Bluetooth URI scheme" // how a broadcast link starts
)

type Entry struct{ Prefix, Registry, Name string }

// Version describes the current data file.
type Version struct {
	Format  int               `json:"format"`
	Updated string            `json:"updated"`
	Count   int               `json:"count"`
	SHA256  string            `json:"sha256"`
	Sources map[string]Source `json:"sources,omitempty"`
	// The Bluetooth lists of companies, services and other names, if any. Older
	// copies of macwho ignore what they don't know, so this needs no new Format.
	Bluetooth *List `json:"bluetooth,omitempty"`
	Services  *List `json:"bluetooth_services,omitempty"`
	Names     *List `json:"bluetooth_names,omitempty"`
	// What broadcasts mean. See the message package.
	Messages *List `json:"bluetooth_messages,omitempty"`
	Values   *List `json:"bluetooth_values,omitempty"`
}

// List describes one of the Bluetooth files.
type List struct {
	Updated string `json:"updated"`
	Count   int    `json:"count"`
	SHA256  string `json:"sha256"`
}

// Source remembers what a server said about a list, to ask for changes only.
type Source struct {
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
}

func isHex(s string) bool {
	return strings.Trim(s, "0123456789ABCDEF") == ""
}

// ParseCSV reads one IEEE list. Any bad row rejects the whole list.
func ParseCSV(r io.Reader, registry string) ([]Entry, error) {
	cr := csv.NewReader(r)
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("%s: no header: %w", registry, err)
	}
	head[0] = strings.TrimPrefix(head[0], "\ufeff")
	if len(head) < 3 || head[0] != "Registry" || head[1] != "Assignment" || head[2] != "Organization Name" {
		return nil, fmt.Errorf("%s: unexpected header %q", registry, head)
	}
	var out []Entry
	for {
		row, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", registry, err)
		}
		prefix := strings.ToUpper(strings.TrimSpace(row[1]))
		if row[0] != registry || len(prefix) != Lengths[registry] || !isHex(prefix) {
			return nil, fmt.Errorf("%s: bad row %q", registry, row[:2])
		}
		name := strings.Join(strings.Fields(row[2]), " ")
		if name == "" {
			name = "Private"
		}
		out = append(out, Entry{prefix, registry, name})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: list is empty", registry)
	}
	return out, nil
}

// ParseYAML reads a list of the Bluetooth SIG. They all have the same layout:
//
//	uuids:
//	 - uuid: 0x1800
//	   name: GAP
//	   id: org.bluetooth.service.gap
//
// So this is not a general YAML reader. Any line that does not fit rejects the
// whole list. Appearances have a second level: the number of a kind of device is
// its category times 64 plus its value in that category.
func ParseYAML(r io.Reader, registry string) ([]Entry, error) {
	var out []Entry
	seen := map[string]bool{}
	var started bool
	var code string
	var category uint64
	number := func(value string) bool {
		var ok bool
		code, ok = strings.CutPrefix(strings.ToUpper(value), "0X")
		if !ok || code == "" || len(code) > 4 || !isHex(code) {
			return false
		}
		code = strings.Repeat("0", 4-len(code)) + code
		return true
	}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ok := false
		field, value, _ := strings.Cut(line, ": ")
		switch {
		case !started:
			ok = slices.Contains([]string{"uuids:", "company_identifiers:", "appearance_values:", "ad_types:", "uri_schemes:"}, line)
			started = ok
		case (field == "- uuid" || field == "- value" || field == "- category") && code == "":
			ok = number(value)
			if registry == Appearance && ok {
				n, _ := strconv.ParseUint(code, 16, 16)
				if field == "- category" {
					category, ok = n<<6, n < 1<<10
					n = 0
				}
				ok = ok && n < 64
				code = fmt.Sprintf("%04X", category|n)
			}
			// The parts of a packet really have a number with two meanings.
			ok = ok && (!seen[code] || registry == ADType)
			seen[code] = true
		case field == "name" && code != "":
			var name string
			name, ok = scalar(value)
			name = strings.Join(strings.Fields(name), " ")
			ok = ok && name != ""
			out = append(out, Entry{code, registry, name})
			code = ""
		case (field == "id" || field == "reference" || line == "subcategory:") && code == "" && len(out) > 0:
			ok = true
		}
		if !ok {
			return nil, fmt.Errorf("%s: bad line %d (%q)", registry, n, line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", registry, err)
	}
	if code != "" || len(out) == 0 {
		return nil, fmt.Errorf("%s: list is empty or cut off", registry)
	}
	return out, nil
}

// scalar reads a YAML string: plain, in single quotes where a quote is doubled,
// or in double quotes where escapes are close enough to Go's.
func scalar(s string) (string, bool) {
	switch {
	case strings.HasPrefix(s, "'"):
		if len(s) < 2 || !strings.HasSuffix(s, "'") {
			return "", false
		}
		in := strings.ReplaceAll(s[1:len(s)-1], "''", "\x00")
		return strings.ReplaceAll(in, "\x00", "'"), !strings.Contains(in, "'")
	case strings.HasPrefix(s, `"`):
		out, err := strconv.Unquote(s)
		return out, err == nil
	}
	return s, true
}

func compare(a, b Entry) int {
	if c := strings.Compare(a.Prefix, b.Prefix); c != 0 {
		return c
	}
	if c := strings.Compare(a.Registry, b.Registry); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

// Encode writes entries as gzipped "prefix\tregistry\tname" lines. The same
// entries always give the same bytes, so the checksum only moves with the data.
func Encode(entries []Entry) ([]byte, error) {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, compare)
	sorted = slices.Compact(sorted)
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	for _, e := range sorted {
		if _, err := fmt.Fprintf(zw, "%s\t%s\t%s\n", e.Prefix, e.Registry, e.Name); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode reads what Encode wrote.
func Decode(r io.Reader) ([]Entry, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	var out []Entry
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 3)
		if len(f) != 3 {
			return nil, fmt.Errorf("bad line %q", sc.Text())
		}
		out = append(out, Entry{f[0], f[1], f[2]})
	}
	return out, sc.Err()
}

// Index answers lookups.
type Index struct {
	sorted []Entry
	by     map[string][]Entry
}

func NewIndex(entries []Entry) *Index {
	ix := &Index{by: map[string][]Entry{}}
	for _, e := range entries {
		if e.Name != parent {
			ix.sorted = append(ix.sorted, e)
		}
	}
	slices.SortFunc(ix.sorted, compare)
	for _, e := range ix.sorted {
		ix.by[e.Prefix] = append(ix.by[e.Prefix], e)
	}
	return ix
}

// Result is a match. Shared lists the smaller blocks under an input that is
// too short to pick one of them.
type Result struct {
	Prefix, Registry string
	Vendors          []string
	Shared           []Entry
}

// Lookup takes 6 to 12 uppercase hex digits and uses the longest block.
func (ix *Index) Lookup(hex string) Result {
	var r Result
	for _, n := range []int{9, 7, 6} {
		if len(hex) < n {
			continue
		}
		if es := ix.by[hex[:n]]; len(es) > 0 {
			r.Prefix, r.Registry = es[0].Prefix, es[0].Registry
			for _, e := range es {
				r.Vendors = append(r.Vendors, e.Name)
			}
			return r
		}
	}
	i, _ := slices.BinarySearchFunc(ix.sorted, hex, func(e Entry, h string) int { return strings.Compare(e.Prefix, h) })
	for ; i < len(ix.sorted) && strings.HasPrefix(ix.sorted[i].Prefix, hex); i++ {
		r.Shared = append(r.Shared, ix.sorted[i])
	}
	return r
}
