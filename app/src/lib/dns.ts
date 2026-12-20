// Validation and presets for the encrypted DNS-over-HTTPS (DoH) server routed
// through the VPN (dns-proxy). Mirrors core/proto/dns.go.

export const DNS_PRESETS = ['cloudflare', 'google', 'quad9', 'adguard'] as const;
export type DnsPreset = (typeof DNS_PRESETS)[number];
export type DnsChoice = DnsPreset | 'custom';

export type DnsValidationError = 'empty' | 'scheme' | 'invalid';

export type CustomDohResult = { ok: true; value: string } | { ok: false; reason: DnsValidationError };

const MAX_LEN = 512;

export function isDnsPreset(value: string): value is DnsPreset {
  return (DNS_PRESETS as readonly string[]).includes(value);
}

export function dnsChoiceOf(value: string): DnsChoice {
  return isDnsPreset(value) ? value : 'custom';
}

export function validateCustomDoh(raw: string): CustomDohResult {
  const v = raw.trim();
  if (!v) return { ok: false, reason: 'empty' };
  if (v.length > MAX_LEN) return { ok: false, reason: 'invalid' };
  if (!/^https:\/\//i.test(v)) return { ok: false, reason: 'scheme' };
  for (let i = 0; i < v.length; i++) {
    const code = v.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) return { ok: false, reason: 'invalid' };
  }
  let u: URL;
  try {
    u = new URL(v);
  } catch {
    return { ok: false, reason: 'invalid' };
  }
  if (u.protocol !== 'https:') return { ok: false, reason: 'scheme' };
  if (u.username || u.password || u.search || v.includes('?') || u.hash || v.includes('#') || v.includes('\\')) {
    return { ok: false, reason: 'invalid' };
  }

  const host = u.hostname;
  if (!host) return { ok: false, reason: 'invalid' };
  if (host.startsWith('[') && host.endsWith(']')) {
    const ip6 = host.slice(1, -1).toLowerCase();
    if (!validIpv6(ip6) || isLoopbackOrUnspecifiedV6(ip6)) return { ok: false, reason: 'invalid' };
  } else if (isIpv4(host)) {
    if (host.startsWith('127.') || host === '0.0.0.0') return { ok: false, reason: 'invalid' };
  } else if (!validHostname(host)) {
    return { ok: false, reason: 'invalid' };
  }

  // Reject explicit port 0 (URL parser rejects >65535 automatically).
  const authority = v.slice('https://'.length).split('/')[0] ?? '';
  const portMatch = authority.startsWith('[') ? /\]:(\d+)$/.exec(authority) : /:(\d+)$/.exec(authority);
  if (portMatch) {
    const p = Number(portMatch[1]);
    if (!Number.isInteger(p) || p < 1 || p > 65535) return { ok: false, reason: 'invalid' };
  }

  return { ok: true, value: v };
}

export function validDnsServer(value: string): boolean {
  if (isDnsPreset(value)) return true;
  if (value !== value.trim()) return false;
  return validateCustomDoh(value).ok;
}

function isIpv4(host: string): boolean {
  const parts = host.split('.');
  if (parts.length !== 4) return false;
  return parts.every((p) => /^\d+$/.test(p) && Number(p) <= 255);
}

function validIpv6(ip: string): boolean {
  return /^[0-9a-f:]+$/i.test(ip) && ip.includes(':');
}

function isLoopbackOrUnspecifiedV6(ip: string): boolean {
  const clean = ip.replace(/^0+/, '');
  if (ip === '::' || ip === '::1' || clean === ':1' || /^0(:0)*$/.test(ip)) return true;
  // IPv4-mapped IPv6 loopback (127.0.0.0/8 -> ::ffff:7f00:0..7fff:ffff) and unspecified (0.0.0.0).
  return /^::ffff:(?:7f[0-9a-f]{2}:[0-9a-f]{1,4}|0+:0+|127\..+|0\.0\.0\.0)$/i.test(ip);
}

function validHostname(host: string): boolean {
  if (host.length > 253 || !host.includes('.')) return false;
  if (host.startsWith('.') || host.endsWith('.')) return false;
  const labels = host.split('.');
  const tld = labels[labels.length - 1] ?? '';
  if (/^\d+$/.test(tld)) return false;
  return labels.every(
    (label) =>
      label.length > 0 &&
      label.length <= 63 &&
      !label.startsWith('-') &&
      !label.endsWith('-') &&
      /^[a-z0-9-]+$/i.test(label),
  );
}
