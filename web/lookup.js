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
