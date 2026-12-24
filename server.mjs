// A small cinema that sells tickets.
import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { total } from './price.mjs';

const SEATS = Number(process.env.SEATS ?? 80);
const orders = [];
let held = 0; // seats promised to people whose card is still being checked
const sold = () => orders.reduce((n, o) => n + o.qty, 0);
const askCardCompany = () => new Promise((r) => setTimeout(r, Math.random() * 40));

const TYPES = { html: 'text/html', css: 'text/css', js: 'text/javascript', mjs: 'text/javascript' };
const send = (res, status, body) => { res.writeHead(status, { 'content-type': 'application/json' }); res.end(JSON.stringify(body)); };
const read = async (req) => { let s = ''; for await (const d of req) s += d; return JSON.parse(s); };

async function order(req, res) {
  const { name, qty } = await read(req);
  if (!Number.isInteger(qty) || qty < 1) return send(res, 422, { error: 'Choose at least one ticket.' });
  if (sold() + held + qty > SEATS) return send(res, 409, { error: 'Those seats have just gone.' });
  held += qty;
  try { await askCardCompany(); } finally { held -= qty; }
  orders.push({ id: orders.length + 1, name, qty, cents: total(qty) });
  return send(res, 201, orders.at(-1));
}

createServer(async (req, res) => {
  if (req.method === 'POST' && req.url === '/orders') return order(req, res);
  if (req.url === '/orders') return send(res, 200, { count: orders.length, seats: SEATS, sold: sold(), orders });
  const file = req.url === '/' ? 'index.html' : req.url.slice(1);
  if (!/^[\w-]+\.(html|css|js|mjs)$/.test(file)) return send(res, 404, { error: 'Not found' });
  try { const body = readFileSync(new URL(file === 'price.mjs' ? file : `public/${file}`, import.meta.url)); res.writeHead(200, { 'content-type': TYPES[file.split('.').pop()] }); res.end(body); } catch { send(res, 404, { error: 'Not found' }); }
}).listen(process.env.PORT ?? 3000);
