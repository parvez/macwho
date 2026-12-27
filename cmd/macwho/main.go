// Command macwho says which company made a network or Bluetooth device.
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
	"github.com/parvez/macwho/internal/db"
	"github.com/parvez/macwho/internal/mac"
)

var version = "dev"

const usage = `usage: macwho [options] <mac, prefix, 0x company ID or service:ID>...
       <command> | macwho [options]
       macwho update
       macwho version

options:
  --json      one JSON object per line
  --no-check  do not look for a newer list (or set MACWHO_NO_CHECK=1)
  --quiet     hide the notice about that check (or set MACWHO_QUIET=1)
  --offline   never use the network

For Bluetooth: macwho 0x004C looks up a company ID, and macwho service:FD5A
a service.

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
	Service    string   `json:"service,omitempty"`
	Randomized bool     `json:"randomized"`
	Group      bool     `json:"group"`
	Shared     []shared `json:"shared"`
}

func (a answer) text() string {
	switch {
	case len(a.Vendors) > 0:
		return strings.Join(a.Vendors, " / ")
	case a.Service != "":
		return "standard service: " + a.Service
	case a.Group:
		// Bluetooth uses this bit differently, and the address alone does not
		// say which kind it is.
		return "group address, or a random Bluetooth address"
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

	// One for each input: an address, or the 4 digits of a company or service.
	type query struct {
		addr             mac.Addr
		company, service string
	}
	var queries []query
	var companies, services bool
	if !update {
		for _, in := range inputs {
			if id, ok := mac.ParseCompany(in); ok {
				queries = append(queries, query{company: id})
				companies = true
				continue
			}
			if id, ok := mac.ParseService(in); ok {
				queries = append(queries, query{service: id})
				services = true
				continue
			}
			a, err := mac.Parse(in)
			if err != nil {
				fmt.Fprintln(stderr, "macwho:", err)
				return 2
			}
			queries = append(queries, query{addr: a})
		}
	}

	o, err := options()
	if err != nil {
		fmt.Fprintln(stderr, "macwho:", err)
		return 3
	}
	o.Offline, o.Force, o.NoCheck = offline, update, noCheck
	o.Companies, o.Services = companies, services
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
		if b := d.Version.Bluetooth; b != nil {
			fmt.Fprintf(stdout, "%d Bluetooth companies, updated %s\n", b.Count, b.Updated)
		}
		if b := d.Version.Services; b != nil {
			fmt.Fprintf(stdout, "%d Bluetooth services, updated %s\n", b.Count, b.Updated)
		}
		return 0
	}
	if companies && d.Companies == nil || services && d.Services == nil {
		if offline {
			fmt.Fprintln(stderr, "macwho: no saved Bluetooth list; run once without --offline")
		} else {
			fmt.Fprintln(stderr, "macwho: no Bluetooth list available")
		}
		return 3
	}

	code := 0
	for i, q := range queries {
		var r db.Result
		var service string
		if q.company == "" && q.service == "" {
			r = d.Index.Lookup(q.addr.Hex)
		} else {
			e := d.Companies[q.company]
			if q.service != "" {
				e = d.Services[q.service]
			}
			switch e.Registry {
			case "": // not listed
			case db.Service, db.SDO: // named by what it does, not by who made it
				r, service = db.Result{Prefix: "0x" + e.Prefix, Registry: e.Registry}, e.Name
			default:
				r = db.Result{Prefix: "0x" + e.Prefix, Registry: e.Registry, Vendors: []string{e.Name}}
			}
		}
		out := answer{Input: inputs[i], Prefix: r.Prefix, Registry: r.Registry, Service: service, Vendors: []string{}, Shared: []shared{}}
		if len(r.Vendors) > 0 {
			out.Vendor, out.Vendors = r.Vendors[0], r.Vendors
		} else if service == "" {
			if q.company == "" && q.service == "" {
				// Only when unlisted: a few old registrations use these bits.
				out.Group, out.Randomized = q.addr.Group(), q.addr.Randomized()
			}
			for _, e := range r.Shared {
				out.Shared = append(out.Shared, shared{e.Prefix, e.Name})
			}
			code = 1
		}
		switch {
		case asJSON:
			_ = json.NewEncoder(stdout).Encode(out)
		case piped || len(queries) > 1:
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
