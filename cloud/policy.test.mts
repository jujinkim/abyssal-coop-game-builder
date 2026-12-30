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
