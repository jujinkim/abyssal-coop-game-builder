import { test } from 'node:test';
import assert from 'node:assert/strict';
import { canRead, monitorEvent, allowedCommand } from './policy.ts';
test('visibility follows guild, channel and member overrides', () => {
  const guild = {
    id: '1',
    owner_id: '7',
    roles: [
      { id: '1', permissions: '1024' },
      { id: '2', permissions: '8' },
    ],
  };
  const deny = { id: '1', type: 0, allow: '0', deny: '1024' };
  const allow = { id: '3', type: 0, allow: '1024', deny: '0' };
  assert.equal(canRead('4', [], guild, [deny]), false);
  assert.equal(canRead('4', ['3'], guild, [deny, allow]), true);
  assert.equal(canRead('4', ['3'], guild, [deny, allow, { ...deny, type: 1, id: '4' }]), false);
  assert.equal(canRead('4', ['2'], guild, [deny]), true);
  assert.equal(canRead('7', [], guild, [deny]), true);
});
test('first missed heartbeat, reminders and recovery', () => {
  assert.equal(monitorEvent(189, 100, 0, 20), null);
  assert.equal(monitorEvent(190, 100, 0, 20), 'down');
  assert.equal(monitorEvent(1389, 100, 190, 20), null);
  assert.equal(monitorEvent(1390, 100, 190, 20), 'down');
  assert.equal(monitorEvent(1410, 1400, 1390, 20), 'up');
  assert.equal(monitorEvent(1410, 1400, 0, 20), null);
});
test('management is scoped to the selected room and never chooses a host', () => {
  const r = { id: 'r', projects: [{ id: 'p' }] };
  const action = { kind: 'settings', room: 'r', project: 'p' };
  assert.equal(allowedCommand({ ...action, settings: { daily: false } }, r), true);
  assert.equal(allowedCommand({ ...action, settings: { hosting: 'tunnel' } }, r), false);
  assert.equal(allowedCommand({ ...action, project: 'other' }, r), false);
  assert.equal(allowedCommand({ ...action, kind: 'admin' }, r), false);
});

test('first game from collected chat permits only an explicit bounded selection', () => {
  const room = { id: 'r', projects: [], waiting: { count: 10, since: 100 } };
  const start = { kind: 'start-game', room: 'r', value: 'Ocean', settings: { rules: '' } };
  for (const window of [
    { unit: 'all' },
    { unit: 'new' },
    { unit: 'hours', amount: 24 },
    { unit: 'days', amount: 7 },
  ]) {
    assert.equal(allowedCommand({ ...start, window }, room), true);
  }
  for (const window of [
    null,
    {},
    { unit: 'all', amount: 5 },
    { unit: 'hours', amount: -1 },
    { unit: 'hours', amount: 0 },
    { unit: 'days', amount: 1.2 },
    { unit: 'days', amount: '12' },
    { unit: 'months', amount: 1 },
    { unit: 'all', project: 'other' },
  ]) {
    assert.equal(allowedCommand({ ...start, window }, room), false);
  }
  const window = { unit: 'all' };
  for (const extra of [
    { value: 'bad/name' },
    { settings: { rules: '', agent: 'claude' } },
    { settings: { rules: '', hosting: 'tunnel' } },
    { room: 'elsewhere' },
    { actor: 'another-user' },
  ]) {
    assert.equal(allowedCommand({ ...start, window, ...extra }, room), false);
  }
});
