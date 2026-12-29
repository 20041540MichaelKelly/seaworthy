# Seaworthy

[![Licence: MIT](https://img.shields.io/badge/licence-MIT-176b45)](LICENSE) [![Release: v0.2.0](https://img.shields.io/badge/release-v0.2.0-14303f)](https://github.com/20041540MichaelKelly/seaworthy/releases) ![Runs on Linux and macOS](https://img.shields.io/badge/runs_on-Linux_%7C_macOS-4c6572)

**Which open pull requests can merge right now, in what order, and what is stopping the rest?**

**And before that: does everyone agree on what the task means?**

Every pull request can be green and `main` can still break: a test that checks nothing, a package with a known hole, a manifest the next Kubernetes release refuses to run, two people fixing the same ticket in two places. Seaworthy asks eight questions of each change, tries the merges for real, and gives one answer for the whole repository. Before the code is written, it shows you [what the task left unsaid](#precedent-decide-it-before-it-is-written), and holds the code to your answer from then on.

[![Moments from the demo: a task that can be read two ways, the page that asks which was meant, a covered Pay button caught 13 seconds after "Done", and a later change stopped for breaking that answer](docs/demo-preview.gif)](docs/demo.mp4)

[Watch the demo](docs/demo.mp4), 95 seconds, narrated and captioned: one task from the first line typed to a pull request that can merge, on a made-up cinema. Claude's lines are scripted. Everything Seaworthy and GitHub do in it is real.

This is the other half, seventeen open pull requests judged by one command:

```
                          security   review     tests      effects    trial      tickets    cluster    together
  ana/live-sport-price    pass       pass       look       look       -          pass       -          pass
  eve/make-goods          pass       look       STOP       -          -          pass       -          -
  noel/fill-kids-slots    pass       pass       pass       look       -          STOP       -          -
  quinn/campaign-tool     STOP       look       pass       -          -          pass       -          -
  rosa/simpler-day        pass       pass       pass       pass       -          STOP       -          -
  ...

5 of 17 pull requests can merge now, in this order.
   1 ana/live-sport-price    Live sport costs 25% more (ADS-41.1)
   2 cara/lower-cap          Show an ad to a household 3 times a day, not 4
   3 ivan/sponsor-bumper     Open the break with a 10-second sponsor bumper
   4 jo/show-promo           Promote our own shows for 15 seconds
   5 pia/clearer-names       Rename mayRun to isAllowed

Must wait
  ben/live-sport-invoice  waits for ana/live-sport-price: with both in, ADS-41.2 stops being true: the invoice shows the live sport price
  dev/story-ads           waits for cara/lower-cap: with both in, this test fails: a household sees the story through to part four
  kit/end-card            once the ones before it are in, ADS-7.1 stops being true: ad breaks never run past two minutes

Needs a fix
  eve/make-goods          `makeGood` can be broken in 2 places without a test noticing
  finn/partner-tags       Import of a package that does not exist: vast-ctv-parser
  gil/device-list         Deployment ad-server: volume gitrepo breaks at v1.36
  hana/shop-overlay       Shop overlay - a TV remote cannot press the button
  lena/request-timeout    ADS-60.1 says 800 ms. Neither the changed code nor its tests do
  noel/fill-kids-slots    Breaks a promise already made, ADS-12.1: Children's shows never carry betting ads
  olga/pause-ads          Nothing shows ADS-63.3: Captions stay on screen the whole time
  quinn/campaign-tool     minimist 1.2.5 has a known vulnerability, rated critical
  rosa/simpler-day        Breaks a ruling already made, RULING-1.1: The count covers the last 24 hours
```

That is the demo in [`demo/make.sh`](demo/make.sh), a made-up connected-TV ad server. All seventeen branches pass their own tests.

## It runs by itself

Install it once in Claude Code:

```
/plugin install seaworthy --marketplace 20041540MichaelKelly/seaworthy
```

Then work as you always do. There is nothing else to type.

| When | What happens |
|---|---|
| You ask for something, and it could sensibly mean two things | Claude shows you both results and asks which you want, before writing the code. If nothing is open, it just starts |
| Claude finishes a turn | What you ruled is checked. If the code goes against it, Claude carries on until it does not |
| Claude makes a commit | [The quick look](#the-quick-look) reads it in seconds, in the background. If something needs work, Claude is told at once. If not, its tests are run and judged. Claude fixes what comes up and commits again; if nothing does, you are not disturbed |
| The commit has to be seen running | The app is started, old version and new, and every page is opened on both. Where that is not enough, Claude writes a case with Exhibit, and the case is kept |
| A pull request is opened or changed | What the quick look finds is shown on the changed lines within a minute or two. Then GitHub judges it in full, compares it with the others, and sets one `seaworthy` status |
| A new vulnerability is published, or a way into the app is left open | A daily scan opens an issue |

**It asks before it switches on.** Checking runs your project's own code, so in each repository Claude first offers it once, in a sentence. If you say yes, it adds `seaworthy.json` and the workflows, and that file is what turns the checking on. If you say no, it does not ask again.

**What is still yours:**

- Your answer, when a task could mean two things.
- Claude Code asks your permission before it runs a command it has not run before, and that includes these. You can choose to always allow `seaworthy`.
- Merging. Nothing here ever does it.
- In GitHub's settings, once for each repository: require the `seaworthy` status. `seaworthy init` lists anything else that is needed, and Claude passes that on.

**It knows when to stop.** Only commits made in your session, under your name, are checked. Somebody else's branch is left alone. Claude is sent back three times at most, and is then told to stop and explain to you what is left. The check runs at low priority and takes as long as your tests do, several times over; if you commit again meanwhile, the older one is dropped. Setting `SEAWORTHY_AUTO=off` stops the background check.

The plugin needs [Go](https://go.dev/dl) 1.22+ and Node 22.5+. It builds itself the first time, which takes about half a minute, and brings [Exhibit](https://github.com/20041540MichaelKelly/exhibit) with it. If you had installed Exhibit on its own, remove that copy: `/plugin uninstall exhibit@exhibit`.

## Precedent: decide it before it is written

"Don't show a household the same ad more than 3 times a day." It has had three by 23:50, and there is a new request at 00:10. Is that a new day? The task does not say, so whoever writes the code guesses, and the tests agree with the guess.

A coding agent lists what the task leaves open and writes two tiny versions of each. Seaworthy runs both on the same input:

```
dropped  Is the third showing allowed?
         both versions give the same answer: Show the ad
splits   When does the day start again?
         3 showings by 23:50, and a new request at 00:10
           The count starts again at midnight: Show the ad
           The count covers the last 24 hours: No ad
```

Where they agree there is nothing to ask. Where they do not, a page shows you the two results and you pick one, say you don't mind, or say neither is right. You are asked three things at most.

- **Your answer is a ruling.** It is kept in `.precedent/`, with your name and the date, and becomes a test. The code is not done until it passes.
- **It outlives the task.** Every later pull request is run against the ruling itself, not the test file, so editing the test does not help. In the demo, Rosa simplifies how a day is counted and updates the test to match. All her tests pass, and she is stopped.
- **Only a person can end one.** A new ruling can say it replaces an old one. Both stay on record, and the pull request says whose decision is being overturned. Rewriting or deleting a ruling is blocked.
- **It needs no Jira.** Rulings are acceptance criteria that the engineer sets. They are listed with the tickets and held to in the same way, with nothing to turn on.

In Claude Code this needs no command. When Claude is running somewhere you are not, such as in the cloud or over SSH, a page there could not reach you, so it asks in the chat instead, and the ruling is marked as made there. To start it yourself, use `/seaworthy:precedent` and the task.

Without Claude Code, write [a draft](demo/rule/cap.json) by hand or with any other agent:

```bash
seaworthy rule draft.json     # run both versions, ask you, write the tests (--terminal asks there instead)
seaworthy rulings             # every ruling here, and whether the code keeps it
```

It works for functions that take and return plain data, in JavaScript, TypeScript and Go, with Node's own test runner, Vitest, Jest and `go test`. Holding pull requests to rulings in a Jest project also needs `results` set, as tickets do. The page is served on your own machine only. Seaworthy itself uses no AI: it runs what it is given.

**Is it worth the interruption?** Tried on [ten past tasks from Clash](docs/precedent-on-clash.md), it asked something that mattered in three. That is a promising sign, not proof, and that page says why.

## Eight questions, one case

| Check | Question |
|---|---|
| security | Is what it brings in safe? |
| review | What would a careful reviewer spot? |
| tests | Do its tests prove it works? |
| effects | What else did it change? |
| trial | Does it work when it is really run? |
| tickets | Does it do what was asked, and keep what was promised and ruled? |
| cluster | Will the cluster run it? |
| together | Does it fit with the rest? |

The checks work on one shared case, in this order, and each uses what the ones before it found.

- **Unsafe code is never run.** If a change brings in malware, a package from the wrong place, or one that newly runs its own code when installed, the later checks do not install or run it. They say so.
- **A broken promise comes with its cause.** The tickets check runs the original test, follows any rename, and quotes what the test said. Where the old and new code were compared, it adds an example.
- **Each problem is said once.** If `npm test` fails because a promise broke, you are told about the promise, not about both. If a test only uses an old name, you are told which name.
- **A changed answer is shown next to what was asked for.** "`clearingPrice(41.1, true)` gave 41 and now gives 51" is listed with the ticket line that should explain it.
- **Only sound changes are compared with each other.** Seventeen pull requests make 136 pairs. Eight were sound alone, so 28 were compared.
- **The merge order catches what pairs cannot.** The bumper, the promo and the end card fit a two-minute break in any pair and overrun it together. Only merging them in turn shows that.
- **A security fix goes first.** When two changes cannot both go in, the one that gets rid of a serious vulnerability wins.

## The quick look

Tests take minutes, and an agent has moved on by then. So the first answer comes in seconds, and nothing of the change is run to get it:

```bash
seaworthy check --quick     # its packages, conflicts with the base branch, and the review
```

The review holds a change against the code around it. It asks no model, so it costs nothing to run, and the same change always gets the same answer. Everything it says names a line you can open:

| It looks for | For example |
|---|---|
| Ways in that nobody guards | A new API route that does not ask who is calling, when most of the others here do. A guard that was taken out |
| Secrets, and secrets by accident | A key in the code, a fallback such as `?? 'change-me'`, an AI key with a prefix that sends it to every browser, a sign-in code made with `Math.random` |
| Tables anyone can read | A Supabase table with no row level security, or a policy that lets everyone write |
| Work that only looks finished | "In a real app this would…", a payment that is simulated, made-up numbers on a dashboard, a password compared with `'1234'` |
| Code in the wrong place | Something only a server has, in a file a browser loads, and the other way round |
| One of two | A kind added to one list and not to its twin, a fix made in one of three places, a text added in one language only |
| Names of things that are not there | A script, a file or an API address that nothing answers to |
| Lines that do less than they seem to | A save nobody waits for, a check that is always true, a refusal with no `return` after it, a comparison that is never true at the end of a list |
| Changes to a database that has data in it | An edited migration, a required column with nothing to put in it, a dropped table |

- **It warns and does not block**, except for a known kind of secret and a conflict left in the file. It goes by the shape of the code, so it is wrong at times.
- **If the code is meant to be so**, put the reason in a comment beside it, and for most of these it is not raised again.
- **One mistake is said once**, however many lines or files it is in.
- **What a project does everywhere already is not raised**, nor what was there before the change. The daily scan covers one thing that was: ways in that do not ask who is calling.
- It reads JavaScript, TypeScript, Svelte, Vue and SQL, and some of it Python. Which files are the product and which are tests, generated or borrowed is worked out from their names.

**What it is worth, measured.** In projects made with AI tools that it had never seen, 6 in 10 of its remarks were right and worth a minute: logins anyone can pass, keys sent to every browser, payments that only pretend. In a well-kept project it found none of 43 bugs that had really happened, because those were mistakes of meaning, which rules like these cannot see. How this was measured, and the rest of the numbers, are in [how well it works](docs/how-well-it-works.md).

## What each kind of change has to show

Seaworthy works out what sort of change a pull request is from its files, what is in them, and what depends on them. A pricing helper used by a page and an API is a full stack change, even though it is one small file.

| Kind | Always | And also |
|---|---|---|
| Frontend | security, tests, effects | It has been opened: by going round the app, by a case that looks at the page, or by hand |
| Backend or data | security, tests, effects | If it raises a risky question, such as doing something twice at once or taking a check away, a case that answers it on a running server |
| Full stack | security, tests, effects | Both. A case that uses the page with the real server behind it covers the two together |
| Infrastructure | security, tests, effects | Kubernetes files are checked against your versions, and are **not proven** until you say which those are. A Dockerfile or Terraform is listed as not checked, next to the decision, unless a case runs a tool such as `terraform validate` on it |
| Shared code, documents, tests | security, tests, effects | Nothing more |

**The kind only ever adds.** It can be guessed wrong, so it never excuses a change from security, tests or effects, and tickets apply to all of them when they are on.

## Trial: the old version against the new

A case is a small file in `.exhibit/cases/` that says what was wrong, or missing, and how to measure it. [Exhibit](https://github.com/20041540MichaelKelly/exhibit) starts the old version and the new, runs the same check on both, and keeps the evidence. It counts only if the old version is **wrong in the way described** and the new one is right. Claude Code writes them for you, with Exhibit's `prove-fix` skill.

- **With no case at all, it still looks.** Say once how the app starts, in `.exhibit/app.json`:

  ```json
  { "serve": { "command": "npm start" } }
  ```

  The command has to listen on `$PORT`. Every change is then opened on the old and the new version, page by page, on a phone and a desktop. A button that can no longer be pressed, a page that no longer opens or a request that newly fails stops the change. What was already wrong before it does not. A case that starts the app is enough too, once it is merged.

- **It counts for the ticket.** Give a check `"criterion": "ADS-41.2"` and that criterion is shown, with no Jira edit and no unit test needed.
- **What was fixed stays fixed.** Once merged, a case is run against every later change that could affect it, as it stands on the base branch. A tidy-up that undoes a fix is told which one.
- **It asks before it is asked.** With no case, you get the two or three questions this code usually gets wrong, by file and line.
- **A case can be retired.** Give it `"retired": "why"` and it is no longer run. The pull request that does so says so.
- **It is run safely.** Not at all if the security check finds the code hostile. No credentials are passed on, a case may not point it at a live site, and it is always this pull request's two versions that are compared, whatever the case says.

`plan` and `check` keep each run, with a page showing both versions side by side. Passwords and keys are taken out of the text but **not out of pictures**: use Exhibit's `mask` for private data. Checks on a page need Chrome, which GitHub's own runners have. The workflow keeps the evidence for 14 days, for anyone who can read the repository's workflow runs.

A run from your own machine can be used with `--qa`. It has to be about the same commit, and unedited since.

## What else did it change?

A pull request says what it edits. It does not say what else moves as a result. In the demo, Ana raises the live sport price, and every test passes:

```
Changing `clearingPrice` also changes `invoiceCpm`, which it does not edit
    invoiceCpm(2000, true) gave "$20.00" and now gives "$25.00"
```

**This check always runs**, whether or not anyone wrote acceptance criteria. It can warn or block, but not be switched off, because nobody can declare a side effect they have not noticed.

1. It finds every file that depends on the change, through relative imports, `tsconfig` paths, your own workspace packages, Go modules and Python packages.
2. It runs your existing tests on the old code and the new, with every function in those files watched. The tests exercise the code; they do not judge it. Tests that cannot notice the change are left out.
3. The old code is run twice. Anything that differs between those two runs, such as a time or a random id, varies on its own and is ignored.
4. It asks functions a few more questions than your tests did, using values your tests gave to a parameter of the same name. It only does this for code that works things out from its arguments, never for anything that could touch a disk, a clock or a network.
5. It groups what moved by the edit that caused it, and lists what it could not follow.

It works for JavaScript, TypeScript, Go and Python, and needs no setup. It has been tried with Node's own test runner, Vitest, Jest, Mocha, AVA, `go test` and pytest.

When an answer is long, it names the part that moved instead of printing it all: `spec.argnames was ('arg',) and is now ('cls', 'arg')`. If only the end of a very long one differs, that is listed as not checked, because there is nothing short to show you. In Python, a test that has not finished after 20 seconds is stopped.

**It finds these in real projects.** In June 2025, [a commit to spf13/cast](https://github.com/spf13/cast/commit/c6df2d8) called "chore: improve map cast functions" passed its tests and was released. Asked about that commit, this check says, among other things:

```
Changing `toMapE` also changes what 3 functions give, and it does not edit them
    ToStringMapString("") gave map{} and now gives nil.
```

Someone else [put the empty map back](https://github.com/spf13/cast/commit/ed018f4) 39 days later. On 42 past changes to three Go projects it spoke up about 7. The other 35 moved nothing else that the tests reach. To see what it would have said about changes you have already merged:

```bash
seaworthy effects COMMIT COMMIT ...
```

That compares each commit with the one before it, and needs none of the other parts. It runs their code, so use it on history you trust.

It sees only what your tests reach. It does not follow changes into a database, a queue, another repository, or what an upgraded package does differently, and it does not watch functions made inside other functions.

## Security

Seaworthy looks up every package version a change adds or upgrades, direct and indirect, in the [OSV](https://osv.dev) database: npm, Python and Go. By default, anything rated **high or critical blocks**, and the rest is raised for a person. Set `"vulnerabilities"` to `low`, `medium`, `high`, `critical` or `off`.

- Only what the change **brings in** counts against it. A problem that was already there does not block unrelated work.
- Known malware always blocks. So do made-up packages, very new ones, and ones that start running code on install.
- If the database cannot be reached, the answer is "not proven", not a pass.
- Go's own records give no rating. Seaworthy looks for one in the records GitHub and the CVE list keep of the same problem. If there is none yet, it is raised for a person.

**`seaworthy scan` covers everything already in use.** A package that was safe when it was merged can have a hole published next month. The daily workflow runs the scan, and keeps one GitHub issue up to date: opened when there is something to fix, closed when there is not.

It matches versions. It does not tell you whether your code reaches the vulnerable part. Your own code is read by [the quick look](#the-quick-look), which knows the common shapes of a leaked secret, an SQL injection or a missing guard. It is not a security audit.

The scan also lists every way into the app that does not ask who is calling, when three in four of the others do. If one is meant to be open, say so in a comment above it.

## Acceptance criteria that stay true

If someone misreads a ticket, the code and its tests share the mistake and everything goes green. This check holds both against the ticket. It uses no AI: it runs the tests, so the same input gives the same answer.

Put a criterion's number in a test's name. Any language will do:

```
test('[ADS-41.1] live sport costs 25% more', ...)     def test_ads_41_1_live_sport():     func TestADS_41_1(t *testing.T)
```

**For the ticket in hand**, each criterion needs a test that passes now and does not pass without the change, or a trial that shows the same. A criterion nobody tested is named. So is a figure in the ticket that appears nowhere in the changed code or its tests, even if the test's name repeats it. A person can also try something by hand and record it, for that commit only.

**After the merge, the criterion becomes a promise.** Later pull requests are run against the *original* tests, so editing, moving or replacing a test does not work. Only a new ticket can end a promise, by saying `replaces ADS-12.1`. That puts the decision with whoever owns the ticket, not with a developer or a coding agent.

**A rename does not break a promise, and cannot hide a broken one.** If `mayRun` becomes `isAllowed`, the original test is run with that one name changed and nothing else: not what it expects, not its text. It does this for JavaScript, TypeScript, Python and Go, and follows moved files in the first three.

| What the change did | What you are told |
|---|---|
| Renamed it, updated the test | Nothing. The promise is kept |
| Renamed it, forgot the test | This test still uses the old name |
| Renamed it, broke it, and edited the test to pass | Breaks a promise, even after allowing for the rename |
| Replaced it with something unrecognisable | Cannot tell whether the promise holds. Keep the old name as an alias, or rename in a pull request of its own |
| Left the code alone and rewrote the test | The promise holds, but check that the new test asks for as much |

**Across all open pull requests**, the plan lists every ticket with what these merges would finish and what would still be open.

```bash
export JIRA_BASE_URL=https://yourco.atlassian.net JIRA_EMAIL=you@yourco.com JIRA_API_TOKEN=...
seaworthy tickets ADS-41 --out tickets.json     # also useful before any code is written
seaworthy plan --tickets tickets.json
```

It reads the list under an "Acceptance criteria" heading, or a field you name with `--field`. It never writes to Jira. Any other tracker works too: write the same [small JSON file](demo/tickets.json).

```json
"tickets": { "projects": ["ADS"] }
```

That is all it needs for `node --test`, Vitest, Go and pytest. For anything else, set `results` to a command that prints JUnit XML, which nearly every test runner can. By default a doubt, such as a missing figure, is raised for a person; `"strict": true` makes it block, and `"needed": true` stops any pull request that names no ticket.

What it cannot do: tell whether a test truly captures the meaning of a sentence. It shows that a named test exists, depends on the change and uses the ticket's figures. If criteria are not numbered in the ticket, their order is their number, so add new ones at the end.

## What you get

- **A merge order.** It picks the largest set in which no two break each other, first opened first, and tells the others exactly who they are waiting for. Two conflicting pull requests no longer block each other for ever. One that git cannot merge into today's base branch is told so at once, and its tests wait until that is settled.
- **Proof of that order.** It performs the merges one after another in a scratch clone and runs your tests after each. That also catches three pull requests that only break together, which no pairwise check can see.
- **One policy.** One file sets how strict each check is. It is read from the base branch, so a pull request cannot loosen its own rules. A company policy can set a floor that repositories may tighten but not lower.
- **Exceptions that end.** Every waiver names who agreed it, why, and the day it stops working.
- **A task, not just a red cross.** `seaworthy brief BRANCH` writes up what failed, the code that matters and how to tell it is done, ready for a person or a coding agent.

## Try it

Needs Linux or macOS, git 2.38+, Go 1.22+ and Node 22.5+.

Download a build for Linux or macOS from the [releases page](https://github.com/20041540MichaelKelly/seaworthy/releases), or build it yourself. Go and Node are needed either way, because they run the parts it is built from.

```bash
git clone https://github.com/20041540MichaelKelly/seaworthy && cd seaworthy
go build -o seaworthy ./cmd/seaworthy
demo/run.sh
```

It takes about three minutes on two cores. The parts it is built from are fetched the first time they are needed. They are all public, so this needs no sign-in. Package data in the demo is a saved copy, so the result is the same every time.

On your own repository, run `seaworthy plan` from the checkout. It judges every local branch, works in a scratch clone and leaves yours alone.

### The daily loop

```bash
seaworthy plan              # every branch: what can merge, and what to do next
seaworthy brief BRANCH      # the task for one that cannot, for you or a coding agent
seaworthy check --quick     # the branch you are on, in seconds
seaworthy check             # the same, with its tests run and judged
seaworthy rulings           # what has been ruled here, and whether your code keeps it
```

**Slow test suites are run side by side.** Each run has its own copy of the code. Tests that turn out not to like that, because they want the same port for instance, are run again one at a time, and it does not count against the change.

**Only what moved is run again.** On a two-core machine, the demo's seventeen branches took just over 3 minutes the first time and 48 seconds when one of them had changed. The answer is the same each time.

- An old answer is used only if everything behind it is the same: both commits, the policy, the ticket, the installed packages, the tools and the day. `--fresh` runs everything.
- **Security is asked again every time.** A vulnerability can be published while your code stands still.
- Nothing is kept if a check could not be settled, and nothing is kept in CI, where pull request code could plant an answer for a later run to find.
- Your tests are assumed not to depend on something outside the repository, such as a shared database. If they do, use `--fresh`.

Several branches are judged at once. If tests fail then, they are run again alone before it counts, because two copies of a suite can want the same port. `-j 1` does one at a time.

The page, the plan and the evidence are kept outside your repository, and `plan` prints where. `--out DIR` puts them somewhere else.

## Use it on GitHub

```bash
seaworthy init --kubernetes 1.35:1.36 --tickets ADS
```

Claude Code runs this for you when you say yes to its offer. The two options are only for what it cannot guess.

This adds `seaworthy.json` and three workflows. One judges each pull request on its own. One scans everything in use every day. The third compares the open pull requests and sets a single `seaworthy` status: green to merge, pending while it waits for another, red when it needs a fix. Require that status in branch protection.

At a company, copy this repository into your organisation and pass `--from YOUR-ORG/seaworthy@COMMIT`. For acceptance criteria, set the variables `JIRA_BASE_URL` and `JIRA_EMAIL` and the secret `JIRA_API_TOKEN`; the token is only given to jobs that never run pull request code. If you keep a private copy of any tool, add a read-only token as the `SEAWORTHY_TOOLS_TOKEN` secret. Everything runs on your own runners. Two things go outside: package names and versions are looked up on the npm, PyPI and OSV services, and tickets are read from your Jira.

For one page across many repositories, collect their `plan.json` files and run `seaworthy board */plan.json`.

### For people who do not read code

`plan` also writes `summary.html`: one page that says how many changes were stopped, and what each would have meant if it had gone out. For the [demo](#try-it) it starts like this:

> **9 of 17 changes were stopped before going out.**
>
> This would no longer be true: “Children's shows never carry betting ads”. It also rewrote the test that would have caught it, so every test was green.

It names changes and never people. The sentences are written beforehand for each kind of problem, and what a ticket or a ruling said is quoted, so no AI is involved and nothing is guessed. A pull request that needs a fix gets the same sentence at the top of its comment. For many repositories, run `seaworthy board --plain */plan.json`.

> **Status:** the plugin has been run in real Claude Code sessions with a stand-in for the model, which shows that everything fires, is delivered and stops when it should. How well Claude judges what is worth asking has not been measured there. The action is run on GitHub for each pull request to this repository, on a small project. The workflows that `init` writes have judged two live pull requests, [one ready](https://github.com/20041540MichaelKelly/seaworthy/pull/12) and [one stopped](https://github.com/20041540MichaelKelly/seaworthy/pull/13). There the plan was started by a label, because the demo was not on the default branch, so its own triggers are still untried. The vulnerability lookup is run against the real OSV database for each pull request to this repository. The daily scan has not run live, and the Jira reader has been tested against a stand-in server, not the real one. Try it on one quiet repository first, without requiring the status.

## Policy

Everything has a default, so an empty file, or none, is already strict. Say only what is particular to you:

```json
{
  "tickets": { "projects": ["ADS"] },
  "kubernetes": { "from": "1.35", "to": "1.36" },
  "vulnerabilities": "high",
  "checks": { "effects": "block" },
  "waivers": [
    { "rule": "CVE-2021-44906", "path": "tools/*", "by": "Mia",
      "reason": "only runs on our own machines", "until": "2027-01-31" }
  ]
}
```

`trial` used to be called `screens`, and the old name still works.

`tickets` and `cluster` need to be told something before they can run, so they stay off until you fill in `tickets` and `kubernetes`. Until then, a change to a Kubernetes file is held as not proven; `"cluster": "off"` turns that off. `checks` sets any check to `block`, `warn` or `off`; all block except `effects`, which warns. What the review finds is nearly always a warning, whatever its setting. `verify` lists what must pass after each merge, and is found for you in Node, Go and Python projects. `prepare` lists what to run in each fresh checkout before its tests, for files git does not keep, such as `["yarn build:shared", "npx prisma generate"]`. An unknown key is an error, so a typo cannot switch a check off.

## What it does not do

- It does not merge anything. It says what can merge; people or your merge queue do it.
- A pass means the evidence held, not that no bug exists. Code that does the wrong thing neatly, with tests that agree with it, [gets through](docs/how-well-it-works.md).
- A check that cannot finish is "not proven", never a pass.
- The order was tested as a sequence. If you merge in another order, plan again.
- A ruling covers the one input it was made on. It shows which reading you meant, not that every case is right.
- Seaworthy cannot tell whether an agent asked the right questions, or answered the page itself. The skill tells it not to, and the ruling carries your git name either way, so read `.precedent/` in review. One marked `"asked": "in the chat"` rests on Claude having passed your answer on.
- Going round the app opens pages as they first load. It does not fill anything in, and it does not know what is right, only what got worse.
- The background check sees commits. Work that is not committed is held to your rulings and nothing else.
- Cases are run on each pull request alone. They are not run again on the merged order.
- Exploring by hand needs Claude Code and a person, so Seaworthy reads the findings rather than starting a run. If something on screen changed and nothing opened it, the report says so.
- A function moved to another file, rather than renamed, usually comes out as "cannot tell". Re-export it from the old place for that one pull request.
- `plan` runs code from open pull requests, with credentials blanked in the environment. That is not a sandbox: use throwaway runners. Pull requests from forks are left out of the plan.

## What it is built from

| Part | Used for | Licence |
|---|---|---|
| [Shipshape Customs](https://github.com/20041540MichaelKelly/shipshape-customs) | security: where each package comes from | MIT |
| Watertight | tests, and what a browser saw | MIT |
| [Exhibit](https://github.com/20041540MichaelKelly/exhibit) | trial: the old version against the new | MIT |
| [Shipshape](https://github.com/20041540MichaelKelly/shipshape) | cluster | AGPL-3.0 |
| [Clash](https://github.com/20041540MichaelKelly/Clash) | together: what each pair does to the other | MIT |
| [ctx-holder](https://github.com/20041540MichaelKelly/ctx-holder) | the code to read in a brief | MIT |

Each is pinned by commit in [`tools.lock.json`](internal/tools/tools.lock.json) and runs as a separate program. Precedent, tickets, promises, renames, vulnerabilities, the merge order and its proof are Seaworthy's own.

## Licence

Seaworthy is [MIT](LICENSE), and its Go and shell files each say so in an [SPDX](https://spdx.dev) tag. The parts above keep their own licences and run as separate programs. The board's typeface, B612, is under the [SIL Open Font License](internal/render/fonts/LICENSE).
