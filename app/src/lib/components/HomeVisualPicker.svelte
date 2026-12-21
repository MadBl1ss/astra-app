<script lang="ts">
  import { ru } from '../i18n/ru';
  import type { HomeVisual } from '../prefs.svelte';
  import { win } from '../shell/window.svelte';
  import Globe from './Globe.svelte';
  import Icon from './Icon.svelte';
  import SettingRow from './SettingRow.svelte';
  import ShaderStage from './ShaderStage.svelte';
  import Starfield from './Starfield.svelte';

  let {
    error,
    value,
    disabled,
    onchange,
  }: {
    error?: string;
    value: HomeVisual;
    disabled: boolean;
    onchange: (visual: HomeVisual) => void;
  } = $props();

  const t = ru.settings;
  const options = [
    { visual: 'globe', label: t.homeVisualGlobe },
    { visual: 'orb', label: t.homeVisualOrb },
    { visual: 'horizon', label: t.homeVisualHorizon },
  ] as const;

  let group: HTMLDivElement | undefined = $state();
  let loaded = $state(false);
  let inView = $state(false);
  let visible = $state(document.visibilityState === 'visible');
  let hovered = $state<HomeVisual | null>(null);
  const active = $derived(inView && visible && win.shown);
  const preview = $derived(hovered ?? value);

  // Compile the shaders only when the picker is reached. Keep the canvases
  // when scrolling away, but run just the one preview the user is looking at.
  $effect(() => {
    if (!group) return;
    const observer = new IntersectionObserver(([entry]) => {
      inView = !!entry?.isIntersecting;
      if (inView) loaded = true;
    });
    observer.observe(group);
    const update = () => (visible = document.visibilityState === 'visible');
    document.addEventListener('visibilitychange', update);
    return () => {
      observer.disconnect();
      document.removeEventListener('visibilitychange', update);
    };
  });
</script>

<SettingRow wide label={t.homeVisual} note={t.homeVisualNote[preview]} {error}>
  {#snippet children(labelledby)}
    <div class="choices" bind:this={group} role="radiogroup" aria-labelledby={labelledby}>
      {#each options as { visual, label } (visual)}
        {@const still = preview !== visual}
        <label onpointerenter={() => (hovered = visual)} onpointerleave={() => (hovered = null)}>
          <input
            class="sr-only"
            type="radio"
            name="home-visual"
            value={visual}
            checked={value === visual}
            {disabled}
            onchange={() => {
              hovered = null;
              onchange(visual);
            }}
          />
          <span class="tile">
            <span class="sky" aria-hidden="true">
              {#if loaded}
                <Starfield active={false} suspended={!active} />
                <span class="model {visual}">
                  {#if visual === 'globe'}
                    <!-- A sample route, independent of the user's location and connection. -->
                    <Globe tone="ok" beam="flow" from={[-3.7, -38.5]} to={[52.4, 4.9]} rate={null} {active} suspended={!active} {still} />
                  {:else}
                    <!-- Start the glass at a bright fold so it reads even in a still thumbnail. -->
                    <ShaderStage
                      {visual}
                      initialPhase={visual === 'orb' ? 6.4 : undefined}
                      tone="ok"
                      beam="flow"
                      rate={null}
                      {active}
                      suspended={!active}
                      {still}
                    />
                  {/if}
                </span>
              {/if}
            </span>
            <span class="name">
              {label}
              {#if value === visual}<span class="check"><Icon name="check" size={17} /></span>{/if}
            </span>
          </span>
        </label>
      {/each}
    </div>
  {/snippet}
</SettingRow>

<style>
  .choices {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: var(--s3);
    width: 100%;
    margin-block: 3px;
  }

  label {
    position: relative;
  }

  .tile {
    display: block;
    overflow: hidden;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--surface-2);
    color: var(--muted);
    cursor: pointer;
    transition: border-color var(--fast), color var(--fast), background var(--fast);
  }

  label:hover input:enabled:not(:checked) + .tile {
    border-color: var(--muted);
    color: var(--text);
  }

  input:checked + .tile {
    border-color: var(--text);
    background: var(--text);
    color: var(--bg);
  }

  input:focus-visible + .tile {
    outline: 2px solid var(--text);
    outline-offset: 2px;
  }

  input:disabled + .tile {
    cursor: default;
    opacity: 0.6;
  }

  .sky {
    --a: var(--globe-ok-a);
    --b: var(--globe-ok-b);
    position: relative;
    display: block;
    aspect-ratio: 1.65;
    overflow: hidden;
    background: var(--sky);
  }

  label:nth-child(2) .sky > :global(canvas) {
    transform: rotate(180deg);
  }

  label:nth-child(3) .sky > :global(canvas) {
    transform: scaleX(-1);
  }

  .model {
    position: absolute;
    top: 50%;
    left: 50%;
    height: 100%;
    aspect-ratio: 1;
    transform: translate(-50%, -50%);
  }

  .globe {
    /* Sample the original dot lattice at twice the thumbnail size. */
    height: 200%;
    transform: translate(-50%, -50%) scale(0.5);
    background: radial-gradient(closest-side, color-mix(in srgb, var(--a) 30%, transparent) 73%, transparent);
  }

  :global([data-theme='dark']) .globe {
    filter: brightness(1.25);
  }

  .horizon {
    width: 100%;
    height: auto;
    aspect-ratio: 4 / 3;
  }

  .name {
    position: relative;
    display: grid;
    place-items: center;
    min-height: 34px;
    font-weight: 500;
  }

  .check {
    position: absolute;
    right: 10px;
    display: flex;
  }
</style>
