// Which method a pasted link goes to, plus parsing of astra:// deep links
// and smart clipboard detection. Both bare server share links (vless://…) and
// server links wrapped for another app (happ://add/vless://…,
// incy://add/vless://…) go to subs.addLink; everything else with a scheme goes
// to subs.add, where the daemon unwraps subscriptions or explains why it cannot.

const SUPPORTED_SERVER = /^(vless|vmess|trojan|ss|hysteria2|hy2|socks|socks5|wireguard|wg|tuic|anytls):\/\/\S+/i;
const ANY_LINK = /^[a-z][a-z0-9+.-]*:\/\/\S/i;
const LINK_PARAMS = ['url', 'link', 'sub', 'config', 'redirect', 'redirect_to'];
const MAX_WRAPS = 4;
const MAX_CLIPBOARD_LEN = 4096;

const VPN_APP_SCHEMES = new Set([
  'astra',
  'happ',
  'incy',
  'v2raytun',
  'hiddify',
  'streisand',
  'v2rayng',
  'sing-box',
  'clash',
  'clashmeta',
  'karing',
  'loon',
  'sub',
  'shadowrocket',
  'nekobox',
  'nekoray',
  'flclash',
  'koala-clash',
  'stash',
]);

const SERVER_SCHEMES = new Set([
  'vless',
  'vmess',
  'trojan',
  'ss',
  'hysteria2',
  'hy2',
  'socks',
  'socks5',
  'wireguard',
  'wg',
  'tuic',
  'anytls',
]);

// Everyday websites people copy frequently that are not raw VPN subscriptions.
// Used only to keep automatic clipboard hints quiet; pasting manually still works.
const COMMON_WEB_HOSTS = new Set([
  'localhost',
  'youtube.com',
  'youtu.be',
  'google.com',
  'google.ru',
  'yandex.ru',
  'ya.ru',
  'vk.com',
  'ok.ru',
  't.me',
  'telegram.org',
  'github.com',
  'gitlab.com',
  'stackoverflow.com',
  'wikipedia.org',
  'reddit.com',
  'x.com',
  'twitter.com',
  'instagram.com',
  'facebook.com',
  'twitch.tv',
  'discord.com',
  'steampowered.com',
  'steamcommunity.com',
  'ozon.ru',
  'wildberries.ru',
  'avito.ru',
  'sberbank.ru',
  'gosuslugi.ru',
  'tbank.ru',
  'tinkoff.ru',
  'mail.ru',
  'habr.com',
  'dzen.ru',
  'kinopoisk.ru',
  'netflix.com',
  'spotify.com',
  'amazon.com',
  'aliexpress.com',
  'aliexpress.ru',
  'chatgpt.com',
  'openai.com',
  'claude.ai',
  'anthropic.com',
  'deepseek.com',
  'perplexity.ai',
  'notion.so',
  'notion.site',
  'figma.com',
  'miro.com',
  'linkedin.com',
  'medium.com',
  'zoom.us',
  'apple.com',
  'microsoft.com',
  'mozilla.org',
  'npmjs.com',
  'pypi.org',
  'crates.io',
  'pkg.go.dev',
  'go.dev',
  'rust-lang.org',
  'ycombinator.com',
  'atlassian.net',
  'jira.com',
  'trello.com',
  'slack.com',
  'dropbox.com',
  'mega.nz',
  'boosty.to',
  'patreon.com',
  'rutube.ru',
  'hh.ru',
  'rbc.ru',
  'vc.ru',
  'pikabu.ru',
  '2gis.ru',
  'dns-shop.ru',
  'citilink.ru',
  'epicgames.com',
  'itch.io',
  'soundcloud.com',
  'vimeo.com',
  'tiktok.com',
  'pinterest.com',
]);

// Known public DoH endpoints that users copy for Settings -> DNS, not VPN subscriptions.
const DOH_HOSTS = new Set([
  '1.1.1.1',
  '1.0.0.1',
  '1.1.1.2',
  '1.1.1.3',
  '8.8.8.8',
  '8.8.4.4',
  '9.9.9.9',
  '149.112.112.112',
  '94.140.14.14',
  '94.140.15.15',
  'cloudflare-dns.com',
  'one.one.one.one',
  'dns.google',
  'dns.quad9.net',
  'dns.adguard-dns.com',
  'dns.adguard.com',
  'dns.nextdns.io',
  'doh.mullvad.net',
  'dns.mullvad.net',
  'doh.opendns.com',
  'doh.cleanbrowsing.org',
  'dns.controld.com',
  'freedns.controld.com',
]);

