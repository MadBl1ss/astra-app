// Run with `pnpm test` (node --test).

import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import type { IntervalHandle, TimerHandle, UpdateEnv, UpdateInfo, UpdateSource } from './update.ts';

// update.ts uses bundler-style extensionless imports (./i18n/ru);
// resolve them to .ts when running directly under Node.
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.startsWith('.') && !specifier.endsWith('.ts') && !specifier.endsWith('.js')) {
      return nextResolve(`${specifier}.ts`, context);
    }
    return nextResolve(specifier, context);
  },
});

const {
  CHECK_EVERY_MS,
  FIRST_CHECK_MS,
  INSTALL_STALE_MS,
  LAST_CHECK_KEY,
  OFFER_STALE_MS,
  ONLINE_SETTLE_MS,
  PENDING_KEY,
  RETRY_DELAYS_MS,
  SHOWN_KEY,
  UpdateController,
  WAKE_JUMP_MS,
  WAKE_SETTLE_MS,
  WAKE_TICK_MS,
  compareVersion,
  parseReleaseNotes,
} = await import('./update.ts');

interface Scheduled {
  id: number;
  at: number;
  interval: number | null;
  fn: () => void;
}

class FakeClock {
  now = 1_700_000_000_000;
  #seq = 1;
  #timers = new Map<number, Scheduled>();

  setTimeout = (fn: () => void, ms: number): TimerHandle => {
    const id = this.#seq++;
    this.#timers.set(id, { id, at: this.now + Math.max(0, ms), interval: null, fn });
    return id as unknown as TimerHandle;
  };

  clearTimeout = (handle: TimerHandle): void => {
    this.#timers.delete(handle as unknown as number);
  };

  setInterval = (fn: () => void, ms: number): IntervalHandle => {
    const id = this.#seq++;
    this.#timers.set(id, { id, at: this.now + Math.max(1, ms), interval: Math.max(1, ms), fn });
    return id as unknown as IntervalHandle;
  };

  clearInterval = (handle: IntervalHandle): void => {
    this.#timers.delete(handle as unknown as number);
  };

  /** Advances virtual time normally, firing due timeouts and intervals in order. */
  async advance(ms: number): Promise<void> {
    const target = this.now + ms;
    while (true) {
      let next: Scheduled | null = null;
      for (const entry of this.#timers.values()) {
        if (entry.at <= target && (!next || entry.at < next.at)) next = entry;
      }
      if (!next) break;
      this.now = next.at;
      if (next.interval !== null) {
        next.at += next.interval;
      } else {
        this.#timers.delete(next.id);
      }
      next.fn();
      await flush();
    }
    this.now = target;
    await flush();
  }

  /**
   * Jumps wall clock forward without firing timers in between (like OS sleep
   * or hibernate). Optionally fires the heartbeat interval once after resume.
   */
  async jump(ms: number, fireInterval = false): Promise<void> {
    this.now += ms;
    for (const entry of this.#timers.values()) {
      if (entry.interval !== null) {
        entry.at = fireInterval ? this.now : this.now + entry.interval;
      }
    }
    if (fireInterval) await this.advance(0);
  }
}

async function flush(): Promise<void> {
  for (let i = 0; i < 6; i += 1) await Promise.resolve();
}

function offer(version: string): UpdateInfo {
  return { version, date: '2026-12-20T14:07:47Z', notes: `Release ${version}` };
}

function makeHarness(current = '0.2.0', seedStorage: Record<string, string> = {}) {
  const clock = new FakeClock();
  const store = new Map<string, string>(Object.entries(seedStorage));
  const env: UpdateEnv = {
    now: () => clock.now,
    currentVersion: () => current,
    storage: {
      get: (k) => store.get(k) ?? null,
      set: (k, v) => {
        if (v === null) store.delete(k);
        else store.set(k, v);
      },
    },
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    setInterval: clock.setInterval,
    clearInterval: clock.clearInterval,
  };
  const ctrl = new UpdateController(env, () => {});
  return { clock, store, ctrl };
}

