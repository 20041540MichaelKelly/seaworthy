# How well it works

Measured on 28 and 29 December 2026. These are results, not promises: they say what happened on this code, on those days.

Claude wrote the rules, ran the tests and judged the results. No person has checked the judging yet, so read each number as "about".

## In short

| Question | Answer |
|---|---|
| Does [the quick look](../README.md#the-quick-look) find what AI-made projects get wrong? | Often. In the last test on projects it had never seen, 31 of 50 remarks were right and worth a minute |
| Does it find the bugs of a project that is well kept? | No. It found 0 of 43 |
| Does it cry wolf there? | Hardly. One remark on 42 ordinary changes, and that one was wrong |
| How long does the reading take? | A third of a second for a usual change there, and 1.2 seconds for the slowest. Looking up new packages comes on top |
| Does judging in full find those bugs? | Not by itself. It found 0 of 5, and pointed near 2 |

So it is worth having against careless mistakes, and little use against a change that does the wrong thing neatly. For that, somebody has to say what was wanted: see [Precedent](../README.md#precedent-decide-it-before-it-is-written).

## Bugs that really happened

**The project.** A web application in daily use, with about 1,000 source files and 337 files of tests, and people who review each other's work.

**How.** A bug fix says which lines were wrong, and git says which change had written them. That gives pairs: a change, and the bug that is known to have come in with it. Seaworthy judged each of those changes as it was on the day it was made, knowing nothing of what came later. What counts as finding a bug was written down first:

- **Found**: a remark that would lead a person to this bug.
- **Near**: a remark about the same function, for another reason.
- **False alarm**: a remark on an ordinary change that is untrue, or true and not worth a minute.

**The quick look** was frozen before it was run on these:

| | Changes | Result |
|---|---|---|
| Changes that brought in a bug | 43 bugs | 0 found, 1 near |
| Ordinary changes | 42 | 1 remark, a false alarm |

The bugs were of a kind that no line gives away: a limit that nobody had thought of, a link that is right for one kind of course and wrong for another, a rule that counts the wrong thing. The code looks as it should. It does something other than what was wanted.

The finished version was run on them once more: still 0 found and 1 near.

**Judging in full** runs the tests on the old and the new code, and breaks the code on purpose. On a busy machine with two cores that took 5 to 25 minutes for each change. On five changes that had brought in a bug, it found none of the bugs and pointed near two. What it did do was say too much, so that is what was worked on. Before and now, on three of those five and on two ordinary changes:

| What was wrong with the change | Must fix, before | now | To look at, before | now | Found? |
|---|---|---|---|---|---|
| Took posts from anyone, signed in or not | 14 | 6 | 6 | 5 | missed |
| A template that does not compile | 18 | 6 | 4 | 4 | near |
| A button named after the wrong week | 1 | 0 | 9 | 3 | missed |
| None known: an ordinary change | 0 | 0 | 5 | 4 | - |
| None known: an ordinary change | 0 | 0 | 2 | 2 | - |

That is half as much to read: 59 things before, 30 now. The third change was stopped for a reason that was not true, because its tests are for a browser and the test command never runs those. It is no longer stopped.

## Projects made with AI tools

**The projects.** Public ones on GitHub whose README says that they were made with Lovable or Claude Code, picked at random by a program. No project was used twice, and none is named here.

**How.** The rules were frozen. Then 30 new projects were read, each as if it were one change, and 50 of the remarks, drawn at random, were held against the code. Right means true, and worth a minute of a person's time. After each round the rules that had been wrong were mended or taken out, and the next round used 30 others.

| Round | Remarks on 30 projects | Right, of 50 |
|---|---|---|
| 1 | 243 | 16 |
| 2 | 293 | about 15 |
| 3 | 70 | 27 |
| 4 | 85 | 31 |

What round 4 showed to be wrong has been mended too, and one mistake in eight files is now said once. On those same 30 projects there are 59 remarks now. How many would be right on projects it has not seen has not been measured again.

Some of what it found, in those 120 projects and the 36 others that the rules were first tried on:

- three private keys, and a database password in a file of settings
- a sign-in that takes `123456` from everyone, and one-time codes made with `Math.random`
- a list of all users, with their e-mail addresses, for anyone who asks
- keys for AI services that are sent to every browser
- a payment page that only pretends to take the money
- made-up growth figures on an administrator's page
- a server that signs its tokens with "change-me" if nobody set a secret

What it was wrong about most: something that is open on purpose, a file that a framework loads by its name, and code that is untidy but does no harm. About one in four of its remarks is about a file that nothing uses, which is true more often than it matters.

## What was not measured

- Bugs that nobody has found yet. A missed bug is only counted if somebody fixed it later.
- Projects in other languages. The review reads JavaScript, TypeScript, Svelte, Vue and SQL, and some Python.
- Whether people act on what it says.
- Whether Claude writes better code when it is told. That is what the quick look is for, and there is no number for it.
