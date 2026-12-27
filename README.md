# macwho: MAC address lookup

Find out which company made a network device from its MAC address, or a Bluetooth device from its company ID or services. No sign-up, and searches on the web page stay in your browser.

![macwho naming the maker of one address, then of every device that arp lists](docs/demo.gif)

- **Web page:** <https://parvez.github.io/macwho/>
- **Command line:** `macwho 08:EA:40:12:34:56`, or `arp -a | macwho` for the devices your computer has seen

The list comes from IEEE's four public registries (MA-L, MA-M, MA-S and IAB) and is checked once a day. Bluetooth company IDs and services come from the [Bluetooth SIG](https://bitbucket.org/bluetooth-SIG/public), which assigns them.

## Install

On macOS or Linux, with [Homebrew](https://brew.sh):

```sh
brew install parvez/macwho/macwho
```

New versions arrive with `brew upgrade`.

On Debian, Ubuntu or Raspberry Pi OS, add the apt repository once:

```sh
sudo curl -fsSL https://parvez.github.io/macwho/apt/macwho.gpg -o /usr/share/keyrings/macwho.gpg
echo "deb [signed-by=/usr/share/keyrings/macwho.gpg] https://parvez.github.io/macwho/apt stable main" | sudo tee /etc/apt/sources.list.d/macwho.list
sudo apt update
sudo apt install macwho
```

New versions then arrive with `sudo apt update && sudo apt upgrade`.

To install one version without adding the repository:

```sh
curl -fL -o /tmp/macwho.deb "https://github.com/parvez/macwho/releases/latest/download/macwho_$(dpkg --print-architecture).deb"
sudo apt install /tmp/macwho.deb
```

To uninstall, run `sudo apt remove macwho`, or `brew uninstall macwho` with Homebrew. The `armhf` package needs ARMv7 or later, so it does not run on a Raspberry Pi 1 or Zero.

On other systems, download the file for your system from [Releases](https://github.com/parvez/macwho/releases), rename it to `macwho`, make it executable and put it on your `PATH`.

Or, with Go: `go install github.com/parvez/macwho/cmd/macwho@latest`

## Use

```
macwho 08:EA:40:12:34:56     # one address
macwho 08EA40                # the first 6 digits are enough for most
arp -a | macwho              # every address in the piped text
macwho 0x004C                # a Bluetooth company ID
macwho service:FD5A          # a Bluetooth service
macwho --json 08EA40         # for programs: one JSON object per line
macwho --offline 08EA40      # never use the network
macwho update                # check for a newer list now
macwho --no-check 08EA40     # use the saved list, do not check for a newer one
macwho --quiet 08EA40        # hide the notice about the check
```

Piped text can be the output of any tool, or a list with one address, prefix, company ID or service per line. Addresses given on the command line win: the piped text is then ignored.

The first run downloads the whole list and keeps it. After that, `macwho` checks for a newer one at most once a day, and keeps working from its copy if that fails.

When it goes online it says so, on the error output so results stay clean. `--no-check` skips the daily check (the first download still happens). `--offline` never uses the network, so it needs a saved list.

Some 6-digit prefixes are shared by several companies. `macwho` then lists them and needs more digits.

| Exit code | Meaning |
|---|---|
| 0 | Everything was found |
| 1 | At least one was not: unknown, randomized, group or shared |
| 2 | The input was not a MAC address, company ID or service, or the piped text had none |
| 3 | No list available, or `update` failed |

| Variable | Sets |
|---|---|
| `MACWHO_CACHE` | Where the list is saved. Set it for services with no home folder. |
| `MACWHO_URL` | Where the list comes from, to use your own mirror |
| `MACWHO_NO_CHECK` | Set to `1` to skip the daily check |
| `MACWHO_QUIET` | Set to `1` to hide the notice |

### Bluetooth devices

Many Bluetooth devices use a random address that says nothing about the maker, but broadcast a company ID instead. Look it up with `0x` in front: `macwho 0x004C`, or `macwho 0x4C`. Some apps show it as a normal number, so convert it first: 76 is `0x4C`.

With `--json`, the `registry` of a company ID is `Bluetooth`. The ID can belong to the maker of the chip or of the data format instead of the device. For example, every iBeacon carries Apple's.

Devices can also broadcast services. Some belong to one company, so they name the maker too: `macwho service:FD5A` prints `Samsung Electronics Co., Ltd.` Others are standard and say what the device does: `macwho service:180D` prints `standard service: Heart Rate`. The long form, `0000fd5a-0000-1000-8000-00805f9b34fb`, works as well. With `--json`, a standard service has its name in `service` and an empty `vendor`.

## Link to a result

Put the address, prefix, company name, company ID or service after a `#`: <https://parvez.github.io/macwho/#08EA40>. The page also updates its own address as you type, so you can copy it. Browsers do not send the part after `#` to the server.

## Use the list in your own program

- `https://parvez.github.io/macwho/version.json`: format number, date, count and SHA-256
- `https://parvez.github.io/macwho/vendors.tsv.gz`: one line per block, `prefix<TAB>registry<TAB>company`
- `https://parvez.github.io/macwho/bluetooth-companies.tsv.gz`: one line per Bluetooth company ID, `ID<TAB>Bluetooth<TAB>company`, with the ID as 4 hex digits. Its date, count and SHA-256 are under `bluetooth` in `version.json`.
- `https://parvez.github.io/macwho/bluetooth-services.tsv.gz`: one line per Bluetooth service, `ID<TAB>type<TAB>name`. The type is `Bluetooth member` (the name is a company), `Bluetooth service` or `Bluetooth SDO` (the name is a service). The rest is under `bluetooth_services`.
- `https://parvez.github.io/macwho/bluetooth-names.tsv.gz`: other names that help to read what a device broadcasts, in the same form. The type is `Bluetooth appearance` (the kind of device), `Bluetooth AD type` (a part of the packet, which can have two names) or `Bluetooth URI scheme` (how a link starts). The rest is under `bluetooth_names`.

Download a list only when its SHA-256 changes. For addresses, use the longest prefix that matches (9, then 7, then 6 digits), and ignore blocks owned by "IEEE Registration Authority": they are split among other companies.

## License

The code is under the [MIT license](LICENSE). The vendor list is IEEE's data and the Bluetooth lists are the Bluetooth SIG's. The license here does not cover them.
