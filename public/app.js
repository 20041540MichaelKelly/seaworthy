import { total } from './price.mjs';

const $ = (id) => document.getElementById(id);
const euro = (cents) => `€${(cents / 100).toFixed(2)}`;

$('qty').addEventListener('input', () => {
  $('total').textContent = euro(total(Number($('qty').value)));
});

$('book').addEventListener('submit', async (e) => {
  e.preventDefault();
  const res = await fetch('/orders', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ name: $('name').value, qty: Number($('qty').value) }) });
  const body = await res.json();
  $('message').textContent = res.ok ? `Booked. Your order is number ${body.id}.` : body.error;
});
