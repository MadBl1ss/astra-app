// Which method a pasted link goes to. Both bare server share links
// (vless://…) and server links wrapped for another app (happ://add/vless://…,
// incy://add/vless://…) go to subs.addLink; everything else with a scheme goes
// to subs.add, where the daemon unwraps subscriptions or explains why it cannot.

const SUPPORTED_SERVER = /^(vless|vmess|trojan|ss|hysteria2|hy2|socks|socks5|wireguard|wg|tuic|anytls):\/\/\S+/i;
const ANY_LINK = /^[a-z][a-z0-9+.-]*:\/\/\S/i;
const LINK_PARAMS = ['url', 'link', 'sub', 'config', 'redirect', 'redirect_to'];
const MAX_WRAPS = 4;

export type LinkKind = 'server' | 'sub';

/** Strips whitespace and invisible characters (BOM, zero-width spaces). */
export function cleanLinkInput(value: string): string {
  return value.replace(/[\uFEFF\u200B\u200C\u200D\u2060]/g, '').trim();
}

/**
 * Peels app wrappers (happ://add/…, incy://add/…, redirect ?link=…) around a
 * supported single-server link. Returns the inner server link, or null.
 */
export function unwrapServerLink(raw: string): string | null {
  let link = cleanLinkInput(raw);
  for (let wraps = 0; ; wraps++) {
    if (SUPPORTED_SERVER.test(link)) return link;
    if (wraps === MAX_WRAPS) return null;
    const i = link.indexOf('://');
    if (i <= 0) return null;
    const scheme = link.slice(0, i).toLowerCase();
    const rest = link.slice(i + 3);
    let inner: string | null = null;
    if (scheme === 'http' || scheme === 'https') {
      inner = innerFromPage(link);
    } else {
      inner = innerFromApp(rest);
    }
    if (!inner) return null;
    link = inner;
  }
}

/** 'server' for subs.addLink, 'sub' for subs.add, null when it is no link at all. */
export function linkKind(value: string): LinkKind | null {
  const v = cleanLinkInput(value);
  if (unwrapServerLink(v) !== null) return 'server';
  if (ANY_LINK.test(v)) return 'sub';
  return null;
}

function innerFromPage(link: string): string | null {
  try {
    const u = new URL(link);
    const outerHash = u.hash;
    for (const k of LINK_PARAMS) {
      const cand = decodeInner(u.searchParams.get(k) ?? '');
      if (cand) return outerHash && !cand.includes('#') ? cand + outerHash : cand;
    }
  } catch {
    // Ignore malformed URLs.
  }
  return null;
}

function innerFromApp(rest: string): string | null {
  const cut = rest.search(/[/?#]/);
  const action = (cut >= 0 ? rest.slice(0, cut) : rest).toLowerCase();
  if (action.startsWith('crypt') || action === 'routing' || action === 'autorouting') return null;
  const after = cut >= 0 ? rest.slice(cut) : '';
  if (after.startsWith('/') && after.length > 1 && after[1] !== '?') {
    const cand = decodeInner(after.slice(1));
    if (cand) return cand;
  }
  const q = after.indexOf('?');
  if (q >= 0) {
    const tail = after.slice(q + 1);
    const hash = tail.indexOf('#');
    const outerHash = hash >= 0 ? tail.slice(hash) : '';
    const params = new URLSearchParams(hash >= 0 ? tail.slice(0, hash) : tail);
    const outerName = (params.get('name') ?? '').trim();
    for (const k of LINK_PARAMS) {
      const cand = decodeInner(params.get(k) ?? '');
      if (cand) {
        if (!cand.includes('#')) {
          if (outerName) return cand + '#' + outerName;
          if (outerHash) return cand + outerHash;
        }
        return cand;
      }
    }
  }
  return decodeInner(rest);
}

function decodeInner(raw: string): string | null {
  const v = raw.trim();
  if (!v) return null;
  if (looksLikeLink(v)) return v;
  const hash = v.indexOf('#');
  const body = hash >= 0 ? v.slice(0, hash) : v;
  const tailHash = hash >= 0 ? v.slice(hash) : '';
  if (body.includes('%')) {
    try {
      const s = decodeURIComponent(body);
      if (looksLikeLink(s)) return tailHash && !s.includes('#') ? s + tailHash : s;
    } catch {
      // Not percent-encoded.
    }
  }
  const rawHash = raw.indexOf('#');
  for (const b of [rawHash >= 0 ? raw.slice(0, rawHash) : raw, body]) {
    try {
      const bin = atob(b.replaceAll(' ', '+').trim().replaceAll('-', '+').replaceAll('_', '/'));
      const s = new TextDecoder('utf-8', { fatal: true })
        .decode(Uint8Array.from(bin, (c) => c.charCodeAt(0)))
        .trim();
      if (looksLikeLink(s)) return tailHash && !s.includes('#') ? s + tailHash : s;
    } catch {
      // Not base64.
    }
  }
  return null;
}

function looksLikeLink(s: string): boolean {
  const i = s.indexOf('://');
  if (i <= 0) return false;
  const scheme = s.slice(0, i).toLowerCase();
  if (!/^[a-z][a-z0-9+.-]*$/.test(scheme)) return false;
  const hash = s.indexOf('#');
  const base = hash >= 0 ? s.slice(0, hash) : s;
  return base.length > i + 3 && !/\s/.test(base);
}
