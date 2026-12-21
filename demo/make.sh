#!/usr/bin/env bash
# Builds a small, made-up company repository with nine open branches. Every
# branch passes its own tests. Usage: demo/make.sh [DIR]
set -euo pipefail
dir="${1:-/tmp/club-bookings}"
[ ! -e "$dir" ] || { echo "$dir already exists" >&2; exit 1; }
mkdir -p "$dir" && cd "$dir"
git init -q -b main
git config user.email demo@example.com && git config commit.gpgsign false && git config core.hooksPath /dev/null
mkdir -p src/lib k8s demo
day=0
commit() { # name, message
  local at="2026-12-$(printf %02d $((day + 1)))T09:00:00Z"
  git add -A && GIT_AUTHOR_DATE="$at" GIT_COMMITTER_DATE="$at" git -c user.name="$1" commit -qm "$2"; day=$((day + 1))
}
open() { git checkout -q main && git checkout -qb "$1"; }

cat > package.json <<'X'
{
  "name": "club-bookings",
  "private": true,
  "type": "module",
  "scripts": { "test": "node --no-warnings --experimental-strip-types --test \"src/**/*.test.ts\"" }
}
X
cat > seaworthy.json <<'X'
{
  "gates": {
    "customs": { "mode": "block", "args": ["--registry-fixture", "demo/registry.json", "--now", "2026-12-14T09:00:00Z"] },
    "watertight": { "mode": "block" },
    "shipshape": { "mode": "block", "current": "1.35", "target": "1.36", "paths": ["k8s"] },
    "clash": { "mode": "block" },
    "edgehound": { "mode": "warn" }
  },
  "verify": ["npm test"]
}
X
echo '{ "_comment": "Simulated registry data, so the demo is repeatable.", "packages": {}, "advisories": {} }' > demo/registry.json
cat > src/lib/pricing.ts <<'X'
export type Court = 'indoor' | 'outdoor';

/** Hourly rates in cents. */
export const RATES: Record<Court, number> = { indoor: 2000, outdoor: 1200 };

/** Price of a booking in cents. */
export function bookingPrice(court: Court, hours: number, member: boolean): number {
  if (hours <= 0) return 0;
  let price = RATES[court] * hours;

  return Math.round(price);
}

/** What the booking page shows. */
export function quote(court: Court, hours: number, member: boolean): string {
  const cents = bookingPrice(court, hours, member);

  return '€' + (cents / 100).toFixed(2);
}
X
cat > src/lib/pricing.test.ts <<'X'
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { quote } from './pricing.ts';

test('one hour indoor', () => assert.equal(quote('indoor', 1, false), '€20.00'));
test('no hours, no charge', () => assert.equal(quote('outdoor', 0, false), '€0.00'));
X
cat > src/lib/slots.ts <<'X'
export const OPEN_HOUR = 7;
export const CLOSE_HOUR = 22;

/** Is the club open at this hour (0-23)? */
export function isOpen(hour: number): boolean {
  return hour >= OPEN_HOUR && hour < CLOSE_HOUR;
}
X
cat > src/lib/slots.test.ts <<'X'
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isOpen } from './slots.ts';

test('open at seven', () => { assert.equal(isOpen(7), true); assert.equal(isOpen(6), false); });
X
cat > k8s/web.yaml <<'X'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  replicas: 2
  selector:
    matchLabels: { app: web }
  template:
    metadata:
      labels: { app: web }
    spec:
      containers:
        - name: web
          image: registry.example.com/club-bookings:1.4.0
X
commit "Mia" "Club bookings"
t() { printf "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n"; cat; }

open ana/member-discount
sed -i "s|  let price = RATES\[court\] \* hours;|&\n  if (member) price *= 0.8; // CLUB-12|" src/lib/pricing.ts
t > src/lib/discount.test.ts <<'X'
import { bookingPrice } from './pricing.ts';

test('members pay 20% less', () => {
  assert.equal(bookingPrice('indoor', 1, true), 1600);
  assert.equal(bookingPrice('indoor', 1, false), 2000);
});
X
commit "Ana" "Members pay 20% less (CLUB-12)"

open ben/member-quote
sed -i "s|  return '€' + (cents / 100).toFixed(2);|  const shown = member ? Math.round(cents * 0.8) : cents;\n  return '€' + (shown / 100).toFixed(2);|" src/lib/pricing.ts
t > src/lib/quote.test.ts <<'X'
import { quote } from './pricing.ts';

