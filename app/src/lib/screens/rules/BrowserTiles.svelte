<script lang="ts">
  import BrowserIcon from '../../components/BrowserIcon.svelte';
  import Icon from '../../components/Icon.svelte';
  import { ru } from '../../i18n/ru';
  import type { BrowserInfo } from '../../proto';

  // Friendly clickable tiles for choosing which installed browsers send all
  // their traffic through the VPN in Smart mode.
  let {
    browsers,
    selected,
    busy = new Set<string>(),
    disabled = false,
    compact = false,
    ontoggle,
  }: {
    browsers: readonly BrowserInfo[];
    /** Lowercased process names currently routed through the VPN. */
    selected: ReadonlySet<string>;
    /** Lowercased process names whose toggle is in flight. */
    busy?: ReadonlySet<string>;
    disabled?: boolean;
    compact?: boolean;
    ontoggle: (browser: BrowserInfo, next: boolean) => void;
  } = $props();

  const t = ru.rules;
</script>

<div class="grid" class:compact>
  {#each browsers as browser (browser.process.toLowerCase())}
    {@const key = browser.process.toLowerCase()}
    {@const on = selected.has(key)}
    {@const pending = busy.has(key)}
    <button
      type="button"
      role="switch"
      class="tile"
      class:on
      aria-checked={on}
      disabled={disabled || pending}
      title={`${browser.name} (${browser.process})`}
      onclick={() => ontoggle(browser, !on)}
    >
      <span class="ico">
        <BrowserIcon id={browser.id} size={compact ? 20 : 24} />
      </span>
      <span class="text">
        <span class="name">{browser.name}</span>
        <span class="state">{on ? t.browserVpn : t.browserSmart}</span>
      </span>
      <span class="pill" aria-hidden="true">
        {#if on}<Icon name="check" size={12} />{/if}
      </span>
    </button>
  {/each}
</div>

<style>
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 8px;
    width: 100%;
  }

  .grid.compact {
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 7px;
  }

  .tile {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
    padding: 9px 10px;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--surface);
    color: var(--text);
    text-align: left;
    transition:
      border-color var(--fast),
      background var(--fast),
      transform var(--fast);
  }

  .compact .tile {
    gap: 8px;
    padding: 7px 9px;
  }

  .tile:hover:not(:disabled) {
    border-color: color-mix(in srgb, var(--muted) 55%, var(--line));
    background: var(--surface-2);
  }

  .tile.on {
    border-color: color-mix(in srgb, var(--vpn) 52%, var(--line));
    background: color-mix(in srgb, var(--vpn) 8%, var(--surface));
  }

  .tile.on:hover:not(:disabled) {
    border-color: color-mix(in srgb, var(--vpn) 75%, var(--line));
    background: color-mix(in srgb, var(--vpn) 12%, var(--surface));
  }

  .tile:disabled {
    opacity: 0.65;
  }

  .ico {
    display: grid;
    flex: none;
    place-items: center;
    width: 34px;
    height: 34px;
    border: 1px solid var(--line);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--muted);
  }

  .compact .ico {
    width: 30px;
    height: 30px;
    border-radius: 7px;
  }

  .tile.on .ico {
    border-color: color-mix(in srgb, var(--vpn) 35%, var(--line));
    background: var(--surface);
  }

  .text {
    display: grid;
    flex: 1;
    gap: 1px;
    min-width: 0;
  }

  .name {
    overflow: hidden;
    font-weight: 500;
    line-height: 1.25;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .state {
    overflow: hidden;
    color: var(--muted);
    font-size: 11px;
    line-height: 1.25;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tile.on .state {
    color: var(--vpn);
  }

  .pill {
    display: grid;
    flex: none;
    place-items: center;
    width: 18px;
    height: 18px;
    border: 1.5px solid var(--line);
    border-radius: 50%;
    color: var(--bg);
    transition:
      border-color var(--fast),
      background var(--fast);
  }

  .tile:hover:not(:disabled) .pill {
    border-color: var(--muted);
  }

  .tile.on .pill {
    border-color: var(--vpn);
    background: var(--vpn);
  }
</style>