const DOH_PATH = /\/(dns-query|resolve)\/?$/i;

const NON_SUB_EXT = /\.(png|jpe?g|gif|webp|svg|ico|bmp|mp4|mp3|webm|mov|avi|mkv|pdf|zip|rar|7z|gz|tar|exe|msi|dmg|deb|rpm|css|m?js|html?|woff2?|ttf|otf)$/i;

export type LinkKind = 'server' | 'sub';

export interface ParsedImport {
  url: string;
  name: string;
  kind: LinkKind;
}

export interface ClipboardCandidate extends ParsedImport {
  /** Safe short label (host or protocol + host) without secret tokens. */
  preview: string;
  /** Non-secret fingerprint for remembering dismissed/handled links. */
  key: string;
}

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

/**
 * Parses an `astra://` deep link into a clean URL and optional subscription
 * name ready to pre-fill the Add dialog. Supports:
 *   - astra://add?url=<encoded>[&name=...]
 *   - astra://import?url=<encoded>[&name=...]
 *   - astra://add/<url> / astra://import/<url>
 *   - astra://<direct server or subscription url>
 */
export function parseAstraDeepLink(raw: string): ParsedImport | null {
  const cleaned = cleanLinkInput(raw);
  if (!cleaned.toLowerCase().startsWith('astra://')) return null;
  const rest = cleaned.slice('astra://'.length);
  if (!rest || rest === '/') return null;

  let extracted: { link: string; name: string } | null = null;

  // Direct link immediately after astra:// (e.g. astra://https://... or astra://vless://...).
  if (looksLikeLink(rest)) {
    extracted = { link: rest, name: '' };
  } else {
    const cut = rest.search(/[/?#]/);
    const action = (cut >= 0 ? rest.slice(0, cut) : rest).toLowerCase();
    const after = cut >= 0 ? rest.slice(cut) : '';

    if (action === 'open' || action === 'show') return null;

    if (after.startsWith('/') && after.length > 1 && after[1] !== '?') {
      extracted = decodeInnerWithName(after.slice(1));
    }
    if (!extracted) {
      const q = after.indexOf('?');
      if (q >= 0) {
        const tail = after.slice(q + 1);
        const hash = tail.indexOf('#');
        const query = hash >= 0 ? tail.slice(0, hash) : tail;
        const frag = hash >= 0 ? tail.slice(hash + 1) : '';
        const params = new URLSearchParams(query);
        const paramName = (params.get('name') ?? '').trim();
        for (const k of LINK_PARAMS) {
          const hit = decodeInnerWithName(params.get(k) ?? '');
          if (hit) {
            extracted = {
              link: hit.link,
              name: paramName || decodeFragName(frag) || hit.name,
            };
            break;
          }
        }
      }
    }
    if (!extracted) {
      extracted = decodeInnerWithName(rest);
    }
  }

  if (!extracted) return null;
  return finalizeImport(extracted.link, extracted.name);
}

/**
 * Checks whether clipboard text looks like a valid subscription or single-server
 * link suitable for a gentle import suggestion, while avoiding false positives
 * on ordinary web URLs.
 */
export function detectClipboardLink(raw: string): ClipboardCandidate | null {
  if (!raw || raw.length > MAX_CLIPBOARD_LEN) return null;
  const cleaned = cleanLinkInput(raw);
  if (!cleaned || /[\r\n]/.test(cleaned)) return null;

  if (cleaned.toLowerCase().startsWith('astra://')) {
    const parsed = parseAstraDeepLink(cleaned);
    if (!parsed) return null;
    return { ...parsed, preview: importPreview(parsed.url, parsed.kind), key: linkFingerprint(parsed.url) };
  }

  const server = unwrapServerLink(cleaned);
  if (server !== null) {
    const base = server.split('#')[0] ?? '';
    if (!base || /\s/.test(base) || !hasServerPayload(server)) return null;
    return {
      url: cleaned,
      name: '',
      kind: 'server',
      preview: importPreview(server, 'server'),
      key: linkFingerprint(cleaned),
    };
  }

  const scheme = schemeOf(cleaned);
  if (!scheme) return null;

  if (VPN_APP_SCHEMES.has(scheme)) {
    const rest = cleaned.slice(scheme.length + 3);
    if (!rest) return null;
    const cut = rest.search(/[/?#]/);
    const action = (cut >= 0 ? rest.slice(0, cut) : rest).toLowerCase();
    if (action === 'routing' || action === 'autorouting' || action.startsWith('crypt')) return null;
    // Require something meaningful after the action (a path, query, or base64 payload).
    if (!innerFromApp(rest)) return null;
    return {
      url: cleaned,
      name: '',
      kind: 'sub',
      preview: importPreview(cleaned, 'sub'),
      key: linkFingerprint(cleaned),
    };
  }

  if (scheme === 'http' || scheme === 'https') {
    const base = cleaned.split('#')[0] ?? '';
    if (/\s/.test(base)) return null;
    let u: URL;
    try {
      u = new URL(cleaned);
    } catch {
      return null;
    }
    const host = u.hostname.toLowerCase();
    if (!host || isLocalOrPrivateHost(host)) return null;

    // Redirect pages that explicitly wrap a subscription/server link are always valid.
    const wrapped = innerFromPage(cleaned);
    if (wrapped && isSafeImportScheme(wrapped)) {
      const kind = linkKind(wrapped);
      if (kind) {
        return {
          url: cleaned,
          name: '',
          kind,
          preview: importPreview(wrapped, kind),
          key: linkFingerprint(cleaned),
        };
      }
    }

    if ((u.pathname === '' || u.pathname === '/') && u.search === '') return null;
    if (NON_SUB_EXT.test(u.pathname)) return null;
    if (DOH_HOSTS.has(host) || DOH_PATH.test(u.pathname)) return null;
    if (isCommonWebHost(host)) return null;

    return {
      url: cleaned,
      name: '',
      kind: 'sub',
      preview: host,
      key: linkFingerprint(cleaned),
    };
  }

  return null;
}

/** Non-secret 64-bit hex fingerprint for deduplicating clipboard suggestions. */
export function linkFingerprint(value: string): string {
  const s = cleanLinkInput(value);
  let h1 = 0x811c9dc5;
  let h2 = 0x01000193;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0;
  }
  return h1.toString(16).padStart(8, '0') + h2.toString(16).padStart(8, '0');
}

function finalizeImport(rawInner: string, outerName: string): ParsedImport | null {
  const inner = cleanLinkInput(rawInner);
  if (!isSafeImportScheme(inner)) return null;

  const server = unwrapServerLink(inner);
  if (server !== null) {
    if (!hasServerPayload(server)) return null;
    const url = outerName && !server.includes('#') ? `${server}#${outerName}` : server;
    return { url, name: '', kind: 'server' };
  }

  const scheme = schemeOf(inner);
  if (scheme === 'http' || scheme === 'https') {
    let url = inner;
    let name = outerName;
    const hash = url.indexOf('#');
    const encHash = hash < 0 ? url.toLowerCase().indexOf('%23') : -1;
    if (hash >= 0 || encHash >= 0) {
      const cut = hash >= 0 ? hash : encHash;
      const frag = hash >= 0 ? url.slice(hash + 1) : decodePercentSafe(url.slice(encHash + 3));
      if (!name) name = decodeFragName(frag);
      // Preserve Happ-style "#Name?fallback-url=..." intact so the daemon parses
      // fallback-url, while normalizing %23 to # for consistency.
      if (frag.includes('?')) {
        if (encHash >= 0) url = `${url.slice(0, cut)}#${frag}`;
      } else {
        url = url.slice(0, cut);
      }
    }
    try {
      const parsed = new URL(url);
      if (!parsed.hostname) return null;
    } catch {
      return null;
    }
    return { url, name, kind: 'sub' };
  }

  // Known VPN wrapper scheme (e.g. astra://add?url=happ://add/...).
  return { url: inner, name: outerName, kind: 'sub' };
}

function isSafeImportScheme(link: string): boolean {
  const scheme = schemeOf(link);
  if (!scheme) return false;
  return scheme === 'http' || scheme === 'https' || SERVER_SCHEMES.has(scheme) || VPN_APP_SCHEMES.has(scheme);
}

function hasServerPayload(serverLink: string): boolean {
  const base = serverLink.split('#')[0] ?? '';
  const i = base.indexOf('://');
  if (i <= 0) return false;
  const body = base.slice(i + 3);
  return body.length > 0 && !/\s/.test(body);
}

function importPreview(link: string, kind: LinkKind): string {
  const scheme = schemeOf(link) ?? '';
  if (kind === 'server') {
    if (scheme === 'vmess') return 'vmess';
    const base = link.split('#')[0] ?? '';
    const body = base.slice(scheme.length + 3);
    if (scheme === 'ss' && !body.includes('@')) {
      // Legacy ss://BASE64(method:password@host:port) carries credentials before
      // any '@': decode only to extract the host, never show the raw base64 blob.
      const token = body.split(/[/?]/)[0] ?? '';
      const host = decodeLegacySsHost(token);
      return host ? `ss · ${host}` : 'ss';
    }
    const match = /^[a-z0-9+.-]+:\/\/(?:[^@\s]*@)?(\[[^\]]+\]|[^:/?#\s]+)/i.exec(base);
    const host = match?.[1];
    // Without '@' a dotless non-IPv6 authority is likely an opaque base64 payload.
    if (host && !body.includes('@') && !host.includes('.') && !host.startsWith('[')) {
      return scheme;
    }
    return host ? `${scheme} · ${host}` : scheme;
  }
  if (scheme === 'http' || scheme === 'https') {
    try {
      return new URL(link).hostname || link.slice(0, 40);
    } catch {
      return scheme;
    }
  }
  const inner = innerFromApp(link.slice(scheme.length + 3));
  if (inner) {
    const innerScheme = schemeOf(inner);
    if (innerScheme === 'http' || innerScheme === 'https') {
      try {
        const host = new URL(inner).hostname;
        if (host) return host;
      } catch {
        // Fall back to scheme label.
      }
    }
  }
  return `${scheme}://…`;
}

function decodeLegacySsHost(token: string): string | null {
  try {
    const bin = atob(token.replaceAll('-', '+').replaceAll('_', '/'));
    const decoded = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(bin, (c) => c.charCodeAt(0)));
    const at = decoded.lastIndexOf('@');
    if (at < 0) return null;
    const hostPort = decoded.slice(at + 1);
    const match = /^(\[[^\]]+\]|[^:/?#\s]+)/.exec(hostPort);
    return match?.[1] ?? null;
  } catch {
    return null;
  }
}

function isLocalOrPrivateHost(host: string): boolean {
  if (host.startsWith('[') && host.endsWith(']')) {
    const ip6 = host.slice(1, -1).toLowerCase();
    return (
      ip6 === '::' ||
      ip6 === '::1' ||
      ip6.startsWith('fe80:') ||
      ip6.startsWith('fc') ||
      ip6.startsWith('fd') ||
      /^::ffff:(?:7f[0-9a-f]{2}|a[0-9a-f]{2}|c0a8|ac1[0-9a-f]|a9fe|0+):[0-9a-f]{1,4}$/i.test(ip6)
    );
  }
  if (
    !host.includes('.') ||
    host === 'localhost' ||
    host.endsWith('.localhost') ||
    host.endsWith('.local') ||
    host.endsWith('.internal') ||
    host.endsWith('.lan') ||
    host.endsWith('.home.arpa')
  ) {
    return true;
  }
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (m) {
    const a = Number(m[1]);
    const b = Number(m[2]);
    if (a === 0 || a === 10 || a === 127) return true;
    if (a === 169 && b === 254) return true;
    if (a === 172 && b >= 16 && b <= 31) return true;
    if (a === 192 && b === 168) return true;
    if (a === 100 && b >= 64 && b <= 127) return true;
  }
  return false;
}

function decodePercentSafe(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

function isCommonWebHost(host: string): boolean {
  if (COMMON_WEB_HOSTS.has(host)) return true;
  for (const domain of COMMON_WEB_HOSTS) {
    if (host.endsWith(`.${domain}`)) return true;
  }
  return false;
}

function schemeOf(s: string): string | null {
  const i = s.indexOf('://');
  if (i <= 0) return null;
  const scheme = s.slice(0, i).toLowerCase();
  return /^[a-z][a-z0-9+.-]*$/.test(scheme) ? scheme : null;
}

function decodeFragName(frag: string): string {
  if (!frag) return '';
  let decoded = frag;
  try {
    decoded = decodeURIComponent(frag);
  } catch {
    // Keep malformed escape as-is.
  }
  return decoded.split('?')[0]!.trim();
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

function decodeInnerWithName(raw: string): { link: string; name: string } | null {
  const v = raw.trim();
  if (!v) return null;
  if (looksLikeLink(v)) return { link: v, name: '' };
  const hash = v.indexOf('#');
  const body = hash >= 0 ? v.slice(0, hash) : v;
  const fragName = hash >= 0 ? decodeFragName(v.slice(hash + 1)) : '';
  if (body.includes('%')) {
    try {
      const s = decodeURIComponent(body);
      if (looksLikeLink(s)) return { link: s, name: fragName };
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
      if (looksLikeLink(s)) return { link: s, name: fragName };
    } catch {
      // Not base64.
    }
  }
  return null;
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