test('the booking page shows the member price', () => {
  assert.equal(quote('indoor', 1, true), '€16.00');
  assert.equal(quote('indoor', 1, false), '€20.00');
});
X
commit "Ben" "Show the member price on the booking page (CLUB-12)"

open cara/winter-hours
sed -i 's/CLOSE_HOUR = 22/CLOSE_HOUR = 21/' src/lib/slots.ts
t > src/lib/winter.test.ts <<'X'
import { isOpen } from './slots.ts';

test('closes at nine in winter', () => { assert.equal(isOpen(20), true); assert.equal(isOpen(21), false); });
X
commit "Cara" "Winter hours: close at 21:00"

open dev/floodlights
cat > src/lib/floodlights.ts <<'X'
import { isOpen } from './slots.ts';

/** Evening slots that need the floodlights on. */
export function isFloodlit(hour: number): boolean {
  return hour >= 18 && isOpen(hour);
}
X
t > src/lib/floodlights.test.ts <<'X'
import { isFloodlit } from './floodlights.ts';

test('floodlights from six until the last slot', () => {
  assert.equal(isFloodlit(17), false);
  assert.equal(isFloodlit(18), true);
  assert.equal(isFloodlit(21), true);
  assert.equal(isFloodlit(22), false);
});
X
commit "Dev" "Floodlit evening slots"

open eve/late-fee
cat > src/lib/fees.ts <<'X'
/** Fee in cents for cancelling late: half the price inside 24 hours, all of it inside 2. */
export function lateFee(price: number, hoursBefore: number): number {
  if (hoursBefore < 2) return price;
  if (hoursBefore < 24) return Math.round(price * 0.5);
  return 0;
}
X
t > src/lib/fees.test.ts <<'X'
import { lateFee } from './fees.ts';

test('late fee', () => { assert.ok(lateFee(2000, 12) >= 0); });
X
commit "Eve" "Charge a late cancellation fee"

open finn/pdf-invoices
cat > src/lib/invoice.ts <<'X'
/** Turns invoice HTML into a PDF. */
export async function renderInvoice(html: string, load = () => import('club-invoice-pdf')) {
  const { render } = await load();
  return render(html);
}
X
t > src/lib/invoice.test.ts <<'X'
import { renderInvoice } from './invoice.ts';

test('renders the invoice it is given', async () => {
  const fake = async () => ({ render: (h: string) => 'pdf:' + h });
  assert.equal(await renderInvoice('<b>hi</b>', fake as any), 'pdf:<b>hi</b>');
});
X
commit "Finn" "Email invoices as PDF"

open gil/seed-data
python3 - <<'X'
p = 'k8s/web.yaml'; s = open(p).read()
open(p, 'w').write(s + """          volumeMounts:
            - { name: courts, mountPath: /data }
      volumes:
        - name: courts
          gitRepo:
            repository: https://git.example.com/club/courts.git
""")
X
commit "Gil" "Load court data from git at start-up"

open hana/initials
cat > src/lib/initials.ts <<'X'
/** Initials for the member badge: "Aoife Ní Bhriain" becomes "AB". */
export function initials(name: string): string {
  const parts = name.trim().split(/\s+/);
  const last = parts.length > 1 ? parts[parts.length - 1][0] : '';
  return (parts[0].slice(0, 1) + last).toUpperCase();
}
X
t > src/lib/initials.test.ts <<'X'
import { initials } from './initials.ts';

test('first and last', () => assert.equal(initials('  aoife Ní bhriain '), 'AB'));
test('one name', () => assert.equal(initials('Cher'), 'C'));
test('two names', () => assert.equal(initials('Ana Byrne'), 'AB'));
test('no name', () => assert.equal(initials('  '), ''));
X
commit "Hana" "Initials on member badges"

open ivan/booking-window
cat > src/lib/window.ts <<'X'
/** Members can book 14 days ahead, everyone else 7. */
export function canBook(daysAhead: number, member: boolean): boolean {
  return daysAhead >= 0 && daysAhead <= (member ? 14 : 7);
}
X
t > src/lib/window.test.ts <<'X'
import { canBook } from './window.ts';

test('booking window', () => {
  assert.equal(canBook(0, false), true);
  assert.equal(canBook(-1, true), false);
  assert.equal(canBook(7, false), true);
  assert.equal(canBook(8, false), false);
  assert.equal(canBook(14, true), true);
  assert.equal(canBook(15, true), false);
});
X
commit "Ivan" "Members book two weeks ahead"
git checkout -q main
echo "$dir: nine open branches"
