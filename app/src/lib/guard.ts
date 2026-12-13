import type { State } from './proto';

export type GuardLook = 'on' | 'off' | 'idle' | 'blocking' | 'not_ready';

/** The switch is a preference. Only an engaged guard can be shown as active. */
export function guardLook({ guard, vpn }: Pick<State, 'guard' | 'vpn'>): GuardLook {
  if (guard.blocking) return 'blocking';
  if (guard.engaged) return 'on';
  if (!guard.enabled) return 'off';
  return vpn.phase === 'off' ? 'idle' : 'not_ready';
}
