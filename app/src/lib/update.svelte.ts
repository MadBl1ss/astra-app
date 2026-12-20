// Updates of the app, from GitHub releases through Tauri's updater plugin.
//
// The window looks for a new version a while after it starts, every few hours
// after that, after waking from sleep, and whenever the user asks in Settings.
// Cached offers expire so opening a window or clicking Install after sleep
// always fetches the latest release instead of installing a superseded build.

import {
  UpdateController,
  defaultEnv,
  explain,
  parseReleaseNotes,
  type LastCheck,
  type NoteLine,
  type UpdateInfo,
  type UpdatePhase,
  type UpdateSnapshot,
  type UpdateSource,
} from './update';
import { app } from './version';

export { explain, parseReleaseNotes, type LastCheck, type NoteLine, type UpdateInfo, type UpdatePhase, type UpdateSource };

class Updates {
  /** The newer version on offer; null when there is none or nobody asked yet. */
  available = $state.raw<UpdateInfo | null>(null);
  /** The dialog is open. */
  open = $state(false);
  phase = $state<UpdatePhase>('offer');
  got = $state(0);
  total = $state<number | null>(null);
  error = $state<string | null>(null);
  checking = $state(false);
  /** Updates come to this window at all: a development build gets none. */
  attached = $state(false);
  lastCheck = $state.raw<LastCheck | null>(null);
  /** The version the last start found itself updated to, for the 'done' line. */
  installed = $state<string | null>(null);

  #controller: UpdateController;
  #listening = false;

  constructor() {
    this.#controller = new UpdateController(defaultEnv(() => app.version), (snap) => this.#sync(snap));
  }

  attach(source: UpdateSource, visible: boolean): void {
    this.#controller.attach(source, visible);
    this.#listenBrowser();
  }

  visible(shown: boolean): void {
    this.#controller.visible(shown);
  }

  focus(): void {
    this.#controller.focus();
  }

  online(): void {
    this.#controller.online();
  }

  check(asked = false): Promise<void> {
    return this.#controller.check(asked);
  }

  show(): void {
    this.#controller.show();
  }

  close(): void {
    this.#controller.close();
  }

  install(): Promise<void> {
    return this.#controller.install();
  }

  #sync(snap: UpdateSnapshot): void {
    this.available = snap.available;
    this.open = snap.open;
    this.phase = snap.phase;
    this.got = snap.got;
    this.total = snap.total;
    this.error = snap.error;
    this.checking = snap.checking;
    this.attached = snap.attached;
    this.lastCheck = snap.lastCheck;
    this.installed = snap.installed;
  }

  #listenBrowser(): void {
    if (this.#listening || typeof window === 'undefined') return;
    this.#listening = true;
    window.addEventListener('focus', () => this.#controller.focus());
    window.addEventListener('online', () => this.#controller.online());
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') this.#controller.focus();
      });
    }
  }
}

export const updates = new Updates();
