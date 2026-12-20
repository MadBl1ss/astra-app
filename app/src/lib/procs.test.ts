import assert from 'node:assert/strict';
import { test } from 'node:test';
import { matchesProcess, mergeProcesses } from './procs.ts';

test('mergeProcesses enriches with window titles, descriptions, icons and sorts windowed apps first', () => {
  const daemon = [
    { name: 'steam.exe', path: 'C:\\Program Files (x86)\\Steam\\steam.exe' },
    { name: 'chrome.exe', path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe' },
    { name: 'helper.exe', path: 'C:\\Tools\\helper.exe' },
  ];
  const enriched = {
    windows: [
      {
        name: 'chrome.exe',
        path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
        title: 'YouTube — Google Chrome',
      },
      {
        name: 'Telegram.exe',
        path: 'C:\\Users\\u\\AppData\\Roaming\\Telegram Desktop\\Telegram.exe',
        title: 'Telegram (3)',
      },
    ],
    meta: {
      'c:\\program files\\google\\chrome\\application\\chrome.exe': {
        icon: 'data:image/png;base64,AAA',
        description: 'Google Chrome',
      },
      'c:\\program files (x86)\\steam\\steam.exe': {
        icon: 'data:image/png;base64,BBB',
        description: 'Steam Client Bootstrapper',
      },
      'c:\\users\\u\\appdata\\roaming\\telegram desktop\\telegram.exe': {
        icon: 'data:image/png;base64,CCC',
        description: 'Telegram Desktop',
      },
    },
  };

  const merged = mergeProcesses(daemon, enriched);
  assert.equal(merged.length, 4);

  // Open windows come first (sorted alphabetically by label).
  assert.equal(merged[0]!.name, 'Telegram.exe');
  assert.equal(merged[0]!.label, 'Telegram (3)');
  assert.equal(merged[0]!.hasWindow, true);
  assert.equal(merged[0]!.icon, 'data:image/png;base64,CCC');

  assert.equal(merged[1]!.name, 'chrome.exe');
  assert.equal(merged[1]!.label, 'YouTube — Google Chrome');
  assert.equal(merged[1]!.hasWindow, true);

  // Background processes follow, using exe FileDescription when available.
  assert.equal(merged[2]!.name, 'helper.exe');
  assert.equal(merged[2]!.label, 'helper.exe');
  assert.equal(merged[2]!.hasWindow, false);
  assert.equal(merged[2]!.icon, null);

  assert.equal(merged[3]!.name, 'steam.exe');
  assert.equal(merged[3]!.label, 'Steam Client Bootstrapper');
  assert.equal(merged[3]!.hasWindow, false);
  assert.equal(merged[3]!.icon, 'data:image/png;base64,BBB');
});

test('mergeProcesses falls back cleanly when enrichment is null', () => {
  const merged = mergeProcesses(
    [
      { name: 'b.exe', path: 'C:\\b.exe' },
      { name: 'a.exe', path: 'C:\\a.exe' },
    ],
    null,
  );
  assert.deepEqual(
    merged.map((m) => ({ name: m.name, label: m.label, icon: m.icon })),
    [
      { name: 'a.exe', label: 'a.exe', icon: null },
      { name: 'b.exe', label: 'b.exe', icon: null },
    ],
  );
});

test('matchesProcess searches window title, description, exe name, and path', () => {
  const [chrome] = mergeProcesses(
    [{ name: 'chrome.exe', path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe' }],
    {
      windows: [
        {
          name: 'chrome.exe',
          path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
          title: 'Документация — Google Chrome',
        },
      ],
      meta: {
        'c:\\program files\\google\\chrome\\application\\chrome.exe': {
          icon: null,
          description: 'Google Chrome Browser',
        },
      },
    },
  );
  assert.ok(chrome);
  assert.equal(matchesProcess(chrome, 'документация'), true);
  assert.equal(matchesProcess(chrome, 'browser'), true);
  assert.equal(matchesProcess(chrome, 'chrome.exe'), true);
  assert.equal(matchesProcess(chrome, 'Program Files'), true);
  assert.equal(matchesProcess(chrome, 'discord'), false);
});
