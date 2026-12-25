// Run with `pnpm test`. Every address here is made up.

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { detectClipboardLink, linkFingerprint, linkKind, parseAstraDeepLink, unwrapServerLink } from './sublink.ts';
import { unwrapSubLink } from './transport/mocklinks.ts';

const SUB = 'https://panel.example.com/sub/abc123';
const b64 = (s: string): string => Buffer.from(s).toString('base64');
const enc = encodeURIComponent;

test('a server link goes to subs.addLink, any other link to subs.add', () => {
  const srv = 'vless://id@vpn.example.com:443?security=tls#🇩🇪 Germany 1';
  assert.equal(linkKind('vless://id@vpn.example.com:443#DE'), 'server');
  assert.equal(linkKind(srv), 'server');
  assert.equal(linkKind('\uFEFF\u200B' + srv), 'server');
  assert.equal(linkKind('happ://add/' + srv), 'server');
  assert.equal(linkKind('incy://add/' + srv), 'server');
  assert.equal(linkKind('incy://import/' + b64(srv)), 'server');
  assert.equal(linkKind('https://panel.example.com/redirect?link=' + enc('happ://add/' + srv)), 'server');
  assert.equal(unwrapServerLink('happ://add/' + srv), srv);
  assert.equal(linkKind('  HY2://pw@vpn.example.com:443 '), 'server');
  assert.equal(linkKind('vmess://' + b64('{"add":"v.example.com","port":"443","id":"uuid"}')), 'server');
  assert.equal(linkKind('happ://add/vmess://' + b64('{"add":"v.example.com","port":"443","id":"uuid"}')), 'server');
  assert.equal(linkKind('socks5://user:pass@s.example.com:1080#Socks'), 'server');
  assert.equal(linkKind('socks://' + b64('user:pass') + '@s.example.com:1080#Socks'), 'server');
  assert.equal(linkKind('wireguard://privkey@wg.example.com:51820?publickey=pub&address=10.0.0.2/32#WG'), 'server');
  assert.equal(linkKind('wg://privkey@wg.example.com:51820?publickey=pub&address=10.0.0.2/32#WG'), 'server');
  assert.equal(linkKind('tuic://uuid:pass@t.example.com:443?sni=t.example.com#TUIC'), 'server');
  assert.equal(linkKind('anytls://pass@a.example.com:443?sni=a.example.com#AnyTLS'), 'server');
  assert.equal(
    unwrapServerLink('https://panel.example.com/redirect?link=happ://add/vless://id@vpn.example.com:443#DE 1'),
    'vless://id@vpn.example.com:443#DE%201',
  );
  assert.equal(
    unwrapServerLink('incy://import/' + b64('vless://id@vpn.example.com:443') + '#MySrv'),
    'vless://id@vpn.example.com:443#MySrv',
  );
  assert.equal(
    unwrapServerLink('v2rayng://import?url=' + enc('vless://id@vpn.example.com:443') + '#OuterName'),
    'vless://id@vpn.example.com:443#OuterName',
  );
  assert.equal(
    unwrapServerLink('https://panel.example.com/redirect?link=' + enc('incy://import/' + b64('vless://id@vpn.example.com:443')) + '#Nested'),
    'vless://id@vpn.example.com:443#Nested',
  );
  assert.deepEqual(unwrapSubLink('happ://add/' + SUB + '%23EncodedName'), { ok: true, url: SUB, name: 'EncodedName' });
  assert.equal(linkKind(SUB), 'sub');
  assert.equal(linkKind('happ://add/' + SUB), 'sub');
  assert.equal(linkKind('happ://crypt5/QUJDREVG'), 'sub');
  assert.equal(linkKind('https://panel.example.com/redirect?link=happ://add/' + SUB), 'sub');
  assert.equal(linkKind('sub://' + b64(SUB)), 'sub');
  assert.equal(linkKind(''), null);
  assert.equal(linkKind('привет'), null);
  assert.equal(linkKind('panel.example.com/sub/abc123'), null);
});

