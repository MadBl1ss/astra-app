// Run with `pnpm test` (node --test).

import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import type { Server, State, Sub } from './proto.ts';

// servers.ts uses bundler-style extensionless imports (./format, ./view, ./i18n/ru);
// resolve them to .ts when running directly under Node.
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.startsWith('.') && !specifier.endsWith('.ts') && !specifier.endsWith('.js')) {
      return nextResolve(`${specifier}.ts`, context);
    }
    return nextResolve(specifier, context);
  },
});

const { SPEED_MAX, favoritesOf, groupServers, listedIds, measuringSubOf, subOrderIds, subPool, testingSubOf } = await import('./servers.ts');

function sub(id: string, name: string, servers: number): Sub {
  return {
    id,
    name,
    url: `https://example.com/${id}`,
    servers,
    updatedAt: null,
    error: null,
    expireAt: null,
    usedBytes: null,
    totalBytes: null,
  };
}

function server(id: string, over: Partial<Server> = {}): Server {
  return {
    id,
    name: id,
    country: null,
    sub: 's1',
    protocol: 'vless',
    via: 'sing-box',
    host: `${id}.example.com`,
    favorite: false,
    order: 0,
    ping: 80,
    pingAt: '2026-12-06T10:00:00Z',
    alive: true,
    stats: null,
    check: null,
    ...over,
  };
}

function makeState(subs: Sub[], servers: Server[]): State {
  return { subs, servers } as State;
}

test('starred servers stay at the top of their own group and appear in favorites', () => {
  const subs = [sub('s1', 'Lider', 3), sub('s2', 'Empty', 0)];
  const servers = [
    server('a', { name: 'Швеция 10', sub: 's1' }),
    server('b', { name: 'Швеция 2', sub: 's1', favorite: true, order: 2 }),
    server('c', { name: 'Германия 1', sub: 's1', favorite: true, order: 0 }),
    server('l1', { name: 'Мой VPS', sub: '', favorite: true, order: 1 }),
    server('l2', { name: 'Домашний', sub: '' }),
  ];
  const s = makeState(subs, servers);
  const favs = favoritesOf(s);
  const groups = groupServers(s, favs, '');

  assert.deepEqual(
    groups.map((g) => g.key),
    ['favorites', 's1', 's2', 'links'],
  );
  // Favorites keep their explicit order.
  assert.deepEqual(
    groups[0]!.servers.map((x) => x.id),
    ['c', 'l1', 'b'],
  );
  // Subscription keeps all of its servers: starred first (in favorites order), then by name.
  assert.deepEqual(
    groups[1]!.servers.map((x) => x.id),
    ['c', 'b', 'a'],
  );
  assert.equal(groups[1]!.starred, 2);
  // Empty subscription stays visible when not searching.
  assert.deepEqual(groups[2]!.servers, []);
  // Links group also keeps starred servers on top.
  assert.deepEqual(
    groups[3]!.servers.map((x) => x.id),
    ['l1', 'l2'],
  );
});

test('search filters both favorites and provider groups and hides empty subs', () => {
  const subs = [sub('s1', 'Lider', 2), sub('s2', 'Empty', 0)];
  const servers = [
    server('a', { name: 'Швеция 2', sub: 's1', favorite: true, order: 0 }),
    server('b', { name: 'Германия 1', sub: 's1' }),
  ];
  const s = makeState(subs, servers);
  const groups = groupServers(s, favoritesOf(s), 'швеция');

  assert.deepEqual(
    groups.map((g) => g.key),
    ['favorites', 's1'],
  );
  assert.deepEqual(
    groups[0]!.servers.map((x) => x.id),
    ['a'],
  );
  assert.deepEqual(
    groups[1]!.servers.map((x) => x.id),
    ['a'],
  );
});

test('listedIds deduplicates servers shown in both favorites and their group', () => {
  const subs = [sub('s1', 'Lider', 2)];
  const servers = [
    server('a', { name: 'Австрия 1', sub: 's1' }),
    server('b', { name: 'Швеция 2', sub: 's1', favorite: true, order: 0 }),
    server('c', { name: 'VPS', sub: '', favorite: true, order: 1 }),
  ];
  const s = makeState(subs, servers);
  const ids = listedIds(groupServers(s, favoritesOf(s), ''));

  assert.deepEqual(ids, ['b', 'c', 'a']);
});

