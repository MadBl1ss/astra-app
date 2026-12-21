// Coordinates incoming astra:// deep links and non-intrusive clipboard import
// suggestions. Neither path ever adds a subscription or server silently: both
// only pre-fill AddDialog or FirstRun so the user sees the privacy notice and
// confirms explicitly.

import {
  detectClipboardLink,
  linkFingerprint,
  parseAstraDeepLink,
  type ClipboardCandidate,
  type ParsedImport,
} from './sublink';
import { readClipboardText } from './shell/clipboard';

const SEEN_KEY = 'astra.clipboard.seen';
const MAX_SEEN = 64;

export interface PendingImport extends ParsedImport {
  id: number;
}

function loadSeen(): string[] {
  try {
    const raw = localStorage.getItem(SEEN_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string').slice(-MAX_SEEN) : [];
  } catch {
    return [];
  }
}

function saveSeen(keys: string[]): void {
  try {
    localStorage.setItem(SEEN_KEY, JSON.stringify(keys.slice(-MAX_SEEN)));
  } catch {
    // Private mode or restricted storage; in-memory deduplication still works.
  }
}

class ImportFlow {
  /** Deep link waiting to be opened in AddDialog or FirstRun. */
  pending = $state<PendingImport | null>(null);
  /** Gentle clipboard suggestion, cleared when dismissed, used, or replaced. */
  hint = $state<ClipboardCandidate | null>(null);

  #seq = 0;
  #seen = loadSeen();
  #scanning = false;
  #watchers = 0;

  constructor() {
    if (typeof location !== 'undefined') {
      const devLink = new URLSearchParams(location.search).get('deeplink');
      if (devLink) this.openDeepLink(devLink);
    }
  }

  openDeepLink(raw: string): boolean {
    const parsed = parseAstraDeepLink(raw);
    if (!parsed) return false;
    this.markSeen(parsed.url);
    this.markSeen(raw);
    this.pending = { id: ++this.#seq, ...parsed };
    return true;
  }

  consumePending(id: number): void {
    if (this.pending?.id === id) this.pending = null;
  }

  isSeen(key: string): boolean {
    return this.#seen.includes(key);
  }

  markSeen(valueOrKey: string): void {
    const trimmed = valueOrKey.trim();
    if (!trimmed) return;
    const key = /^[0-9a-f]{16}$/.test(trimmed) ? trimmed : linkFingerprint(trimmed);
    if (!this.#seen.includes(key)) {
      this.#seen = [...this.#seen, key].slice(-MAX_SEEN);
      saveSeen(this.#seen);
    }
    if (this.hint?.key === key) {
      this.hint = null;
    }
  }

  /**
   * Registers an active screen that can display clipboard import hints
   * (FirstRun or Servers). Keeps background focus scans off on every other
   * screen so Astra never touches the clipboard unnecessarily.
   */
  watchClipboard(): () => void {
    this.#watchers += 1;
    void this.scanClipboard();
    let active = true;
    return () => {
      if (!active) return;
      active = false;
      this.#watchers = Math.max(0, this.#watchers - 1);
      if (this.#watchers === 0) this.hint = null;
    };
  }

  async scanClipboard(): Promise<void> {
    if (this.#watchers === 0 || this.#scanning) return;
    this.#scanning = true;
    try {
      const text = await readClipboardText(false);
      if (this.#watchers === 0 || !text) {
        this.hint = null;
        return;
      }
      const cand = detectClipboardLink(text);
      if (!cand || this.isSeen(cand.key)) {
        this.hint = null;
        return;
      }
      this.hint = cand;
    } finally {
      this.#scanning = false;
    }
  }

  dismissHint(): void {
    if (!this.hint) return;
    this.markSeen(this.hint.key);
    this.hint = null;
  }

  takeHint(): ClipboardCandidate | null {
    const cand = this.hint;
    if (!cand) return null;
    this.markSeen(cand.key);
    this.hint = null;
    return cand;
  }
}

export const importFlow = new ImportFlow();
