// Written by `seaworthy rule` from .precedent/RULING-1.json. Edits here are put back:
// if the ruling is wrong, a person has to make a new one that replaces it.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { total } from './price.mjs';

test('[RULING-1.1] Every fourth ticket is free', async () => {
  // 8 tickets at €10 each: €60.00
  assert.deepEqual(await total(8), 6000);
});