test('subPool returns all servers by name up to SPEED_MAX and caps larger subs by fastest ping', () => {
  const small = makeState(
    [sub('s1', 'Lider', 3)],
    [
      server('a', { name: 'Швеция 10', sub: 's1' }),
      server('b', { name: 'Швеция 2', sub: 's1' }),
      server('c', { name: 'Германия 1', sub: 's1' }),
      server('other', { name: 'Другой', sub: 's2' }),
    ],
  );
  assert.deepEqual(subPool(small, 's1'), { ids: ['c', 'b', 'a'], total: 3 });
  assert.deepEqual(subPool(small, 'missing'), { ids: [], total: 0 });

  const manyCount = SPEED_MAX + 5;
  const manyServers: Server[] = [];
  for (let i = 0; i < manyCount; i++) {
    // First 3 are dead or untested; remaining have descending pings so the last ones are quickest.
    const alive = i >= 3;
    const ping = alive ? 200 - i : null;
    manyServers.push(server(`s-${i}`, { name: `Сервер ${i}`, sub: 'big', alive, ping }));
  }
  const big = makeState([sub('big', 'Big', manyCount)], manyServers);
  const pool = subPool(big, 'big');

  assert.equal(pool.total, manyCount);
  assert.equal(pool.ids.length, SPEED_MAX);
  // Quickest server (highest index, lowest ping) comes first; dead ones are excluded.
  assert.equal(pool.ids[0], `s-${manyCount - 1}`);
  assert.ok(!pool.ids.includes('s-0'));
  assert.ok(!pool.ids.includes('s-1'));
  assert.ok(!pool.ids.includes('s-2'));
});

test('subOrderIds returns a single subscription in group order (starred first, then by name)', () => {
  const subs = [sub('s1', 'Klex', 3), sub('s2', 'Port', 1)];
  const servers = [
    server('a', { name: 'Швеция 10', sub: 's1' }),
    server('b', { name: 'Швеция 2', sub: 's1', favorite: true, order: 2 }),
    server('c', { name: 'Германия 1', sub: 's1', favorite: true, order: 0 }),
    server('p1', { name: 'Финляндия 1', sub: 's2', favorite: true, order: 1 }),
  ];
  const s = makeState(subs, servers);
  assert.deepEqual(subOrderIds(s, favoritesOf(s), 's1'), ['c', 'b', 'a']);
  assert.deepEqual(subOrderIds(s, favoritesOf(s), 's2'), ['p1']);
  assert.deepEqual(subOrderIds(s, favoritesOf(s), 'missing'), []);
});

test('testingSubOf and measuringSubOf identify single-provider runs without false positives', () => {
  const subs = [sub('s1', 'Klex', 2), sub('s2', 'Port', 1)];
  const baseServers = [
    server('a', { sub: 's1' }),
    server('b', { sub: 's1' }),
    server('c', { sub: 's2' }),
    server('l1', { sub: '' }),
  ];

  const idle = { ...makeState(subs, baseServers), test: null, speed: null } as State;
  assert.equal(testingSubOf(idle), null);
  assert.equal(measuringSubOf(idle), null);

  // Ping test covering only s1 -> 's1'.
  const testS1 = {
    ...idle,
    test: { started: '2026-12-24T12:00:00Z', stage: 'testing', own: false, done: 0, total: 2, alive: 0 },
    servers: [
      server('a', { sub: 's1', check: 'running' }),
      server('b', { sub: 's1', check: 'queued' }),
      server('c', { sub: 's2', check: null }),
    ],
  } as State;
  assert.equal(testingSubOf(testS1), 's1');

  // Ping test spanning multiple providers -> null.
  const testAll = {
    ...testS1,
    servers: [
      server('a', { sub: 's1', check: 'running' }),
      server('c', { sub: 's2', check: 'queued' }),
    ],
  } as State;
  assert.equal(testingSubOf(testAll), null);

  // Speed test of a whole multi-server provider -> 's1'.
  const speedS1 = {
    ...idle,
    speed: {
      started: '2026-12-24T12:00:00Z',
      stage: 'testing',
      own: false,
      ids: ['a', 'b'],
      current: 'a',
      phase: 'download',
      results: [],
      maxBytes: 25_000_000,
      maxSeconds: 8,
    },
  } as State;
  assert.equal(measuringSubOf(speedS1), 's1');

  // Single-server row test inside a multi-server provider -> null (does not claim the whole provider pill).
  const speedOneOfMany = { ...speedS1, speed: { ...speedS1.speed!, ids: ['a'] } } as State;
  assert.equal(measuringSubOf(speedOneOfMany), null);

  // Single-server provider tested by itself -> 's2'.
  const speedSole = { ...speedS1, speed: { ...speedS1.speed!, ids: ['c'] } } as State;
  assert.equal(measuringSubOf(speedSole), 's2');

  // Cross-provider speed test (e.g. best/favorites) -> null.
  const speedMixed = { ...speedS1, speed: { ...speedS1.speed!, ids: ['a', 'c'] } } as State;
  assert.equal(measuringSubOf(speedMixed), null);
});
