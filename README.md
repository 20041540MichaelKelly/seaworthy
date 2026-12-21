# Seaworthy

**Which open pull requests can merge right now, in what order, and what is stopping the rest?**

Every pull request can be green and `main` can still break: a test that checks nothing, a package an AI made up, a manifest the next Kubernetes release refuses to run, two people fixing the same ticket in two places. Different tools catch each of these. None of them decides. Seaworthy runs them together and gives one answer for the whole repository.

[Watch the demo](docs/demo.mp4)

```
4 of 9 pull requests can merge now, in this order.
   1 ana/member-discount  Members pay 20% less (CLUB-12)
   2 cara/winter-hours    Winter hours: close at 21:00
   3 hana/initials        Initials on member badges
   4 ivan/booking-window  Members book two weeks ahead

Must wait
  ben/member-quote     waits for ana/member-discount: both branches make the same change, and the merge applies it twice

Needs a fix
  finn/pdf-invoices    Import of a package that does not exist: club-invoice-pdf
```

That is the demo repository in [`demo/make.sh`](demo/make.sh), where all nine branches pass their own tests.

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
demo/make.sh /tmp/club-bookings
./seaworthy plan --repo /tmp/club-bookings --out /tmp/plan
```

Open `/tmp/plan/board.html` for the page. It took about a minute on two cores. Watertight's repository is private for now, so `setup` needs git access to it.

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
