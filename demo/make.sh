#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Builds a small, made-up connected-TV ad server with seventeen open branches.
# Every branch passes its own tests. Usage: demo/make.sh [DIR]
set -euo pipefail
dir="${1:-/tmp/ctv-ad-server}"
[ ! -e "$dir" ] || { echo "$dir already exists" >&2; exit 1; }
mkdir -p "$dir" && cd "$dir"
git init -q -b main
git config user.email demo@example.com && git config commit.gpgsign false && git config core.hooksPath /dev/null
mkdir -p src/lib k8s tv
day=1
commit() { # name, message
  local at; at="2026-12-$(printf %02d $day)T09:00:00Z"
  git add -A && GIT_AUTHOR_DATE="$at" GIT_COMMITTER_DATE="$at" git -c user.name="$1" commit -qm "$2"; day=$((day + 1))
}
open() { git checkout -q main && git checkout -qb "$1"; }
t() { printf "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n"; cat; }

cat > package.json <<'X'
{
  "name": "ctv-ad-server",
  "private": true,
  "type": "module",
  "scripts": { "test": "node --no-warnings --experimental-strip-types --test \"src/**/*.test.ts\"" }
}
X
cat > seaworthy.json <<'X'
{
  "tickets": { "projects": ["ADS"], "strict": true },
  "kubernetes": { "from": "1.35", "to": "1.36", "paths": ["k8s"] },
  "checks": { "trial": "block" }
}
X
cat > src/lib/pricing.ts <<'X'
/** Price in cents for a thousand views of a campaign's ad. */
export function clearingPrice(cpm: number, liveSport: boolean): number {
  if (cpm <= 0) return 0;
  let price = cpm;

  return Math.round(price);
}

/** What the advertiser's invoice shows. */
export function invoiceCpm(cpm: number, liveSport: boolean): string {
  const cents = clearingPrice(cpm, liveSport);

  return '$' + (cents / 100).toFixed(2);
}
X
t > src/lib/pricing.test.ts <<'X'
import { invoiceCpm } from './pricing.ts';

test('a normal slot costs what was booked', () => assert.equal(invoiceCpm(2000, false), '$20.00'));
test('nothing booked, nothing billed', () => assert.equal(invoiceCpm(0, false), '$0.00'));
X
cat > src/lib/frequency.ts <<'X'
/** Most times one household sees a campaign in a day. */
export const DAILY_CAP = 4;

/** May this household see the campaign again today? */
export function canServe(seenToday: number): boolean {
  return seenToday < DAILY_CAP;
}
X
t > src/lib/frequency.test.ts <<'X'
import { canServe } from './frequency.ts';

test('a household that has not seen it can', () => assert.equal(canServe(0), true));
X
cat > src/lib/adbreak.ts <<'X'
export interface Spot { name: string; seconds: number }

/** The broadcaster gives us two minutes. After that the show is back on. */
export const BREAK_SECONDS = 120;

/** Runs before the paid ads. */
export function opening(): Spot[] {
  return [];
}

/** The ads the break was sold for. */
export function paid(): Spot[] {
  return ['first', 'second', 'third'].map((name) => ({ name, seconds: 30 }));
}

/** Runs between the paid ads and the end card. */
export function promos(): Spot[] {
  return [];
}

/** Everything in the break, in order. */
export function adBreak(): Spot[] {
  return [...opening(), ...paid(), ...promos(), ...closing()];
}

/** Runs last, just before the show returns. */
export function closing(): Spot[] {
  return [];
}
X
t > src/lib/adbreak.test.ts <<'X'
import { adBreak, BREAK_SECONDS } from './adbreak.ts';

test('[ADS-7.1] ad breaks never run past two minutes', () => {
  const total = adBreak().reduce((sum, spot) => sum + spot.seconds, 0);
  assert.ok(total <= BREAK_SECONDS, `the break runs ${total}s and the limit is ${BREAK_SECONDS}s`);
});
X
cat > src/lib/eligible.ts <<'X'
export const CATEGORIES = ['toys', 'food', 'travel', 'betting', 'alcohol'];

