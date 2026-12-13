import assert from 'node:assert/strict';
import { test } from 'node:test';
import { guardLook } from './guard.ts';
import { ru } from './i18n/ru.ts';

test('the lock reports the actual guard state separately from its preference', () => {
  const vpn = { desired: 'on', phase: 'on', mode: 'rule', since: null, failReason: null, failText: null } as const;
  const guard = { enabled: true, engaged: false, blocking: false, allowLan: true };
  assert.equal(guardLook({ vpn, guard }), 'not_ready');
  assert.equal(guardLook({ vpn: { ...vpn, phase: 'off' }, guard }), 'idle');
  assert.equal(guardLook({ vpn, guard: { ...guard, enabled: false } }), 'off');
  assert.equal(guardLook({ vpn, guard: { ...guard, engaged: true } }), 'on');
  assert.equal(guardLook({ vpn, guard: { ...guard, engaged: true, blocking: true } }), 'blocking');
  assert.equal(new Set(Object.values(ru.quick.guardStatus)).size, 5);
});
