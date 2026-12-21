// Reads clipboard text cleanly: in the Tauri window via a Win32 command (no
// WebView2 permission prompt, works on focus/screen entry), in a browser tab
// via the standard Clipboard API on explicit click or `?clipboard=` for previews.

import { inWindow } from '../transport';

function queryClipboard(): string | null {
  if (typeof location === 'undefined') return null;
  const v = new URLSearchParams(location.search).get('clipboard');
  return v && v.trim() ? v : null;
}

/**
 * Returns clipboard text or null. When `interactive` is false (background scan
 * on focus / screen open), browser tabs only read `?clipboard=` and never
 * trigger a browser permission prompt.
 */
export async function readClipboardText(interactive: boolean): Promise<string | null> {
  if (inWindow) {
    try {
      const { invoke } = await import('@tauri-apps/api/core');
      // Return null directly when the native reader reports an empty/non-text
      // clipboard so WebView2 never falls through to a browser permission prompt.
      return await invoke<string | null>('clipboard_read');
    } catch {
      // Non-Windows or command error: fall through to Web Clipboard API if interactive.
    }
  } else {
    const dev = queryClipboard();
    if (dev !== null) return dev;
    if (!interactive) return null;
  }

  if (!interactive || typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
    return null;
  }
  try {
    return await navigator.clipboard.readText();
  } catch {
    return null;
  }
}
