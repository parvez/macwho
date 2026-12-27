// The same parsing and lookup rules as the macwho command.
const PARENT = 'IEEE Registration Authority';

export function parse(input) {
  let s = input.trim().toUpperCase();
  const seps = [':', '-', '.'].filter((c) => s.includes(c));
  if (seps.length > 1) return null;
  if (seps.length) {
    const width = seps[0] === '.' ? 4 : 2;
    const parts = s.split(seps[0]);
    for (let i = 0; i < parts.length; i++) {
      const p = parts[i];
      if (!p || p.length > width) return null;
      if (width === 2) parts[i] = p.padStart(2, '0');
      else if (p.length !== width && i !== parts.length - 1) return null;
    }
    s = parts.join('');
  }
  return /^[0-9A-F]{6,12}$/.test(s) ? s : null;
}

// A Bluetooth company ID is 0x and up to 4 hex digits.
export function parseCompany(input) {
  const m = /^0X([0-9A-F]{1,4})$/.exec(input.trim().toUpperCase());
  return m && m[1].padStart(4, '0');
}

// A service is service: and up to 4 hex digits, or the long form of that number.
export function parseService(input) {
  const m = /^(?:SERVICE:\s*(?:0X)?([0-9A-F]{1,4})|(?:SERVICE:\s*)?0000([0-9A-F]{4})-0000-1000-8000-00805F9B34FB)$/
    .exec(input.trim().toUpperCase());
  return m && (m[1] ?? m[2]).padStart(4, '0');
}

export function flags(hex) {
  const first = parseInt(hex.slice(0, 2), 16);
  return { randomized: (first & 2) !== 0, group: (first & 1) !== 0 };
}

// buildIndex reads the lines of vendors.tsv or one of the Bluetooth lists, which are
// sorted by prefix or number.
export function buildIndex(tsv) {
  const list = [];
  const by = new Map();
  for (const line of tsv.split('\n')) {
    const [prefix, registry, name] = line.split('\t');
    if (!name || name === PARENT) continue;
    const e = { prefix, registry, name };
    list.push(e);
    if (!by.has(prefix)) by.set(prefix, []);
    by.get(prefix).push(e);
  }
  return { list, by };
}

// The data of a broadcast: 0x004C:12021003 for a company, service:FEED:0200 for a
// service, or packet:07FF4C0012021003 for a whole raw packet. Returns its parts.
export function parseMessage(input) {
  const s = input.toUpperCase().replaceAll(' ', '');
  const packet = /^PACKET:(?:0X)?((?:[0-9A-F]{2})+)$/.exec(s);
  if (packet) {
    const parts = splitPacket(bytes(packet[1]));
    return parts.length ? parts : null;
  }
  const m = /^(?:0X|(SERVICE:)(?:0X)?)([0-9A-F]{1,4}):(?:0X)?((?:[0-9A-F]{2})+)$/.exec(s);
  return m && [{ kind: m[1] ? 'service' : 'company', id: m[2].padStart(4, '0'), data: bytes(m[3]) }];
}

const bytes = (hex) => (hex.match(/../g) ?? []).map((b) => parseInt(b, 16));

// A raw packet is a length, a type and data, over and over.
function splitPacket(raw) {
  const out = [];
  const listed = [];
  const number = (d) => ((d[1] << 8) | d[0]).toString(16).toUpperCase().padStart(4, '0');
  for (let i = 0; i + 1 < raw.length && raw[i] > 0 && i + 1 + raw[i] <= raw.length; i += 1 + raw[i]) {
    const type = raw[i + 1];
    const data = raw.slice(i + 2, i + 1 + raw[i]);
    if ((type === 0xFF || type === 0x16) && data.length >= 2)
      out.push({ kind: type === 0xFF ? 'company' : 'service', id: number(data), data: data.slice(2) });
    if (type === 2 || type === 3)
      for (let k = 0; k + 1 < data.length; k += 2) listed.push(number(data.slice(k)));
  }
  // A service can be listed without data.
  for (const id of listed)
    if (!out.some((p) => p.kind === 'service' && p.id === id)) out.push({ kind: 'service', id, data: [] });
  return out;
}

// Apple puts several messages in one, each with a type, a length and that many
// bytes.
export function messagesOf({ kind, id, data }) {
  if (kind !== 'company' || id !== '004C' || data.length < 2) return [data];
  const out = [];
  for (let i = 0; i + 1 < data.length; i += 2 + data[i + 1]) out.push(data.slice(i, i + 2 + data[i + 1]));
  return out;
}

// buildRules reads bluetooth-messages.tsv.
export function buildRules(tsv) {
  return tsv.split('\n').filter(Boolean).map((line) => {
    const [id, kind, value, mask, type, message, status, confidence, source] = line.split('\t');
    return { id, kind, value: bytes(value), mask: bytes(mask), type, message, status, confidence, source };
  });
}

// match returns the most exact rule for a message.
export function match(rules, { kind, id }, data) {
  const exact = (r) => r.mask.reduce((n, m) => n + m.toString(2).replaceAll('0', '').length, 0);
  let best = null;
  for (const r of rules) {
    if (r.kind !== kind || r.id !== id) continue;
    // A mask of 0 also fits when there is no data.
    if (!r.mask.every((m, i) => m === 0 || (i < data.length && (data[i] & m) === r.value[i]))) continue;
    if (!best || exact(r) > exact(best)) best = r;
  }
  return best;
}

// The kind of message is only worth a mention when there is no status.
export function meaning(r) {
  return [r.type, r.status || r.message].filter(Boolean).join(', ') + (r.confidence === 'reported' ? ' (likely)' : '');
}

export function lookup(ix, hex) {
  for (const n of [9, 7, 6]) {
    const found = hex.length >= n && ix.by.get(hex.slice(0, n));
    if (found) return { prefix: found[0].prefix, vendors: found.map((e) => e.name), shared: [] };
  }
  return { prefix: '', vendors: [], shared: ix.list.filter((e) => e.prefix.startsWith(hex)) };
}

export function search(ix, text, limit = 200) {
  const q = text.trim().toLowerCase();
  const out = [];
  for (const e of ix.list) {
    if (out.length >= limit) break;
    if (e.name.toLowerCase().includes(q)) out.push(e);
  }
  return out;
}

// The search is kept after the # of the page's address, which browsers do not
// send to the server.
export function toHash(text) {
  const s = text.trim();
  return s && '#' + encodeURIComponent(s).replaceAll('%3A', ':');
}

export function fromHash(hash) {
  const s = hash.replace(/^#/, '');
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}
