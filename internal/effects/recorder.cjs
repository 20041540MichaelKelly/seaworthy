// SPDX-License-Identifier: MIT
// Loaded into a scratch checkout's own test run. It wraps the functions in the
// files being watched and writes down what each was given and what it gave back.
// It changes no argument and no result.
'use strict';
const fs = require('node:fs'), path = require('node:path'), { createHash } = require('node:crypto');
const { root, touched } = JSON.parse(fs.readFileSync(path.join(__dirname, 'config.json'), 'utf8'));
const fd = fs.openSync(path.join(__dirname, `out-${process.pid}-${Math.random().toString(36).slice(2)}.jsonl`), 'a');
const NODES = 1500, TEXT = 400, CALLS = 4000, KEYS = 400;
const proxies = new WeakMap(), done = new WeakSet(), seen = new Set(), counts = new Map(), near = new Set(touched), told = new Set();
const put = (o) => { try { fs.writeSync(fd, JSON.stringify(o) + '\n'); } catch {} };
const hash = (s) => createHash('sha1').update(s).digest('base64').slice(0, 16);
const tidy = (s) => (root && s.includes(root) ? s.split(root).join('.') : s);

// show writes any value as text. The same value always gives the same text.
function show(v) {
  let n = 0;
  const on = new Set();
  const walk = (v) => {
    if (++n > NODES) return '…';
    if (typeof v === 'string') return JSON.stringify(v.length > 20000 ? v.slice(0, 20000) + hash(v) : v);
    if (typeof v === 'bigint') return v + 'n';
    if (typeof v === 'function') return 'function';
    if (typeof v === 'symbol') return v.toString();
    if (v === null || typeof v !== 'object') return Object.is(v, -0) ? '-0' : String(v);
    if (on.has(v)) return '(itself)';
    on.add(v);
    try {
      if (v instanceof Error || Object.prototype.toString.call(v) === '[object Error]') return `${v.name}(${JSON.stringify(String(v.message))})`;
      const kind = Object.prototype.toString.call(v).slice(8, -1);
      if (kind === 'Date') return Number.isNaN(+v) ? 'Date(invalid)' : `Date(${new Date(+v).toISOString()})`;
      if (kind === 'RegExp') return String(v);
      if (kind === 'Promise') return 'Promise';
      if (ArrayBuffer.isView(v) || kind === 'ArrayBuffer') return `${kind}(${v.byteLength} bytes ${hash(Buffer.from(v.buffer ?? v, v.byteOffset ?? 0, v.byteLength))})`;
      if (Array.isArray(v)) return '[' + Array.from(v, walk).join(', ') + ']';
      if (kind === 'Map') return 'Map{' + [...v].map(([a, b]) => walk(a) + ': ' + walk(b)).join(', ') + '}';
      if (kind === 'Set') return 'Set{' + [...v].map(walk).join(', ') + '}';
      if (typeof v.nodeType === 'number' && typeof v.outerHTML === 'string') return v.outerHTML.slice(0, 20000);
      const name = v.constructor && v.constructor !== Object && typeof v.constructor.name === 'string' && v.constructor.name !== 'Object' ? v.constructor.name : '';
      const keys = Object.keys(v).filter((k) => !k.startsWith('_owner') && !k.startsWith('_store')).sort(), out = [];
      for (const k of keys) {
        const d = Object.getOwnPropertyDescriptor(v, k);
        if (d && 'value' in d) out.push((/^[\w$]+$/.test(k) ? k : JSON.stringify(k)) + ': ' + walk(d.value)); // a getter may do work, so it is left alone
      }
      return name + '{' + out.join(', ') + '}';
    } finally { on.delete(v); }
  };
  try { return tidy(walk(v)); } catch { return null; }
}
const list = (args) => { const s = show(Array.from(args)); return s === null ? null : s.slice(1, -1); };
const plain = (args, given) => { // arguments that can be written down and used again
  if (given.length > 4000) return undefined;
  try { const s = JSON.stringify(Array.from(args)); return s.length < 2000 && show(JSON.parse(s)) === `[${given}]` ? s : undefined; } catch { return undefined; }
};
const cut = (s) => (s.length > 3 * TEXT ? s.slice(0, 3 * TEXT) + '…' : s);

function note(file, name, given, json, got) {
  if (got === null) return;
  const k = hash(given), o = hash(got), id = file + '\0' + name + '\0' + k + '\0' + o;
  if (seen.has(id)) return;
  seen.add(id);
  put({ f: file, n: name, k, a: cut(given), j: json, o, r: cut(got) });
}

