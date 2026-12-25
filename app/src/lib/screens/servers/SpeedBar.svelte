<script lang="ts">
  import Button from '../../components/Button.svelte';
  import Icon from '../../components/Icon.svelte';
  import { bytes } from '../../format';
  import { ru } from '../../i18n/ru';
  import type { Server, SpeedRun, SpeedSample } from '../../proto';
  import type { SpeedRound } from '../../rounds';
  import { mbpsText, winner } from '../../rating';
  import { displayName, flagOf } from '../../view';

  // Live inline telemetry strip for speed measurement on the Servers screen:
  // keeps real-time throughput, sparkline, and quick controls visible right
  // above the list without interrupting the user with a modal dialog.
  let {
    run,
    round,
    servers,
    selected,
    sample,
    history,
    pings,
    onstop,
    onopen,
    onselect,
    ondismiss,
  }: {
    /** Active speed run from daemon state; null once finished. */
    run: SpeedRun | null;
    /** Tracked speed round (active or lingering summary). */
    round: SpeedRound;
    servers: readonly Server[];
    selected: string | null;
    sample: SpeedSample | null;
    history: readonly number[];
    pings: readonly (number | null)[];
    onstop: () => void;
    onopen: () => void;
    onselect: (id: string) => void;
    ondismiss: () => void;
  } = $props();

  const t = ru.speed;
  const s = ru.servers;
  const byId = $derived(new Map(servers.map((x) => [x.id, x])));
  const running = $derived(run !== null);
  const preparing = $derived(run?.stage === 'preparing');
  const phase = $derived(run ? (run.stage === 'preparing' ? 'preparing' : (run.phase ?? 'between')) : null);
  const current = $derived(run?.current ? (byId.get(run.current) ?? null) : null);
  const doneCount = $derived(round.results.size);
  const totalCount = $derived(round.ids.length);
  const resultsList = $derived([...round.results.values()]);
  const best = $derived(winner(resultsList));
  const bestServer = $derived(best ? (byId.get(best.id) ?? null) : null);

  // Smooth progress across servers plus partial progress inside the active download.
  const fillPct = $derived.by(() => {
    if (!totalCount) return 0;
    if (!running) return Math.min(100, (doneCount / totalCount) * 100);
    let partial = 0;
    if (phase === 'ping') partial = Math.min(0.25, pings.length * 0.08);
    else if (phase === 'download' && sample) {
      const byBytes = round.maxBytes > 0 ? sample.bytes / round.maxBytes : 0;
      const byTime = round.maxSeconds > 0 ? sample.elapsed / (round.maxSeconds * 1000) : 0;
      partial = 0.25 + 0.72 * Math.min(1, Math.max(byBytes, byTime));
    }
    return Math.min(100, ((doneCount + partial) / totalCount) * 100);
  });

  const spark = $derived.by(() => {
    if (history.length < 2) return null;
    const hi = Math.max(1, ...history);
    const w = 112;
    const h = 24;
    const pts = history.map((v, i) => [
      (i / (history.length - 1)) * w,
      h - 2 - (v / hi) * (h - 5),
    ] as const);
    const poly = pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(' ');
    const last = pts[pts.length - 1]!;
    return { poly, lx: last[0], ly: last[1], w, h };
  });

  const heardPing = $derived.by(() => {
    for (let i = pings.length - 1; i >= 0; i--) {
      const p = pings[i];
      if (p !== null && p !== undefined) return p;
    }
    return null;
  });
</script>

