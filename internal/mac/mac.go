// Package mac reads MAC addresses and prefixes in the ways tools print them.
package mac

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/parvez/macwho/internal/message"
)

// Addr is a MAC address or a prefix of one: 6 to 12 uppercase hex digits.
type Addr struct{ Hex string }

// Parse accepts colon, dash and dot separated forms, bare hex, and the
// short octets macOS prints (8:ea:40:1:2:3).
func Parse(s string) (Addr, error) {
	in := strings.ToUpper(strings.TrimSpace(s))
	bad := fmt.Errorf("not a MAC address, a prefix, a Bluetooth company ID like 0x004C or a service like service:FD5A: %q", s)
	var sep string
	for _, c := range []string{":", "-", "."} {
		if strings.Contains(in, c) {
			if sep != "" {
				return Addr{}, bad
			}
			sep = c
		}
	}
	if sep != "" {
		parts := strings.Split(in, sep)
		width := 2
		if sep == "." {
			width = 4
		}
		for i, p := range parts {
			switch {
			case p == "" || len(p) > width:
				return Addr{}, bad
			case sep != "." && len(p) == 1:
				parts[i] = "0" + p
			case sep == "." && len(p) != width && i != len(parts)-1:
				return Addr{}, bad
			}
		}
		in = strings.Join(parts, "")
	}
	if len(in) < 6 || len(in) > 12 {
		return Addr{}, bad
	}
	for _, r := range in {
		if !strings.ContainsRune("0123456789ABCDEF", r) {
			return Addr{}, bad
		}
	}
	return Addr{Hex: in}, nil
}

// ParseCompany reads a Bluetooth company ID, 0x and up to 4 hex digits, and
// returns the 4 digits. The 0x sets it apart from an address.
func ParseCompany(s string) (string, bool) {
	digits, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(s)), "0X")
	if !ok {
		return "", false
	}
	return number(digits)
}

// ParseService reads a Bluetooth service and returns its 4 digits. It is
// service: and up to 4 hex digits, or the long form of the same number. A bare
// number could also be a company ID.
func ParseService(s string) (string, bool) {
	in := strings.ToUpper(strings.TrimSpace(s))
	in, named := strings.CutPrefix(in, "SERVICE:")
	in = strings.TrimSpace(in)
	if long, ok := strings.CutSuffix(in, "-0000-1000-8000-00805F9B34FB"); ok {
		digits, ok := strings.CutPrefix(long, "0000")
		if !ok || len(digits) != 4 {
			return "", false
		}
		return number(digits)
	}
	if !named {
		return "", false
	}
	return number(strings.TrimPrefix(in, "0X"))
}

// number reads up to 4 hex digits and returns all 4.
func number(digits string) (string, bool) {
	if digits == "" || len(digits) > 4 || strings.Trim(digits, "0123456789ABCDEF") != "" {
		return "", false
	}
	return strings.Repeat("0", 4-len(digits)) + digits, true
}

// Find returns the MAC addresses in text such as the output of "arp -a", as
// they were written. Inside a line only complete, separated addresses count, so
// times, IP addresses and long numbers are left alone. A line with nothing else
// on it can hold any form that Parse, ParseCompany, ParseService or
// message.ParseInput accepts, so a list of those works too.
func Find(text string) []string {
	var found []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		_, err := Parse(line)
		_, company := ParseCompany(line)
		_, data := message.ParseInput(line)
		if _, service := ParseService(line); company || service || data || err == nil {
			found = append(found, line)
			continue
		}
		for _, w := range strings.FieldsFunc(line, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(":-._", r)
		}) {
			w = strings.Trim(w, ":-.")
			if _, err := Parse(w); err == nil && complete(w) {
				found = append(found, w)
			}
		}
	}
	return found
}

// complete reports a whole address with separators: 6 parts, or 3 with dots.
func complete(s string) bool {
	return strings.Count(s, ":") == 5 || strings.Count(s, "-") == 5 ||
		strings.Count(s, ".") == 2 && len(s) == 14
}

func (a Addr) first() uint64 {
	n, _ := strconv.ParseUint(a.Hex[:2], 16, 8)
	return n
}

// Randomized reports a locally administered address, which has no maker.
func (a Addr) Randomized() bool { return a.first()&2 != 0 }

// Group reports a multicast or broadcast address.
func (a Addr) Group() bool { return a.first()&1 != 0 }