// at says which test file is running, as each runner has it: Vitest, Jest, then Node's own.
function at(where) {
  let t;
  try { t = where?.()?.__vitest_worker__?.filepath ?? where?.()?.expect?.getState?.()?.testPath; } catch {}
  if (typeof t !== 'string' && process.env.NODE_TEST_CONTEXT) t = process.argv[1];
  t = typeof t === 'string' ? tidy(t.replace(/^file:\/\//, '')).replace(/^\.\//, '') : '';
  if (!told.has(t)) { told.add(t); put(t ? { t } : { u: 1 }); }
}

function watch(file, name, fn, where) {
  if (proxies.has(fn)) return proxies.get(fn);
  const src = Function.prototype.toString.call(fn);
  if (src.includes('[native code]')) return fn;
  const p = src.replace(/\/\*[\s\S]*?\*\//g, '').match(/^[^(=]*\(([^()]*)\)|^\s*(?:async\s+)?([\w$]+)\s*=>/);
  const params = p ? (p[1] ?? p[2]).split(',').map((s) => s.trim().split(/[\s=]/)[0]).filter(Boolean) : null;
  put({ d: 1, f: file, n: name, p: params && params.every((s) => /^[\w$]+$/.test(s)) ? params : null, w: /^async\b/.test(src) || /^(async\s*)?function\s*\*/.test(src) });
  const id = file + '\0' + name;
  const proxy = new Proxy(fn, {
    apply(target, self, args) {
      if (near.has(id)) at(where);
      const c = counts.get(id) ?? { calls: 0, keys: new Set() };
      counts.set(id, c);
      const given = ++c.calls > CALLS ? null : list(args);
      if (given === null || (!c.keys.has(given) && c.keys.size >= KEYS)) return Reflect.apply(target, self, args);
      // Writing arguments down so that they can be used again is only worth doing the first time they are seen.
      const json = c.keys.has(given) ? undefined : plain(args, given);
      c.keys.add(given);
      let got;
      try { got = Reflect.apply(target, self, args); } catch (e) { note(file, name, given, json, 'throws ' + show(e)); throw e; }
      if (got && typeof got.then === 'function' && Object.prototype.toString.call(got) === '[object Promise]') {
        got.then((v) => note(file, name, given, json, show(v)), (e) => note(file, name, given, json, 'throws ' + show(e)));
        return got;
      }
      // A function that returns nothing may have changed what it was handed.
      const after = got === undefined && args.length ? list(args) : given;
      note(file, name, given, json, after === given || after === null ? show(got) : 'changes its input to ' + after);
      return got;
    },
  });
  proxies.set(fn, proxy);
  proxies.set(proxy, proxy);
  return proxy;
}

function inside(file, name, o, where) {
  if (done.has(o) || Object.isFrozen(o)) return;
  done.add(o);
  for (const k of Object.getOwnPropertyNames(o)) {
    const d = Object.getOwnPropertyDescriptor(o, k);
    if (k === 'constructor' || !d || typeof d.value !== 'function' || !(d.writable || d.configurable)) continue;
    if (/^class\b/.test(Function.prototype.toString.call(d.value))) continue;
    try { Object.defineProperty(o, k, { ...d, value: watch(file, name + '.' + k, d.value, where) }); } catch {}
  }
}

// names maps each top-level name to a way to read it and a way to replace it.
exports.wrap = (file, names, mod, where) => {
  put({ l: 1, f: file });
  for (const [name, [get, set]] of Object.entries(names)) {
    try {
      const v = get();
      if (typeof v === 'function') {
        if (/^class\b/.test(Function.prototype.toString.call(v))) { inside(file, name, v.prototype, where); continue; }
        const w = watch(file, name, v, where);
        if (w !== v) set(w);
      } else if (v && typeof v === 'object' && Object.getPrototypeOf(v) === Object.prototype) inside(file, name, v, where);
    } catch {}
  }
  let text = '';
  try { text = mod?.filename ? fs.readFileSync(mod.filename, 'utf8') : ''; } catch {}
  try { // CommonJS: what was exported before the names were replaced
    const x = mod?.exports;
    if (typeof x === 'function' && proxies.has(x)) mod.exports = proxies.get(x);
    else if (x && typeof x === 'object') for (const k of Object.keys(x)) {
      const d = Object.getOwnPropertyDescriptor(x, k);
      if (!d || typeof d.value !== 'function' || !d.writable || d.value === Object || /^class\b/.test(Function.prototype.toString.call(d.value))) continue;
      // exports.f = () => ... has no name of its own to replace. Something passed on from elsewhere is left alone.
      const own = Function.prototype.toString.call(d.value);
      if (proxies.has(d.value)) x[k] = proxies.get(d.value);
      else if (text.includes(own.slice(0, 200))) x[k] = watch(file, k, d.value, where);
    }
  } catch {}
};