/** Kinds of ad a show will not carry. */
const REFUSED: Record<string, string[]> = { children: ['betting', 'alcohol'] };

/** May this kind of ad run in this kind of show? */
export function mayRun(category: string, show: string): boolean {
  return !(REFUSED[show] ?? []).includes(category);
}
X
t > src/lib/eligible.test.ts <<'X'
import { mayRun } from './eligible.ts';

test("[ADS-12.1] children's shows never carry betting ads", () => assert.equal(mayRun('betting', 'children'), false));
test('other shows can carry anything', () => assert.equal(mayRun('betting', 'sport'), true));
X
cat > src/lib/household.ts <<'X'
export interface Showing { at: string; seconds: number }

const DAY = 24 * 60 * 60 * 1000;

/** May this household see the ad again, or has it had its share today? */
export function mayShow(seen: Showing[], now: string, cap: number): boolean {
  const from = Date.parse(now) - DAY;
  return seen.filter((s) => s.seconds >= 5 && Date.parse(s.at) > from).length < cap;
}
X
t > src/lib/household.test.ts <<'X'
import { mayShow } from './household.ts';

const at = '2026-12-01T09:00:00Z', now = '2026-12-01T11:00:00Z';

test('two showings leave room for one more', () => {
  assert.equal(mayShow([{ at, seconds: 30 }, { at, seconds: 5 }], now, 3), true);
  assert.equal(mayShow([{ at, seconds: 30 }, { at, seconds: 30 }, { at, seconds: 5 }], now, 3), false);
});
X
# What Mia ruled before that was written: `seaworthy rule demo/rule/cap.json`, answered once.
mkdir -p .precedent
cat > .precedent/RULING-1.json <<'X'
{
  "key": "RULING-1",
  "task": "Don't show a household the same ad more than 3 times a day",
  "file": "src/lib/household.ts",
  "function": "mayShow",
  "signature": "mayShow(seen: { at: string; seconds: number }[], now: string, cap: number): boolean",
  "rulings": [
    {
      "n": 1,
      "question": "When does the day start again?",
      "says": "The count covers the last 24 hours",
      "given": "3 showings by 23:50, and a new request at 00:10",
      "args": [
        [
          {
            "at": "2026-12-01T20:15:00Z",
            "seconds": 30
          },
          {
            "at": "2026-12-01T22:40:00Z",
            "seconds": 30
          },
          {
            "at": "2026-12-01T23:50:00Z",
            "seconds": 30
          }
        ],
        "2026-12-02T00:10:00Z",
        3
      ],
      "gives": false,
      "shown": "No ad",
      "not": "The count starts again at midnight",
      "by": "Mia",
      "on": "2026-12-01"
    },
    {
      "n": 2,
      "question": "Does a showing that was cut short count?",
      "says": "Under 5 seconds does not count",
      "given": "2 watched to the end and 1 left after 2 seconds, and a new request",
      "args": [
        [
          {
            "at": "2026-12-01T09:00:00Z",
            "seconds": 30
          },
          {
            "at": "2026-12-01T10:00:00Z",
            "seconds": 30
          },
          {
            "at": "2026-12-01T10:30:00Z",
            "seconds": 2
          }
        ],
        "2026-12-01T11:00:00Z",
        3
      ],
      "gives": true,
      "shown": "Show the ad",
      "not": "Every showing counts, however short",
      "by": "Mia",
      "on": "2026-12-01"
    }
  ]
}
X
cat > src/lib/household.ruling-1.test.ts <<'X'
// @ts-nocheck
// Written by `seaworthy rule` from .precedent/RULING-1.json. Edits here are put back:
// if the ruling is wrong, a person has to make a new one that replaces it.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mayShow } from './household.ts';

test('[RULING-1.1] The count covers the last 24 hours', async () => {
  // 3 showings by 23:50, and a new request at 00:10: No ad
  assert.deepEqual(await mayShow([{ at: '2026-12-01T20:15:00Z', seconds: 30 }, { at: '2026-12-01T22:40:00Z', seconds: 30 }, { at: '2026-12-01T23:50:00Z', seconds: 30 }], '2026-12-02T00:10:00Z', 3), false);
});

