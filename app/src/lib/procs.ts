// Merges the daemon's process list (from Session 0) with user-session window
// titles, human-readable .exe descriptions, and extracted icons.

import type { ProcessInfo } from './proto';

export interface ExeMeta {
  icon?: string | null;
  description?: string | null;
}

export interface WindowProcess {
  name: string;
  path: string;
  title: string;
}

export interface EnrichedProcesses {
  windows: WindowProcess[];
  /** Keyed by lowercased full executable path. */
  meta: Record<string, ExeMeta>;
}

export interface ProcessItem {
  /** Executable filename added to rules (e.g. "chrome.exe"). */
  name: string;
  /** Full path on disk. */
  path: string;
  /** Primary display title: open window title, else exe description, else exe name. */
  label: string;
  /** True when the process currently has a visible top-level window. */
  hasWindow: boolean;
  windowTitle: string | null;
  description: string | null;
  /** Extracted icon data URI, or null to show the fallback app icon. */
  icon: string | null;
}

export function mergeProcesses(daemonProcs: ProcessInfo[], enriched: EnrichedProcesses | null): ProcessItem[] {
  const byName = new Map<string, { name: string; path: string; windowTitle: string | null }>();

  for (const p of daemonProcs) {
    const key = p.name.trim().toLowerCase();
    if (!key) continue;
    byName.set(key, { name: p.name, path: p.path, windowTitle: null });
  }

  for (const w of enriched?.windows ?? []) {
    const key = w.name.trim().toLowerCase();
    if (!key) continue;
    const title = w.title.trim() || null;
    const existing = byName.get(key);
    if (existing) {
      if (!existing.windowTitle && title) existing.windowTitle = title;
      if (!existing.path && w.path) existing.path = w.path;
    } else {
      byName.set(key, { name: w.name, path: w.path, windowTitle: title });
    }
  }

  const metaMap = enriched?.meta ?? {};
  const items: ProcessItem[] = [];

  for (const entry of byName.values()) {
    const meta = entry.path ? metaMap[entry.path.toLowerCase()] : undefined;
    const description = meta?.description?.trim() || null;
    const icon = meta?.icon?.trim() || null;
    const label = entry.windowTitle ?? description ?? entry.name;
    items.push({
      name: entry.name,
      path: entry.path,
      label,
      hasWindow: entry.windowTitle !== null,
      windowTitle: entry.windowTitle,
      description,
      icon,
    });
  }

  items.sort((a, b) => {
    if (a.hasWindow !== b.hasWindow) return a.hasWindow ? -1 : 1;
    const byLabel = a.label.localeCompare(b.label, 'ru', { sensitivity: 'base' });
    if (byLabel !== 0) return byLabel;
    return a.name.localeCompare(b.name, 'en', { sensitivity: 'base' });
  });

  return items;
}

/** Matches a process against a search query by window title, description, exe name, or path. */
export function matchesProcess(item: ProcessItem, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const hay = `${item.label} ${item.windowTitle ?? ''} ${item.description ?? ''} ${item.name} ${item.path}`.toLowerCase();
  return hay.includes(q);
}
