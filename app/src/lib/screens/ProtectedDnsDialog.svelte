<script lang="ts">
  import Button from '../components/Button.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Icon from '../components/Icon.svelte';
  import { ru } from '../i18n/ru';

  // Shown right after switching Smart mode DNS to Protected. Cannot be
  // dismissed for 5 seconds so the outage trade-off for direct sites is read.
  const LOCK_SECONDS = 5;

  let {
    onclose,
    onrevert,
  }: {
    onclose: () => void;
    onrevert: () => void;
  } = $props();

  const t = ru.protectedDnsDialog;
  let left = $state(LOCK_SECONDS);

  $effect(() => {
    if (left <= 0) return;
    const timer = setTimeout(() => {
      left -= 1;
    }, 1000);
    return () => clearTimeout(timer);
  });

  function close(): void {
    if (left > 0) return;
    onclose();
  }

  function revert(): void {
    if (left > 0) return;
    onrevert();
  }
</script>

<Dialog title={t.title} width={480} onclose={close}>
  <div class="warn" role="alert">
    <span class="ico"><Icon name="alert" size={16} /></span>
    <p>{t.warn}</p>
  </div>

  <div class="box">
    <h3>{t.whatTitle}</h3>
    <ul>
      {#each t.steps as step (step)}
        <li>{step}</li>
      {/each}
    </ul>
    <p class="local">{t.localNote}</p>
  </div>

  <p class="foot"><Icon name="info" size={14} /><span>{t.foot}</span></p>

  {#snippet actions()}
    <Button variant="ghost" disabled={left > 0} onclick={revert}>{t.revert}</Button>
    <span class="confirm">
      <Button disabled={left > 0} onclick={close}>
        {left > 0 ? t.confirmWait(left) : t.confirm}
      </Button>
    </span>
  {/snippet}
</Dialog>

<style>
  .warn {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border: 1px solid color-mix(in srgb, var(--warn) 45%, var(--line));
    border-radius: var(--r-card);
    background: var(--bg);
    line-height: 1.45;
  }

  .ico {
    display: flex;
    flex: none;
    margin-top: 2px;
    color: var(--warn);
  }

  .box {
    display: grid;
    gap: 8px;
    padding: 10px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--bg);
    line-height: 1.45;
  }

  h3 {
    font-size: var(--fs-body);
    font-weight: 600;
  }

  ul {
    display: grid;
    gap: 6px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    position: relative;
    padding-left: 14px;
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  li::before {
    content: '';
    position: absolute;
    top: 0.6em;
    left: 2px;
    width: 4px;
    height: 4px;
    border-radius: 50%;
    background: var(--muted);
  }

  .local {
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .foot {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    color: var(--muted);
    font-size: var(--fs-cap);
    line-height: 1.4;
  }

  .foot :global(svg) {
    flex: none;
    margin-top: 1px;
  }

  .confirm :global(button) {
    min-width: 112px;
    justify-content: center;
    font-variant-numeric: tabular-nums;
  }
</style>
