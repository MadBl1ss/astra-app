<script lang="ts" module>
  export type Preset = 'current' | 'favorites' | 'best' | 'sub' | 'picked';
</script>

<script lang="ts">
  import { untrack } from 'svelte';
  import { flip } from 'svelte/animate';
  import Button from '../../components/Button.svelte';
  import Dialog from '../../components/Dialog.svelte';
  import Icon from '../../components/Icon.svelte';
  import Segments from '../../components/Segments.svelte';
  import Select, { type SelectItem } from '../../components/Select.svelte';
  import { bytes } from '../../format';
  import { ru } from '../../i18n/ru';
  import type { Server, SpeedResult, SpeedRun, SpeedSample, State } from '../../proto';
  import { bestOf, mbpsText, winner } from '../../rating';
  import { SPEED_MAX, favoritesOf, protocolLabel, subPool } from '../../servers';
  import { daemon } from '../../store.svelte';
  import { displayName, flagOf, pingTone } from '../../view';
  import SpeedGauge from './SpeedGauge.svelte';

  // Spacious speed test dialog: full-width configuration before starting (so
  // presets, provider picker, and server list have plenty of room), then a
  // balanced two-column live dial and ranked leaderboard while running and
  // once finished. Closing does not stop the test — it continues inline on
  // the Servers screen.
  let {
    state: s,
    preset: first = 'current',
    picked = [],
    sub: firstSub = null,
    initialRun = null,
    initialStopped = false,
    autostart = false,
    onclose,
  }: {
    state: State;
    preset?: Preset;
    picked?: string[];
    sub?: string | null;
    /** Completed inline speed run to display immediately in results mode. */
    initialRun?: SpeedRun | null;
    initialStopped?: boolean;
    autostart?: boolean;
    onclose: () => void;
  } = $props();

  const t = ru.speed;
  const sv = ru.servers;
  // A server's turn takes about this long: three pings and the download.
  const TURN_S = 11;

  let preset = $state<Preset>(untrack(() => first));
  const byId = $derived(new Map(s.servers.map((x) => [x.id, x])));
  const subs = $derived(s.subs.filter((x) => s.servers.some((y) => y.sub === x.id)));
  let subId = $state<string | null>(untrack(() => firstSub));
  const sub = $derived(subs.find((x) => x.id === subId) ?? subs[0] ?? null);
  const subItems = $derived<SelectItem[]>(
    subs.map((x) => ({ value: x.id, label: x.name, meta: sv.count(s.servers.filter((y) => y.sub === x.id).length) })),
  );
  const ofSub = $derived(sub ? subPool(s, sub.id) : { ids: [], total: 0 });
  const pools = $derived<Record<Preset, string[]>>({
    current: s.server.selected ? [s.server.selected] : [],
    favorites: favoritesOf(s)
      .slice(0, SPEED_MAX)
      .map((x) => x.id),
    best: bestOf(s.servers, 5).map((x) => x.id),
    sub: ofSub.ids,
    picked: picked.filter((id) => byId.has(id)),
  });
  const chosen = $derived(pools[preset]);
  const options = $derived(
    (['current', 'favorites', 'best', 'sub', 'picked'] as const)
      .filter((p) => (p !== 'picked' || picked.length > 0) && (p !== 'sub' || subs.length > 0))
      .map((p) => ({ value: p, label: t.presets[p] })),
  );
  const emptyText = $derived(
    preset === 'favorites' ? t.noFavorites : preset === 'best' ? t.noBest : preset === 'sub' ? t.noSub : t.noCurrent,
  );

  // ---- the run ----

  // Kept locally so completed results stay on screen after State.speed clears,
  // or when opened from the inline summary bar's "Подробнее" button.
  let kept = $state<SpeedRun | null>(untrack(() => (s.speed ? null : initialRun)));
  let stopped = $state(untrack(() => (s.speed ? false : initialStopped)));
  $effect(() => {
    const live = s.speed;
    untrack(() => {
      if (live) {
        if (kept && kept.started !== live.started) stopped = false;
        kept = live;
      }
    });
  });
  const run = $derived(s.speed ?? kept);
  const mode = $derived<'idle' | 'running' | 'done'>(s.speed ? 'running' : kept ? 'done' : 'idle');

  // The needle: a few samples a second, heard while this dialog is open.
  let sample = $state<SpeedSample | null>(null);
  let history = $state<number[]>([]);
  let pings = $state<(number | null)[]>([]);
  let onServer = $state<string | null>(null);
  $effect(() =>
    daemon.watchSpeed((x) => {
      if (x.id !== onServer) {
        onServer = x.id;
        pings = [];
        history = [];
        sample = null;
      }
      if (x.phase === 'ping') pings = [...pings, x.ping];
      else {
        sample = x;
        history = [...history.slice(-90), x.mbps];
      }
    }),
  );
  $effect(() => {
    const current = run?.current ?? null;
    untrack(() => {
      if (current !== onServer) {
        onServer = current;
        pings = [];
        history = [];
        sample = null;
      }
    });
  });

  const phase = $derived(mode === 'running' ? (s.speed!.stage === 'preparing' ? 'preparing' : (s.speed!.phase ?? 'between')) : null);
  const results = $derived(run?.results ?? []);
  const best = $derived(winner(results));
  const top = $derived(Math.max(1, ...results.map((r) => r.mbps ?? 0)));
  const needle = $derived(phase === 'download' && sample ? sample.mbps : mode === 'done' && best ? best.mbps! : 0);

  /** The queue: measured in order while running, ranked fastest-first when done. */
  const rows = $derived.by(() => {
    if (!run) return [];
    const got = new Map(results.map((r) => [r.id, r]));
    const list = run.ids.map((id) => ({ id, server: byId.get(id) ?? null, result: got.get(id) ?? null }));
    if (mode !== 'done') return list;
    return [...list].sort((a, b) => (b.result?.mbps ?? -1) - (a.result?.mbps ?? -1));
  });

  // ---- the cost ----

  const perServer = $derived(run?.maxBytes ?? 25 * 1024 * 1024);
  const lowSubs = $derived.by(() => {
    const need = perServer * chosen.length;
    const subSet = new Set(chosen.map((id) => byId.get(id)?.sub).filter((x): x is string => !!x));
    return s.subs.filter((item) => {
      if (!subSet.has(item.id) || item.totalBytes === null || item.usedBytes === null) return false;
      return item.totalBytes - item.usedBytes < need * 20;
    });
  });

  // ---- actions ----

  let starting = $state(false);
  async function start(): Promise<void> {
    if (chosen.length === 0) return;
    starting = true;
    kept = null;
    stopped = false;
    await daemon.rpc('server.speedTest', { ids: chosen });
    starting = false;
  }

  function stop(): void {
    stopped = true;
    void daemon.rpc('server.testStop', undefined);
  }

  $effect(() => {
    if (untrack(() => autostart && mode === 'idle' && chosen.length > 0)) void start();
  });

  function nameOf(server: Server | null, id: string): string {
    return server ? displayName(server) : id;
  }

  const spark = $derived.by(() => {
    if (history.length < 2) return null;
    const hi = Math.max(1, ...history);
    const w = 280;
    const h = 44;
    const pts = history.map((v, i) => [(i / (history.length - 1)) * w, h - 3 - (v / hi) * (h - 7)] as const);
    const poly = pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(' ');
    const last = pts[pts.length - 1]!;
    return { poly, lx: last[0], ly: last[1] };
  });
