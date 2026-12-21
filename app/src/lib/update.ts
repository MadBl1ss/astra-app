// Update state machine and freshness policy for the app.
//
// Plain TypeScript with injected clock, storage and timers so `node --test`
// can drive sleep/wake jumps, stale offers, offline retries and install
// races without a browser or Svelte runtime. The reactive store in
// update.svelte.ts mirrors the snapshot into $state fields.

import { ru } from './i18n/ru';

export interface UpdateInfo {
  version: string;
  /** RFC 3339, when the release says. */
  date: string | null;
  notes: string;
}

/** Where updates come from: the plugin in the window, a fake in a browser. */
export interface UpdateSource {
  check(): Promise<UpdateInfo | null>;
  /** Resolves once the package is downloaded and its signature checked. */
  download(
    version: string,
    progress: (got: number, total: number | null) => void,
    downloaded: () => void,
  ): Promise<void>;
  /** On Windows the app exits here when the installer has started. */
  install(): Promise<void>;
}

/** How the last look for a new version ended. */
export interface LastCheck {
  /** Epoch ms. */
  at: number;
  /** Words for the user when it failed. */
  error: string | null;
}

export type UpdatePhase =
  | 'offer'
  /** Verifying that the cached offer is still the latest release before downloading. */
  | 'check'
  | 'download'
  | 'verify'
  | 'install'
  | 'error'
  /** The app was restarted by the installer with the new version. */
  | 'done'
  /** The app was restarted, but with the old version: the installer did not finish. */
  | 'missed';

export interface UpdateSnapshot {
  available: UpdateInfo | null;
  open: boolean;
  phase: UpdatePhase;
  got: number;
  total: number | null;
  error: string | null;
  checking: boolean;
  attached: boolean;
  lastCheck: LastCheck | null;
  installed: string | null;
}

export interface UpdateStorage {
  get(key: string): string | null;
  set(key: string, value: string | null): void;
}

export type TimerHandle = ReturnType<typeof setTimeout>;
export type IntervalHandle = ReturnType<typeof setInterval>;

export interface UpdateEnv {
  now: () => number;
  currentVersion: () => string;
  storage: UpdateStorage;
  setTimeout: (fn: () => void, ms: number) => TimerHandle;
  clearTimeout: (id: TimerHandle) => void;
  setInterval: (fn: () => void, ms: number) => IntervalHandle;
  clearInterval: (id: IntervalHandle) => void;
}

export const FIRST_CHECK_MS = 8_000;
export const CHECK_EVERY_MS = 6 * 60 * 60 * 1000;
/** Cached offers older than this are re-checked before auto-opening or on show/focus. */
export const OFFER_STALE_MS = 5 * 60 * 1000;
/** Before downloading, re-check if the offer was fetched longer ago than this. */
export const INSTALL_STALE_MS = 30_000;
/** Minimum gap before retrying a failed background check on window show/focus. */
export const RETRY_COOLDOWN_MS = 15_000;
/** Short backoff after a failed background check (e.g. boot or wake before Wi-Fi). */
export const RETRY_DELAYS_MS: readonly number[] = [15_000, 60_000, 5 * 60_000];
/** Lightweight wall-clock heartbeat to notice sleep/hibernate and missed 6 h intervals. */
export const WAKE_TICK_MS = 60_000;
/** A wall-clock jump larger than this during a 1-minute tick means the machine slept. */
export const WAKE_JUMP_MS = 2 * 60_000;
/** Give Wi-Fi and VPN a moment to settle after waking up before hitting GitHub. */
export const WAKE_SETTLE_MS = 5_000;
/** Short debounce after an online or VPN-recovery event. */
export const ONLINE_SETTLE_MS = 2_000;

export const SHOWN_KEY = 'strelka.update.shown';
export const PENDING_KEY = 'strelka.update.pending';
export const LAST_CHECK_KEY = 'strelka.update.lastCheck';

type CheckResult = { ok: true; available: UpdateInfo | null } | { ok: false; error: string };

export interface NoteLine {
  item: boolean;
  text: string;
}

/**
 * Turns release notes from CHANGELOG.md / latest.json into paragraphs and list
 * items. Hard-wrapped indented continuation lines are joined onto their item
 * with a single space instead of breaking one sentence into separate blocks.
 */
