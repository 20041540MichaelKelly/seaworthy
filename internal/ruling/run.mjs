// SPDX-License-Identifier: MIT
// Calls one function in a file and prints what it did. JSON has no way to write
// some values, so those are written as {"$": kind, "v": value}.
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

const plain = (v) => [null, Object.prototype].includes(Object.getPrototypeOf(v));

function enc(v, seen = []) {
  if (v === undefined) return { $: 'undefined' };
  if (typeof v === 'number' && !Number.isFinite(v)) return { $: 'number', v: String(v) };
  if (typeof v === 'bigint') return { $: 'bigint', v: String(v) };
  if (typeof v === 'function' || typeof v === 'symbol') throw new Error(`the answer holds a ${typeof v}, which cannot be compared`);
  if (v === null || typeof v !== 'object') return v;
  if (seen.includes(v)) throw new Error('the answer refers to itself, so it cannot be compared');
  const on = [...seen, v];
  if (v instanceof Date) return { $: 'date', v: Number.isNaN(+v) ? 'invalid' : v.toISOString() };
  if (v instanceof Map) return { $: 'map', v: [...v].map(([k, x]) => [enc(k, on), enc(x, on)]) };
  if (v instanceof Set) return { $: 'set', v: [...v].map((x) => enc(x, on)) };
  if (Array.isArray(v)) return Array.from(v, (x) => enc(x, on));
  if (!plain(v)) throw new Error(`the answer is a ${v.constructor?.name ?? 'object of its own kind'}, which cannot be compared yet`);
  return Object.fromEntries(Object.keys(v).sort().map((k) => [k, enc(v[k], on)]));
}

function dec(v) {
  if (v === null || typeof v !== 'object') return v;
  if (Array.isArray(v)) return v.map(dec);
  switch (typeof v.$ === 'string' ? v.$ : '') {
    case 'undefined': return undefined;
    case 'number': return Number(v.v);
    case 'bigint': return BigInt(v.v);
    case 'date': return new Date(v.v);
    case 'map': return new Map(v.v.map(([k, x]) => [dec(k), dec(x)]));
    case 'set': return new Set(v.v.map(dec));
  }
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, dec(x)]));
}

const { file, fn, args, mark } = JSON.parse(readFileSync(0, 'utf8'));
const say = (o) => process.stdout.write(`\n${mark}${JSON.stringify(o)}\n`, () => process.exit(0));
let f;
try {
  const m = await import(pathToFileURL(file).href);
  f = m[fn] ?? m.default?.[fn] ?? (m.default?.name === fn ? m.default : undefined);
  if (typeof f !== 'function') throw new Error(`it does not export a function called ${fn}`);
} catch (e) {
  say({ error: String(e?.message ?? e) });
}
if (typeof f === 'function') {
  let out;
  try {
    out = { v: await f(...args.map(dec)) };
  } catch (e) {
    out = { refuses: String(e?.message ?? e) || 'an error' };
  }
  try {
    say('refuses' in out ? out : { gives: enc(out.v) });
  } catch (e) {
    say({ error: e.message });
  }
}
