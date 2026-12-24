// Package mac reads MAC addresses and prefixes in the ways tools print them.
package mac

import (
	"fmt"
	"strconv"
	"strings"
)

// Addr is a MAC address or a prefix of one: 6 to 12 uppercase hex digits.
type Addr struct{ Hex string }

// Parse accepts colon, dash and dot separated forms, bare hex, and the
// short octets macOS prints (8:ea:40:1:2:3).
func Parse(s string) (Addr, error) {
	in := strings.ToUpper(strings.TrimSpace(s))
	bad := fmt.Errorf("not a MAC address or prefix: %q", s)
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

func (a Addr) first() uint64 {
	n, _ := strconv.ParseUint(a.Hex[:2], 16, 8)
	return n
}

// Randomized reports a locally administered address, which has no maker.
func (a Addr) Randomized() bool { return a.first()&2 != 0 }

// Group reports a multicast or broadcast address.
func (a Addr) Group() bool { return a.first()&1 != 0 }