export function parseReleaseNotes(raw: string): NoteLine[] {
  const out: NoteLine[] = [];
  let active: NoteLine | null = null;
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) {
      active = null;
      continue;
    }
    const bullet = trimmed.match(/^[-*•]\s+(.*)$/);
    if (bullet) {
      active = { item: true, text: bullet[1]!.replace(/\s+/g, ' ').trim() };
      out.push(active);
      continue;
    }
    if (active && /^\s+/.test(line)) {
      active.text = `${active.text} ${trimmed.replace(/\s+/g, ' ')}`;
      continue;
    }
    active = { item: false, text: trimmed.replace(/\s+/g, ' ') };
    out.push(active);
  }
  return out;
}

/**
 * Compares two SemVer strings (`0.2.4` > `0.2.1`, `0.2.10` > `0.2.2`,
 * release > prerelease). Falls back to lexical comparison for non-semver input.
 */
export function compareVersion(a: string, b: string): number {
  const parse = (raw: string) => {
    const clean = raw.trim().replace(/^[vV]/, '').split('+', 1)[0] ?? '';
    const dash = clean.indexOf('-');
    const main = (dash >= 0 ? clean.slice(0, dash) : clean).split('.');
    const pre = dash >= 0 ? clean.slice(dash + 1).split('.') : null;
    const nums = main.map((part) => (/^\d+$/.test(part) ? Number(part) : Number.NaN));
    if (nums.length === 0 || nums.some((n) => Number.isNaN(n))) return null;
    return { nums, pre };
  };
  const pa = parse(a);
  const pb = parse(b);
  if (!pa || !pb) return a === b ? 0 : a < b ? -1 : 1;
  const len = Math.max(pa.nums.length, pb.nums.length);
  for (let i = 0; i < len; i += 1) {
    const d = (pa.nums[i] ?? 0) - (pb.nums[i] ?? 0);
    if (d !== 0) return d < 0 ? -1 : 1;
  }
  if (!pa.pre && !pb.pre) return 0;
  if (!pa.pre) return 1;
  if (!pb.pre) return -1;
  const preLen = Math.max(pa.pre.length, pb.pre.length);
  for (let i = 0; i < preLen; i += 1) {
    const ia = pa.pre[i];
    const ib = pb.pre[i];
    if (ia === undefined) return -1;
    if (ib === undefined) return 1;
    const na = /^\d+$/.test(ia) ? Number(ia) : null;
    const nb = /^\d+$/.test(ib) ? Number(ib) : null;
    if (na !== null && nb !== null) {
      if (na !== nb) return na < nb ? -1 : 1;
    } else if (na !== null) {
      return -1;
    } else if (nb !== null) {
      return 1;
    } else if (ia !== ib) {
      return ia < ib ? -1 : 1;
    }
  }
  return 0;
}

/** Turns what the plugin throws into words for the user. */
export function explain(err: unknown, stage: 'check' | 'download' | 'install'): string {
  const raw = String(err instanceof Error ? err.message : err).toLowerCase();
  const t = ru.update.errors;
  if (stage === 'install') {
    // ShellExecute's answer when the UAC prompt was declined.
    if (raw.includes('os error 5') || raw.includes('denied') || raw.includes('отказано')) return t.uac;
    return t.install;
  }
  if (raw.includes('signature') || raw.includes('minisign') || raw.includes('подпис')) return t.signature;
  return stage === 'check' ? t.check : t.network;
}

export function browserStorage(): UpdateStorage {
  return {
    get(key) {
      try {
        return localStorage.getItem(key);
      } catch {
        return null;
      }
    },
    set(key, value) {
      try {
        if (value === null) localStorage.removeItem(key);
        else localStorage.setItem(key, value);
      } catch {
        // Without storage the dialog may open twice; nothing worse.
      }
    },
  };
}

export function defaultEnv(currentVersion: () => string): UpdateEnv {
  return {
    now: () => Date.now(),
    currentVersion,
    storage: browserStorage(),
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (id) => globalThis.clearTimeout(id),
    setInterval: (fn, ms) => globalThis.setInterval(fn, ms),
    clearInterval: (id) => globalThis.clearInterval(id),
  };
}

export class UpdateController {
  available: UpdateInfo | null = null;
  open = false;
  phase: UpdatePhase = 'offer';
  got = 0;
  total: number | null = null;
  error: string | null = null;
  checking = false;
  attached = false;
  lastCheck: LastCheck | null = null;
  installed: string | null = null;

