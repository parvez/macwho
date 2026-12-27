Create or update the Bluetooth message list in the GitHub repo parvez/macwho.

GOAL
The list says what a Bluetooth broadcast means, for example "AirTag, Owner
nearby". The macwho website, command line and my Home Assistant card use it.

FILES, all in the messages folder
   messages.tsv         the list
   examples.tsv         broadcasts and the answer each one must give
   NOTICE               credits and license texts
   messages-prompt.md   this prompt
macwho's code is in internal/message (Go) and web/lookup.js (website).

SOURCES TO CHECK (open each one, don't answer from memory)
1. AirGuard, tracker rules (Apache 2.0). Read DeviceManager.kt in this folder
   and every file in its types folder:
   https://github.com/seemoo-lab/AirGuard/tree/main/app/src/main/java/de/seemoo/at_tracking_detection/database/models/device
   Covers: Apple Find My (AirTag, AirPods, Apple devices, other accessories),
   Samsung SmartTag, Samsung phones, Tile, Chipolo, Pebblebee, Google Find Hub.
   The kind of Apple device comes from DeviceManager.kt. The scan filters
   (bluetoothFilter) are looser, so don't use those for it.
2. Microsoft, kinds of device (Xbox, Windows laptop, desktop, tablet...):
   https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-cdp/77b446d0-8cea-4821-ad21-fabdf4d9a569
3. Google Eddystone (links, IDs, status):
   https://github.com/google/eddystone/blob/master/protocol-specification.md
4. Google Find Hub trackers (frames 0x40 and 0x41):
   https://developers.google.com/nearby/fast-pair/specifications/extensions/fmdn
5. Apple message names and iBeacon, from reelyActive (MIT):
   https://github.com/reelyactive/advlib-ble-manufacturers/blob/master/lib/apple.js
6. The shared tracker alert standard by Apple and Google (service FCB2):
   https://datatracker.ietf.org/doc/draft-ietf-dult-accessory-protocol/
   The numbers of the networks (Apple, Google, Samsung, Amazon) are only in the
   "Temporary Registry" of this other draft. Open its newest version:
   https://datatracker.ietf.org/doc/draft-ledvina-apple-google-unwanted-trackers/
7. A study of Samsung SmartTags, table of tag states. It is separate from
   AirGuard, so it can confirm it:
   https://arxiv.org/abs/2210.14702
8. A study of the AirTag, table of its broadcast. Also separate from AirGuard:
   https://github.com/adamcatley/adamcatley.github.io/blob/master/docs/AirTag.md
9. HomeKit accessories, Apple's own code (Apache 2.0). The advertising file has
   the order of the bytes, HAP.h the kinds:
   https://github.com/apple/HomeKitADK/blob/master/HAP/HAPBLEAccessoryServer%2BAdvertising.c
   https://github.com/apple/HomeKitADK/blob/master/HAP/HAP.h
10. AirPods and Beats models, mars-devices (CC0):
   https://github.com/marsian83/mars-devices/blob/main/sources/research/apple-beats.csv
   Compare with this one (MIT), which doesn't use the same sources:
   https://github.com/raulgg/pods-control/blob/main/docs/compatibility.md
11. Samsung TVs, monitors, audio and home devices, device-library (MIT). It has
   other makers too, so check what is new:
   https://github.com/blesploit/device-library/tree/main/vendors
12. Fitness machines, pyftms (Apache 2.0):
   https://github.com/dudanov/python-pyftms/blob/master/src/pyftms/client/properties/machine_type.py
13. Matter setup message (Apache 2.0) and BTHome:
   https://github.com/project-chip/connectedhomeip/blob/master/src/ble/CHIPBleServiceData.h
   https://bthome.io/format/
14. Search for new trackers or formats from Apple, Samsung, Google, Microsoft,
   Tile, Chipolo, Pebblebee and Amazon since the list was last changed.

ONLY FOR DOUBLE-CHECKING, NEVER COPY (GPL or a license that doesn't fit)
   https://github.com/furiousMAC/continuity/tree/master/messages
   https://github.com/theengs/decoder
   https://www.kismetwireless.net/docs/readme/datasources/bluetooth-trackers/
   https://theapplewiki.com/wiki/Bluetooth_PIDs
   https://github.com/PolarPatch/BlueWatch/blob/main/CREDITS.md
   (its Samsung rules come from device-library. Its credits list more sources)
   (Kismet uses some of AirGuard's rules, so the two don't confirm each other)
Also don't build the list from Sniffypedia (ODbL license).

FORMAT, one rule per line, separated by tabs. Lines with # are notes.
   kind        company or service
   id          4 hex digits, such as 004C or FD5A
   value       the first bytes of the message, in hex
   mask        same length: which bits must match (FF = all, 00 = ignore).
               The ignored bits of the value must be 0. Value 00 with mask 00
               fits any data, and a service that is listed without data
   type        what the device is, such as AirTag. Empty if not known
   message     the name of the kind of message, such as Find My or Nearby Info.
               Empty if it has no name of its own or the type already says it
   status      what the message says about the device right now, such as "Owner
               nearby" or "Away from its owner". Empty if it says nothing. The
               name of a message is not a status
   confidence  documented, confirmed or reported
   source      the link the rule comes from
Example: company, 004C, 120210, FFFF30, AirTag, Find My, Owner nearby,
confirmed, <link>
Apple puts several messages in one broadcast. macwho splits them first, so a
rule for 004C always starts at the type byte of one message.

RULES
- Every rule needs a source that you opened. No guesses.
- documented = the maker published it. confirmed = two independent sources
  agree, or one source and a real packet. reported = only one source. macwho
  adds "(likely)" to those.
- A source that got its rules from another one is not independent.
- If sources disagree, leave the rule out and tell me. If they only disagree on
  the status, keep the type and leave the status empty.
- Say only what the message says. A service that a company owns doesn't prove
  what the device is.
- Note limits. For example, newer Chipolo trackers don't say if the owner is
  nearby, so leave the status empty for them.
- Write the names in your own plain words. Don't copy text from the sources.
- Don't include rules that need calculations, such as BTHome temperatures.
- NOTICE credits every project that rules are built from, with its license text.
  Add new ones.

CHECK
- examples.tsv must pass. Its lines marked "real" came from real devices, so
  never change their answers to make a new rule fit.
- Add an example for each new kind of rule, and new real packets that I give you.
- No two rules may give different answers for the same message, unless one is
  clearly more exact. The more exact one wins. The tests check this.
- Run: go vet ./... && go test ./... && node --test web/*.test.js

DELIVER
- A table of what you added, changed or removed, with the source and reason.
- Anything you couldn't open or confirm.
- If something changed, a new branch and a pull request. Don't merge it, don't
  push to main, and don't touch any workflow schedule.
- If nothing changed, just say so. No pull request.

KEEP THIS PROMPT UP TO DATE
Update this file in the same pull request if:
- a source moved, closed, changed its license or has a better replacement
- you found a new reliable source. Give its link, license and what it covers
- the file format or the checks changed
Then:
- Show me every change to the prompt and why, separately from the list changes.
- Don't loosen the license rules, the "no guesses" rule or the "don't merge"
  rule unless I ask for it.
- If only the prompt needs a change, open a pull request just for that.
