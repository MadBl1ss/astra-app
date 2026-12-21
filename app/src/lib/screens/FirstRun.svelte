<script lang="ts">
  import { untrack } from 'svelte';
  import Button from '../components/Button.svelte';
  import Field from '../components/Field.svelte';
  import Icon from '../components/Icon.svelte';
  import Mark from '../components/Mark.svelte';
  import { importFlow } from '../deeplink.svelte';
  import { ru } from '../i18n/ru';
  import type { BrowserInfo, LegacyFolder, LegacyImportResult } from '../proto';
  import { readClipboardText } from '../shell/clipboard';
  import { oldTrayAutostart, oldTrayAutostartOff } from '../shell/oldtray';
  import { daemon } from '../store.svelte';
  import { cleanLinkInput, linkKind, parseAstraDeepLink } from '../sublink';
  import BrowserTiles from './rules/BrowserTiles.svelte';

  // First-run onboarding: step 1 adds a subscription (or migrates an old
  // Strelka); step 2 lets the user choose which installed browsers should go
  // fully through the VPN in Smart mode, with clear reassurance that blocked
  // sites work in Smart mode either way.
  let { ondone }: { ondone: () => void } = $props();

  const t = ru.firstRun;

  let stage = $state<'sub' | 'browsers'>('sub');
  let link = $state('');
  let prefilled = $state<{ url: string; name: string } | null>(null);
  let fromDeepLink = $state(false);
  let error = $state<string | null>(null);
  let pasteNote = $state<string | null>(null);
  let step = $state<'idle' | 'adding' | 'saving' | 'starting'>('idle');
  let addedNote = $state<string | null>(null);

  // Installed browsers detected on this machine for step 2.
  let browsers = $state<BrowserInfo[]>([]);
  let initialBrowsers = $state<Set<string>>(new Set());
  let pickedBrowsers = $state<Set<string>>(new Set());

  // Every old Strelka the daemon found; the user picks the one to bring
  // over (two on one machine happen: a copy in Downloads, another in use).
  let found = $state<LegacyFolder[]>([]);
  let picked = $state<string | null>(null);
  // The old tray's own entry in the user's Run key: the daemon cannot see it.
  let trayAtLogin = $state<string | null>(null);
  let legacyStep = $state<'idle' | 'importing' | 'retiring'>('idle');
  let legacyError = $state<string | null>(null);
  let imported = $state<LegacyImportResult | null>(null);
  let retired = $state(false);
  const busy = $derived(step !== 'idle' || legacyStep !== 'idle');

  $effect(() => {
    void daemon
      .call('legacy.detect')
      .then((r) => {
        found = r.found;
        picked = r.found[0]?.dir ?? null;
      })
      .catch(() => {
        // Nothing found is the same as nothing there: the field is enough.
      });
    void daemon
      .call('rules.browsers')
      .then((r) => {
        browsers = r.browsers;
      })
      .catch(() => {
        // Without browser detection step 2 is simply skipped.
      });
    void oldTrayAutostart().then((v) => (trayAtLogin = v));
  });

  $effect(() => {
    if (stage !== 'sub' || imported) return;
    return importFlow.watchClipboard();
  });

  $effect(() => {
    const p = importFlow.pending;
    if (!p || busy) return;
    untrack(() => {
      importFlow.consumePending(p.id);
      stage = 'sub';
      imported = null;
      link = p.url;
      prefilled = p.name ? { url: p.url, name: p.name } : null;
      fromDeepLink = true;
      error = null;
      pasteNote = null;
    });
  });

  async function pasteFromClipboard(): Promise<void> {
    error = null;
    pasteNote = null;
    const raw = await readClipboardText(true);
    const cleaned = raw ? cleanLinkInput(raw) : '';
    if (!cleaned) {
      pasteNote = ru.addDialog.clipboardEmpty;
      return;
    }
    const deep = parseAstraDeepLink(cleaned);
    link = deep ? deep.url : cleaned;
    prefilled = deep && deep.name ? { url: deep.url, name: deep.name } : null;
    importFlow.markSeen(cleaned);
    importFlow.markSeen(link);
  }

  function useClipboardHint(): void {
    const cand = importFlow.takeHint();
    if (!cand) return;
    link = cand.url;
    prefilled = cand.name ? { url: cand.url, name: cand.name } : null;
    error = null;
    pasteNote = null;
  }

  // The old tray kills every sing-box and xray by name when it starts, the
  // new one's included. While it runs or starts at logon, the new VPN is not
  // started without first turning the old one off - with the user's word.
  const running = $derived(found.some((f) => f.running));
  const needsRetire = $derived(
    !retired && found.length > 0 && (running || found.some((f) => f.autostart) || trayAtLogin !== null),
  );
  const mayStart = $derived(retired || !running);

  async function enterBrowsersStep(): Promise<void> {
    try {
      const r = await daemon.call('rules.get');
      const existing = new Set(r.vpn.processes.map((p) => p.toLowerCase()));
      const preselected = new Set(browsers.map((b) => b.process.toLowerCase()).filter((p) => existing.has(p)));
      initialBrowsers = new Set(preselected);
      pickedBrowsers = preselected;
    } catch {
      initialBrowsers = new Set();
      pickedBrowsers = new Set();
    }
    error = null;
    step = 'idle';
    stage = 'browsers';
  }

  function toggleBrowser(browser: BrowserInfo, on: boolean): void {
    const key = browser.process.toLowerCase();
    const next = new Set(pickedBrowsers);
    if (on) next.add(key);
    else next.delete(key);
    pickedBrowsers = next;
  }

  async function start(): Promise<void> {
    step = 'starting';
    try {
      await daemon.call('vpn.start');
      ondone();
    } catch (err) {
      error = (err as Error).message;
      step = 'idle';
    }
  }

  async function connect(): Promise<void> {
    const value = link.trim();
    error = null;
    if (value === '') {
      error = t.empty;
      return;
    }
    // A link made for an app (happ://add/…) is a subscription too; the
    // daemon unwraps it or says why it cannot.
    const kind = linkKind(value);
    if (kind === null) {
      error = t.notLink;
      return;
    }
    step = 'adding';
    try {
      if (kind === 'sub') {
        const subName = prefilled && prefilled.url === value ? prefilled.name.trim() : '';
        const res = await daemon.call('subs.add', subName ? { url: value, name: subName } : { url: value });
        importFlow.markSeen(value);
        addedNote = t.subAdded(res.servers);
      } else {
        await daemon.call('subs.addLink', { link: value });
        importFlow.markSeen(value);
        addedNote = t.linkAdded;
      }
    } catch (err) {
      error = (err as Error).message;
      step = 'idle';
      return;
    }
    if (browsers.length > 0) {
      await enterBrowsersStep();
      return;
    }
    if (mayStart) await start();
    else ondone();
  }

  async function finishBrowsers(andStart: boolean): Promise<void> {
    error = null;
    step = 'saving';
    try {
      const byKey = new Map(browsers.map((b) => [b.process.toLowerCase(), b.process]));
      for (const key of pickedBrowsers) {
        if (!initialBrowsers.has(key)) {
          await daemon.call('rules.add', { list: 'vpn', value: byKey.get(key) ?? key, kind: 'process' });
        }
      }
      for (const key of initialBrowsers) {
        if (!pickedBrowsers.has(key)) {
          await daemon.call('rules.remove', { list: 'vpn', kind: 'process', value: byKey.get(key) ?? key });
        }
      }
    } catch (err) {
      error = (err as Error).message;
      step = 'idle';
      return;
    }
    if (andStart && mayStart) await start();
    else ondone();
  }

  /** The daemon stops the old programs and its task, the window its tray entry. */
  async function retire(): Promise<boolean> {
    legacyStep = 'retiring';
    try {
      await daemon.call('legacy.retire');
    } catch (err) {
      legacyError = (err as Error).message;
      return false;
    } finally {
      legacyStep = 'idle';
    }
    try {
      await oldTrayAutostartOff();
      trayAtLogin = null;
    } catch (err) {
      // The daemon's part is done, and it is the part that matters today;
      // the entry would only bring the old tray back at the next logon.
      legacyError = t.legacyTrayFailed(String(err));
    }
    retired = true;
    found = found.map((f) => ({ ...f, running: false, autostart: false }));
    return true;
  }

  /**
   * Brings the picked Strelka over; with andConnect, also turns the old one
   * off and advances to browser setup (or starts right away). Each part is
   * done once: after a failure the same button carries on from where it stopped.
   */
  async function bringOver(andConnect: boolean): Promise<void> {
    if (!picked) return;
    legacyError = null;
    let result = imported;
    if (!result) {
      legacyStep = 'importing';
      try {
        result = imported = await daemon.call('legacy.import', { dir: picked });
      } catch (err) {
        legacyError = (err as Error).message;
        return;
      } finally {
        legacyStep = 'idle';
      }
    }
    if (!andConnect) return;
    if (needsRetire && !(await retire())) return;
    if (result.servers > 0) {
      addedNote = t.legacyDone(result.subs, result.servers, result.rules);
      if (browsers.length > 0) {
        await enterBrowsersStep();
        return;
      }
      await start();
    }
  }