  #env: UpdateEnv;
  #onChange: (snap: UpdateSnapshot) => void;
  #source: UpdateSource | null = null;
  #visible = false;
  /** Timestamp of the last successful check (even when no update was found). */
  #freshAt: number | null = null;
  /** Shared promise for an active check so manual checks and install() join it. */
  #inflight: Promise<CheckResult> | null = null;
  #initialDone = false;
  #retryStep = 0;
  #lastTick = 0;
  #firstTimer: TimerHandle | null = null;
  #retryTimer: TimerHandle | null = null;
  #settleTimer: TimerHandle | null = null;
  #wakeInterval: IntervalHandle | null = null;

  constructor(env: UpdateEnv, onChange: (snap: UpdateSnapshot) => void) {
    this.#env = env;
    this.#onChange = onChange;
  }

  snapshot(): UpdateSnapshot {
    return {
      available: this.available,
      open: this.open,
      phase: this.phase,
      got: this.got,
      total: this.total,
      error: this.error,
      checking: this.checking,
      attached: this.attached,
      lastCheck: this.lastCheck,
      installed: this.installed,
    };
  }

  /**
   * Starts looking for updates. `visible` tells whether the window is in
   * sight; the dialog never opens itself into a hidden window.
   */
  attach(source: UpdateSource, visible: boolean): void {
    this.dispose();
    this.#source = source;
    this.#visible = visible;
    this.attached = true;
    this.#initialDone = false;
    this.#retryStep = 0;
    this.#lastTick = this.#env.now();
    this.#afterRestart();
    const cachedAt = this.phase === 'missed' ? null : this.#readLastCheck(this.#lastTick);
    if (cachedAt !== null) {
      this.lastCheck = { at: cachedAt, error: null };
      this.#freshAt = cachedAt;
      this.#initialDone = true;
      this.#emit();
    } else {
      this.#emit();
      // After a missed update the retry button needs the offer at once.
      this.#firstTimer = this.#env.setTimeout(
        () => {
          this.#firstTimer = null;
          void this.check();
        },
        this.phase === 'missed' ? 0 : FIRST_CHECK_MS,
      );
    }
    this.#wakeInterval = this.#env.setInterval(() => this.#onTick(), WAKE_TICK_MS);
  }

  /** Cancels timers; used by tests and if attach() is called again. */
  dispose(): void {
    if (this.#firstTimer !== null) {
      this.#env.clearTimeout(this.#firstTimer);
      this.#firstTimer = null;
    }
    if (this.#retryTimer !== null) {
      this.#env.clearTimeout(this.#retryTimer);
      this.#retryTimer = null;
    }
    if (this.#settleTimer !== null) {
      this.#env.clearTimeout(this.#settleTimer);
      this.#settleTimer = null;
    }
    if (this.#wakeInterval !== null) {
      this.#env.clearInterval(this.#wakeInterval);
      this.#wakeInterval = null;
    }
  }

  /** The window was shown or hidden. */
  visible(shown: boolean): void {
    this.#visible = shown;
    if (!shown) return;
    if (this.open && this.phase === 'offer' && this.available && this.#isOfferFresh()) {
      this.#env.storage.set(SHOWN_KEY, this.available.version);
    }
    if (this.#needsRefresh()) {
      void this.check();
      return;
    }
    this.#offer();
  }

  /** The already-visible window gained focus or came back from being minimized. */
  focus(): void {
    if (!this.#visible) return;
    if (this.#needsRefresh()) void this.check();
  }

  /** Network or VPN connectivity came back after a sleep or outage. */
  online(): void {
    if (!this.#source || !this.#initialDone || this.#busy()) return;
    const now = this.#env.now();
    const should =
      Boolean(this.lastCheck?.error) ||
      (this.available !== null && !this.#isOfferFresh(now)) ||
      this.#intervalElapsed(now);
    if (!should) return;
    this.#retryStep = 0;
    this.#scheduleSettle(ONLINE_SETTLE_MS);
  }

  /**
   * Looks once. In the background a failure stays quiet (no network, GitHub
   * down: retry with backoff, and Settings shows it under the button); `asked`
   * is the button itself, and a new version found then opens at once.
   */
  async check(asked = false): Promise<void> {
    if (!this.#source || this.#busy()) return;
    if (!asked && this.#inflight) return;
    if (asked) this.#retryStep = 0;

    const prevVersion = this.available?.version ?? null;
    const res = await this.#runCheck();
    if (this.#busy()) return;

    if (!res.ok) {
      this.#scheduleRetry();
      return;
    }

    const v = res.available?.version;
    if (!v) {
      if (this.open && (this.phase === 'offer' || this.phase === 'error')) {
        this.error = null;
        this.phase = 'offer';
        this.open = false;
        this.#emit();
      }
      return;
    }

    if (asked) {
      this.#env.storage.set(SHOWN_KEY, v);
      this.error = null;
      this.phase = 'offer';
      this.open = true;
      this.#emit();
      return;
    }

    if (this.open && this.phase === 'error' && v !== prevVersion) {
      // A newer release superseded the version whose install failed earlier.
      this.error = null;
      this.phase = 'offer';
      if (this.#visible) this.#env.storage.set(SHOWN_KEY, v);
      this.#emit();
      return;
    }

    if (this.open && this.phase === 'offer') {
      if (this.#visible) this.#env.storage.set(SHOWN_KEY, v);
      return;
    }

    this.#offer();
  }

  /** The item over Settings, or the button on the "update" screen. */
  show(): void {
    if (!this.#busy() && this.phase !== 'error') this.phase = 'offer';
    this.open = true;
    if (this.phase === 'offer' && this.available && this.#isInstallFresh()) {
      this.#env.storage.set(SHOWN_KEY, this.available.version);
    }
    this.#emit();
    if (!this.#busy() && this.available && !this.#isInstallFresh()) {
      void this.check();
    }
  }

  close(): void {
    // Once check/download/install has started there is no stopping it half-way;
    // the dialog stays until it ends one way or the other.
    if (this.#busy()) return;
    this.open = false;
    if (this.phase === 'done' || this.phase === 'missed' || this.phase === 'error') {
      this.error = null;
      this.phase = 'offer';
    }
    this.#emit();
  }

  async install(): Promise<void> {
    const source = this.#source;
    if (!source || !this.available || this.#busy()) return;

    const mustCheck =
      this.#inflight !== null ||
      this.phase === 'error' ||
      this.phase === 'missed' ||
      !this.#isInstallFresh();

    this.error = null;
    this.got = 0;
    this.total = null;

    if (mustCheck) {
      this.phase = 'check';
      this.#emit();
      const res = await this.#runCheck();
      if (!res.ok) {
        this.#fail(res.error);
        return;
      }
      if (!res.available) {
        this.phase = 'offer';
        this.open = false;
        this.#emit();
        return;
      }
      this.#env.storage.set(SHOWN_KEY, res.available.version);
    }

    const target = this.available;
    if (!target) {
      this.phase = 'offer';
      this.open = false;
      this.#emit();
      return;
    }

    this.phase = 'download';
    this.#emit();
    try {
      await source.download(
        target.version,
        (got, total) => {
          this.got = got;
          this.total = total;
          this.#emit();
        },
        () => {
          this.phase = 'verify';
          this.#emit();
        },
      );
    } catch (err) {
      this.#fail(explain(err, 'download'));
      return;
    }

    this.phase = 'install';
    this.#emit();
    // Remembered before the app goes: the next start compares.
    this.#env.storage.set(PENDING_KEY, target.version);
    try {
      await source.install();
    } catch (err) {
      this.#env.storage.set(PENDING_KEY, null);
      this.#fail(explain(err, 'install'));
    }
  }

  #runCheck(): Promise<CheckResult> {
    if (this.#inflight) return this.#inflight;
    const source = this.#source;
    if (!source) return Promise.resolve({ ok: false, error: ru.update.errors.check });

    this.#initialDone = true;
    this.#lastTick = this.#env.now();
    this.#clearScheduledChecks();
    this.checking = true;
    this.#emit();

    const run = (async (): Promise<CheckResult> => {
      let error: string | null = null;
      let found: UpdateInfo | null = null;
      try {
        found = await source.check();
        this.available = found;
        const at = this.#env.now();
        this.#freshAt = at;
        this.lastCheck = { at, error: null };
        this.#retryStep = 0;
        // Persist recent up-to-date checks across tray window unloads so
        // reopening the window does not re-query GitHub every few minutes.
        // When an update is available, clear the cache so reopening still
        // fetches and surfaces the badge.
        this.#env.storage.set(
          LAST_CHECK_KEY,
          found === null ? JSON.stringify({ at, version: this.#env.currentVersion() }) : null,
        );
      } catch (err) {
        error = explain(err, 'check');
        this.lastCheck = { at: this.#env.now(), error };
      } finally {
        this.checking = false;
        this.#inflight = null;
      }
      this.#emit();
      if (error !== null) return { ok: false, error };
      return { ok: true, available: found };
    })();

    this.#inflight = run;
    return run;
  }

  #onTick(): void {
    const now = this.#env.now();
    const gap = now - this.#lastTick;
    this.#lastTick = now;
    if (!this.#source || this.#busy()) return;
    if (gap > WAKE_JUMP_MS) {
      // Wall clock jumped past the tick period: the machine slept or hibernated.
      // Give Wi-Fi and VPN a few seconds to come back before checking.
      this.#retryStep = 0;
      this.#scheduleSettle(WAKE_SETTLE_MS);
      return;
    }
    if (this.#initialDone && this.#intervalElapsed(now)) {
      void this.check();
    }
  }

  #needsRefresh(): boolean {
    if (!this.#source || !this.#initialDone || this.#busy()) return false;
    const now = this.#env.now();
    if (this.available && !this.#isOfferFresh(now)) return true;
    if (this.lastCheck?.error) {
      const elapsed = now - this.lastCheck.at;
      if (elapsed < 0 || elapsed >= RETRY_COOLDOWN_MS) return true;
    }
    return this.#intervalElapsed(now);
  }

  #isOfferFresh(now = this.#env.now()): boolean {
    return this.#freshAt !== null && now >= this.#freshAt && now - this.#freshAt < OFFER_STALE_MS;
  }

  #isInstallFresh(now = this.#env.now()): boolean {
    return this.#freshAt !== null && now >= this.#freshAt && now - this.#freshAt < INSTALL_STALE_MS;
  }

  #intervalElapsed(now: number): boolean {
    if (!this.lastCheck) return false;
    return now < this.lastCheck.at || now - this.lastCheck.at >= CHECK_EVERY_MS;
  }

  #scheduleRetry(): void {
    if (this.#busy() || this.#retryTimer !== null) return;
    const delay = RETRY_DELAYS_MS[this.#retryStep];
    if (delay === undefined) return;
    this.#retryStep += 1;
    this.#retryTimer = this.#env.setTimeout(() => {
      this.#retryTimer = null;
      void this.check();
    }, delay);
  }

  #scheduleSettle(delay: number): void {
    if (this.#settleTimer !== null) this.#env.clearTimeout(this.#settleTimer);
    this.#settleTimer = this.#env.setTimeout(() => {
      this.#settleTimer = null;
      void this.check();
    }, delay);
  }

  #clearScheduledChecks(): void {
    if (this.#firstTimer !== null) {
      this.#env.clearTimeout(this.#firstTimer);
      this.#firstTimer = null;
    }
    if (this.#retryTimer !== null) {
      this.#env.clearTimeout(this.#retryTimer);
      this.#retryTimer = null;
    }
    if (this.#settleTimer !== null) {
      this.#env.clearTimeout(this.#settleTimer);
      this.#settleTimer = null;
    }
  }

  #fail(text: string): void {
    this.error = text;
    this.phase = 'error';
    this.open = true;
    this.#emit();
  }

  #busy(): boolean {
    return (
      this.phase === 'check' ||
      this.phase === 'download' ||
      this.phase === 'verify' ||
      this.phase === 'install'
    );
  }

  /** Opens the dialog by itself once per version, only in sight and only while fresh. */
  #offer(): void {
    const v = this.available?.version;
    if (!v || !this.#visible || this.open || !this.#isOfferFresh() || this.#env.storage.get(SHOWN_KEY) === v) return;
    this.#env.storage.set(SHOWN_KEY, v);
    this.phase = 'offer';
    this.open = true;
    this.#emit();
  }

  /** Says how the update the last run started has gone. */
  #afterRestart(): void {
    const pending = this.#env.storage.get(PENDING_KEY);
    if (!pending) return;
    this.#env.storage.set(PENDING_KEY, null);
    const current = this.#env.currentVersion();
    const ok = compareVersion(current, pending) >= 0;
    this.installed = ok ? current : pending;
    this.phase = ok ? 'done' : 'missed';
    this.open = true;
  }

  /** Restores the last up-to-date check timestamp if still within CHECK_EVERY_MS. */
  #readLastCheck(now: number): number | null {
    const raw = this.#env.storage.get(LAST_CHECK_KEY);
    if (!raw) return null;
    try {
      const parsed = JSON.parse(raw) as { at?: unknown; version?: unknown };
      if (
        parsed.version === this.#env.currentVersion() &&
        typeof parsed.at === 'number' &&
        Number.isFinite(parsed.at) &&
        parsed.at <= now &&
        now - parsed.at < CHECK_EVERY_MS
      ) {
        return parsed.at;
      }
    } catch {
      // Ignore malformed stored timestamp.
    }
    return null;
  }

  #emit(): void {
    this.#onChange(this.snapshot());
  }
}
