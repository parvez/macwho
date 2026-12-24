# macwho

Find out which company made a network device from its MAC address.

- **Web page:** <https://parvez.github.io/macwho/>
- **Command line:** `macwho 08:EA:40:12:34:56`

The list comes from IEEE's four public registries (MA-L, MA-M, MA-S and IAB) and is checked once a day.

## Install

Download the file for your system from [Releases](https://github.com/parvez/macwho/releases), rename it to `macwho`, make it executable and put it on your `PATH`.

Or, with Go: `go install github.com/parvez/macwho/cmd/macwho@latest`

## Use

```
macwho 08:EA:40:12:34:56     # one address
macwho 08EA40                # the first 6 digits are enough for most
macwho --json 08EA40         # for programs: one JSON object per line
macwho --offline 08EA40      # never use the network
macwho update                # check for a newer list now
```

The first run downloads the whole list and keeps it. After that, `macwho` checks for a newer one at most once a day, and keeps working from its copy if that fails.

Some 6-digit prefixes are shared by several companies. `macwho` then lists them and needs more digits.

| Exit code | Meaning |
|---|---|
| 0 | Every address was found |
| 1 | At least one was not: unknown, randomized, group or shared |
| 2 | The input was not a MAC address |
| 3 | No list available, or `update` failed |

| Variable | Sets |
|---|---|
| `MACWHO_CACHE` | Where the list is saved. Set it for services with no home folder. |
| `MACWHO_URL` | Where the list comes from, to use your own mirror |

## Use the list in your own program

- `https://parvez.github.io/macwho/version.json`: format number, date, count and SHA-256
- `https://parvez.github.io/macwho/vendors.tsv.gz`: one line per block, `prefix<TAB>registry<TAB>company`

Download the list only when the SHA-256 changes. Use the longest prefix that matches (9, then 7, then 6 digits), and ignore blocks owned by "IEEE Registration Authority": they are split among other companies.

## License

The code is under the [MIT license](LICENSE). The vendor list is IEEE's data, and the license here does not cover it.