test('the mock unwraps what the daemon unwraps', () => {
  const cases: [string, string, string][] = [
    [SUB, SUB, ''],
    [SUB + '#Мой', SUB + '#Мой', ''],
    ['https://panel.example.com/redirect?link=happ://add/' + SUB, SUB, ''],
    ['https://panel.example.com/redirect?link=' + enc('happ://add/' + SUB), SUB, ''],
    ['https://panel.example.com/redirect?link=' + b64('happ://add/' + SUB), SUB, ''],
    ['happ://add/' + SUB, SUB, ''],
    ['happ://add/https://panel.example.com/sub?token=a&b=c', 'https://panel.example.com/sub?token=a&b=c', ''],
    ['v2raytun://import/' + SUB, SUB, ''],
    ['hiddify://import/' + SUB + '#%D0%9C%D0%BE%D0%B9%20VPN', SUB, 'Мой VPN'],
    ['streisand://import/' + SUB + '#Мой', SUB, 'Мой'],
    ['incy://add/' + SUB, SUB, ''],
    ['incy://import/' + b64(SUB), SUB, ''],
    ['sing-box://import-remote-profile?url=' + enc(SUB) + '#Мой', SUB, 'Мой'],
    ['clash://install-config?url=' + enc(SUB) + '&name=Provider', SUB, 'Provider'],
    ['v2rayng://install-sub/?url=' + enc(SUB + '#Мой'), SUB, 'Мой'],
    ['sub://' + b64(SUB) + '#Мой', SUB, 'Мой'],
    ['https://panel.example.com/r?link=' + enc('hiddify://import/happ://add/sub://' + b64(SUB)), SUB, ''],
    ['astra://add?url=' + enc(SUB) + '&name=Мой', SUB, 'Мой'],
    ['astra://import?url=' + enc(SUB), SUB, ''],
    ['astra://add/' + SUB, SUB, ''],
    ['astra://' + SUB, SUB, ''],
  ];
  for (const [input, url, name] of cases) {
    assert.deepEqual(unwrapSubLink(input), { ok: true, url, name }, input);
  }
});

test('the mock refuses what the daemon refuses', () => {
  assert.deepEqual(unwrapSubLink('happ://crypt5/QUJDREVG'), { ok: false, why: 'encrypted', app: 'Happ' });
  assert.deepEqual(unwrapSubLink('incy://crypt1/QUJDREVG'), { ok: false, why: 'encrypted', app: 'INCY' });
  assert.deepEqual(unwrapSubLink('https://panel.example.com/redirect?link=happ://crypt4/QUJD'), {
    ok: false,
    why: 'encrypted',
    app: 'Happ',
  });
  assert.deepEqual(unwrapSubLink('happ://routing/onadd/' + b64('{}')), { ok: false, why: 'routing', app: 'Happ' });
  assert.deepEqual(unwrapSubLink('happ://add/vless://id@vpn.example.com:443'), { ok: false, why: 'server' });
  assert.deepEqual(unwrapSubLink('happ://add/hello'), { ok: false, why: 'noSub' });
  assert.deepEqual(unwrapSubLink('incy://connect'), { ok: false, why: 'noSub' });
  assert.deepEqual(unwrapSubLink('привет'), { ok: false, why: 'notLink' });
  assert.deepEqual(unwrapSubLink('https://'), { ok: false, why: 'notLink' });
  const fiveDeep =
    'https://a.example.com/r?link=' + enc('clash://install-config?url=' + enc('hiddify://import/happ://add/sub://' + b64(SUB)));
  assert.deepEqual(unwrapSubLink(fiveDeep), { ok: false, why: 'noSub' });
});

