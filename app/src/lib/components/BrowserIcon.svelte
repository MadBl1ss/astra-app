<script lang="ts">
  import arc from '../assets/browsers/arc.svg';
  import brave from '../assets/browsers/brave.svg';
  import chrome from '../assets/browsers/chrome.svg';
  import chromium from '../assets/browsers/chromium.svg';
  import comet from '../assets/browsers/comet.svg';
  import edge from '../assets/browsers/edge.svg';
  import firefox from '../assets/browsers/firefox.svg';
  import floorp from '../assets/browsers/floorp.svg';
  import librewolf from '../assets/browsers/librewolf.svg';
  import opera from '../assets/browsers/opera.svg';
  import operagx from '../assets/browsers/operagx.svg';
  import thorium from '../assets/browsers/thorium.svg';
  import tor from '../assets/browsers/tor.png';
  import vivaldi from '../assets/browsers/vivaldi.svg';
  import waterfox from '../assets/browsers/waterfox.svg';
  import yandex from '../assets/browsers/yandex.png';
  import zen from '../assets/browsers/zen.svg';
  import Icon from './Icon.svelte';

  const ICONS: Record<string, string> = {
    arc,
    brave,
    chrome,
    chromium,
    comet,
    edge,
    firefox,
    floorp,
    librewolf,
    opera,
    operagx,
    thorium,
    tor,
    vivaldi,
    waterfox,
    yandex,
    zen,
  };

  let { id, size = 22 }: { id: string; size?: number } = $props();
  const src = $derived(ICONS[id] ?? null);
</script>

{#if src}
  <img {src} width={size} height={size} alt="" aria-hidden="true" draggable="false" />
{:else}
  <Icon name="globe" size={size - 2} />
{/if}

<style>
  img {
    display: block;
    flex: none;
    object-fit: contain;
    user-select: none;
  }
</style>
