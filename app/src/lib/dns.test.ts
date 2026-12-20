import assert from 'node:assert/strict';
import { test } from 'node:test';
import { dnsChoiceOf, isDnsPreset, validDnsServer, validateCustomDoh } from './dns.ts';

test('presets are recognized and classified', () => {
  for (const preset of ['cloudflare', 'google', 'quad9', 'adguard']) {
    assert.equal(isDnsPreset(preset), true);
    assert.equal(dnsChoiceOf(preset), preset);
    assert.equal(validDnsServer(preset), true);
  }
  assert.equal(isDnsPreset('https://dns.nextdns.io/a1b2c3'), false);
  assert.equal(dnsChoiceOf('https://dns.nextdns.io/a1b2c3'), 'custom');
});

test('validateCustomDoh accepts valid DoH URLs and rejects invalid ones', () => {
  for (const url of [
    'https://dns.google/dns-query',
    'https://dns.quad9.net',
    'https://dns.adguard-dns.com/dns-query',
    'https://dns.nextdns.io/a1b2c3',
    'https://doh.example.com:8443/custom/query',
    'https://1.1.1.2/dns-query',
    'https://[2606:4700:4700::1111]/dns-query',
  ]) {
    const res = validateCustomDoh(url);
    assert.deepEqual(res, { ok: true, value: url }, url);
    assert.equal(validDnsServer(url), true, url);
  }

  assert.deepEqual(validateCustomDoh('   '), { ok: false, reason: 'empty' });
  assert.deepEqual(validateCustomDoh('http://1.1.1.1/dns-query'), { ok: false, reason: 'scheme' });
  assert.deepEqual(validateCustomDoh('dns.google'), { ok: false, reason: 'scheme' });

  for (const bad of [
    'https://',
    'https://localhost/dns-query',
    'https://127.0.0.1/dns-query',
    'https://127.1/dns-query',
    'https://0177.0.0.1/dns-query',
    'https://0.0.0.0/dns-query',
    'https://[::1]/dns-query',
    'https://[::ffff:127.0.0.1]/dns-query',
    'https://[::ffff:0.0.0.0]/dns-query',
    'https://user:pass@dns.example.com/dns-query',
    'https://dns.example.com/dns-query?foo=1',
    'https://dns.example.com/dns-query?',
    'https://dns.example.com/dns-query#frag',
    'https://dns.example.com/dns-query#',
    'https://dns.example.com\\dns-query',
    'https://dns.example.com:0/dns-query',
    'https://dns.example.com:70000/dns-query',
    'https://bad host/dns-query',
    'https://-bad.example.com/dns-query',
  ]) {
    assert.equal(validateCustomDoh(bad).ok, false, bad);
    assert.equal(validDnsServer(bad), false, bad);
  }
});
