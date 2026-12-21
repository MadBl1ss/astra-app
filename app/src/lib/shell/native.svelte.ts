// What the main window coordinates with the Rust shell: window visibility,
// deep links, autostart registration, and shell preferences. The tray icon,
// menu, and toast delivery live in Rust so they keep working with zero
// WebView2 processes when the window is unloaded in the tray.

import { invoke } from '@tauri-apps/api/core';
import { listen } from '@tauri-apps/api/event';
import { importFlow } from '../deeplink.svelte';
import { daemon } from '../store.svelte';
import { theme } from '../theme.svelte';
import { toasts } from '../toasts.svelte';
import { updates } from '../update.svelte';
import { win } from './window.svelte';

const AUTOSTART_KEY = 'strelka.autostart.offered';

export interface ShellPrefs {
  unloadInTray: boolean;
  systemToasts: boolean | null;
  theme: 'dark' | 'light';
}

export interface ShellPrefsPatch {
  unloadInTray?: boolean;
  systemToasts?: boolean;
  theme?: 'dark' | 'light';
}

/**
 * The first run of an installed build registers the window to start hidden
 * at login: the tray icon is how the user sees the VPN. Only once — if the
 * user turns it off later, it stays off. Development builds never do it:
 * a debug binary in the startup list is nobody's wish.
 */
async function offerAutostart(): Promise<void> {
  if (import.meta.env.DEV) return;
  try {
    if (localStorage.getItem(AUTOSTART_KEY)) return;
    const { enable, isEnabled } = await import('@tauri-apps/plugin-autostart');
    if (!(await isEnabled())) await enable();
    localStorage.setItem(AUTOSTART_KEY, '1');
  } catch {
    // Not registered; the next start tries again.
  }
}

async function watchWindow(): Promise<void> {
  await listen<boolean>('window://shown', (event) => {
    win.shown = event.payload;
    updates.visible(event.payload);
    if (event.payload) {
      daemon.syncNow();
      void importFlow.scanClipboard();
    }
  });
  const { getCurrentWindow } = await import('@tauri-apps/api/window');
  const current = getCurrentWindow();
  await current.onFocusChanged(({ payload: focused }) => {
    if (focused) {
      daemon.syncNow();
      updates.focus();
      void importFlow.scanClipboard();
    }
  });
  win.shown = await current.isVisible();
  updates.visible(win.shown);
  if (win.shown) {
    daemon.syncNow();
    void importFlow.scanClipboard();
  }
}

async function watchDeepLinks(): Promise<void> {
  await listen<string>('deeplink://open', ({ payload }) => {
    importFlow.openDeepLink(payload);
  });
  const queued = await invoke<string[]>('deeplink_take').catch(() => []);
  for (const url of queued) {
    importFlow.openDeepLink(url);
  }
}

/**
 * After sleep with VPN enabled, Windows can keep reporting online through the
 * TUN interface while the tunnel is still recovering. Retry a failed or stale
 * update check once the VPN settles back to "on" or "off".
 */
function watchVpnRecovery(): void {
  let prevPhase: string | null = null;
  $effect(() => {
    const phase = daemon.state?.vpn.phase ?? null;
    const recovered =
      (prevPhase === 'recovering' || prevPhase === 'connecting' || prevPhase === 'failed') &&
      (phase === 'on' || phase === 'off');
    prevPhase = phase;
    if (recovered) updates.online();
  });
}

/**
 * Syncs shell-owned preferences (`shell.json`) with the page's theme and
 * notification preference so Rust's background toast center uses the user's
 * choices even before the main window is ever opened.
 */
async function syncShellPrefs(): Promise<void> {
  toasts.showMain = () => void invoke('main_show');
  toasts.screenBusy = () => invoke<boolean>('screen_busy');
  toasts.ownWindow = await invoke<boolean>('toasts_native').catch(() => false);

  const saved = await invoke<ShellPrefs>('shell_prefs_get').catch(() => null);
  if (saved) {
    if (saved.systemToasts === null) {
      // One-time migration from older installs that kept this only in localStorage.
      void invoke('shell_prefs_set', {
        patch: { systemToasts: toasts.systemPref, theme: theme.resolved } satisfies ShellPrefsPatch,
      }).catch(() => {});
    } else if (saved.systemToasts !== toasts.systemPref) {
      toasts.setSystemPref(saved.systemToasts);
    }
  }

  $effect.root(() => {
    $effect(() => {
      // Keep ToastLayer inactive in the real window: Rust owns toast rendering.
      toasts.mode = toasts.ownWindow && !toasts.systemPref ? 'window' : 'system';
    });
    $effect(() => {
      const systemToasts = toasts.systemPref;
      const resolved = theme.resolved;
      void invoke('shell_prefs_set', {
        patch: { systemToasts, theme: resolved } satisfies ShellPrefsPatch,
      }).catch(() => {});
    });
  });
}

export function start(): void {
  $effect.root(() => {
    watchVpnRecovery();
  });
  void watchWindow();
  void watchDeepLinks();
  void listen<string>('daemon://notice', ({ payload }) => {
    if (payload) daemon.say(payload);
  });
  void syncShellPrefs();
  void offerAutostart();
}
