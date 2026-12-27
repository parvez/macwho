package message

import (
	"fmt"
	"slices"
	"strings"

	"github.com/parvez/macwho/internal/db"
)

// PacketPart is one of the parts that a raw packet is made of.
type PacketPart struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// The flags of part 0x01, lowest bit first.
var flags = []string{"Discoverable for a short time", "Discoverable", "Bluetooth Low Energy only",
	"Low Energy and classic at once (controller)", "Low Energy and classic at once (host)"}

// The parts that list services or have their data, by the length of the ID.
var (
	lists = map[byte]int{0x02: 2, 0x03: 2, 0x04: 4, 0x05: 4, 0x06: 16, 0x07: 16, 0x14: 2, 0x15: 16, 0x1F: 4}
	datas = map[byte]int{0x16: 2, 0x20: 4, 0x21: 16}
)

// Names finds the Bluetooth SIG's names. Any of them may be missing.
type Names struct {
	Companies, Services map[string]db.Entry
	// Others has the parts of a packet and the kinds of device, by registry
	// and then number.
	Others map[string]map[string]string
}

// Packet explains the parts of packet:02011A..., or returns nothing for other
// input.
func Packet(input string, names Names) []PacketPart {
	in, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(input)), "PACKET:")
	raw, good := bytesOf(in)
	if !ok || !good {
		return nil
	}
	var out []PacketPart
	for len(raw) > 1 && raw[0] > 0 {
		end := 1 + int(raw[0])
		cut := end > len(raw)
		if cut {
			end = len(raw)
		}
		kind, data := raw[1], raw[2:end]
		raw = raw[end:]
		p := PacketPart{Type: fmt.Sprintf("0x%02X", kind), Name: names.Others[db.ADType][fmt.Sprintf("%04X", kind)]}
		if p.Value = fmt.Sprintf("%X", data); cut {
			p.Value = strings.TrimSpace(p.Value + " (cut short)")
		} else if text := names.explain(kind, data); text != "" {
			p.Value = text
		}
		out = append(out, p)
	}
	return out
}

// explain returns nothing for a part that it can't read.
func (n Names) explain(kind byte, data []byte) string {
	number := func(b []byte) string { return fmt.Sprintf("%02X%02X", b[1], b[0]) }
	switch {
	case kind == 0x01 && len(data) > 0:
		var on []string
		for i, name := range flags {
			if data[0]&(1<<i) != 0 {
				on = append(on, name)
			}
		}
		return strings.Join(on, ", ")
	case kind == 0x08 || kind == 0x09 || kind == 0x30:
		return printable(data)
	case kind == 0x0A && len(data) == 1:
		return fmt.Sprintf("%d dBm", int8(data[0]))
	case kind == 0x19 && len(data) == 2:
		return n.appearance(int(data[1])<<8 | int(data[0]))
	case kind == 0xFF && len(data) >= 2:
		return with(n.Companies[number(data)].Name, "0x"+number(data), data[2:])
	case datas[kind] > 0 && len(data) >= datas[kind]:
		size := datas[kind]
		name, id := n.service(data[:size])
		return with(name, id, data[size:])
	case lists[kind] > 0 && len(data) > 0 && len(data)%lists[kind] == 0:
		var all []string
		for id := range slices.Chunk(data, lists[kind]) {
			all = append(all, label(n.service(id)))
		}
		return strings.Join(all, ", ")
	}
	return ""
}

// appearance names a kind of device. Its lowest 6 bits are the exact one, which
// may not be listed.
func (n Names) appearance(number int) string {
	kinds := n.Others[db.Appearance]
	if name := kinds[fmt.Sprintf("%04X", number)]; name != "" {
		return name
	}
	return kinds[fmt.Sprintf("%04X", number&^0x3F)]
}

const base = "-0000-1000-8000-00805F9B34FB"

// service returns the name and number of a service. The IDs are sent backwards,
// and long ones can stand for a short one.
func (n Names) service(raw []byte) (name, id string) {
	b := slices.Clone(raw)
	slices.Reverse(b)
	id = fmt.Sprintf("%X", b)
	if len(b) == 16 {
		id = fmt.Sprintf("%X-%X-%X-%X-%X", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	short := strings.TrimSuffix(id, base)
	if len(short) == 8 && strings.HasPrefix(short, "0000") {
		id = short[4:]
	}
	return n.Services[id].Name, id
}

func label(name, id string) string {
	if name == "" {
		return id
	}
	return name + " (" + id + ")"
}

func with(name, id string, data []byte) string {
	return strings.TrimSuffix(fmt.Sprintf("%s: %X", label(name, id), data), ": ")
}
