<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import IconButton from '../../components/IconButton.svelte';
  import Popcard from '../../components/Popcard.svelte';
  import RatingCard from '../../components/RatingCard.svelte';
  import ScoreRing from '../../components/ScoreRing.svelte';
  import { ago } from '../../format';
  import { ru } from '../../i18n/ru';
  import type { Check, Server, SpeedPhase, SpeedResult } from '../../proto';
  import type { SpeedCheck } from '../../rounds';
  import { dialAt, isReliable, mbpsText, tierOf } from '../../rating';
  import { protocolLabel, type PingView } from '../../servers';
  import { displayName, flagOf } from '../../view';

  // One server: the whole row picks it, the star and (for a server added by
  // link) the bin are buttons of their own. In the favourites a grip on the
  // left drags the row; Alt+arrows on the row do the same from the keyboard.
  let {
    server,
    selected,
    ping,
    check = null,
    fresh = false,
    shift = 0,
    dragging = false,
    grip = false,
    best = false,
    fast = false,
    measuring = null,
    speedCheck = null,
    liveSpeed = null,
    livePings = [],
    speedResult = null,
    tag = null,
    now,
    onselect,
    onstar,
    onremove,
    onmeasure,
    onstopMeasure,
    ongrip,
    onkeydown,
  }: {
    server: Server;
    selected: boolean;
    ping: PingView;
    /** Where the server is in the test under way. */
    check?: Check | null;
    /** Its result came in this round: it lands with a flash. */
    fresh?: boolean;
    /** Pixels to slide by while another row is dragged past this one. */
    shift?: number;
    dragging?: boolean;
    grip?: boolean;
    /** The highest score of all: a crown. */
    best?: boolean;
    /** Downloads about as fast as the fastest measured. */
    fast?: boolean;
    /** What a speed test is doing to this server right now. */
    measuring?: SpeedPhase | null;
    /** Where the server sits in the inline speed round. */
    speedCheck?: SpeedCheck | null;
    /** Live throughput (Mbit/s) while this row is downloading. */
    liveSpeed?: number | null;
    /** Ping probe outcomes while this row is in the ping phase of a speed test. */
    livePings?: readonly (number | null)[];
    /** Result landed for this server in the current/just-finished speed round. */
    speedResult?: SpeedResult | null;
    /** Whose server it is: the subscription's name, grey (tone null) or in
     *  one of the tag tints. In the favourites only, where it is not said by
     *  the group. */
    tag?: { name: string; tone: number | null } | null;
    /** The clock for "measured 3 h ago". */
    now: number;
    onselect: () => void;
    onstar: () => void;
    onremove?: () => void;
    /** Measures this server's speed inline; absent while that cannot be done. */
    onmeasure?: () => void;
    /** Stops an inline speed measurement currently running on this row. */
    onstopMeasure?: () => void;
    ongrip?: (event: PointerEvent) => void;
    onkeydown?: (event: KeyboardEvent) => void;
  } = $props();

  const t = ru.servers;
  const r = ru.rating;
  const name = $derived(displayName(server));
  const flag = $derived(flagOf(server));
  const stats = $derived(server.stats);
  const tier = $derived(tierOf(stats));
  const steady = $derived(isReliable(stats));
  const ringLabel = $derived(
    tier === 'none' ? r.labelNone : tier === 'new' ? r.labelNew : r.label(stats!.score, r.tiers[tier]),
  );
  const summary = $derived(
    [
      ringLabel,
      stats && stats.avg > 0 ? `${r.ping} ${r.pingValue(stats.avg, stats.jitter)}` : '',
      stats ? `${r.answers} ${r.answersValue(Math.round((1 - stats.loss) * 100))}` : '',
      stats?.speed != null ? `${r.speed} ${mbpsText(stats.speed)} ${ru.speed.unit}` : '',
      steady ? r.stable : '',
    ]
      .filter(Boolean)
      .join('. '),
  );
  const speedRunning = $derived(speedCheck === 'running' || measuring !== null);
  const speedFresh = $derived(speedCheck === 'done' && speedResult !== null);
  const speedFillPct = $derived(
    speedRunning && measuring === 'download' && liveSpeed !== null ? Math.max(10, Math.round(dialAt(liveSpeed) * 100)) : 0,
  );
  const speedTitle = $derived.by(() => {
    if (speedRunning) return t.measuring;
    if (speedCheck === 'queued') return t.speedQueued;
    if (speedFresh && speedResult!.mbps === null) return speedResult!.error ?? t.speedFailed;
    if (stats?.speed != null) return r.speedTitle(mbpsText(stats.speed), ago(stats.speedAt, now));
    return undefined;
  });
</script>