test('stale cached offer in tray refreshes before auto-opening the dialog', async () => {
  const { clock, store, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download() {},
    async install() {},
  };

  // Started hidden in tray when 0.2.1 was latest.
  ctrl.attach(source, false);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);
  assert.equal(ctrl.available?.version, '0.2.1');
  assert.equal(ctrl.open, false);

  // Days pass while asleep, 0.2.4 is now out; user opens the window from tray
  // before the periodic wake timer has fired.
  await clock.jump(7 * 24 * 60 * 60 * 1000);
  latest = offer('0.2.4');

  ctrl.visible(true);
  // Stale 0.2.1 popup must never flash open before the fresh check finishes.
  assert.equal(ctrl.open, false);
  assert.equal(ctrl.checking, true);

  await flush();
  assert.equal(checks, 2);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.open, true);
  assert.equal(ctrl.phase, 'offer');
  assert.equal(store.get(SHOWN_KEY), '0.2.4');
  ctrl.dispose();
});

test('fresh offer in tray opens immediately without a redundant check', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return offer('0.2.4');
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, false);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);
  assert.equal(ctrl.open, false);

  // Opened 1 minute later (within OFFER_STALE_MS): shows right away.
  await clock.advance(60_000);
  ctrl.visible(true);
  assert.equal(ctrl.open, true);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(checks, 1);
  ctrl.dispose();
});

test('clicking install on a stale open dialog fetches and installs the newest release', async () => {
  const { clock, store, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  let checks = 0;
  const downloaded: string[] = [];
  let installed = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download(version, progress, done) {
      downloaded.push(version);
      progress(100, 100);
      done();
    },
    async install() {
      installed += 1;
    },
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(ctrl.open, true);
  assert.equal(ctrl.available?.version, '0.2.1');

  // Time passes past INSTALL_STALE_MS and 0.2.4 ships while the 0.2.1 dialog stays open.
  await clock.jump(INSTALL_STALE_MS + 10_000);
  latest = offer('0.2.4');

  await ctrl.install();
  assert.equal(checks, 2);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.deepEqual(downloaded, ['0.2.4']);
  assert.equal(installed, 1);
  assert.equal(store.get(PENDING_KEY), '0.2.4');
  assert.equal(store.get(SHOWN_KEY), '0.2.4');
  ctrl.dispose();
});

test('install joins an in-flight refresh check instead of downloading a stale version or duplicating checks', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let checks = 0;
  let resolveSecond!: (v: UpdateInfo | null) => void;
  const downloaded: string[] = [];
  const source: UpdateSource = {
    check() {
      checks += 1;
      if (checks === 1) return Promise.resolve(offer('0.2.1'));
      return new Promise<UpdateInfo | null>((resolve) => {
        resolveSecond = resolve;
      });
    },
    async download(version, _progress, done) {
      downloaded.push(version);
      done();
    },
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(ctrl.available?.version, '0.2.1');

  // Dialog stayed open past OFFER_STALE_MS; focusing starts a background refresh.
  await clock.jump(OFFER_STALE_MS + 1000);
  ctrl.focus();
  assert.equal(checks, 2);
  assert.equal(ctrl.checking, true);

  // User clicks Install before the focus refresh finishes.
  const installPromise = ctrl.install();
  assert.equal(ctrl.phase, 'check');
  assert.equal(checks, 2);

  resolveSecond(offer('0.2.4'));
  await installPromise;
  assert.equal(checks, 2);
  assert.deepEqual(downloaded, ['0.2.4']);
  assert.equal(ctrl.available?.version, '0.2.4');
  ctrl.dispose();
});

test('focusing an open stale dialog updates it in place and marks the new version shown', async () => {
  const { clock, store, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  const source: UpdateSource = {
    async check() {
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(ctrl.open, true);
  assert.equal(store.get(SHOWN_KEY), '0.2.1');

  await clock.jump(OFFER_STALE_MS + 5_000);
  latest = offer('0.2.4');
  ctrl.focus();
  await flush();

  assert.equal(ctrl.open, true);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(store.get(SHOWN_KEY), '0.2.4');

  // Closing ("Позже") and reopening the window does not pop 0.2.4 a second time.
  ctrl.close();
  ctrl.visible(false);
  ctrl.visible(true);
  assert.equal(ctrl.open, false);
  ctrl.dispose();
});

test('show() refreshes an offer older than INSTALL_STALE_MS in place', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  const source: UpdateSource = {
    async check() {
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  ctrl.close();

  await clock.jump(INSTALL_STALE_MS + 5_000);
  latest = offer('0.2.4');
  ctrl.show();
  assert.equal(ctrl.open, true);
  assert.equal(ctrl.checking, true);

  await flush();
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.checking, false);
  ctrl.dispose();
});

test('sleep/hibernate jump triggers a settled re-check and offers the new version', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);
  ctrl.close();

  // Machine sleeps for 3 hours (even shorter than CHECK_EVERY_MS), 0.2.4 drops meanwhile.
  latest = offer('0.2.4');
  await clock.jump(WAKE_JUMP_MS + 3 * 60 * 60 * 1000, true);
  // Gives Wi-Fi/VPN WAKE_SETTLE_MS before hitting GitHub.
  assert.equal(checks, 1);

  await clock.advance(WAKE_SETTLE_MS);
  assert.equal(checks, 2);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.open, true);
  ctrl.dispose();
});

test('offline wake does not pop a stale offer and recovers on backoff and online()', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let mode: '0.2.1' | 'offline' | '0.2.4' = '0.2.1';
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      if (mode === 'offline') throw new Error('network down');
      return offer(mode);
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, false);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(ctrl.available?.version, '0.2.1');

  // Days later, laptop wakes offline and user opens Astra.
  await clock.jump(24 * 60 * 60 * 1000);
  mode = 'offline';
  ctrl.visible(true);
  await flush();
  assert.equal(checks, 2);
  assert.ok(ctrl.lastCheck?.error);
  // Still must not pop up stale 0.2.1 while offline.
  assert.equal(ctrl.open, false);

  // Backoff retry #1 runs after RETRY_DELAYS_MS[0] (still offline).
  await clock.advance(RETRY_DELAYS_MS[0]!);
  assert.equal(checks, 3);
  assert.equal(ctrl.open, false);

  // Wi-Fi reconnects -> online() debounces ONLINE_SETTLE_MS and finds 0.2.4.
  mode = '0.2.4';
  ctrl.online();
  await clock.advance(ONLINE_SETTLE_MS);
  assert.equal(checks, 4);
  assert.equal(ctrl.lastCheck?.error, null);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.open, true);
  // The heartbeat tick after an already-handled wake must not fire a redundant check.
  await clock.advance(WAKE_TICK_MS);
  assert.equal(checks, 4);
  ctrl.dispose();
});