</script>

{#snippet subsLine(f: LegacyFolder)}
  <span class="meta">
    {t.legacySubs(f.subs)}
    {#if f.running}<span class="tag run">{t.legacyRunningNow}</span>{/if}
    {#if f.autostart}<span class="tag">{t.legacyAtLogin}</span>{/if}
  </span>
{/snippet}

<div class="first">
  <div class="col">
    <div class="top">
      <span class="mark" aria-hidden="true"><Mark size={30} /></span>
      {#if browsers.length > 0}
        <ol class="steps" aria-label={t.title}>
          <li class:active={stage === 'sub'} class:done={stage === 'browsers'}>
            <span class="num">{#if stage === 'browsers'}<Icon name="check" size={12} />{:else}1{/if}</span>
            <span>{t.stepSub}</span>
          </li>
          <li class="bar" aria-hidden="true"></li>
          <li class:active={stage === 'browsers'}>
            <span class="num">2</span>
            <span>{t.stepBrowsers}</span>
          </li>
        </ol>
      {/if}
    </div>

    {#if stage === 'sub'}
      <h1>{t.title}</h1>

      {#if found.length > 0 && !imported}
        <section class="legacy" aria-labelledby="legacy-title">
          <h2 id="legacy-title">{t.legacyTitle(found.length)}</h2>
          {#if found.length > 1}
            <fieldset class="pick">
              <legend>{t.legacyPick}</legend>
              {#each found as f (f.dir)}
                <label class="option">
                  <input type="radio" name="legacy" value={f.dir} bind:group={picked} disabled={busy} />
                  <span class="what">
                    <span class="dir">{f.dir}</span>
                    {@render subsLine(f)}
                  </span>
                </label>
              {/each}
            </fieldset>
          {:else}
            {#each found as f (f.dir)}
              <p class="dir">{f.dir}</p>
              {@render subsLine(f)}
            {/each}
          {/if}
          <p>{t.legacyText}</p>
          {#if needsRetire}<p class="note">{t.legacyRetireNote(found.length > 1)}</p>{/if}
          {#if legacyError}<p class="error" role="alert">{legacyError}</p>{/if}
          <div class="acts">
            <Button icon="swap" busy={legacyStep !== 'idle'} disabled={step !== 'idle'} onclick={() => bringOver(true)}>
              {legacyStep === 'importing' ? t.legacyBusy : legacyStep === 'retiring' ? t.legacyRetiring : t.legacyImport}
            </Button>
            {#if needsRetire}
              <Button variant="ghost" disabled={busy} onclick={() => bringOver(false)}>{t.legacyImportOnly}</Button>
            {/if}
          </div>
        </section>
        <p class="or"><span>{t.or}</span></p>
      {:else if imported}
        <section class="legacy done" role="status">
          <p>{t.legacyDone(imported.subs, imported.servers, imported.rules)}</p>
          {#if imported.failed.length > 0}<p class="warn">{t.legacyFailed(imported.failed.join(', '))}</p>{/if}
          {#if legacyError}<p class="error" role="alert">{legacyError}</p>{/if}
          {#if needsRetire}
            <p class="note">{t.legacyThenConnect}</p>
            <div class="acts">
              <Button icon="power" {busy} onclick={() => bringOver(true)}>
                {legacyStep === 'retiring' ? t.legacyRetiring : step === 'starting' ? t.starting : t.legacyRetireAndConnect}
              </Button>
            </div>
          {:else if imported.servers > 0}
            <div class="acts">
              <Button
                icon={browsers.length > 0 ? 'check' : 'power'}
                busy={step === 'starting'}
                onclick={() => (browsers.length > 0 ? enterBrowsersStep() : start())}
              >
                {browsers.length > 0 ? t.next : t.connectImported}
              </Button>
            </div>
          {/if}
        </section>
      {/if}

      {#if !imported}
        <p class="lead">{t.lead}</p>
        {#if fromDeepLink}
          <p class="hint-card">
            <Icon name="link" size={15} />
            <span>{ru.addDialog.deepLinkNote}</span>
          </p>
        {/if}
        <form
          onsubmit={(event) => {
            event.preventDefault();
            void connect();
          }}
        >
          <Field
            label={t.field}
            hideLabel
            bind:value={link}
            placeholder={t.placeholder}
            inputmode="url"
            mono
            icon="link"
            note={pasteNote ?? (linkKind(link) === 'sub' ? ru.addDialog.privacy : null)}
            {error}
            disabled={busy}
            onkeydown={() => (pasteNote = null)}
          >
            {#snippet trail()}
              <button
                type="button"
                class="paste-inline"
                title={ru.addDialog.paste}
                disabled={busy}
                onclick={pasteFromClipboard}
              >
                <Icon name="clipboard" size={14} />
                <span>{t.paste}</span>
              </button>
            {/snippet}
          </Field>
          <Button type="submit" icon={browsers.length > 0 ? 'check' : 'power'} busy={step !== 'idle'} disabled={legacyStep !== 'idle'}>
            {step === 'adding' ? t.adding : step === 'starting' ? t.starting : browsers.length > 0 ? t.next : t.connect}
          </Button>
        </form>
        {#if importFlow.hint && !link.trim()}
          {@const hint = importFlow.hint}
          <div class="clip-hint" role="region" aria-label={hint.kind === 'server' ? ru.servers.clipboardServer : ru.servers.clipboardSub}>
            <span class="clip-ico"><Icon name="clipboard" size={15} /></span>
            <span class="clip-text">
              <span class="clip-title">{hint.kind === 'server' ? ru.servers.clipboardServer : ru.servers.clipboardSub}</span>
              <span class="clip-preview">{hint.preview}</span>
            </span>
            <Button variant="ghost" onclick={useClipboardHint}>{t.clipboardUse}</Button>
            <button type="button" class="clip-close" aria-label={ru.servers.clipboardDismiss} onclick={() => importFlow.dismissHint()}>
              <Icon name="close" size={14} />
            </button>
          </div>
        {/if}
      {/if}

      <button type="button" class="skip" disabled={busy} onclick={ondone}>{t.skip}</button>
    {:else}
      {#if addedNote}
        <p class="done-badge" role="status"><Icon name="check" size={14} /><span>{addedNote}</span></p>
      {/if}
      <h1>{t.browsersTitle}</h1>
      <p class="lead">{t.browsersLead}</p>
      <p class="hint-card">
        <Icon name="info" size={15} />
        <span>{t.browsersHint}</span>
      </p>
      <BrowserTiles {browsers} selected={pickedBrowsers} disabled={busy} ontoggle={toggleBrowser} />
      <p class="foot">{t.browsersFootnote}</p>
      {#if error}<p class="err" role="alert">{error}</p>{/if}
      <div class="finish">
        <Button icon={mayStart ? 'power' : 'check'} {busy} onclick={() => finishBrowsers(true)}>
          {#if step === 'saving'}
            {t.browsersSaving}
          {:else if step === 'starting'}
            {t.starting}
          {:else if mayStart}
            {t.browsersConnect(pickedBrowsers.size)}
          {:else}
            {t.browsersDone}
          {/if}
        </Button>
        {#if mayStart}
          <button type="button" class="skip inline" disabled={busy} onclick={() => finishBrowsers(false)}>{t.skip}</button>
        {/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .first {
    display: grid;
    place-items: center;
    min-height: 0;
    padding: 24px;
    overflow-y: auto;
  }

  .col {
    display: grid;
    justify-items: start;
    gap: var(--s3);
    width: min(580px, 100%);
  }

  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--s3);
    width: 100%;
  }

  .mark {
    display: grid;
    place-items: center;
    width: 48px;
    height: 48px;
    border: 1px solid var(--line);
    border-radius: 14px;
    background: var(--surface);
    color: var(--text);
  }

  .steps {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .steps li {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .steps li.active {
    color: var(--text);
    font-weight: 500;
  }

  .steps li.done {
    color: var(--vpn);
  }

  .steps .num {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border: 1px solid var(--line);
    border-radius: 50%;
    background: var(--surface);
    font-size: 11px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }

  .steps li.active .num {
    border-color: var(--text);
    background: var(--text);
    color: var(--bg);
  }

  .steps li.done .num {
    border-color: color-mix(in srgb, var(--vpn) 60%, var(--line));
    background: color-mix(in srgb, var(--vpn) 14%, var(--surface));
    color: var(--vpn);
  }

  .steps .bar {
    width: 22px;
    height: 1px;
    background: var(--line);
  }

  h1 {
    font: 600 var(--fs-state) / 1.15 var(--font-display);
    letter-spacing: -0.01em;
  }

  .lead {
    color: var(--muted);
    line-height: 1.45;
  }

  .done-badge {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 3px 10px 3px 8px;
    border: 1px solid color-mix(in srgb, var(--vpn) 45%, var(--line));
    border-radius: 999px;
    background: color-mix(in srgb, var(--vpn) 10%, var(--surface));
    color: var(--vpn);
    font-size: var(--fs-cap);
  }

  .hint-card {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    width: 100%;
    padding: 10px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-ctl);
    background: var(--surface);
    color: var(--text);
    font-size: var(--fs-cap);
    line-height: 1.45;
  }

  .hint-card :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--vpn);
  }

  .foot {
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .err {
    color: var(--bad);
  }

  .finish {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--s3);
    margin-top: 4px;
  }

  form {
    display: grid;
    grid-template-columns: 1fr auto;
    align-items: start;
    gap: var(--s2);
    width: 100%;
  }

  .legacy {
    display: grid;
    gap: 6px;
    width: 100%;
    padding: 14px 16px;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--surface);
  }

  .legacy h2 {
    font-size: var(--fs-head);
    font-weight: 600;
  }

  .legacy p {
    color: var(--muted);
  }

  .legacy.done p,
  .legacy .note {
    color: var(--text);
  }

  .dir {
    color: var(--text);
    font-family: var(--font-mono);
    font-size: var(--fs-cap);
    overflow-wrap: anywhere;
  }

  /* After .legacy.done p, with the same weight: a warning stays a warning. */
  .legacy p.warn {
    color: var(--warn);
  }

  .legacy p.error {
    color: var(--bad);
  }

  .meta {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 8px;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .tag {
    padding: 0 6px;
    border: 1px solid var(--line);
    border-radius: 999px;
    white-space: nowrap;
  }

  /* Running is a VPN of its own right now: the word says it, the colour
     only underlines it. */
  .tag.run {
    border-color: color-mix(in srgb, var(--warn) 50%, var(--line));
    color: var(--warn);
  }

  .pick {
    display: grid;
    gap: 4px;
    min-width: 0;
    margin: 2px 0 4px;
    padding: 0;
    border: 0;
  }

  .pick legend {
    margin-bottom: 4px;
    padding: 0;
    color: var(--muted);
  }

  .option {
    display: grid;
    grid-template-columns: auto 1fr;
    align-items: start;
    gap: 10px;
    padding: 8px 10px;
    border: 1px solid var(--line);
    border-radius: var(--r-ctl);
    cursor: pointer;
  }

  .option:hover {
    background: var(--surface-2);
  }

  .option:has(input:checked) {
    border-color: var(--muted);
    background: var(--surface-2);
  }

  .option input {
    margin: 2px 0 0;
    accent-color: var(--text);
  }

  .what {
    display: grid;
    gap: 2px;
    min-width: 0;
  }

  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: var(--s2);
    margin-top: 6px;
  }

  .or {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    align-items: center;
    gap: var(--s3);
    width: 100%;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .or::before,
  .or::after {
    content: '';
    height: 1px;
    background: var(--line);
  }

  .or span {
    grid-column: 2;
  }

  .skip {
    margin-top: var(--s2);
    padding: 2px 0;
    border: 0;
    background: none;
    color: var(--muted);
    font: inherit;
    text-decoration: underline;
    text-underline-offset: 3px;
    cursor: pointer;
  }

  .skip.inline {
    margin-top: 0;
  }

  .skip:hover:not(:disabled) {
    color: var(--text);
  }

  .paste-inline {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 23px;
    padding: 0 7px;
    border: 0;
    border-radius: calc(var(--r-ctl) - 2px);
    background: transparent;
    color: var(--muted);
    font-size: var(--fs-cap);
    white-space: nowrap;
  }

  .paste-inline:hover:not(:disabled) {
    background: var(--surface);
    color: var(--text);
  }

  .clip-hint {
    display: flex;
    align-items: center;
    gap: var(--s2);
    width: 100%;
    padding: 7px 8px 7px 12px;
    border: 1px solid color-mix(in srgb, var(--vpn) 35%, var(--line));
    border-radius: var(--r-ctl);
    background: color-mix(in srgb, var(--vpn) 6%, var(--surface));
  }

  .clip-ico {
    display: flex;
    color: var(--vpn);
  }

  .clip-text {
    display: flex;
    flex: 1;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 2px 8px;
    min-width: 0;
  }

  .clip-title {
    font-size: var(--fs-cap);
    font-weight: 500;
  }

  .clip-preview {
    overflow: hidden;
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: var(--fs-cap);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .clip-close {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    padding: 0;
    border: 0;
    border-radius: var(--r-ctl);
    background: transparent;
    color: var(--muted);
  }

  .clip-close:hover {
    background: var(--surface-2);
    color: var(--text);
  }
</style>