test('parseAstraDeepLink handles query, path, direct and encoded forms', () => {
  const srv = 'vless://11111111-1111-4111-8111-111111111111@de.example.com:443?security=tls#Germany';
  const subQuery = 'https://panel.example.com/sub?token=a&b=c';

  assert.deepEqual(parseAstraDeepLink('astra://add?url=' + enc(subQuery) + '&name=My%20VPN'), {
    url: subQuery,
    name: 'My VPN',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://import?url=' + enc(SUB)), {
    url: SUB,
    name: '',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add/' + SUB), {
    url: SUB,
    name: '',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add/' + SUB + '#%D0%9C%D0%BE%D0%B9%20VPN'), {
    url: SUB,
    name: 'Мой VPN',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add/' + SUB + '%23%D0%9C%D0%BE%D0%B9%20VPN'), {
    url: SUB,
    name: 'Мой VPN',
    kind: 'sub',
  });
  const backup = 'https://backup.example.com/sub/abc123';
  assert.deepEqual(
    parseAstraDeepLink('astra://add?url=' + enc(SUB + '#Мой VPN?fallback-url=' + backup)),
    {
      url: SUB + '#Мой VPN?fallback-url=' + backup,
      name: 'Мой VPN',
      kind: 'sub',
    },
  );
  assert.deepEqual(unwrapSubLink(SUB + '#Мой VPN?fallback-url=' + backup), {
    ok: true,
    url: SUB,
    name: 'Мой VPN',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add/' + enc(SUB)), {
    url: SUB,
    name: '',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://' + SUB), {
    url: SUB,
    name: '',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add/' + srv), {
    url: srv,
    name: '',
    kind: 'server',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add?url=' + enc(srv)), {
    url: srv,
    name: '',
    kind: 'server',
  });
  assert.deepEqual(parseAstraDeepLink('astra://' + srv), {
    url: srv,
    name: '',
    kind: 'server',
  });
  assert.deepEqual(parseAstraDeepLink('astra://add?url=' + enc('happ://add/' + SUB)), {
    url: 'happ://add/' + SUB,
    name: '',
    kind: 'sub',
  });
  assert.deepEqual(parseAstraDeepLink('ASTRA://add/' + b64(SUB)), {
    url: SUB,
    name: '',
    kind: 'sub',
  });

  // Control/empty or unsafe schemes are ignored.
  assert.equal(parseAstraDeepLink('astra://'), null);
  assert.equal(parseAstraDeepLink('astra://open'), null);
  assert.equal(parseAstraDeepLink('astra://add?url=javascript%3Aalert(1)'), null);
  assert.equal(parseAstraDeepLink('astra://add?url=file%3A%2F%2F%2FC%3A%2FWindows%2Fwin.ini'), null);
  assert.equal(parseAstraDeepLink('https://example.com'), null);
});

