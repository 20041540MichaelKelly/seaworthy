import test from 'node:test';
import assert from 'node:assert/strict';
import { total } from './price.mjs';
test('one ticket', () => assert.equal(total(1), 1000));
test('two tickets', () => assert.equal(total(2), 2000));
