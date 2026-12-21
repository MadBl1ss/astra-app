<script lang="ts">
  import { untrack } from 'svelte';
  import { version as APP_VERSION } from '../../../package.json';
  import Button from '../components/Button.svelte';
  import Field from '../components/Field.svelte';
  import HomeVisualPicker from '../components/HomeVisualPicker.svelte';
  import Icon from '../components/Icon.svelte';
  import Popcard from '../components/Popcard.svelte';
  import Segments from '../components/Segments.svelte';
  import Select, { type SelectItem } from '../components/Select.svelte';
  import SettingRow from '../components/SettingRow.svelte';
  import Switch from '../components/Switch.svelte';
  import { clock } from '../format';
  import { dnsChoiceOf, isDnsPreset, validateCustomDoh, type DnsChoice } from '../dns';
  import { CITIES, cityOf } from '../globe/cities';
  import { ru } from '../i18n/ru';
  import { prefs, type HomeVisual, type TagLook } from '../prefs.svelte';
  import type { EngineVersion, Settings, State } from '../proto';
  import { fileName, report } from '../report.svelte';
  import { daemon } from '../store.svelte';
  import { theme, type ThemeChoice } from '../theme.svelte';
  import { toasts } from '../toasts.svelte';
  import { inWindow } from '../transport';
  import { updates as appUpdates } from '../update.svelte';
  import { guardLook } from '../guard';
  import { flagOfCode } from '../view';
  import DiagDialog from './DiagDialog.svelte';
  import ProtectedDnsDialog from './ProtectedDnsDialog.svelte';

  let { state: s }: { state: State } = $props();

  const t = ru.settings;

  // A change shows at once; the daemon's State confirms it a moment later.
  // Until then the new value is held here, so a switch does not jump back
  // and forth. A refusal drops it and puts the reason under the row.
  let pending = $state<Partial<Settings>>({});
  let errors = $state<Partial<Record<keyof Settings, string>>>({});
  const shown = $derived<Settings>({ ...s.settings, ...pending });

  $effect(() => {
    const confirmed = Object.keys(pending).filter(
      (k) => s.settings[k as keyof Settings] === pending[k as keyof Settings],
    );
    if (confirmed.length === 0) return;
    const next = { ...pending };
    for (const k of confirmed) delete next[k as keyof Settings];
    pending = next;
  });

  async function set<K extends keyof Settings>(key: K, value: Settings[K]): Promise<void> {
    pending = { ...pending, [key]: value };
    errors = { ...errors, [key]: undefined };
    try {
      await daemon.call('settings.set', { patch: { [key]: value } });
      // Accepted but unchanged by the daemon's own cleaning: let go later.
      setTimeout(() => forget(key, value), 2000);
    } catch (err) {
      forget(key, value);
      errors = { ...errors, [key]: (err as Error).message };
    }
  }

  function forget<K extends keyof Settings>(key: K, value: Settings[K]): void {
    if (pending[key] !== value) return;
    const next = { ...pending };
    delete next[key];
    pending = next;
  }

  // ---- the local proxy: a switch and a port ----

  const DEFAULT_PORT = 10808;
  let lastPort = $state(DEFAULT_PORT);
  let portText = $state('');
  let portError = $state<string | null>(null);
  // A number, so that the field is refilled only when the port itself
  // changes, not with every State that brings new traffic figures.
  const port = $derived(shown.localProxyPort);
  $effect(() => {
    if (port > 0) lastPort = port;
  });
  $effect(() => {
    portText = String(port > 0 ? port : untrack(() => lastPort));
  });

  function applyPort(): void {
    const port = Number(portText.trim());
    if (!Number.isInteger(port) || port < 1024 || port > 65535) {
      portError = t.portBad;
      return;
    }
    portError = null;
    if (port !== shown.localProxyPort) void set('localProxyPort', port);
  }

  // ---- the window's own settings ----

  const themes: readonly { value: ThemeChoice; label: string }[] = [
    { value: 'dark', label: t.themeDark },
    { value: 'light', label: t.themeLight },
  ];

  const tagLooks: readonly { value: TagLook; label: string }[] = [
    { value: 'off', label: t.tagsOff },
    { value: 'mono', label: t.tagsMono },
    { value: 'color', label: t.tagsColor },
  ];

  function pickHomeVisual(visual: HomeVisual): void {
    prefs.setHomeVisual(visual);
    if (visual !== 'globe' && shown.detectPlace) void set('detectPlace', false);
  }

  let trayAtLogin = $state<boolean | null>(null);
  let trayError = $state<string | null>(null);
  let unloadInTray = $state<boolean | null>(null);
  let unloadError = $state<string | null>(null);
  $effect(() => {
    if (!inWindow) return;
    void import('@tauri-apps/plugin-autostart').then(async ({ isEnabled }) => {
      trayAtLogin = await isEnabled();
    });
    void import('@tauri-apps/api/core').then(async ({ invoke }) => {
      const saved = await invoke<{ unloadInTray: boolean }>('shell_prefs_get').catch(() => null);
      unloadInTray = saved?.unloadInTray ?? true;
    });
  });

  async function setTrayAtLogin(on: boolean): Promise<void> {
    trayError = null;
    const before = trayAtLogin;
    trayAtLogin = on;
    try {
      const { enable, disable } = await import('@tauri-apps/plugin-autostart');
      await (on ? enable() : disable());
    } catch (err) {
      trayAtLogin = before;
      trayError = String(err);
    }
  }

  async function setUnloadInTray(on: boolean): Promise<void> {
    unloadError = null;
    const before = unloadInTray;
    unloadInTray = on;
    try {
      const { invoke } = await import('@tauri-apps/api/core');
      const saved = await invoke<{ unloadInTray: boolean }>('shell_prefs_set', {
        patch: { unloadInTray: on },
      });
      unloadInTray = saved.unloadInTray;
    } catch (err) {
      unloadInTray = before;
      unloadError = String(err);
    }
  }

  // ---- about ----

  // The window looks for updates by itself; the button looks now, and what
  // it found stays under it.
  const updateNote = $derived.by(() => {
    if (!appUpdates.attached) return t.updatesOff;
    if (appUpdates.available) return t.updatesFound(appUpdates.available.version);
    if (appUpdates.lastCheck && !appUpdates.lastCheck.error) return t.updatesLatest(clock(new Date(appUpdates.lastCheck.at).toISOString()));
    return t.updatesNote;
  });
  const updateError = $derived(appUpdates.lastCheck?.error ?? null);

  let engines = $state<EngineVersion[] | null>(null);
  $effect(() => {
    void daemon
      .call('engine.versions')
      .then((r) => (engines = r.engines))
      .catch(() => (engines = []));
  });

  const notify = [
    { value: 'all', label: t.notifyAll },
    { value: 'important', label: t.notifyImportant },
    { value: 'silent', label: t.notifySilent },
  ] as const;

  const ipv6 = [
    { value: 'tunnel', label: t.ipv6Tunnel },
    { value: 'block', label: t.ipv6Block },
  ] as const;

  const smartDns = [
    { value: 'split', label: t.smartDnsSplit },
    { value: 'protected', label: t.smartDnsProtected },
  ] as const;
  const dnsSummary = `${t.smartDnsIntro} ${t.smartDnsSplit}. ${t.smartDnsDefault}. ${t.smartDnsSplitInfo} ${t.smartDnsProtected}. ${t.smartDnsProtectedInfo}`;
  let protectedDnsNotice = $state(false);

  function pickSmartDns(mode: Settings['smartDns']): void {
    if (mode === shown.smartDns) return;
    void set('smartDns', mode);
    if (mode === 'protected') protectedDnsNotice = true;
  }

  // ---- encrypted DoH server (dns-proxy) ----

  const dnsOptions = [
    { value: 'cloudflare', label: t.dnsPresets.cloudflare },
    { value: 'google', label: t.dnsPresets.google },
    { value: 'quad9', label: t.dnsPresets.quad9 },
    { value: 'adguard', label: t.dnsPresets.adguard },
    { value: 'custom', label: t.dnsPresets.custom },
  ] as const;

  let customDnsOpen = $state(false);
  let lastCustomDns = $state('');
  let customDnsText = $state('');
  let customDnsError = $state<string | null>(null);

  const dnsServerValue = $derived(shown.dnsServer);
  const dnsChoice = $derived<DnsChoice>(customDnsOpen ? 'custom' : dnsChoiceOf(dnsServerValue));
  const customDnsDirty = $derived(
    customDnsText.trim() !== '' && customDnsText.trim() !== (isDnsPreset(dnsServerValue) ? '' : dnsServerValue),
  );

  $effect(() => {
    if (!isDnsPreset(dnsServerValue)) {
      lastCustomDns = dnsServerValue;
      customDnsText = dnsServerValue;
      customDnsOpen = true;
    }
  });

  function pickDnsChoice(choice: DnsChoice): void {
    customDnsError = null;
    if (choice === 'custom') {
      customDnsOpen = true;
      if (!customDnsText) customDnsText = lastCustomDns;
      return;
    }
    customDnsOpen = false;
    if (choice !== shown.dnsServer) void set('dnsServer', choice);
  }

  function applyCustomDns(): void {
    const res = validateCustomDoh(customDnsText);
    if (!res.ok) {
      customDnsError = t.dnsCustomErrors[res.reason];
      return;
    }
    customDnsError = null;
    customDnsText = res.value;
    lastCustomDns = res.value;
    if (res.value !== shown.dnsServer) void set('dnsServer', res.value);
  }

  const updates = [
    { value: 'off', label: t.autoUpdateOff },
    { value: '6h', label: t.autoUpdate6 },
    { value: '12h', label: t.autoUpdate12 },
    { value: '24h', label: t.autoUpdate24 },
  ] as const;

  // ---- the near end of the globe's beam ----

  const cityItems: SelectItem[] = CITIES.map((c) => ({ value: c.id, label: c.name, flag: flagOfCode(c.country) }));
  const chosenCity = $derived(s.place?.source === 'manual' ? (cityOf(s.place)?.id ?? null) : null);
  const placeNote = $derived(
    !s.place ? t.placeNone : s.place.source === 'manual' ? t.placeManual(s.place.city) : t.placeIp(s.place.city, shown.detectPlace),
  );
  let placeBusy = $state(false);
  let placeError = $state<string | null>(null);

  async function pickCity(id: string): Promise<void> {
    const c = CITIES.find((x) => x.id === id);
    if (!c) return;
    placeError = null;
    try {
      await daemon.call('place.set', { lat: c.lat, lon: c.lon, city: c.name, country: c.country });
    } catch (err) {
      placeError = (err as Error).message;
    }
  }

  async function detectPlace(): Promise<void> {
    placeBusy = true;
    placeError = null;
    try {
      await daemon.call('place.detect');
    } catch (err) {
      placeError = (err as Error).message;
    } finally {
      placeBusy = false;
    }
  }

  // ---- toasts: Strelka's own or the system's ----

  const systemNote = $derived(
    toasts.ownWindow === null ? t.systemToastsBrowser : toasts.ownWindow ? t.systemToastsNote : t.systemToastsForced,
  );

  let checking = $state(false);

  const guard = $derived(guardLook(s));
  const restartable = $derived(s.vpn.phase === 'on' || s.vpn.phase === 'recovering' || s.vpn.phase === 'failed');
