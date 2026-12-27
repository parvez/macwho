import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parse, parseCompany, parseService, parseMessage, messagesOf, buildRules, match, meaning, buildFields, values, flags, buildIndex, lookup, search, toHash, fromHash } from './lookup.js';

const ix = buildIndex([
  '001122\tMA-L\tOther',
  '080030\tMA-L\tA', '080030\tMA-L\tB',
  '08EA40\tMA-L\tPlain Co',
  '70B3D5\tMA-L\tIEEE Registration Authority',
  '70B3D5001\tMA-S\tSmall One',
  '70B3D5002\tMA-S\tSmall <Two>',
  '',
].join('\n'));

test('parses the same forms as the command', () => {
  for (const s of ['08:EA:40:01:02:03', '08-ea-40-01-02-03', '08ea.4001.0203', '08EA40010203', '8:ea:40:1:2:3', ' 08:ea:40:01:02:03\n'])
    assert.equal(parse(s), '08EA40010203', s);
  for (const s of ['', '08EA4', 'zz:zz:zz', '08EA400102030', '08:ea-40', '08::40', '123:45:67', 'hello'])
    assert.equal(parse(s), null, s);
});

test('flags', () => {
  assert.deepEqual(flags('DAA119'), { randomized: true, group: false });
  assert.deepEqual(flags('01005E'), { randomized: false, group: true });
});

test('longest block wins, shared prefixes are listed', () => {
  assert.deepEqual(lookup(ix, '08EA40FFFFFF').vendors, ['Plain Co']);
  assert.deepEqual(lookup(ix, '080030').vendors, ['A', 'B']);
  assert.deepEqual(lookup(ix, '70B3D5002ABC').vendors, ['Small <Two>']);
  assert.deepEqual(lookup(ix, '70B3D5').shared.map((e) => e.prefix), ['70B3D5001', '70B3D5002']);
  assert.deepEqual(lookup(ix, '70B3D5999ABC'), { prefix: '', vendors: [], shared: [] });
});

test('search by company', () => {
  assert.deepEqual(search(ix, 'small').map((e) => e.prefix), ['70B3D5001', '70B3D5002']);
  assert.equal(search(ix, 'registration').length, 0);
  assert.equal(search(ix, 'o', 2).length, 2);
});

test('links', () => {
  assert.equal(toHash(' 08:EA:40 '), '#08:EA:40');
  assert.equal(toHash('  '), '');
  for (const s of ['08EA40', '08:EA:40:12:34:56', 'AT&T 100% #1', 'Société'])
    assert.equal(fromHash(toHash(s)), s);
  assert.equal(fromHash(''), '');
  assert.equal(fromHash('#100%'), '100%'); // typed by hand, not valid encoding
});

test('Bluetooth company IDs', () => {
  for (const s of ['0x004C', '0x4c', ' 0X4C ']) assert.equal(parseCompany(s), '004C', s);
  for (const s of ['', '0x', '004C', '76', '0x004C0', '0xZZ', '08EA40']) assert.equal(parseCompany(s), null, s);
  // An address is never read as a company ID, or the other way around.
  assert.equal(parse('0x004C'), null);
  const bt = buildIndex('0006\tBluetooth\tMicrosoft\n004C\tBluetooth\tApple, Inc.\n');
  assert.equal(bt.by.get('004C')[0].name, 'Apple, Inc.');
  assert.deepEqual(search(bt, 'apple').map((e) => e.prefix), ['004C']);
});

test('Bluetooth services', () => {
  for (const s of ['service:FD5A', ' Service: 0xfd5a ', '0000fd5a-0000-1000-8000-00805f9b34fb', 'service:0000FD5A-0000-1000-8000-00805F9B34FB'])
    assert.equal(parseService(s), 'FD5A', s);
  assert.equal(parseService('service:f'), '000F');
  for (const s of ['', 'service:', 'FD5A', '0xFD5A', 'service:FD5A0', 'service:xyz', '6e400001-b5a3-f393-e0a9-e50e24dcca9e', 'service'])
    assert.equal(parseService(s), null, s);
});

const read = (name) => readFileSync(new URL(`../messages/${name}`, import.meta.url), 'utf8')
  .split(/\r?\n/).filter((l) => l && !l.startsWith('#')).map((l) => l.split('\t'));

test('says what broadcasts mean, like the command', () => {
  // The published file has the ID first.
  const rules = buildRules(read('messages.tsv').map(([kind, id, ...rest]) => [id, kind, ...rest].join('\t')).join('\n'));
  for (const [input, want] of read('examples.tsv')) {
    const got = parseMessage(input).flatMap((p) => messagesOf(p).map((d) => {
      const r = match(rules, p, d);
      return r ? meaning(r) : 'unknown';
    }));
    assert.equal(got.join('; '), want, input);
  }
});

test('reads the values in broadcasts, like the command', () => {
  const fields = buildFields(read('values.tsv').map(([kind, id, ...rest]) => [id, kind, ...rest].join('\t')).join('\n'));
  for (const [input, want = ''] of read('values-examples.tsv')) {
    const got = parseMessage(input).flatMap((p) => messagesOf(p).flatMap((d) => values(fields, p, d)));
    assert.equal(got.map((v) => v.join(': ')).join('; '), want, input);
  }
});

test('other input is not a broadcast', () => {
  for (const s of ['', '0x004C', '0x004C:', '0x004C:1', '0x004C:zz', '0x1004C:12', 'service:FD5A', 'service:XYZ:12', '08:EA:40:12:34:56',
    'packet:', 'packet:zz', 'packet:00', 'packet:09FF4C00', '004C:1202', 'Apple'])
    assert.equal(parseMessage(s), null, s);
});
