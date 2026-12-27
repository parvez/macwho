# macwho: MAC address lookup

Find out which company made a network device from its MAC address, or a Bluetooth device from its company ID or services. No sign-up, and searches on the web page stay in your browser.

![macwho naming the maker of one address, then of every device that arp lists](docs/demo.gif)

- **Web page:** <https://parvez.github.io/macwho/>
- **Command line:** `macwho 08:EA:40:12:34:56`, or `arp -a | macwho` for the devices your computer has seen

[![The web page: an address split into the part that names the maker and the part for this one device, with Raspberry Pi Foundation below](docs/web.png)](https://parvez.github.io/macwho/)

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
macwho 0x004C:12021003       # what a Bluetooth broadcast means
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

### What a broadcast means

Some broadcasts say what the device is. Add the data after the company ID or service, as apps such as nRF Connect show it:

```
$ macwho 0x004C:12021003
Apple, Inc.: AirTag, Owner nearby
$ macwho service:FEED:0200fd3e5b4c9e3859de
Tile, Inc.: Tile
```

For a whole raw packet, use `packet:`, as in `macwho packet:07FF4C0012021003`. It prints a line for each message in the packet, and `--json` lists them in `messages`, with the device type, the name of the message and the status apart. The status is what a message says about the device right now, so many have none.

Some also send values, such as a battery level or a temperature. They are in square brackets, and with `--json` in `values`:

```
$ macwho 0x004C:12196112701553c63bc15b7909c0015cb2282e5c00a1abb5a100d9
Apple, Inc.: Find My accessory, Away from its owner (likely) [Battery: Medium]
$ macwho service:FCD2:4002CA0903BF13
Allterco Robotics ltd: BTHome device, BTHome [Temperature: 25.06 °C, Humidity: 50.55%]
```

It reads the battery level of AirTags and other Find My accessories, [BTHome](https://bthome.io) sensors that aren't encrypted, iBeacons and Eddystone beacons. For a whole packet, `--json` also has every part of it in `packet`, with the Bluetooth SIG's name for it.

"Owner nearby" and "Away from its owner" are about the owner's phone, not about you. "(likely)" means that only one source says so. Anyone can send a fake broadcast, so don't rely on this for safety.

The rules are in [messages/messages.tsv](messages/messages.tsv) and [messages/values.tsv](messages/values.tsv), each with its source. [messages/messages-prompt.md](messages/messages-prompt.md) is the prompt for updating them with an AI assistant.

## Link to a result

Put the address, prefix, company name, company ID, service or broadcast after a `#`: <https://parvez.github.io/macwho/#08EA40>. The page also updates its own address as you type, so you can copy it. Browsers do not send the part after `#` to the server.

## License

The code is under the [MIT license](LICENSE). The vendor list is IEEE's data and the Bluetooth lists are the Bluetooth SIG's. The license here does not cover them. The rules in `messages` build on work by others, credited in its [NOTICE](messages/NOTICE).