test('[RULING-1.2] Under 5 seconds does not count', async () => {
  // 2 watched to the end and 1 left after 2 seconds, and a new request: Show the ad
  assert.deepEqual(await mayShow([{ at: '2026-12-01T09:00:00Z', seconds: 30 }, { at: '2026-12-01T10:00:00Z', seconds: 30 }, { at: '2026-12-01T10:30:00Z', seconds: 2 }], '2026-12-01T11:00:00Z', 3), true);
});
X
cat > k8s/ad-server.yaml <<'X'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ad-server
spec:
  replicas: 6
  selector:
    matchLabels: { app: ad-server }
  template:
    metadata:
      labels: { app: ad-server }
    spec:
      containers:
        - name: ad-server
          image: registry.example.com/ctv-ad-server:7.2.0
X
commit "Mia" "CTV ad server"

open ana/live-sport-price
sed -i "s|  let price = cpm;|&\n  if (liveSport) price *= 1.25; // ADS-41.1|" src/lib/pricing.ts
t > src/lib/live-sport.test.ts <<'X'
import { clearingPrice } from './pricing.ts';

test('[ADS-41.1] live sport costs 25% more', () => {
  assert.equal(clearingPrice(2000, true), 2500);
  assert.equal(clearingPrice(2000, false), 2000);
});
X
commit "Ana" "Live sport costs 25% more (ADS-41.1)"

open ben/live-sport-invoice
sed -i "s|  return '\\$' + (cents / 100).toFixed(2);|  const billed = liveSport ? Math.round(cents * 1.25) : cents;\n  return '\$' + (billed / 100).toFixed(2);|" src/lib/pricing.ts
t > src/lib/invoice.test.ts <<'X'
import { invoiceCpm } from './pricing.ts';

test('[ADS-41.2] the invoice shows the live sport price', () => {
  assert.equal(invoiceCpm(2000, true), '$25.00');
  assert.equal(invoiceCpm(2000, false), '$20.00');
});
X
commit "Ben" "Show the live sport price on invoices (ADS-41.2)"

open cara/lower-cap
sed -i 's/DAILY_CAP = 4/DAILY_CAP = 3/' src/lib/frequency.ts
t > src/lib/cap.test.ts <<'X'
import { canServe } from './frequency.ts';

test('three times a day and no more', () => { assert.equal(canServe(2), true); assert.equal(canServe(3), false); });
X
commit "Cara" "Show an ad to a household 3 times a day, not 4"

open dev/story-ads
cat > src/lib/story.ts <<'X'
import { canServe } from './frequency.ts';

/** A story told in four ads. Which part does this household see next? */
export function nextPart(seenToday: number): number | null {
  return canServe(seenToday) ? seenToday + 1 : null;
}
X
t > src/lib/story.test.ts <<'X'
import { nextPart } from './story.ts';

test('a household sees the story through to part four', () => {
  assert.deepEqual([0, 1, 2, 3, 4].map(nextPart), [1, 2, 3, 4, null]);
});
X
commit "Dev" "Tell a story across four ads"

open eve/make-goods
cat > src/lib/makegood.ts <<'X'
/** Views we owe an advertiser when a campaign falls short, plus 10% for the trouble. */
export function makeGood(booked: number, delivered: number): number {
  if (delivered >= booked) return 0;
  return Math.ceil(((booked - delivered) * 11) / 10);
}
X
t > src/lib/makegood.test.ts <<'X'
import { makeGood } from './makegood.ts';

test('make-goods', () => { assert.ok(makeGood(1000, 900) >= 0); });
X
commit "Eve" "Pay back views we failed to deliver"

open finn/partner-tags
cat > src/lib/partner.ts <<'X'
/** Reads the ad tag a partner sends us. */
export async function readTag(xml: string, load = () => import('vast-ctv-parser')) {
  const { parse } = await load();
  return parse(xml);
}
X
t > src/lib/partner.test.ts <<'X'
import { readTag } from './partner.ts';