</script>

<Dialog title={t.title} width={920} height={600} fill {onclose}>
  {#if mode === 'idle'}
    <!-- Full-width setup view: no empty 0 Mbit/s dial stealing half the space. -->
    <div class="setup">
      <div class="controls">
        <Segments label={t.what} {options} value={preset} onchange={(v) => (preset = v)} />
        {#if preset === 'sub' && sub}
          <Select items={subItems} value={sub.id} label={t.whichSub} placeholder={t.whichSub} onchange={(v) => (subId = v)} />
        {/if}
      </div>

      {#if chosen.length === 0}
        <div class="empty-box">
          <Icon name="gauge" size={24} />
          <p>{emptyText}</p>
        </div>
      {:else}
        <div class="list-head">
          <span class="cap">{t.toMeasure(chosen.length)}</span>
          <span class="budget">
            {t.cost(bytes(perServer), bytes(perServer * chosen.length))}
            <span class="sep" aria-hidden="true">·</span>
            {t.about(chosen.length * TURN_S)}
          </span>
        </div>
        <ul class="pick">
          {#each chosen as id, i (id)}
            {@const x = byId.get(id) ?? null}
            <li style:--i={Math.min(i, 12)}>
              <span class="idx">{i + 1}</span>
              <span class="flag">{x ? (flagOf(x) ?? '') : ''}</span>
              <span class="nm">{nameOf(x, id)}</span>
              {#if x}
                <span class="proto">{protocolLabel(x)}</span>
                <span class="pg {x.alive && x.ping !== null ? pingTone(x.ping) : 'none'}">
                  {x.alive && x.ping !== null ? t.pingMs(x.ping) : '—'}
                </span>
                <span class="was">
                  {#if x.stats?.speed != null}{mbpsText(x.stats.speed)} <small>{t.unit}</small>{/if}
                </span>
              {/if}
            </li>
          {/each}
        </ul>
        <div class="cost">
          <p>{t.oneByOne} {s.vpn.phase === 'on' ? t.viaVpn : t.withoutVpn}</p>
          {#if preset === 'sub' && ofSub.total > ofSub.ids.length}
            <p class="warn"><Icon name="info" size={13} />{t.subTooMany(ofSub.ids.length, ofSub.total)}</p>
          {/if}
          {#each lowSubs as item (item.id)}
            <p class="warn"><Icon name="alert" size={13} />{t.trafficLeft(item.name, bytes(item.totalBytes! - item.usedBytes!))}</p>
          {/each}
        </div>
      {/if}
    </div>
  {:else}
    <div class="dash">
      <div class="dial">
        <SpeedGauge value={needle} live={phase === 'download'}>
          {#if phase === 'download' && sample}
            <span class="big">{mbpsText(sample.mbps)}</span>
            <span class="unit">{t.unit}</span>
          {:else if phase === 'ping' || (phase === 'between' && pings.length > 0)}
            {@const heard = pings.filter((x): x is number => x !== null)}
            <span class="big ping">{heard.length > 0 ? heard[heard.length - 1] : '…'}<small>{t.ms}</small></span>
            <span class="unit">{t.pingDots}</span>
          {:else if mode === 'done' && best}
            <span class="big">{mbpsText(best.mbps!)}</span>
            <span class="unit">{t.unit} · {t.winner}</span>
          {:else}
            <span class="big rest">0</span>
            <span class="unit">{t.unit}</span>
          {/if}
        </SpeedGauge>
        <div class="under">
          {#if mode === 'running'}
            {@const cur = run?.current ? byId.get(run.current) : null}
            <p class="now" aria-live="polite">
              {#if phase === 'preparing'}
                {t.preparing}
              {:else if cur}
                <span class="flag">{flagOf(cur) ?? ''}</span>
                <span class="nm">{displayName(cur)}</span>
                <span class="ph">{phase === 'ping' ? t.ping : t.download}</span>
              {:else}
                {t.between}
              {/if}
            </p>
            <div class="pings" aria-hidden="true">
              {#each { length: 3 } as _, i (i)}
                <span class="dot" class:got={pings[i] !== undefined && pings[i] !== null} class:miss={pings[i] === null}></span>
              {/each}
              {#if phase === 'download' && sample}
                <span class="prog">{t.progress(bytes(sample.bytes), (sample.elapsed / 1000).toFixed(1).replace('.', ','))}</span>
              {/if}
            </div>
            <svg class="spark" viewBox="0 0 280 44" preserveAspectRatio="none" aria-hidden="true">
              {#if spark}
                <polygon class="area" points="0,44 {spark.poly} 280,44" />
                <polyline class="stroke" points={spark.poly} />
                <circle class="spark-dot" cx={spark.lx} cy={spark.ly} r="2.6" />
              {/if}
            </svg>
          {:else}
            {#if best}
              {@const w = byId.get(best.id) ?? null}
              <div class="winner-card" role="status">
                <span class="win-head"><Icon name="crown" size={14} />{t.winner}</span>
                <p class="win-name">
                  <span class="flag">{w ? (flagOf(w) ?? '') : ''}</span>
                  <span>{nameOf(w, best.id)}</span>
                </p>
                <p class="win-meta">
                  <span class="win-speed">{mbpsText(best.mbps!)} {t.unit}</span>
                  {#if best.ping !== null}
                    <span class="sep">·</span>
                    <span>{t.pingMs(best.ping)}</span>
                  {/if}
                  {#if best.jitter !== null}
                    <span class="sep">·</span>
                    <span>± {best.jitter} {t.ms}</span>
                  {/if}
                </p>
              </div>
            {:else}
              <p class="now" role="status">{stopped ? t.stopped : t.none}</p>
            {/if}
            <p class="hint">{t.ceiling}</p>
          {/if}
        </div>
      </div>

      <div class="side">
        <div class="list-head">
          <span class="cap">
            {#if mode === 'done'}
              {t.results} · {sv.count(rows.length)}
            {:else}
              {t.queue} · {t.inlineCount(results.length, run?.ids.length ?? 0)}
            {/if}
          </span>
          {#if mode === 'done'}
            <span class="sub-hint">{t.pickRowHint}</span>
          {:else if run}
            <span class="via">{run.own ? sv.testOwn : sv.testThroughVpn}</span>
          {/if}
        </div>
        <ol class="queue">
          {#each rows as row, i (row.id)}
            {@const r: SpeedResult | null = row.result}
            {@const active = run?.current === row.id && mode === 'running'}
            {@const isBest = mode === 'done' && best?.id === row.id}
            {@const isSelected = s.server.selected === row.id}
            {@const clickable = mode === 'done' && row.server !== null}
            <li
              class:active
              class:done={r !== null}
              class:failed={r !== null && r.mbps === null}
              class:best={isBest}
              class:selected={isSelected}
              class:clickable
              animate:flip={{ duration: 420 }}
            >
              {#if clickable}
                <button
                  type="button"
                  class="qpick"
                  aria-current={isSelected ? 'true' : undefined}
                  onclick={() => daemon.selectServer(row.id)}
                >
                  <span class="rank" class:crown={isBest} title={isBest ? t.winner : undefined}>
                    {#if isBest}<Icon name="crown" size={14} />{:else if r?.mbps != null}{i + 1}{/if}
                  </span>
                  <span class="flag">{row.server ? (flagOf(row.server) ?? '') : ''}</span>
                  <span class="nm" title={nameOf(row.server, row.id)}>{nameOf(row.server, row.id)}</span>
                  {#if isSelected}<span class="picked-mark" title={sv.selected}><Icon name="check" size={13} /></span>{/if}
                  {#if r}
                    {#if r.mbps !== null}
                      <span class="pg {r.ping !== null ? pingTone(r.ping) : 'none'}" title={r.jitter !== null ? t.jitter(r.jitter) : undefined}>
                        {r.ping !== null ? t.pingMs(r.ping) : '—'}
                      </span>
                      <span class="bar"><i style:width="{(r.mbps / top) * 100}%"></i></span>
                      <span class="mb">{mbpsText(r.mbps)}<small>{t.unit}</small></span>
                    {:else}
                      <span class="err" title={r.error ?? undefined}><Icon name="alert" size={13} />{r.error}</span>
                    {/if}
                  {:else}
                    <span class="wait">—</span>
                  {/if}
                </button>
              {:else}
                <div class="qrow">
                  <span class="rank" class:crown={isBest} title={isBest ? t.winner : undefined}>
                    {#if isBest}<Icon name="crown" size={14} />{:else if mode === 'done' && r?.mbps != null}{i + 1}{:else}{i + 1}{/if}
                  </span>
                  <span class="flag">{row.server ? (flagOf(row.server) ?? '') : ''}</span>
                  <span class="nm" title={nameOf(row.server, row.id)}>{nameOf(row.server, row.id)}</span>
                  {#if r}
                    {#if r.mbps !== null}
                      <span class="pg {r.ping !== null ? pingTone(r.ping) : 'none'}" title={r.jitter !== null ? t.jitter(r.jitter) : undefined}>
                        {r.ping !== null ? t.pingMs(r.ping) : '—'}
                      </span>
                      <span class="bar"><i style:width="{(r.mbps / top) * 100}%"></i></span>
                      <span class="mb">{mbpsText(r.mbps)}<small>{t.unit}</small></span>
                    {:else}
                      <span class="err" title={r.error ?? undefined}><Icon name="alert" size={13} />{r.error}</span>
                    {/if}
                  {:else if active}
                    <span class="live">
                      {#if phase === 'download' && sample}
                        <span class="mb">{mbpsText(sample.mbps)}<small>{t.unit}</small></span>
                      {:else}
                        <span class="hop"><i></i><i></i><i></i></span>
                      {/if}
                    </span>
                  {:else}
                    <span class="wait">{t.waiting}</span>
                  {/if}
                </div>
              {/if}
            </li>
          {/each}
        </ol>
      </div>
    </div>
  {/if}

  {#snippet actions()}
    {#if mode === 'running'}
      <Button variant="ghost" onclick={onclose}>{t.hide}</Button>
      <Button icon="halt" onclick={stop}>{t.stop}</Button>
    {:else if mode === 'done'}
      <Button variant="ghost" onclick={onclose}>{t.close}</Button>
      <Button variant="ghost" icon="refresh" onclick={() => (kept = null)}>{t.again}</Button>
      {#if best}
        {@const chosenNow = s.server.selected === best.id}
        <Button icon="check" disabled={chosenNow} onclick={() => daemon.selectServer(best.id)}>{chosenNow ? t.chosen : t.choose}</Button>
      {/if}
    {:else}
      <Button variant="ghost" onclick={onclose}>{t.close}</Button>
      <Button icon="gauge" busy={starting} disabled={chosen.length === 0 || s.busy !== null} onclick={start}>{t.start}</Button>
    {/if}
  {/snippet}
</Dialog>

<style>
  .setup {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: var(--s3);
    min-height: 0;
  }

  .controls {
    display: grid;
    flex: none;
    gap: var(--s2);
  }

  .empty-box {
    display: grid;
    flex: 1;
    place-content: center;
    justify-items: center;
    gap: var(--s2);
    border: 1px dashed var(--line);
    border-radius: var(--r-card);
    color: var(--muted);
    text-align: center;
  }

  .list-head {
    display: flex;
    flex: none;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--s2);
  }

  .cap {
    color: var(--muted);
    font-size: var(--fs-cap);
    font-weight: 500;
  }

  .budget,
  .sub-hint {
    color: var(--muted);
    font-size: var(--fs-cap);
    font-variant-numeric: tabular-nums;
  }

  .via {
    padding: 0 7px;
    border: 1px solid var(--line);
    border-radius: 9px;
    color: var(--muted);
    font-size: var(--fs-cap);
    line-height: 16px;
  }

  .dash {
    display: grid;
    flex: 1;
    grid-template-columns: 300px minmax(0, 1fr);
    gap: var(--s5);
    min-height: 0;
  }

  @media (max-width: 840px) {
    .dash {
      grid-template-columns: 268px minmax(0, 1fr);
      gap: var(--s4);
    }
  }

  .dial {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: var(--s3);
    min-height: 0;
    padding: var(--s1) 0;
    overflow-y: auto;
  }

  .big {
    font: 600 34px / 1 var(--font-display);
    letter-spacing: -0.02em;
    font-variant-numeric: tabular-nums;
  }

  .big small {
    margin-left: 3px;
    color: var(--muted);
    font-size: 14px;
    font-weight: 400;
  }

  .big.rest {
    color: var(--muted);
  }

  .unit {
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .under {
    display: grid;
    justify-items: center;
    gap: 8px;
    width: 100%;
    max-width: 288px;
  }

  .now {
    display: flex;
    flex-wrap: nowrap;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-width: 0;
    max-width: 100%;
    height: 22px;
    overflow: hidden;
    font-size: var(--fs-body);
    text-align: center;
  }

  .now .nm {
    min-width: 0;
    overflow: hidden;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ph {
    flex: none;
    padding: 0 7px;
    border: 1px solid var(--line);
    border-radius: 9px;
    background: var(--surface-2);
    color: var(--muted);
    font-size: 11px;
    line-height: 17px;
  }

  .winner-card {
    display: grid;
    justify-items: center;
    gap: 4px;
    width: 100%;
    padding: 10px 12px;
    border: 1px solid color-mix(in srgb, var(--vpn) 40%, var(--line));
    border-radius: var(--r-card);
    background: color-mix(in srgb, var(--vpn) 7%, var(--surface-2));
    text-align: center;
  }

  .win-head {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--vpn);
    font-size: var(--fs-cap);
    font-weight: 500;
  }

  .win-name {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    max-width: 100%;
    font-weight: 600;
    overflow-wrap: anywhere;
  }

  .win-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    gap: 6px;
    color: var(--muted);
    font-size: var(--fs-cap);
    font-variant-numeric: tabular-nums;
  }

  .win-speed {
    color: var(--text);
    font-weight: 600;
  }

  .hint {
    color: var(--muted);
    font-size: var(--fs-cap);
    line-height: 1.45;
    text-align: center;
  }

  .pings {
    display: flex;
    align-items: center;
    gap: 5px;
    min-height: 16px;
    color: var(--muted);
    font-size: var(--fs-cap);
    font-variant-numeric: tabular-nums;
  }

  .dot {
    width: 7px;
    height: 7px;
    border: 1.5px solid var(--line);
    border-radius: 50%;
    transition:
      background 0.25s,
      border-color 0.25s,
      transform 0.25s;
  }

  .dot.got {
    border-color: var(--vpn);
    background: var(--vpn);
    transform: scale(1.15);
  }

  .dot.miss {
    border-color: var(--bad);
  }

  .prog {
    margin-left: 6px;
  }

  .spark {
    width: 100%;
    max-width: 280px;
    height: 44px;
    overflow: visible;
  }

  .area {
    fill: color-mix(in srgb, var(--globe-ok-a) 16%, transparent);
  }

  .stroke {
    fill: none;
    stroke: var(--globe-ok-a);
    stroke-width: 1.7;
    stroke-linejoin: round;
    vector-effect: non-scaling-stroke;
  }

  .spark-dot {
    fill: var(--globe-ok-b);
    filter: drop-shadow(0 0 4px color-mix(in srgb, var(--globe-ok-b) 70%, transparent));
  }

  .side {
    display: flex;
    flex-direction: column;
    gap: var(--s2);
    min-width: 0;
    min-height: 0;
  }

  .pick,
  .queue {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-height: 0;
    margin: 0;
    padding: 2px 0;
    list-style: none;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--surface-2);
    overflow-x: hidden;
    overflow-y: auto;
  }

  .pick li,
  .queue li {
    position: relative;
    flex: none;
    border-top: 1px solid var(--line);
  }

  .pick li:first-child,
  .queue li:first-child {
    border-top-color: transparent;
  }

  .pick li {
    display: flex;
    align-items: center;
    gap: var(--s2);
    min-height: 36px;
    padding: 0 12px;
    animation: slide 0.28s cubic-bezier(0.2, 0.8, 0.2, 1) both;
    animation-delay: calc(var(--i, 0) * 25ms);
  }

  .qrow,
  .qpick {
    display: flex;
    align-items: center;
    gap: var(--s2);
    width: 100%;
    min-height: 38px;
    padding: 0 12px;
    border: 0;
    background: transparent;
    text-align: left;
  }

  .qpick:hover {
    background: color-mix(in srgb, var(--text) 6%, transparent);
  }

  .qpick:focus-visible {
    outline-offset: -2px;
  }

  @keyframes slide {
    from {
      opacity: 0;
      transform: translateX(8px);
    }
  }

  .idx,
  .rank {
    display: inline-flex;
    flex: none;
    justify-content: center;
    width: 22px;
    color: var(--muted);
    font-size: var(--fs-cap);
    font-variant-numeric: tabular-nums;
  }

  .flag {
    flex: none;
    width: 20px;
    font-size: 15px;
    line-height: 1;
    text-align: center;
  }

  .nm {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .picked-mark {
    display: inline-flex;
    flex: none;
    color: var(--text);
  }

  .proto {
    flex: none;
    width: 54px;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .was {
    flex: none;
    min-width: 82px;
    color: var(--muted);
    font-size: var(--fs-cap);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  .was small,
  .mb small {
    margin-left: 3px;
    color: var(--muted);
    font-size: 11px;
    font-weight: 400;
  }

  .wait {
    flex: none;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .pg {
    flex: none;
    width: 54px;
    color: var(--muted);
    font-size: var(--fs-cap);
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  .pg.ok {
    color: var(--vpn);
  }

  .pg.warn {
    color: var(--warn);
  }

  .pg.bad {
    color: var(--bad);
  }

  .cost {
    display: grid;
    flex: none;
    gap: 5px;
    padding: 9px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-ctl);
    background: var(--surface-2);
    color: var(--muted);
    font-size: var(--fs-cap);
    line-height: 1.45;
  }

  .cost .warn {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--warn);
  }

  .queue li.active {
    background: var(--surface);
  }

  /* The server being measured: a light runs along its row. */
  .queue li.active::after {
    content: '';
    position: absolute;
    inset: 0;
    background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--globe-ok-a) 13%, transparent), transparent) no-repeat;
    background-size: 40% 100%;
    animation: sweep 1.3s ease-in-out infinite;
    pointer-events: none;
  }

  @keyframes sweep {
    from {
      background-position: -60% 0;
    }
    to {
      background-position: 160% 0;
    }
  }

  .queue li.done {
    animation: land 0.45s cubic-bezier(0.2, 0.8, 0.2, 1);
  }

  @keyframes land {
    from {
      background: color-mix(in srgb, var(--text) 8%, transparent);
    }
  }

  .bar {
    position: relative;
    flex: none;
    width: 108px;
    height: 6px;
    overflow: hidden;
    border-radius: 3px;
    background: var(--line);
  }

  .bar i {
    position: absolute;
    inset: 0 auto 0 0;
    border-radius: 3px;
    background: linear-gradient(90deg, var(--globe-ok-a), var(--globe-ok-b));
    transition: width 0.6s cubic-bezier(0.22, 1, 0.36, 1);
    animation: grow 0.7s cubic-bezier(0.22, 1, 0.36, 1) both;
    transform-origin: left;
  }

  @keyframes grow {
    from {
      transform: scaleX(0);
    }
  }

  .mb {
    flex: none;
    min-width: 84px;
    font-weight: 600;
    text-align: right;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .live {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: flex-end;
    min-width: 84px;
  }

  .hop {
    display: inline-flex;
    gap: 3px;
  }

  .hop i {
    width: 4px;
    height: 4px;
    border-radius: 50%;
    background: var(--muted);
    animation: hop 0.9s ease-in-out infinite;
  }

  .hop i:nth-child(2) {
    animation-delay: 0.15s;
  }

  .hop i:nth-child(3) {
    animation-delay: 0.3s;
  }

  @keyframes hop {
    0%,
    70%,
    100% {
      opacity: 0.3;
      transform: translateY(0);
    }
    35% {
      opacity: 1;
      transform: translateY(-3px);
    }
  }

  .err {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 5px;
    max-width: 48%;
    overflow: hidden;
    color: var(--bad);
    font-size: var(--fs-cap);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .queue li.best {
    background: color-mix(in srgb, var(--vpn) 9%, var(--surface));
  }

  .queue li.selected {
    box-shadow: inset 2px 0 0 var(--text);
  }

  .rank.crown {
    color: var(--vpn);
    animation: crown 0.6s cubic-bezier(0.2, 0.8, 0.2, 1.4) 0.3s both;
  }

  @keyframes crown {
    from {
      opacity: 0;
      transform: translateY(-6px) rotate(-20deg) scale(0.6);
    }
  }
</style>