test('manual check(true) joins an in-flight background check and opens the dialog', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let checks = 0;
  let resolveSecond!: (v: UpdateInfo | null) => void;
  const source: UpdateSource = {
    check() {
      checks += 1;
      if (checks === 1) return Promise.resolve(offer('0.2.1'));
      return new Promise<UpdateInfo | null>((resolve) => {
        resolveSecond = resolve;
      });
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  ctrl.close();

  await clock.jump(CHECK_EVERY_MS);
  const bg = ctrl.check(false);
  const manual = ctrl.check(true);
  assert.equal(checks, 2);

  resolveSecond(offer('0.2.1'));
  await Promise.all([bg, manual]);
  // Even though 0.2.1 was already shown once before, manual check opens it.
  assert.equal(ctrl.open, true);
  assert.equal(ctrl.available?.version, '0.2.1');
  ctrl.dispose();
});

test('pre-install check returning null closes dialog without downloading', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  let downloaded = false;
  const source: UpdateSource = {
    async check() {
      return latest;
    },
    async download() {
      downloaded = true;
    },
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(ctrl.open, true);

  await clock.jump(INSTALL_STALE_MS + 1000);
  latest = null;
  await ctrl.install();
  assert.equal(downloaded, false);
  assert.equal(ctrl.available, null);
  assert.equal(ctrl.open, false);
  assert.equal(ctrl.phase, 'offer');
  ctrl.dispose();
});

test('backward clock jump invalidates offer freshness', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = offer('0.2.1');
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, false);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);

  // Clock jumps backwards by an hour: cached offer must not stay artificially fresh.
  await clock.jump(-60 * 60 * 1000);
  latest = offer('0.2.4');
  ctrl.visible(true);
  assert.equal(ctrl.open, false);
  await flush();
  assert.equal(checks, 2);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.open, true);
  ctrl.dispose();
});

test('afterRestart accepts equal or newer versions as done and older as missed', async () => {
  {
    const { ctrl } = makeHarness('0.2.4', { [PENDING_KEY]: '0.2.1' });
    const source: UpdateSource = {
      async check() {
        return null;
      },
      async download() {},
      async install() {},
    };
    ctrl.attach(source, true);
    assert.equal(ctrl.phase, 'done');
    assert.equal(ctrl.installed, '0.2.4');
    assert.equal(ctrl.open, true);
    ctrl.dispose();
  }
  {
    const { clock, ctrl } = makeHarness('0.2.0', { [PENDING_KEY]: '0.2.1' });
    let checks = 0;
    const source: UpdateSource = {
      async check() {
        checks += 1;
        return offer('0.2.4');
      },
      async download() {},
      async install() {},
    };
    ctrl.attach(source, true);
    assert.equal(ctrl.phase, 'missed');
    assert.equal(ctrl.installed, '0.2.1');
    await clock.advance(0);
    assert.equal(checks, 1);
    assert.equal(ctrl.available?.version, '0.2.4');
    ctrl.dispose();
  }
});

