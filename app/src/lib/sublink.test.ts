// Run with `pnpm test`. Every address here is made up.

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { linkKind, unwrapServerLink } from './sublink.ts';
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
