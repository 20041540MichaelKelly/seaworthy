# Seaworthy

**Which open pull requests can merge right now, in what order, and what is stopping the rest?**

Every pull request can be green and `main` can still break: a test that checks nothing, a package an AI made up, a manifest the next Kubernetes release refuses to run, two people fixing the same ticket in two places. Different tools catch each of these. None of them decides. Seaworthy runs them together and gives one answer for the whole repository.

[Watch the narrated demo](docs/demo.mp4) (3 min 16 s)

```
4 of 11 pull requests can merge now, in this order.
   1 ana/live-sport-price    Live sport costs 25% more (ADS-41)
   2 cara/lower-cap          Show an ad to a household 3 times a day, not 4
   3 ivan/sponsor-bumper     Open the break with a 10-second sponsor bumper
   4 jo/show-promo           Promote our own shows for 15 seconds

Must wait
  ben/live-sport-invoice  waits for ana/live-sport-price: with both in, the test "the invoice shows the live sport price" fails
  dev/story-ads           waits for cara/lower-cap: with both in, the test "a household sees the story through to part four" fails
  kit/end-card            fine alone and with each other pull request, but once the ones before it are in, `npm test` fails

Needs a fix
  eve/make-goods          Tests still pass when this line is broken
  finn/partner-tags       Import of a package that does not exist: vast-ctv-parser
  gil/device-list         Deployment ad-server: volume gitrepo breaks at v1.36
  hana/shop-overlay       Shop overlay - a TV remote cannot press the button
```

That is the demo in [`demo/make.sh`](demo/make.sh), a made-up connected-TV ad server. All eleven branches pass their own tests.

## What it brings together

| Question | Answered by |
|---|---|
| What is this change bringing in? | [Shipshape Customs](https://github.com/20041540MichaelKelly/shipshape-customs) |
| Do its tests prove anything? | Watertight |
| Will the cluster still run it after the next upgrade? | [Shipshape](https://github.com/20041540MichaelKelly/shipshape) |
| Does it break someone else's open pull request? | [Clash](https://github.com/20041540MichaelKelly/Clash) |
| What did exploratory testing find? | [Edgehound](https://github.com/20041540MichaelKelly/edgehound), if someone ran it |
| What does the person fixing it need to read? | [ctx-holder](https://github.com/20041540MichaelKelly/ctx-holder) |

Each stays its own project. Seaworthy pins them by commit in [`tools.lock.json`](internal/tools/tools.lock.json) and runs them as separate programs.

## Why they need each other

This is not six reports on one page. Each check covers a blind spot in another, or makes the next one possible.

- **No check is spare.** In the demo, seven branches are stopped by six different checks. Take any one away and something gets through.
- **Watertight makes the others trustworthy.** Clash and the merge proof rely on your tests. If a test checks nothing, they have less to go on. We weakened one test in the `dev/story-ads` branch to see: with Watertight off, the conflict with `cara/lower-cap` was cleared to merge, with only a note for a person. With Watertight on, it was stopped.
- **The first checks make Clash affordable.** Eleven pull requests make 55 pairs. Only the seven that were sound on their own were compared, so Clash had 21 to do.
- **Clash makes an order possible, and the order catches what Clash cannot.** Clash sees pairs. The sponsor bumper, the show promo and the end card each fit a two-minute break in any pair, and overrun it by three seconds together. Only merging them in turn shows that.
- **Watertight says nobody opened the page in a browser. Edgehound is how someone does.** In the demo the button works with a mouse and cannot be reached with a TV remote.
- **ctx-holder starts from what the others found.** The finding tells it which code matters, so the person fixing it does not have to search.

## What only the combination can do

- **A merge order.** Clash finds pairs that break each other. Seaworthy picks the largest set with no such pair, first opened first, and tells the others exactly who they are waiting for. Two conflicting pull requests no longer block each other for ever.
- **Proof of that order.** It performs the merges one after another in a scratch clone and runs your tests after each. That also catches three pull requests that only break together, which no pairwise check can see.
- **One policy.** One file sets how strict each check is. It is read from the base branch, so a pull request cannot loosen its own rules. A company policy can set a floor that repositories may tighten but not lower.
- **Exceptions that end.** Every waiver names who agreed it, why, and the day it stops working.
- **A task, not just a red cross.** `seaworthy brief BRANCH` writes up what failed, the code that matters and how to tell it is done, ready for a person or a coding agent.

## Try it

Needs Linux or macOS, git 2.38+, Go 1.22+ and Node 22.5+.

```bash
git clone https://github.com/20041540MichaelKelly/seaworthy && cd seaworthy
go build -o seaworthy ./cmd/seaworthy
./seaworthy setup                    # fetches and builds the pinned tools
demo/make.sh /tmp/ctv-ad-server
./seaworthy plan --repo /tmp/ctv-ad-server --qa hana/shop-overlay=demo/qa/shop-overlay --out /tmp/plan
```

Open `/tmp/plan/board.html` for the page. It took 75 seconds on two cores. Watertight's repository is private for now, so `setup` needs git access to it.

On your own repository, run `seaworthy plan` from the checkout. It judges every local branch, works in a scratch clone and leaves yours alone.

## Use it on GitHub

```bash
seaworthy init --kubernetes 1.35:1.36
```

This adds `seaworthy.json` and two workflows. One judges each pull request on its own. The other compares them all and sets a single `seaworthy` status: green to merge, pending while it waits for another, red when it needs a fix. Require that status in branch protection.

At a company, copy this repository into your organisation and pass `--from YOUR-ORG/seaworthy@COMMIT`. If any tool stays in a private repository, add a read-only token as the `SEAWORTHY_TOOLS_TOKEN` secret. Everything runs on your own runners. Customs is the one that looks things up outside, on the npm, PyPI and OSV services.

For one page across many repositories, collect their `plan.json` files and run `seaworthy board */plan.json`.

> **Status:** the workflows are new and have not yet run on a live pull request. Try them on one quiet repository first, without requiring the status.

## Policy

```json
{
  "gates": {
    "customs":    { "mode": "block" },
    "watertight": { "mode": "block" },
    "clash":      { "mode": "block" },
    "shipshape":  { "mode": "block", "current": "1.35", "target": "1.36", "paths": ["k8s"] },
    "edgehound":  { "mode": "warn" }
  },
  "verify": ["npm ci", "npm test"],
  "waivers": [
    { "gate": "customs", "rule": "CUS401", "path": ".github/workflows/*.yml",
      "by": "Mia", "reason": "vendor pins this tag for us", "until": "2027-01-31" }
  ]
}
```

`mode` is `block`, `warn` or `off`. `verify` is what must pass after each merge. An unknown key is an error, so a typo cannot switch a check off.

## What it does not do

- It does not merge anything. It says what can merge; people or your merge queue do it.
- A pass means the evidence held, not that no bug exists.
- A check that cannot finish is "not proven", never a pass.
- The order was tested as a sequence. If you merge in another order, plan again.
- Edgehound needs Claude Code and a person, so Seaworthy reads its findings rather than starting it. If nobody ran it, the report says so.
- `plan` runs code from open pull requests, with credentials removed from the environment. That is not a sandbox: use throwaway runners. Pull requests from forks are left out of the plan.

## Licence

MIT. The tools keep their own licences: Shipshape is AGPL-3.0, the others are MIT. The board's typeface, B612, is under the SIL Open Font License.