</script>

<div class="settings">
  <h1>{ru.nav.settings}</h1>

  <section>
    <h2>{t.start}</h2>
    <div class="card">
      <SettingRow label={t.startOnBoot} note={t.startOnBootNote} error={errors.startOnBoot}>
        {#snippet children()}
          <Switch size="sm" label={t.startOnBoot} checked={shown.startOnBoot} onchange={(on) => set('startOnBoot', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow
        label={t.trayAtLogin}
        note={inWindow ? t.trayAtLoginNote : t.trayAtLoginBrowser}
        error={trayError}
      >
        {#snippet children()}
          <Switch
            size="sm"
            label={t.trayAtLogin}
            checked={trayAtLogin ?? false}
            disabled={!inWindow || trayAtLogin === null}
            onchange={(on) => setTrayAtLogin(on)}
          />
        {/snippet}
      </SettingRow>
      <SettingRow
        label={t.unloadInTray}
        note={inWindow ? (unloadInTray === false ? t.unloadInTrayOffNote : t.unloadInTrayNote) : t.unloadInTrayBrowser}
        error={unloadError}
      >
        {#snippet children()}
          <Switch
            size="sm"
            label={t.unloadInTray}
            checked={unloadInTray ?? false}
            disabled={!inWindow || unloadInTray === null}
            onchange={(on) => setUnloadInTray(on)}
          />
        {/snippet}
      </SettingRow>
    </div>
  </section>

  <section>
    <h2>{t.notify}</h2>
    <div class="card">
      <SettingRow label={t.notifyLevel} note={t.notifyNote[shown.notify]} error={errors.notify}>
        {#snippet children()}
          <div class="seg3">
            <Segments options={notify} value={shown.notify} label={t.notifyLevel} onchange={(v) => set('notify', v)} />
          </div>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.subWarnings} note={t.subWarningsNote} error={errors.subWarnings}>
        {#snippet children()}
          <Switch size="sm" label={t.subWarnings} checked={shown.subWarnings} onchange={(on) => set('subWarnings', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow
        label={t.serverWarnings}
        note={shown.subWarnings && shown.serverWarnings ? t.serverWarningsNote : `${t.serverWarningsNote} ${t.warningsOff}`}
        error={errors.serverWarnings}
      >
        {#snippet children()}
          <Switch size="sm" label={t.serverWarnings} checked={shown.serverWarnings} onchange={(on) => set('serverWarnings', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow label={t.quietFullscreen} note={t.quietFullscreenNote} error={errors.quietFullscreen}>
        {#snippet children()}
          <Switch
            size="sm"
            label={t.quietFullscreen}
            checked={shown.quietFullscreen}
            onchange={(on) => set('quietFullscreen', on)}
          />
        {/snippet}
      </SettingRow>
      <SettingRow label={t.systemToasts} note={systemNote}>
        {#snippet children()}
          <Switch
            size="sm"
            label={t.systemToasts}
            checked={toasts.ownWindow === false || toasts.systemPref}
            disabled={!toasts.ownWindow}
            onchange={(on) => toasts.setSystemPref(on)}
          />
        {/snippet}
      </SettingRow>
    </div>
  </section>

  <section>
    <h2>{t.protect}</h2>
    <div class="card">
      <SettingRow
        label={t.guard}
        note={`${ru.quick.guardStatus[guard]}. ${t.guardNote}`}
        warn={guard === 'not_ready' ? ru.quick.guardNotReadyHint : null}
        error={errors.guard}
      >
        {#snippet children()}
          <Switch size="sm" label={ru.quick.guardSwitch} checked={shown.guard} onchange={(on) => set('guard', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow label={t.allowLan} note={t.allowLanNote} error={errors.allowLan}>
        {#snippet children()}
          <Switch size="sm" label={t.allowLan} checked={shown.allowLan} onchange={(on) => set('allowLan', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow label={t.ipv6} note={t.ipv6Note} error={errors.ipv6}>
        {#snippet children()}
          <div class="seg2">
            <Segments options={ipv6} value={shown.ipv6} label={t.ipv6} onchange={(v) => set('ipv6', v)} />
          </div>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.failover} note={t.failoverNote} error={errors.failover}>
        {#snippet children()}
          <Switch size="sm" label={t.failover} checked={shown.failover} onchange={(on) => set('failover', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow label={t.rating} note={t.ratingNote} error={errors.rating}>
        {#snippet children()}
          <Switch size="sm" label={t.rating} checked={shown.rating} onchange={(on) => set('rating', on)} />
        {/snippet}
      </SettingRow>
    </div>
  </section>

  <section>
    <h2>{t.network}</h2>
    <div class="card">
      <SettingRow label={t.smartDns} note={t.smartDnsNote[shown.smartDns]} error={errors.smartDns}>
        {#snippet children()}
          <div class="seg2">
            <Segments options={smartDns} value={shown.smartDns} label={t.smartDns} onchange={pickSmartDns} />
          </div>
          <Popcard width={396} summary={dnsSummary}>
            {#snippet trigger(describedby)}
              <button type="button" class="dns-help" aria-label={t.smartDnsHelp} aria-describedby={describedby}>
                <Icon name="info" size={16} />
              </button>
            {/snippet}
            {#snippet card()}
              <span class="dns-tip">
                <span>{t.smartDnsIntro}</span>
                <strong>{t.smartDnsSplit} <span>{t.smartDnsDefault}</span></strong>
                <span>{t.smartDnsSplitInfo}</span>
                <strong>{t.smartDnsProtected}</strong>
                <span>{t.smartDnsProtectedInfo}</span>
              </span>
            {/snippet}
          </Popcard>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.dnsServer} note={t.dnsPresetNote[dnsChoice]} error={errors.dnsServer} wide>
        {#snippet children()}
          <div class="dns-ctl">
            <Segments options={dnsOptions} value={dnsChoice} label={t.dnsServer} onchange={pickDnsChoice} />
            {#if dnsChoice === 'custom'}
              <div class="dns-custom">
                <Field
                  label={t.dnsCustomLabel}
                  hideLabel
                  bind:value={customDnsText}
                  placeholder={t.dnsCustomPlaceholder}
                  inputmode="url"
                  mono
                  error={customDnsError}
                  onkeydown={() => (customDnsError = null)}
                  onenter={applyCustomDns}
                />
                <Button disabled={!customDnsDirty} onclick={applyCustomDns}>{t.dnsCustomSave}</Button>
              </div>
            {/if}
          </div>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.wsl} note={t.wslNote} error={errors.routeWsl}>
        {#snippet children()}
          <Switch size="sm" label={t.wsl} checked={shown.routeWsl} onchange={(on) => set('routeWsl', on)} />
        {/snippet}
      </SettingRow>
      <SettingRow
        label={t.proxy}
        note={shown.localProxyPort > 0 ? t.proxyNote(shown.localProxyPort) : t.proxyOffNote}
        error={portError ?? errors.localProxyPort}
      >
        {#snippet children()}
          {#if shown.localProxyPort > 0}
            <Field
              label={t.port}
              hideLabel
              bind:value={portText}
              invalid={portError !== null}
              inputmode="numeric"
              mono
              width="92px"
              onenter={applyPort}
              onblur={applyPort}
            />
          {/if}
          <Switch
            size="sm"
            label={t.proxy}
            checked={shown.localProxyPort > 0}
            onchange={(on) => {
              portError = null;
              void set('localProxyPort', on ? lastPort : 0);
            }}
          />
        {/snippet}
      </SettingRow>
    </div>
  </section>

  <section>
    <h2>{t.subs}</h2>
    <div class="card">
      <SettingRow label={t.autoUpdate} note={t.autoUpdateNote} error={errors.autoUpdateSubs}>
        {#snippet children()}
          <div class="seg4">
            <Segments options={updates} value={shown.autoUpdateSubs} label={t.autoUpdate} onchange={(v) => set('autoUpdateSubs', v)} />
          </div>
        {/snippet}
      </SettingRow>
    </div>
  </section>

  <section>
    <h2>{t.look}</h2>
    <div class="card">
      <SettingRow label={t.theme}>
        {#snippet children()}
          <div class="seg2">
            <Segments options={themes} value={theme.choice} label={t.theme} onchange={(choice) => theme.set(choice)} />
          </div>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.tags} note={t.tagsNote[prefs.tags]}>
        {#snippet children()}
          <div class="seg3">
            <Segments options={tagLooks} value={prefs.tags} label={t.tags} onchange={(look) => prefs.setTags(look)} />
          </div>
        {/snippet}
      </SettingRow>
      <HomeVisualPicker value={prefs.homeVisual} disabled={placeBusy} error={errors.detectPlace} onchange={pickHomeVisual} />
      {#if prefs.homeVisual === 'globe'}
        <SettingRow label={t.place} note={placeNote} error={placeError}>
          {#snippet children()}
            <div class="place">
              <Select items={cityItems} value={chosenCity} label={t.place} placeholder={t.placePick} disabled={placeBusy} onchange={pickCity} />
            </div>
          {/snippet}
        </SettingRow>
      {/if}
      {#if prefs.homeVisual === 'globe' || shown.detectPlace}
        <SettingRow label={t.placeDetect} note={t.placeDetectHint}>
          {#snippet children()}
            <Switch size="sm" label={t.placeDetect} checked={shown.detectPlace} disabled={placeBusy}
              onchange={(on) => on ? detectPlace() : set('detectPlace', false)} />
          {/snippet}
        </SettingRow>
      {/if}
    </div>
  </section>

  <section>
    <h2>{t.about}</h2>
    <div class="card">
      <div class="versions">
        <dl>
          <dt>{t.appVersion}</dt>
          <dd>{APP_VERSION}</dd>
          <dt>{t.daemonVersion}</dt>
          <dd>{s.version}</dd>
          {#each engines ?? [{ name: 'sing-box', version: null }, { name: 'xray', version: null }] as e (e.name)}
            <dt>{e.name === 'xray' ? 'Xray' : 'sing-box'}</dt>
            <dd class:muted={!e.version}>{engines === null ? '…' : (e.version ?? t.engineUnknown)}</dd>
          {/each}
        </dl>
      </div>
      <SettingRow label={t.updates} note={updateNote} error={updateError}>
        {#snippet children()}
          {#if appUpdates.available}
            <Button variant="ghost" icon="refresh" busy={appUpdates.checking} onclick={() => appUpdates.check(true)}>
              {appUpdates.checking ? t.updatesChecking : t.updatesCheck}
            </Button>
            <Button icon="download" onclick={() => appUpdates.show()}>{ru.update.outdated(appUpdates.available.version)}</Button>
          {:else}
            <Button icon="refresh" busy={appUpdates.checking} disabled={!appUpdates.attached} onclick={() => appUpdates.check(true)}>
              {appUpdates.checking ? t.updatesChecking : t.updatesCheck}
            </Button>
          {/if}
        {/snippet}
      </SettingRow>
      <SettingRow label={t.check} note={t.checkNote}>
        {#snippet children()}
          <Button icon="pulse" onclick={() => (checking = true)}>{t.checkButton}</Button>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.restart} note={restartable ? t.restartNote : t.restartOff}>
        {#snippet children()}
          <Button icon="refresh" disabled={!restartable} onclick={() => daemon.rpc('vpn.restart')}>{t.restartButton}</Button>
        {/snippet}
      </SettingRow>
      <SettingRow label={t.report} note={report.path ? report.path : t.reportNote}>
        {#snippet children()}
          {#if report.path && inWindow}
            <Button variant="ghost" icon="folder" onclick={() => report.reveal()}>{ru.journal.reportShow}</Button>
          {/if}
          <Button icon="report" busy={report.busy} title={report.path ? fileName(report.path) : undefined} onclick={() => report.make()}>
            {report.busy ? ru.journal.reporting : ru.journal.report}
          </Button>
        {/snippet}
      </SettingRow>
      <p class="credits">{t.credits}</p>
    </div>
  </section>
</div>

{#if checking}
  <DiagDialog onclose={() => (checking = false)} />
{/if}

{#if protectedDnsNotice}
  <ProtectedDnsDialog
    onclose={() => (protectedDnsNotice = false)}
    onrevert={() => {
      protectedDnsNotice = false;
      void set('smartDns', 'split');
    }}
  />
{/if}

<style>
  .settings {
    display: grid;
    gap: var(--s5);
    max-width: 760px;
    padding-bottom: var(--s4);
  }

  h1 {
    font: 600 var(--fs-state) / 1.15 var(--font-display);
    letter-spacing: -0.01em;
  }

  h2 {
    margin-bottom: var(--s2);
    font-size: var(--fs-head);
    font-weight: 600;
  }

  .card {
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--surface);
  }

  .seg2 {
    width: 220px;
  }

  .dns-ctl {
    display: grid;
    gap: var(--s2);
    width: 100%;
  }

  .dns-custom {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: start;
    gap: var(--s2);
  }

  .dns-help {
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    padding: 0;
    border: 0;
    border-radius: var(--r-ctl);
    background: transparent;
    color: var(--muted);
  }

  .dns-help:is(:hover, :focus-visible) {
    background: var(--surface-2);
    color: var(--text);
  }

  .dns-tip {
    display: grid;
    gap: 2px;
  }

  .dns-tip strong {
    margin-top: var(--s2);
    font-weight: 600;
  }

  .dns-tip strong span {
    margin-left: var(--s1);
    color: var(--vpn);
  }

  .seg3 {
    width: 330px;
  }

  .seg4 {
    width: 360px;
  }

  .place {
    width: 220px;
  }

  @media (max-width: 900px) {
    .seg3 {
      width: 290px;
    }

    .seg4 {
      width: 310px;
    }
  }

  .versions {
    padding: 11px 14px;
    border-bottom: 1px solid var(--line);
  }

  dl {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 3px var(--s4);
    margin: 0;
  }

  dt {
    color: var(--muted);
  }

  dd {
    margin: 0;
  }

  dd.muted {
    color: var(--muted);
  }

  .credits {
    padding: 9px 14px 11px;
    border-top: 1px solid var(--line);
    color: var(--muted);
    font-size: var(--fs-cap);
  }
</style>