<li
  class="row"
  class:selected
  class:dragging
  class:shifted={shift !== 0 && !dragging}
  class:running={check === 'running'}
  class:landed={fresh && (check === null || check === 'done')}
  class:miss={fresh && !server.alive}
  class:speed-running={speedRunning}
  class:speed-landed={speedFresh}
  class:speed-miss={speedFresh && speedResult?.mbps === null}
  style:transform={shift ? `translateY(${shift}px)` : undefined}
>
  {#if speedFillPct > 0}
    <span class="speed-fill" style:width="{speedFillPct}%" aria-hidden="true"></span>
  {/if}
  {#if grip}
    <span class="grip" title={t.drag} aria-hidden="true" onpointerdown={ongrip}><Icon name="grip" size={14} /></span>
  {/if}
  <button type="button" class="pick" data-id={server.id} aria-current={selected ? 'true' : undefined} onclick={onselect} {onkeydown}>
    <span class="mark" aria-hidden="true">{#if selected}<Icon name="check" size={14} />{/if}</span>
    {#if selected}<span class="sr-only">{t.selected}:</span>{/if}
    <span class="flag">{flag ?? ''}</span>
    <span class="title">
      <span class="name" title={server.name !== name ? server.name : undefined}>{name}</span>
      {#if tag}
        <span class="tag" class:tinted={tag.tone !== null} title={tag.name} style:--tone={tag.tone !== null ? `var(--tag-${tag.tone + 1})` : undefined}>
          <span class="sr-only">,</span>{tag.name}
        </span>
      {/if}
    </span>
    {#if best}
      <span class="badge best" title={r.bestTitle}><Icon name="crown" size={12} />{r.best}</span>
    {:else if steady}
      <span class="badge" title={r.stableTitle}><Icon name="steady" size={12} />{r.stable}</span>
    {/if}
    <span
      class="speed"
      class:fast={fast && !speedRunning && !(speedFresh && speedResult?.mbps === null)}
      class:live={speedRunning && measuring === 'download'}
      class:fresh={speedFresh && speedResult?.mbps !== null}
      class:failed={speedFresh && speedResult?.mbps === null}
      title={speedTitle}
    >
      {#if speedRunning}
        {#if measuring === 'download' && liveSpeed !== null}
          <span class="live-val">
            <span class="num">{mbpsText(liveSpeed)}</span><span class="unit">{ru.speed.unit}</span>
            <i class="live-bar" aria-hidden="true"></i>
          </span>
        {:else}
          <span class="needle" aria-hidden="true"><Icon name="gauge" size={13} /></span>
          <span class="sdots" aria-hidden="true">
            {#each { length: 3 } as _, i (i)}
              <i class:got={livePings[i] !== undefined && livePings[i] !== null} class:miss={livePings[i] === null}></i>
            {/each}
          </span>
          <span class="sr-only">{t.measuring}</span>
        {/if}
      {:else if speedCheck === 'queued'}
        <span class="slot speed-slot" aria-hidden="true"></span>
        <span class="sr-only">{t.speedQueued}</span>
      {:else if speedFresh && speedResult?.mbps === null}
        <Icon name="alert" size={12} /><span>—</span>
      {:else if stats?.speed != null}
        {#if fast}<Icon name="bolt" size={12} />{/if}{mbpsText(stats.speed)}<span class="unit">{ru.speed.unit}</span>
      {/if}
    </span>
    <span class="proto" title={server.via === 'xray' ? `${protocolLabel(server)}, ${t.viaXray}` : undefined}>{protocolLabel(server)}</span>
    <Popcard summary={summary}>
      {#snippet trigger()}
        <ScoreRing {stats} label={ringLabel} />
      {/snippet}
      {#snippet card()}
        {#if stats}<RatingCard {stats} {now} {best} />{:else}<p class="nostats">{r.labelNone}</p>{/if}
      {/snippet}
    </Popcard>
    {#if check === 'queued'}
      <span class="ping" title={t.checkQueued}><span class="slot" aria-hidden="true"></span><span class="sr-only">{t.checkQueued}</span></span>
    {:else if check === 'running'}
      <span class="ping" title={t.checkRunning}>
        <span class="dots" aria-hidden="true"><i></i><i></i><i></i></span><span class="sr-only">{t.checkRunning}</span>
      </span>
    {:else}
      <span class="ping {ping.tone}" class:fresh title={ping.title}>{ping.text}</span>
    {/if}
  </button>
  <span class="act" class:shown={speedRunning}>
    {#if speedRunning && onstopMeasure}
      <IconButton icon="halt" label={t.measureStop(name)} onclick={onstopMeasure} />
    {:else if onmeasure}
      <IconButton icon="gauge" label={t.measure(name)} onclick={onmeasure} />
    {:else}
      <span class="gap"></span>
    {/if}
  </span>
  <IconButton
    icon="star"
    fill={server.favorite}
    pressed={server.favorite}
    label={server.favorite ? t.favoriteRemove(name) : t.favoriteAdd(name)}
    onclick={onstar}
  />
  {#if onremove}
    <IconButton icon="trash" tone="bad" label={t.removeServer(name)} onclick={onremove} />
  {:else}
    <span class="gap"></span>
  {/if}
</li>

<style>
  .row {
    position: relative;
    display: flex;
    align-items: center;
    gap: 2px;
    height: var(--row);
    padding-right: 4px;
    border-top: 1px solid var(--line);
    background: var(--surface);
  }

  .row:first-child {
    border-top-color: transparent;
  }

  .shifted {
    transition: transform var(--fast) ease-out;
  }

  .dragging {
    z-index: 2;
    border-radius: var(--r-ctl);
    box-shadow: var(--shadow-pop);
  }

  .selected {
    background: var(--surface-2);
  }

  /* Picked is said by a mark, a word for readers and a bar, not by colour. */
  .selected::before {
    content: '';
    position: absolute;
    top: 6px;
    bottom: 6px;
    left: 0;
    width: 2px;
    border-radius: 1px;
    background: var(--text);
  }

  .grip {
    display: grid;
    flex: none;
    place-items: center;
    width: 20px;
    height: 100%;
    color: var(--muted);
    cursor: grab;
    touch-action: none;
  }

  .dragging .grip {
    cursor: grabbing;
  }

  .pick {
    display: flex;
    flex: 1;
    align-items: center;
    gap: var(--s2);
    min-width: 0;
    height: 100%;
    padding: 0 8px 0 6px;
    border: 0;
    border-radius: var(--r-ctl);
    background: transparent;
    text-align: left;
  }

  .row:not(.selected) .pick:hover {
    background: color-mix(in srgb, var(--surface-2) 60%, transparent);
  }

  .pick:focus-visible {
    outline-offset: -2px;
  }

  .mark {
    display: flex;
    flex: none;
    width: 14px;
    color: var(--text);
  }

  .flag {
    flex: none;
    width: 20px;
    font-size: 15px;
    line-height: 1;
    text-align: center;
  }

  .title {
    display: flex;
    flex: 1;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* Whose server: quiet next to the name, never wider than a short word or
     two; the name gives way first. */
  .tag {
    flex: none;
    max-width: 96px;
    padding: 0 6px;
    overflow: hidden;
    border: 1px solid var(--line);
    border-radius: 4px;
    background: var(--surface-2);
    color: var(--muted);
    font-size: 10.5px;
    letter-spacing: 0.02em;
    line-height: 15px;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag.tinted {
    border-color: color-mix(in srgb, var(--tone) 30%, transparent);
    background: color-mix(in srgb, var(--tone) 10%, transparent);
    color: var(--tone);
  }

  .proto {
    flex: none;
    width: 52px;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  /* A word after the name that the eye can catch in a long list: the best
     server, or one that has been steady for days. */
  .badge {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 3px;
    padding: 0 7px 0 5px;
    border: 1px solid color-mix(in srgb, var(--vpn) 40%, transparent);
    border-radius: 9px;
    background: color-mix(in srgb, var(--vpn) 8%, transparent);
    color: var(--vpn);
    font-size: 11px;
    line-height: 17px;
    animation: badge 0.35s cubic-bezier(0.2, 0.8, 0.2, 1) both;
  }

  .badge.best {
    border-color: color-mix(in srgb, var(--vpn) 70%, transparent);
    background: color-mix(in srgb, var(--vpn) 14%, transparent);
  }

  @keyframes badge {
    from {
      opacity: 0;
      transform: scale(0.8);
    }
  }

  .speed {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: flex-end;
    gap: 3px;
    width: 96px;
    height: 22px;
    color: var(--muted);
    font-size: var(--fs-cap);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }

  .speed.fast {
    color: var(--vpn);
  }

  .speed.live {
    color: var(--text);
    font-weight: 600;
  }

  .speed.failed {
    color: var(--bad);
  }

  .speed.fresh {
    animation: land 0.36s cubic-bezier(0.2, 0.8, 0.2, 1) both;
  }

  .live-val {
    position: relative;
    display: inline-flex;
    align-items: baseline;
    padding-bottom: 2px;
  }

  .live-bar {
    position: absolute;
    right: 0;
    bottom: 0;
    left: 0;
    height: 1.5px;
    border-radius: 1px;
    background: linear-gradient(90deg, var(--globe-ok-a), var(--globe-ok-b));
    animation: live-pulse 1.1s ease-in-out infinite;
  }

  @keyframes live-pulse {
    50% {
      opacity: 0.45;
    }
  }

  .unit {
    margin-left: 3px;
    font-weight: 400;
    opacity: 0.75;
  }

  /* The server a speed test is on: the dial's needle swings alongside the
     three ping dots before the live download fill takes over. */
  .needle {
    display: inline-flex;
    color: var(--globe-ok-a);
    animation: swing 0.9s ease-in-out infinite alternate;
  }

  .sdots {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    margin-left: 2px;
  }

  .sdots i {
    width: 5px;
    height: 5px;
    border: 1px solid var(--line);
    border-radius: 50%;
    transition:
      background 0.2s,
      border-color 0.2s,
      transform 0.2s;
  }

  .sdots i.got {
    border-color: var(--vpn);
    background: var(--vpn);
    transform: scale(1.15);
  }

  .sdots i.miss {
    border-color: var(--bad);
  }

  .speed-slot {
    width: 28px;
    opacity: 0.7;
  }

  /* Live translucent throughput fill gliding behind the row while it downloads. */
  .speed-fill {
    position: absolute;
    inset: 0 auto 0 0;
    z-index: 0;
    background: linear-gradient(
      90deg,
      color-mix(in srgb, var(--globe-ok-a) 9%, transparent),
      color-mix(in srgb, var(--globe-ok-b) 15%, transparent)
    );
    box-shadow: inset -2px 0 0 color-mix(in srgb, var(--globe-ok-b) 55%, transparent);
    pointer-events: none;
    transition: width 0.24s ease-out;
  }

  .row > :not(.speed-fill) {
    position: relative;
    z-index: 1;
  }

  .speed-running::after,
  .speed-landed::after {
    content: '';
    position: absolute;
    inset: 0;
    z-index: 0;
    border-radius: inherit;
    pointer-events: none;
  }

  .speed-running::after {
    background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--globe-ok-a) 13%, transparent), transparent) no-repeat;
    background-size: 38% 100%;
    animation: sweep 1.2s ease-in-out infinite;
  }

  .speed-landed::after {
    background: color-mix(in srgb, var(--vpn) 13%, transparent);
    animation: flash 1s ease-out forwards;
  }

  .speed-landed.speed-miss::after {
    background: color-mix(in srgb, var(--bad) 14%, transparent);
  }

  @keyframes swing {
    from {
      transform: rotate(-18deg);
    }
    to {
      transform: rotate(14deg);
    }
  }

  /* The measure button shows on hover and focus only: a list of a hundred
     gauges would be noise. */
  .act {
    display: inline-flex;
    flex: none;
    opacity: 0;
    transition: opacity var(--fast);
  }

  .row:hover .act,
  .act:focus-within,
  .act.shown {
    opacity: 1;
  }

  .nostats {
    color: var(--muted);
  }

  .ping {
    flex: none;
    width: 62px;
    color: var(--muted);
    text-align: right;
    white-space: nowrap;
  }

  .ping.ok {
    color: var(--vpn);
  }

  .ping.warn {
    color: var(--warn);
  }

  .ping.bad {
    color: var(--bad);
  }

  /* The test, row by row. A queued server holds an empty slot where its
     number will be; the one being tested has dots that hop and a light
     that runs along the row; a result lands into the slot and the row
     flashes once, red-tinted when the server did not answer. */
  .slot {
    display: inline-block;
    width: 22px;
    height: 4px;
    border-radius: 2px;
    background: var(--line);
    vertical-align: middle;
  }

  .dots {
    display: inline-flex;
    gap: 3px;
    vertical-align: middle;
  }

  .dots i {
    width: 4px;
    height: 4px;
    border-radius: 50%;
    background: var(--muted);
    animation: hop 0.9s ease-in-out infinite;
  }

  .dots i:nth-child(2) {
    animation-delay: 0.15s;
  }

  .dots i:nth-child(3) {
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

  .running::after,
  .landed::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    pointer-events: none;
  }

  .running::after {
    background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--text) 7%, transparent), transparent) no-repeat;
    background-size: 35% 100%;
    animation: sweep 1.3s ease-in-out infinite;
  }

  @keyframes sweep {
    from {
      background-position: -60% 0;
    }
    to {
      background-position: 160% 0;
    }
  }

  .landed::after {
    background: color-mix(in srgb, var(--text) 9%, transparent);
    animation: flash 0.9s ease-out forwards;
  }

  .landed.miss::after {
    background: color-mix(in srgb, var(--bad) 14%, transparent);
  }

  @keyframes flash {
    to {
      opacity: 0;
    }
  }

  .ping.fresh {
    animation: land 0.32s cubic-bezier(0.2, 0.8, 0.2, 1) both;
  }

  @keyframes land {
    from {
      opacity: 0;
      transform: translateY(5px) scale(0.9);
    }
  }

  .gap {
    flex: none;
    width: 28px;
  }
</style>
