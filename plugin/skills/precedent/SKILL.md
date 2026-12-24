---
description: Before writing code, find what the task leaves unsaid, run both ways of reading it, and let the person pick the result they want. Each pick becomes a test. Use it by yourself, without being asked, before building or changing behaviour in JavaScript, TypeScript or Go whenever the task could sensibly be read two ways, and when asked to use Precedent or make a ruling.
argument-hint: "[the task, in your own words]"
---

# Rule on it first

Task: `$ARGUMENTS`. If it is empty, use the task being discussed.

You are about to guess at whatever this task does not say. Find those guesses, and have the person make the ones that matter. Write no code for the task until step 5.

`seaworthy` is on your path. If it is not, it is at `${CLAUDE_PLUGIN_DATA}/bin/seaworthy`. Run it yourself: the person never has to.

1. **Read first.** Read the code this touches, its tests, and `seaworthy rulings`, which lists what has been ruled here before. Anything already settled by one of those is not a question. Follow it.

2. **Choose the function.** Name the one function that will hold the decision, and its file. It may not exist yet. It has to take and return plain data. Anything that varies on its own, such as the time or a random number, is passed in. If the decision is buried in something larger, plan to pull it out into a function: that is better code anyway.

3. **List what the task leaves open.** Keep a gap only if all of these are true:
   - Two careful engineers could each build it differently and both say they did the task.
   - The person would notice, or a customer would, or it costs money, loses data or is hard to undo.
   - They can answer it without reading code.

   Look at: where a limit falls exactly, what a day or a month means and in whose time zone, nothing or zero or one, the same thing twice, what happens to what is already there, who wins when two rules meet, rounding, order and ties, and what a failure should do. Leave out names, style, libraries and layout.

   Put the one that would hurt most first. At most three are asked. **If there is nothing worth asking, say so and build the task.** A dull question costs more than it saves.

4. **Write the draft and run it.** Save this outside the repository, then run `seaworthy rule DRAFT.json` with the longest timeout you have. It opens a page and waits for the person. Tell them it is waiting, and give them the address it prints.

   When Claude Code is not on the person's own machine, no page can reach them, so it prints the questions instead. Put them to the person in the chat, with your question tool if you have one, in the words it gives, and save what they say with `--picked`. If the person says they cannot open the page, run it again with `--chat`.

   ```json
   {
     "task": "Don't show a household the same ad more than 3 times a day",
     "file": "src/lib/household.ts",
     "function": "mayShow",
     "signature": "mayShow(seen: { at: string; seconds: number }[], now: string, cap: number): boolean",
     "gaps": [{
       "question": "When does the day start again?",
       "given": "3 showings by 23:50, and a new request at 00:10",
       "args": [[{ "at": "2026-12-01T20:15:00Z", "seconds": 30 }, { "at": "2026-12-01T22:40:00Z", "seconds": 30 }, { "at": "2026-12-01T23:50:00Z", "seconds": 30 }], "2026-12-02T00:10:00Z", 3],
       "words": { "true": "Show the ad", "false": "No ad" },
       "readings": [
         { "says": "The count starts again at midnight", "code": "export function mayShow(seen, now, cap) { return seen.filter((s) => s.at.slice(0, 10) === now.slice(0, 10)).length < cap; }" },
         { "says": "The count covers the last 24 hours", "code": "export function mayShow(seen, now, cap) { const from = Date.parse(now) - 86400000; return seen.filter((s) => Date.parse(s.at) > from).length < cap; }" }
       ]
     }]
   }
   ```

   - `question`, `given` and `says` are for the person: everyday words, no code, one short line each. `given` says what the input is, never which answer is right.
   - `args` are the function's real arguments, and the smallest input on which the two readings part. Work it out by hand before running it.
   - `readings` are exactly two, the one you would have built first. Each `code` is a whole small file that exports the function (JavaScript, TypeScript) or defines it (Go). Write only enough to show that reading. It may import from the repository.
   - `words` says what a result means, by result. Use `"refuses"` for an error. Leave it out when the result speaks for itself.
   - `$` writes values JSON cannot: `{"$":"date","v":"2026-01-02T00:00:00Z"}`, `{"$":"undefined"}`, `{"$":"number","v":"NaN"}`, `map`, `set`, `bigint`.
   - A gap about another function can have its own `file` and `function`. If the project keeps tests in a folder of their own, name it in `"tests"`.
   - Leave ticket numbers out of `says`.
   - To decide something again, give the gap `"replaces": "RULING-1.2"`. Do this only when the person asked for the change.

   A gap is dropped when both versions give the same answer. Read why. If your input was wrong, fix it and run the draft again. If they really agree, it was never a question.

5. **Build it.** The tests it wrote fail until the code does what was ruled. Make them pass by changing the code. Never edit those tests or anything in `.precedent/`: `seaworthy rulings` puts tests back, and Seaworthy stops the pull request. If a reading marked "Neither" comes back with a note, draft that gap again from what the person said before you build it.

6. **Hand over.** Commit `.precedent/` and the tests with the code. Say what was ruled, and list what you assumed, so the person can object.

Never answer for the person: not on the page, not through `--terminal`, and not through `--picked` before they have replied. The ruling is worth something only because a person made it.
