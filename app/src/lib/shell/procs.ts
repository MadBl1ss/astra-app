// Fetches user-session window titles, exe descriptions, and extracted .exe
// icons from the Tauri shell (Win32). In browser mock mode returns realistic
// preview metadata so the picker can be inspected without a Windows shell.

import chromeIcon from '../assets/browsers/chrome.svg?url';
import firefoxIcon from '../assets/browsers/firefox.svg?url';
import type { EnrichedProcesses } from '../procs';
import type { ProcessInfo } from '../proto';
import { inWindow } from '../transport';

const real = inWindow && !new URLSearchParams(location.search).has('mock');

function badgeSvg(bg: string, letter: string): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24" rx="6" fill="${bg}"/><text x="12" y="16.2" text-anchor="middle" fill="#fff" font-family="Segoe UI,sans-serif" font-size="12" font-weight="700">${letter}</text></svg>`;
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;
}

const MOCK_WINDOWS: Record<string, string> = {
  'chrome.exe': 'YouTube — Google Chrome',
  'telegram.exe': 'Telegram (3)',
  'discord.exe': '#general — Discord',
  'code.exe': 'Settings.svelte — astra-app — Visual Studio Code',
  'spotify.exe': 'Spotify — Плейлист дня',
  'firefox.exe': 'Mozilla Firefox',
};

const MOCK_META: Record<string, { description?: string; icon?: string }> = {
  'chrome.exe': { description: 'Google Chrome', icon: chromeIcon },
  'firefox.exe': { description: 'Firefox', icon: firefoxIcon },
  'telegram.exe': { description: 'Telegram Desktop', icon: badgeSvg('#229ED9', 'T') },
  'discord.exe': { description: 'Discord', icon: badgeSvg('#5865F2', 'D') },
  'code.exe': { description: 'Visual Studio Code', icon: badgeSvg('#007ACC', 'V') },
  'spotify.exe': { description: 'Spotify', icon: badgeSvg('#1DB954', 'S') },
  'steam.exe': { description: 'Steam', icon: badgeSvg('#1B2838', 'S') },
  'obs64.exe': { description: 'OBS Studio', icon: badgeSvg('#302E31', 'O') },
  'qbittorrent.exe': { description: 'qBittorrent', icon: badgeSvg('#2F67BA', 'q') },
  'figma.exe': { description: 'Figma', icon: badgeSvg('#A259FF', 'F') },
};

export async function enrichProcesses(procs: ProcessInfo[]): Promise<EnrichedProcesses | null> {
  if (!real) {
    const windows = [];
    const meta: EnrichedProcesses['meta'] = {};
    for (const p of procs) {
      const nameKey = p.name.toLowerCase();
      const title = MOCK_WINDOWS[nameKey];
      if (title) windows.push({ name: p.name, path: p.path, title });
      const info = MOCK_META[nameKey];
      if (info && p.path) {
        meta[p.path.toLowerCase()] = { icon: info.icon ?? null, description: info.description ?? null };
      }
    }
    return { windows, meta };
  }
  try {
    const { invoke } = await import('@tauri-apps/api/core');
    const paths = [...new Set(procs.map((p) => p.path).filter(Boolean))];
    return await invoke<EnrichedProcesses>('procs_enrich', { paths });
  } catch {
    return null;
  }
}
