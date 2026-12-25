// Command macwho says which company made a network device.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parvez/macwho/internal/cache"
	"github.com/parvez/macwho/internal/mac"
)

var version = "dev"

const usage = `usage: macwho [options] <mac or prefix>...
       <command> | macwho [options]
       macwho update
       macwho version

options:
  --json      one JSON object per line
  --no-check  do not look for a newer list (or set MACWHO_NO_CHECK=1)
  --quiet     hide the notice about that check (or set MACWHO_QUIET=1)
  --offline   never use the network

With no address, macwho looks up every one in the text piped to it, for
example: arp -a | macwho

Once a day macwho checks online for a newer list.
MACWHO_CACHE sets where the list is saved, MACWHO_URL where it comes from.
`

type shared struct {
	Prefix string `json:"prefix"`
	Vendor string `json:"vendor"`
}

type answer struct {
	Input      string   `json:"input"`
	Prefix     string   `json:"prefix"`
	Registry   string   `json:"registry"`
	Vendor     string   `json:"vendor"`
	Vendors    []string `json:"vendors"`
	Randomized bool     `json:"randomized"`
	Group      bool     `json:"group"`
	Shared     []shared `json:"shared"`
}

func (a answer) text() string {
	switch {
	case len(a.Vendors) > 0:
		return strings.Join(a.Vendors, " / ")
	case a.Group:
		return "group address"
	case a.Randomized:
		return "randomized address"
	case len(a.Shared) > 0:
		s := "shared prefix, type more digits:"
		for _, m := range a.Shared {
			s += "\n  " + m.Prefix + "  " + m.Vendor
		}
		return s
	}
	return "unknown"
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func options() (cache.Options, error) {
	dir := os.Getenv("MACWHO_CACHE")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return cache.Options{}, fmt.Errorf("%w; set MACWHO_CACHE", err)
		}
		dir = filepath.Join(base, "macwho")
	}
	return cache.Options{
		Dir: dir, BaseURL: env("MACWHO_URL", "https://parvez.github.io/macwho/"),
		Now: time.Now(), Client: &http.Client{Timeout: 20 * time.Second},
	}, nil
}

// run takes the piped text as stdin, or nil when nothing is piped.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var inputs []string
	var asJSON, offline bool
	noCheck := os.Getenv("MACWHO_NO_CHECK") != ""
	quiet := os.Getenv("MACWHO_QUIET") != ""
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case a == "--no-check":
			noCheck = true
		case a == "--quiet":
			quiet = true
		case a == "--offline":
			offline = true
		case a == "-h" || a == "--help":
			fmt.Fprint(stdout, usage)
			return 0
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(stderr, "macwho: unknown option %s\n%s", a, usage)
			return 2
		default:
			inputs = append(inputs, a)
		}
	}
	piped := len(inputs) == 0 && stdin != nil
	if len(inputs) == 0 && !piped {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if len(inputs) == 1 && inputs[0] == "version" {
		fmt.Fprintln(stdout, version)
		return 0
	}
	update := len(inputs) == 1 && inputs[0] == "update"

	if piped {
		text, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintln(stderr, "macwho:", err)
			return 2
		}
		if inputs = mac.Find(string(text)); len(inputs) == 0 {
			fmt.Fprintln(stderr, "macwho: no MAC address in the piped text (see macwho --help)")
			return 2
		}
	}

	var addrs []mac.Addr
	if !update {
		for _, in := range inputs {
			a, err := mac.Parse(in)
			if err != nil {
				fmt.Fprintln(stderr, "macwho:", err)
				return 2
			}
			addrs = append(addrs, a)
		}
	}

	o, err := options()
	if err != nil {
		fmt.Fprintln(stderr, "macwho:", err)
		return 3
	}
	o.Offline, o.Force, o.NoCheck = offline, update, noCheck
	// "update" asks for the check, so it needs no notice. Errors go to stderr
	// too, which keeps results clean for programs.
	if !quiet && !update {
		o.OnCheck = func() {
			fmt.Fprintln(stderr, "macwho: checking online for a newer list, once a day (--no-check skips it, --quiet hides this)")
		}
	}
	d, err := cache.Load(context.Background(), o)
	if err != nil {
		fmt.Fprintln(stderr, "macwho:", err)
		return 3
	}
	if d.Stale != nil {
		fmt.Fprintln(stderr, "macwho: could not update the saved list:", d.Stale)
	}
	if update {
		if d.Stale != nil {
			return 3
		}
		fmt.Fprintf(stdout, "%d entries, updated %s\n", d.Version.Count, d.Version.Updated)
		return 0
	}

	code := 0
	for i, a := range addrs {
		r := d.Index.Lookup(a.Hex)
		out := answer{Input: inputs[i], Prefix: r.Prefix, Registry: r.Registry, Vendors: []string{}, Shared: []shared{}}
		if len(r.Vendors) > 0 {
			out.Vendor, out.Vendors = r.Vendors[0], r.Vendors
		} else {
			// Only when unlisted: a few old registrations use these bits.
			out.Group, out.Randomized = a.Group(), a.Randomized()
			for _, e := range r.Shared {
				out.Shared = append(out.Shared, shared{e.Prefix, e.Name})
			}
			code = 1
		}
		switch {
		case asJSON:
			_ = json.NewEncoder(stdout).Encode(out)
		case piped || len(addrs) > 1:
			fmt.Fprintf(stdout, "%s\t%s\n", out.Input, out.text())
		default:
			fmt.Fprintln(stdout, out.text())
		}
	}
	return code
}

func main() {
	var stdin io.Reader
	// A terminal or /dev/null is a character device: nothing is piped.
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		stdin = os.Stdin
	}
	os.Exit(run(os.Args[1:], stdin, os.Stdout, os.Stderr))
}