test('detectClipboardLink recognizes valid VPN links and ignores noisy web URLs', () => {
  const srv = 'vless://id@de.example.com:443?security=tls#DE';

  const gotSub = detectClipboardLink(SUB);
  assert.ok(gotSub);
  assert.equal(gotSub.kind, 'sub');
  assert.equal(gotSub.url, SUB);
  assert.equal(gotSub.preview, 'panel.example.com');
  assert.equal(gotSub.key, linkFingerprint(SUB));

  const gotHapp = detectClipboardLink('happ://add/' + SUB);
  assert.ok(gotHapp);
  assert.equal(gotHapp.kind, 'sub');
  assert.equal(gotHapp.preview, 'panel.example.com');

  const gotTun = detectClipboardLink('v2raytun://import/' + SUB);
  assert.ok(gotTun);
  assert.equal(gotTun.kind, 'sub');

  const gotHiddify = detectClipboardLink('hiddify://import/' + SUB);
  assert.ok(gotHiddify);
  assert.equal(gotHiddify.kind, 'sub');

  const gotAstra = detectClipboardLink('astra://add?url=' + enc(SUB) + '&name=Work');
  assert.ok(gotAstra);
  assert.equal(gotAstra.url, SUB);
  assert.equal(gotAstra.name, 'Work');
  assert.equal(gotAstra.kind, 'sub');

  const gotServer = detectClipboardLink(srv);
  assert.ok(gotServer);
  assert.equal(gotServer.kind, 'server');
  assert.equal(gotServer.preview, 'vless · de.example.com');

  // Legacy ss://BASE64(method:password@host:port) must never expose credentials in preview.
  const secretPass = 'super-secret-pass-999';
  const legacySs = 'ss://' + b64(`aes-256-gcm:${secretPass}@ss.example.com:8388`) + '#SS';
  const gotLegacySs = detectClipboardLink(legacySs);
  assert.ok(gotLegacySs);
  assert.equal(gotLegacySs.kind, 'server');
  assert.equal(gotLegacySs.preview, 'ss · ss.example.com');
  assert.equal(gotLegacySs.preview.includes(secretPass), false);
  const opaqueSs = 'ss://' + b64('not-an-at-token-secret') + '#Bad';
  const gotOpaqueSs = detectClipboardLink(opaqueSs);
  assert.ok(gotOpaqueSs);
  assert.equal(gotOpaqueSs.preview, 'ss');

  // Ordinary websites (known and arbitrary unknown domains), homepages, private/LAN hosts,
  // DoH URLs, encrypted app links, files, OAuth redirects, and plain text do not trigger hints.
  assert.equal(detectClipboardLink('https://www.youtube.com/watch?v=dQw4w9WgXcQ'), null);
  assert.equal(detectClipboardLink('https://github.com/MadBl1ss/astra-app'), null);
  assert.equal(detectClipboardLink('https://notion.so/workspace/page'), null);
  assert.equal(detectClipboardLink('https://www.figma.com/file/abc123'), null);
  assert.equal(detectClipboardLink('https://rutracker.org/forum/viewtopic.php?t=6543210'), null);
  assert.equal(detectClipboardLink('https://some-tracker.org/forum/viewtopic.php?t=6543210'), null);
  assert.equal(detectClipboardLink('https://random-forum.ru/topic/12345'), null);
  assert.equal(detectClipboardLink('https://random-news.org/articles/2026/12/headline'), null);
  assert.equal(detectClipboardLink('https://random-shop.ru/catalog/item-12345'), null);
  assert.equal(detectClipboardLink('https://random-blog.com/subscribe'), null);
  assert.equal(detectClipboardLink('https://random-blog.com/subscribe?utm_source=x'), null);
  assert.equal(detectClipboardLink('https://random-saas.com/subscriptions/pricing'), null);
  assert.equal(detectClipboardLink('https://random-saas.com/sub/billing'), null);
  assert.equal(detectClipboardLink('https://nordvpn.com/pricing'), null);
  assert.equal(detectClipboardLink('https://nordvpn.com/blog/what-is-vpn'), null);
  assert.equal(detectClipboardLink('https://auth.example.com/login?redirect=https://app.example.com/dashboard'), null);
  assert.equal(detectClipboardLink('https://panel.example.com/redirect?link=happ://crypt5/QUJD'), null);
  assert.equal(detectClipboardLink('https://short.example.com/aB3dE5'), null);
  assert.equal(detectClipboardLink('https://wiki.example.com/clash/barbarians'), null);
  assert.equal(detectClipboardLink('https://panel.example.com/'), null);
  assert.equal(detectClipboardLink('https://cdn.example.com/photo.png'), null);
  assert.equal(detectClipboardLink('http://127.0.0.1:1420/?mock=ok'), null);
  assert.equal(detectClipboardLink('http://127.0.0.2:3000/api'), null);
  assert.equal(detectClipboardLink('http://192.168.1.1/admin'), null);
  assert.equal(detectClipboardLink('http://10.0.0.1/status'), null);
  assert.equal(detectClipboardLink('https://[::1]:8443/panel'), null);
  assert.equal(detectClipboardLink('https://dns.adguard-dns.com/dns-query'), null);
  assert.equal(detectClipboardLink('https://dns.nextdns.io/a1b2c3'), null);
  assert.equal(detectClipboardLink('https://doh.example.com/dns-query'), null);
  assert.equal(detectClipboardLink('happ://crypt5/QUJDREVG'), null);
  assert.equal(detectClipboardLink('happ://crypt'), null);
  assert.equal(detectClipboardLink('happ://routing/onadd/' + b64('{}')), null);
  assert.equal(detectClipboardLink('просто текст'), null);
  assert.equal(detectClipboardLink(SUB + '\n' + SUB), null);

  // Common real-world VPN subscription URL patterns still trigger gentle hints.
  assert.equal(detectClipboardLink('https://panel.example.com/sub/eyJhbGciOiJIUzI1NiJ9')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/sub?token=abc123')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/api/v1/client/subscribe?token=a1b2c3d4e5f67890')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/subscribe/a1b2c3d4e5f67890')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://sub.provider.example/aBcDeFgH1234')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://sub.provider.example/my_account')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://sub.provider.example/login'), null);
  assert.equal(detectClipboardLink('https://myvpn.example/550e8400-e29b-41d4-a716-446655440000')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/link/aBcDeFg123?sub=3')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/x8k2/550e8400-e29b-41d4-a716-446655440000/all.txt')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://stealth.example/k9M2pQ7xR4wN8vL3')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://stealth.example/s/k9M2pQ7xR4wN8vL3')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://stealth.example/7f3b9a2c4e1d8f0a6b5c3e2d1a9f8b7c')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://stealth.example/550e8400-e29b-41d4-a716-446655440000')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://stealth.example/abc#MyVPN?fallback-url=https://backup.example/abc')?.kind, 'sub');
  assert.equal(detectClipboardLink('https://panel.example.com/redirect?link=happ://add/' + SUB)?.kind, 'sub');
});