<div class="bar" class:running class:done={!running} role="region" aria-label={t.title}>
  <div class="row">
    {#if running}
      <span class="emblem" class:live={phase === 'download'} aria-hidden="true">
        <Icon name="gauge" size={16} />
      </span>
      <div class="info">
        <p class="lead" aria-live="polite">
          {#if preparing}
            <span>{t.preparing}</span>
          {:else if current}
            <span class="flag">{flagOf(current) ?? ''}</span>
            <span class="name">{displayName(current)}</span>
            <span class="phase">{phase === 'ping' ? t.ping : t.download}</span>
          {:else}
            <span>{t.between}</span>
          {/if}
        </p>
        <p class="sub">
          <span
            class="num count"
            title={round.cappedFrom && round.cappedFrom > totalCount ? t.inlineCapped(totalCount, round.cappedFrom) : undefined}
          >
            {t.inlineCount(doneCount, totalCount)}
          </span>
          {#if round.cappedFrom && round.cappedFrom > totalCount}
            <span class="capped"><span class="sep" aria-hidden="true">·</span>{t.inlineCapped(totalCount, round.cappedFrom)}</span>
          {/if}
          <span class="detail">
            {#if phase === 'ping'}
              <span class="sep" aria-hidden="true">·</span>
              <span class="pings" aria-hidden="true">
                {#each { length: 3 } as _, i (i)}
                  <i class:got={pings[i] !== undefined && pings[i] !== null} class:miss={pings[i] === null}></i>
                {/each}
              </span>
            {:else if phase === 'download' && sample}
              <span class="sep" aria-hidden="true">·</span>
              <span class="num">{t.progress(bytes(sample.bytes), (sample.elapsed / 1000).toFixed(1).replace('.', ','))}</span>
            {/if}
          </span>
          <span class="via">{round.own ? s.testOwn : s.testThroughVpn}</span>
        </p>
      </div>

      <div class="meter">
        {#if phase === 'download' && sample}
          <span class="readout live">
            <span class="val">{mbpsText(sample.mbps)}</span>
            <span class="unit">{t.unit}</span>
          </span>
        {:else if phase === 'ping' && heardPing !== null}
          <span class="readout">
            <span class="val">{heardPing}</span>
            <span class="unit">{t.ms}</span>
          </span>
        {:else}
          <span class="readout idle">
            <span class="val">—</span>
          </span>
        {/if}
        <svg class="spark" viewBox="0 0 112 24" aria-hidden="true">
          {#if spark}
            <polygon class="area" points="0,24 {spark.poly} 112,24" />
            <polyline class="stroke" points={spark.poly} />
            <circle class="head-dot" cx={spark.lx} cy={spark.ly} r="2.3" />
          {:else}
            <line class="base" x1="0" y1="21" x2="112" y2="21" />
          {/if}
        </svg>
      </div>

      <div class="acts">
        <Button variant="ghost" icon="gauge" onclick={onopen}>{t.inlineOpen}</Button>
        <Button icon="halt" onclick={onstop}>{t.stop}</Button>
      </div>
    {:else}
      <span class="emblem" class:won={best !== null} aria-hidden="true">
        <Icon name={best ? 'crown' : 'info'} size={16} />
      </span>
      <div class="info">
        <p class="lead" role="status">
          {#if best}
            <span class="name">{t.best(bestServer ? displayName(bestServer) : best.id, mbpsText(best.mbps!))}</span>
          {:else}
            <span>{round.stopped ? t.stopped : t.none}</span>
          {/if}
        </p>
        <p class="sub">
          <span class="num">{round.stopped && doneCount < totalCount ? t.inlineStopped(doneCount, totalCount) : t.inlineDone(doneCount, totalCount)}</span>
          <span class="via">{round.own ? s.testOwn : s.testThroughVpn}</span>
        </p>
      </div>
      <div class="acts">
        {#if best}
          {@const chosenNow = selected === best.id}
          <Button icon="check" disabled={chosenNow} onclick={() => onselect(best.id)}>{chosenNow ? t.chosen : t.choose}</Button>
        {/if}
        <Button variant="ghost" icon="gauge" onclick={onopen}>{t.inlineResults}</Button>
        <button type="button" class="close" aria-label={t.inlineDismiss} title={t.inlineDismiss} onclick={ondismiss}>
          <Icon name="close" size={14} />
        </button>
      </div>
    {/if}
  </div>

  <div class="track" class:indet={preparing} aria-hidden="true">
    {#if !preparing}
      <span class="fill" class:full={!running} style:width="{fillPct}%"></span>
    {/if}
  </div>
</div>

<style>
  /* Strict fixed height prevents any vertical layout shift in the server list
     below as servers cycle through ping, download, between-server, and done. */
  .bar {
    position: relative;
    flex: none;
    height: 60px;
    overflow: hidden;
    margin: var(--s2) 0 var(--s1);
    border: 1px solid color-mix(in srgb, var(--globe-ok-a) 30%, var(--line));
    border-radius: var(--r-card);
    background: color-mix(in srgb, var(--globe-ok-a) 4%, var(--surface));
    animation: drop var(--slow) ease-out;
  }

  .bar.done {
    border-color: color-mix(in srgb, var(--vpn) 35%, var(--line));
    background: color-mix(in srgb, var(--vpn) 5%, var(--surface));
  }

  @keyframes drop {
    from {
      opacity: 0;
      transform: translateY(-6px);
    }
  }

  .row {
    display: flex;
    align-items: center;
    gap: var(--s3);
    height: 56px;
    padding: 0 10px 0 12px;
    overflow: hidden;
  }

  .emblem {
    display: grid;
    flex: none;
    place-items: center;
    width: 30px;
    height: 30px;
    border: 1px solid var(--line);
    border-radius: 50%;
    background: var(--surface-2);
    color: var(--muted);
  }

  .emblem.live {
    border-color: color-mix(in srgb, var(--globe-ok-a) 55%, var(--line));
    color: var(--globe-ok-a);
    animation: pulse-ring 1.6s ease-in-out infinite;
  }

  .emblem.live :global(svg) {
    animation: swing 0.9s ease-in-out infinite alternate;
  }

  .emblem.won {
    border-color: color-mix(in srgb, var(--vpn) 55%, var(--line));
    background: color-mix(in srgb, var(--vpn) 12%, var(--surface-2));
    color: var(--vpn);
  }

  @keyframes pulse-ring {
    50% {
      box-shadow: 0 0 0 4px color-mix(in srgb, var(--globe-ok-a) 18%, transparent);
    }
  }

  @keyframes swing {
    from {
      transform: rotate(-16deg);
    }
    to {
      transform: rotate(14deg);
    }
  }

  .info {
    display: grid;
    flex: 1;
    gap: 2px;
    min-width: 0;
  }

  .lead {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 20px;
    min-width: 0;
    overflow: hidden;
    font-weight: 500;
  }

  .flag {
    flex: none;
    font-size: 14px;
    line-height: 1;
  }

  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .phase {
    flex: none;
    padding: 0 6px;
    border: 1px solid var(--line);
    border-radius: 9px;
    background: var(--surface-2);
    color: var(--muted);
    font-size: 11px;
    font-weight: 400;
    line-height: 16px;
  }

  .sub {
    display: flex;
    flex-wrap: nowrap;
    align-items: center;
    gap: 6px;
    height: 18px;
    min-width: 0;
    overflow: hidden;
    color: var(--muted);
    font-size: var(--fs-cap);
    white-space: nowrap;
  }

  .count,
  .detail,
  .via {
    flex: none;
  }

  .detail {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .capped {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .num {
    font-variant-numeric: tabular-nums;
  }

  .via {
    padding: 0 6px;
    border: 1px solid var(--line);
    border-radius: 9px;
    line-height: 15px;
  }

  .pings {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .pings i {
    width: 6px;
    height: 6px;
    border: 1.5px solid var(--line);
    border-radius: 50%;
    transition:
      background 0.2s,
      border-color 0.2s,
      transform 0.2s;
  }

  .pings i.got {
    border-color: var(--vpn);
    background: var(--vpn);
    transform: scale(1.15);
  }

  .pings i.miss {
    border-color: var(--bad);
  }

  .meter {
    display: flex;
    flex: none;
    align-items: center;
    gap: 10px;
  }

  .readout {
    display: inline-flex;
    flex: none;
    align-items: baseline;
    justify-content: flex-end;
    gap: 4px;
    width: 108px;
    height: 22px;
    line-height: 22px;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .val {
    font: 600 18px / 1 var(--font-display);
    letter-spacing: -0.02em;
  }

  .readout.live .val {
    color: var(--text);
  }

  .readout.idle .val {
    color: var(--muted);
  }

  .unit {
    color: var(--muted);
    font-size: 11px;
  }

  .spark {
    flex: none;
    width: 112px;
    height: 24px;
    overflow: visible;
  }

  @media (max-width: 1040px) {
    .capped {
      display: none;
    }
  }

  @media (max-width: 880px) {
    .spark {
      display: none;
    }
  }

  .area {
    fill: color-mix(in srgb, var(--globe-ok-a) 16%, transparent);
  }

  .stroke {
    fill: none;
    stroke: var(--globe-ok-a);
    stroke-width: 1.6;
    stroke-linecap: round;
    stroke-linejoin: round;
    vector-effect: non-scaling-stroke;
  }

  .head-dot {
    fill: var(--globe-ok-b);
    filter: drop-shadow(0 0 4px color-mix(in srgb, var(--globe-ok-b) 70%, transparent));
  }

  .base {
    stroke: var(--line);
    stroke-width: 1;
    stroke-dasharray: 3 3;
  }

  .acts {
    display: flex;
    flex: none;
    align-items: center;
    gap: 6px;
  }

  .close {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    padding: 0;
    border: 0;
    border-radius: var(--r-ctl);
    background: transparent;
    color: var(--muted);
  }

  .close:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .track {
    position: relative;
    height: 2px;
    background: color-mix(in srgb, var(--line) 65%, transparent);
  }

  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    background: linear-gradient(90deg, var(--globe-ok-a), var(--globe-ok-b));
    transition: width 0.28s ease-out;
  }

  .fill:not(.full)::after {
    content: '';
    position: absolute;
    inset: 0;
    background: linear-gradient(90deg, transparent, rgb(255 255 255 / 0.55), transparent) no-repeat;
    background-size: 35% 100%;
    animation: shine 1.4s ease-in-out infinite;
  }

  .track.indet::after {
    content: '';
    position: absolute;
    inset: 0 auto 0 0;
    width: 30%;
    background: linear-gradient(90deg, transparent, var(--globe-ok-a), var(--globe-ok-b), transparent);
    animation: slide 1.1s ease-in-out infinite;
  }

  @keyframes shine {
    from {
      background-position: -60% 0;
    }
    to {
      background-position: 160% 0;
    }
  }

  @keyframes slide {
    from {
      transform: translateX(-100%);
    }
    to {
      transform: translateX(340%);
    }
  }
</style>
