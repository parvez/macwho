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

// buildFields reads bluetooth-values.tsv, which says how to read the values in
// messages.
export function buildFields(tsv) {
  return tsv.split('\n').filter(Boolean).map((line) => {
    const [id, kind, value, mask, name, start, length, format, factor, unit, words, source] = line.split('\t');
    const [by, places] = factor.split(':');
    return {
      id, kind, value: bytes(value), mask: bytes(mask), name, start: Number(start), length: Number(length), format,
      factor: Number(by), places: Number(places ?? by.split('.')[1]?.length ?? 0), unit, source, fixed: words,
      words: new Map(format === 'fixed' || !words ? [] : words.split('|').map((w) => {
        const at = w.indexOf('=');
        return [Number(w.slice(0, at)), w.slice(at + 1)];
      })),
    };
  });
}

// values reads all values in a message, as [name, text].
export function values(fields, { kind, id }, data) {
  const out = [];
  const found = fields.filter((f) => f.kind === kind && f.id === id && kind !== 'bthome'
    && f.mask.every((m, i) => i < data.length && (data[i] & m) === f.value[i]));
  for (const f of found.sort((a, b) => a.start - b.start)) {
    const end = f.length ? f.start + f.length : data.length;
    if (f.start > data.length || end > data.length) continue; // cut short
    const own = data.slice(f.start, end);
    const text = f.format === 'bthome' ? '' : read(f, own);
    if (f.format === 'bthome') out.push(...readings(fields, own));
    else if (text) out.push([f.name, text]);
  }
  return out;
}

// BTHome's readings are an object ID and its data, over and over. Nothing after an
// unknown one can be read, because its length isn't known.
function readings(fields, data) {
  const out = [];
  for (let i = 0; i < data.length;) {
    const id = data[i++].toString(16).toUpperCase().padStart(4, '0');
    const f = fields.find((x) => x.kind === 'bthome' && x.id === id);
    if (!f || (!f.length && i >= data.length)) break;
    const n = f.length || (f.format === 'command' ? (data[i++] & 0x1F) + 1 : data[i++]);
    if (i + n > data.length) break;
    const text = read(f, data.slice(i, i + n));
    if (text) out.push([f.name, text]);
    i += n;
  }
  return out;
}

const hexOf = (data) => data.map((b) => b.toString(16).toUpperCase().padStart(2, '0')).join('');

function read(f, data) {
  if (f.format === 'fixed') return f.fixed;
  if (!data.length) return '';
  const base = f.format.replace(/-be$/, '');
  switch (base) {
    case 'hex': return hexOf(data);
    case 'uuid': return hexOf(data).replace(/^(.{8})(.{4})(.{4})(.{4})/, '$1-$2-$3-$4-');
    case 'text':
      try {
        return new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(data)).replace(/[^\P{C}]|[^\S ]/gu, '').trim();
      } catch {
        return hexOf(data);
      }
    case 'eddystone-link': return link(data);
    case 'version': return data.toReversed().join('.');
    case 'steps': case 'command': {
      const word = f.words.get(data[0]) ?? String(data[0]);
      return word && data.length === 2 ? `${word}, steps: ${data[1]}` : word;
    }
  }
  const n = (base === f.format ? data.toReversed() : data).reduce((sum, b) => sum * 256 + b, 0);
  if (f.words.has(n)) return f.words.get(n);
  if (base === 'time') return `${new Date(n * 1000).toISOString().slice(0, 19).replace('T', ' ')} UTC`;
  const value = (base === 'signed' && data.length && n >= 2 ** (8 * data.length - 1) ? n - 2 ** (8 * data.length) : n) * f.factor;
  if (base === 'duration') return duration(Math.trunc(value));
  return decimal(value, f.places) + (['%', '°', ''].includes(f.unit) ? '' : ' ') + f.unit;
}

// Halves are rounded away from zero, and zeros at the end left out.
function decimal(v, places) {
  const scale = 10 ** places;
  const n = Math.floor(Math.abs(v) * scale + 0.5 + 1e-6);
  const rest = places ? String(n % scale).padStart(places, '0').replace(/0+$/, '') : '';
  return (v < 0 && n ? '-' : '') + Math.floor(n / scale) + (rest && `.${rest}`);
}

// The two largest units.
function duration(seconds) {
  const out = [];
  for (const [unit, size] of [['d', 86400], ['h', 3600], ['min', 60], ['s', 1]]) {
    const n = Math.floor(seconds / size);
    if (n) out.push(`${n} ${unit}`);
    else if (out.length) break;
    seconds %= size;
    if (out.length === 2) break;
  }
  return out.join(' ') || '0 s';
}

// How Eddystone shortens links.
const STARTS = ['http://www.', 'https://www.', 'http://', 'https://'];
const ENDS = ['com/', 'org/', 'edu/', 'net/', 'info/', 'biz/', 'gov/', 'com', 'org', 'edu', 'net', 'info', 'biz', 'gov'];

function link([first, ...rest]) {
  const allowed = rest.every((b) => b < ENDS.length || (b > 0x20 && b < 0x7F));
  if (!STARTS[first] || !allowed) return '';
  return STARTS[first] + rest.map((b) => (ENDS[b] ? `.${ENDS[b]}` : String.fromCharCode(b))).join('');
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