test('periodic wall-clock 6h tick checks even without wake jump', async () => {
  const { clock, ctrl } = makeHarness('0.2.0');
  let latest: UpdateInfo | null = null;
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);

  latest = offer('0.2.4');
  await clock.advance(CHECK_EVERY_MS + WAKE_TICK_MS);
  assert.equal(checks, 2);
  assert.equal(ctrl.available?.version, '0.2.4');
  assert.equal(ctrl.open, true);
  // Sanity: heartbeat tick period stays lightweight.
  assert.equal(WAKE_TICK_MS, 60_000);
  ctrl.dispose();
});

test('compareVersion handles semver ordering and prereleases', () => {
  assert.equal(compareVersion('0.2.4', '0.2.1'), 1);
  assert.equal(compareVersion('0.2.10', '0.2.2'), 1);
  assert.equal(compareVersion('v0.2.4', '0.2.4'), 0);
  assert.equal(compareVersion('0.2.4', '0.2.4-rc.1'), 1);
  assert.equal(compareVersion('0.2.4-rc.2', '0.2.4-rc.10'), -1);
  assert.equal(compareVersion('0.2.0', '0.2.4'), -1);
});

test('parseReleaseNotes joins wrapped indented bullet lines into one item', () => {
  const raw = [
    '- Первый пункт, который перенесён',
    '  на вторую строку и на',
    '  третью строку.',
    '- Второй пункт одной строкой.',
    '',
    'Обычный абзац после пустой строки.',
  ].join('\n');
  assert.deepEqual(parseReleaseNotes(raw), [
    { item: true, text: 'Первый пункт, который перенесён на вторую строку и на третью строку.' },
    { item: true, text: 'Второй пункт одной строкой.' },
    { item: false, text: 'Обычный абзац после пустой строки.' },
  ]);
  // Unindented plain lines (no bullet prefix) stay separate paragraphs.
  assert.deepEqual(parseReleaseNotes('Строка 1.\nСтрока 2.'), [
    { item: false, text: 'Строка 1.' },
    { item: false, text: 'Строка 2.' },
  ]);
  assert.deepEqual(parseReleaseNotes('   \n\n  '), []);
});

test('recent up-to-date check persists across window unload/reopen and re-checks after 6h', async () => {
  const { clock, store, ctrl } = makeHarness('0.2.8');
  let latest: UpdateInfo | null = null;
  let checks = 0;
  const source: UpdateSource = {
    async check() {
      checks += 1;
      return latest;
    },
    async download() {},
    async install() {},
  };

  ctrl.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);
  assert.ok(store.get(LAST_CHECK_KEY));
  ctrl.dispose();

  // Reopen 10 minutes later after tray unload: skips immediate GitHub check.
  await clock.jump(10 * 60 * 1000);
  const env2: UpdateEnv = {
    now: () => clock.now,
    currentVersion: () => '0.2.8',
    storage: {
      get: (k) => store.get(k) ?? null,
      set: (k, v) => {
        if (v === null) store.delete(k);
        else store.set(k, v);
      },
    },
    setTimeout: clock.setTimeout,
    clearTimeout: clock.clearTimeout,
    setInterval: clock.setInterval,
    clearInterval: clock.clearInterval,
  };
  const ctrl2 = new UpdateController(env2, () => {});
  ctrl2.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 1);
  assert.equal(ctrl2.lastCheck?.error, null);
  ctrl2.dispose();

  // Reopen after CHECK_EVERY_MS: performs a fresh check and offers the new release.
  await clock.jump(CHECK_EVERY_MS);
  latest = offer('0.2.9');
  const ctrl3 = new UpdateController(env2, () => {});
  ctrl3.attach(source, true);
  await clock.advance(FIRST_CHECK_MS);
  assert.equal(checks, 2);
  assert.equal(ctrl3.available?.version, '0.2.9');
  assert.equal(ctrl3.open, true);
  // Available release clears cached up-to-date timestamp so future reopens keep checking.
  assert.equal(store.get(LAST_CHECK_KEY), undefined);
  ctrl3.dispose();
});
