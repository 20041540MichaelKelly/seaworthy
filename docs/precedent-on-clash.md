# Precedent on ten past tasks from Clash

The question was whether asking first is worth the interruption. So ten tasks from [Clash](https://github.com/20041540MichaelKelly/Clash)'s own history were drafted as if they were new, both readings were run with `seaworthy rule --try`, and the result was compared with what the code did then, what it does now, and whether it was changed later. The bar, set beforehand: if fewer than three of the ten raise something that would have changed what was accepted, drop the idea.

**Three of ten did.** All ten produced at least one question that split. In seven, Clash had already done what most people would pick, so asking would have cost time and changed nothing.

| Task | Question that mattered | What happened |
|---|---|---|
| Merge every pair of branches and report what breaks | Two branches clash only in a lockfile. Is that the end of it? | It was. The checks stopped there until the next day's change (`d0d2424`): 54 of 120 pairs on a real repository had never had their builds or tests checked |
| Report layers that could not be checked as unchecked | A package was broken already, and neither branch touches it. Is the pair unchecked? | At first that depended on how much of the project was broken. Changed three days later to the other reading (`5e29950`) |
| Add `-exclude` for branch patterns | Does a star reach past a slash? | It does not, **and that is still a bug**: see below |
| Merge `package.json` key by key | Both raise one package to different versions | Left as a conflict, the likely pick |
| Try numbers one above and one below | One below zero, for a count | Tried anyway, and harmless |
| Report only new type errors | An old error moved to another line | Not new, the likely pick |
| Replay MySQL migrations | The lock file and the SQL disagree | The lock file wins, the likely pick |
| Report duplicate Prisma fields | Both add the same field | Reported, as Prisma refuses it |
| Run a failing test again | It passes the second time | A note, the likely pick |
| Keep forks away from write access | The fork has been deleted | Treated as a fork, the safe pick |

## The bug it found

Clash's help suggests `-exclude 'dependabot/*'`. Real Dependabot branches look like `dependabot/npm_and_yarn/lodash-4.17.21`, with a second slash, and Go's `path.Match` stops a star at a slash. Run on `cb5ae7c`:

```
$ clash -all -exclude 'dependabot/*'
  [1/1] dependabot/npm_and_yarn/lodash-4.17.21 × feature
```

The branch it was told to leave out is compared. A pattern that is not valid, such as `[wip`, is ignored without a word.

## How far to trust this

- **It only just clears the bar**, and one person's judgement decided which questions mattered.
- **It was not blind.** Claude wrote the drafts after seeing Clash's list of commits, which gives away the first two. Only the third was found cold.
- **Seven of ten interruptions were not needed.** The skill says to ask nothing when nothing is worth asking. Whether it holds to that will show in use.
- The two readings were small stand-ins for the decision, not Clash's own code.

A better test is ten new tasks, counting how often you pick the answer the agent would not have.