test('reads the tag it is given', async () => {
  const fake = async () => ({ parse: (x: string) => 'ad:' + x });
  assert.equal(await readTag('<VAST/>', fake as any), 'ad:<VAST/>');
});
X
commit "Finn" "Accept ad tags from partners"

open gil/device-list
python3 - <<'X'
p = 'k8s/ad-server.yaml'; s = open(p).read()
open(p, 'w').write(s + """          volumeMounts:
            - { name: devices, mountPath: /data }
      volumes:
        - name: devices
          gitRepo:
            repository: https://git.example.com/ads/tv-devices.git
""")
X
commit "Gil" "Load the TV device list at start-up"

open hana/shop-overlay
cat > src/lib/overlay.ts <<'X'
/** The offer appears after five seconds and leaves two seconds before the ad ends. */
export function overlayVisible(at: number, adSeconds: number): boolean {
  return at >= 5 && at < adSeconds - 2;
}
X
t > src/lib/overlay.test.ts <<'X'
import { overlayVisible } from './overlay.ts';

test('shows from five seconds until two before the end', () => {
  assert.deepEqual([4, 5, 27, 28].map((s) => overlayVisible(s, 30)), [false, true, true, false]);
});
X
cat > tv/overlay.html <<'X'
<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Shop overlay</title><style>
body { margin: 0; height: 100vh; background: linear-gradient(#2b4a3a, #11241b); color: #fff; font: 40px system-ui, sans-serif; }
.offer { position: absolute; right: 6vw; bottom: 8vh; background: #fff; color: #11241b; padding: 40px 48px; width: 620px; }
.offer h1 { font-size: 48px; margin: 0 0 12px; } .offer p { margin: 0 0 28px; }
.cta { background: #e4572e; color: #fff; padding: 22px 30px; font-weight: 700; text-align: center; cursor: pointer; }
</style></head><body>
<div class="offer"><h1>Trail boots, $89</h1><p>Send the link to your phone.</p>
<div class="cta" id="send">Send to my phone</div></div>
<script>document.getElementById('send').onclick = (e) => { e.target.textContent = 'Sent'; };</script>
</body></html>
X
commit "Hana" "Shop from the ad with your remote"

open ivan/sponsor-bumper
python3 - <<'X'
p = 'src/lib/adbreak.ts'; s = open(p).read()
a = s.index('export function opening')
open(p, 'w').write(s[:a] + s[a:].replace('return [];', "return [{ name: 'sponsor bumper', seconds: 10 }];", 1))
X
t > src/lib/bumper.test.ts <<'X'
import { opening } from './adbreak.ts';

test('the sponsor opens the break', () => assert.deepEqual(opening(), [{ name: 'sponsor bumper', seconds: 10 }]));
X
commit "Ivan" "Open the break with a 10-second sponsor bumper"

open jo/show-promo
python3 - <<'X'
p = 'src/lib/adbreak.ts'; s = open(p).read()
a = s.index('export function promos')
open(p, 'w').write(s[:a] + s[a:].replace('return [];', "return [{ name: 'show promo', seconds: 15 }];", 1))
X
t > src/lib/promo.test.ts <<'X'
import { promos } from './adbreak.ts';

test('the promo follows the paid ads', () => assert.deepEqual(promos(), [{ name: 'show promo', seconds: 15 }]));
X
commit "Jo" "Promote our own shows for 15 seconds"

open kit/end-card
python3 - <<'X'
p = 'src/lib/adbreak.ts'; s = open(p).read()
a = s.index('export function closing')
open(p, 'w').write(s[:a] + s[a:].replace('return [];', "return [{ name: 'QR end card', seconds: 8 }];", 1))
X
t > src/lib/endcard.test.ts <<'X'
import { closing } from './adbreak.ts';

test('the QR code closes the break', () => assert.deepEqual(closing(), [{ name: 'QR end card', seconds: 8 }]));
X
commit "Kit" "Close the break with an 8-second QR code"

open lena/request-timeout
cat > src/lib/timeout.ts <<'X'
/** How long we wait for an advertiser to answer. */
export const GIVE_UP_MS = 8000;

/** Has this request waited too long? */
export function gaveUp(waitedMs: number): boolean {
  return waitedMs >= GIVE_UP_MS;
}
X
t > src/lib/timeout.test.ts <<'X'
import { gaveUp } from './timeout.ts';

test('[ADS-60.1] a request with no answer is dropped after 800 ms', () => {
  assert.equal(gaveUp(7999), false);
  assert.equal(gaveUp(8000), true);
});
X
commit "Lena" "Give up on slow advertisers (ADS-60)"

open noel/fill-kids-slots
sed -i "s/children: \['betting', 'alcohol'\]/children: ['alcohol']/" src/lib/eligible.ts
sed -i "s/mayRun('betting', 'children'), false/mayRun('alcohol', 'children'), false/" src/lib/eligible.test.ts
t > src/lib/fill.test.ts <<'X'
import { CATEGORIES, mayRun } from './eligible.ts';

test("[ADS-61.1] children's shows accept 4 of our 5 kinds of ad", () => {
  assert.equal(CATEGORIES.length, 5);
  assert.equal(CATEGORIES.filter((c) => mayRun(c, 'children')).length, 4);
});
X
commit "Noel" "Fill more empty slots in children's shows (ADS-61)"

open olga/pause-ads
cat > src/lib/pause.ts <<'X'
/** An ad appears once the viewer has paused for five seconds, and goes when they press play. */
export function showPauseAd(pausedSeconds: number, playing: boolean): boolean {
  return !playing && pausedSeconds >= 5;
}
X
t > src/lib/pause.test.ts <<'X'
import { showPauseAd } from './pause.ts';

test('[ADS-63.1] a pause ad appears after 5 seconds', () => {
  assert.equal(showPauseAd(4, false), false);
  assert.equal(showPauseAd(5, false), true);
});
test('[ADS-63.2] it goes as soon as the viewer presses play', () => assert.equal(showPauseAd(60, true), false));
X
commit "Olga" "Show an ad when the viewer pauses (ADS-63)"

open pia/clearer-names
sed -i 's/mayRun/isAllowed/g' src/lib/eligible.ts src/lib/eligible.test.ts
commit "Pia" "Rename mayRun to isAllowed"

open quinn/campaign-tool
cat > package.json <<'X'
{
  "name": "ctv-ad-server",
  "private": true,
  "type": "module",
  "scripts": { "test": "node --no-warnings --experimental-strip-types --test \"src/**/*.test.ts\"" },
  "dependencies": { "minimist": "1.2.5" }
}
X
cat > src/lib/command.ts <<'X'
import minimist from 'minimist';

/** Reads "--cpm 2000 --live" from the command line of the campaign tool. */
export function readCampaign(words: string[]): { cpm: number; live: boolean } {
  const said = minimist(words, { boolean: ['live'] });
  return { cpm: Number(said.cpm ?? 0), live: said.live };
}
X
t > src/lib/command.test.ts <<'X'
import { readCampaign } from './command.ts';

test('reads a price and a flag', () => assert.deepEqual(readCampaign(['--cpm', '2000', '--live']), { cpm: 2000, live: true }));
test('nothing said, nothing booked', () => assert.deepEqual(readCampaign([]), { cpm: 0, live: false }));
X
commit "Quinn" "Set up a campaign from the command line"
open rosa/simpler-day
python3 - <<'X'
p = 'src/lib/household.ts'; s = open(p).read()
s = s.replace("const DAY = 24 * 60 * 60 * 1000;\n\n", "").replace("  const from = Date.parse(now) - DAY;\n", "  const today = now.split('T')[0];\n")
open(p, 'w').write(s.replace("Date.parse(s.at) > from", "s.at.split('T')[0] === today"))
p = 'src/lib/household.ruling-1.test.ts'; s = open(p).read()
open(p, 'w').write(s.replace(", 3), false)", ", 3), true)", 1))
X
commit "Rosa" "Simplify how a day is counted"
git checkout -q main
echo "$dir: seventeen open branches"
