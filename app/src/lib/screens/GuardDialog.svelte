<script lang="ts">
  import Button from '../components/Button.svelte';
  import Dialog from '../components/Dialog.svelte';
  import Icon, { type IconName } from '../components/Icon.svelte';
  import { ru } from '../i18n/ru';
  import type { GuardLook } from '../guard';

  // How Kill-switch behaves in each situation, with a way to toggle it right
  // while reading about it (mirrors ModeDialog).
  let {
    enabled,
    status,
    ontoggle,
    onsettings,
    onclose,
  }: {
    enabled: boolean;
    status: GuardLook;
    ontoggle: (on: boolean) => void;
    onsettings: () => void;
    onclose: () => void;
  } = $props();

  const t = ru.guardDialog;
  const active = $derived(status === 'on' || status === 'blocking');
  const icons: readonly IconName[] = ['shield', 'lock', 'unlock'];
</script>

<Dialog title={t.title} width={580} {onclose}>
  <p class="intro">{t.intro}</p>

  <div class="status" class:on={status === 'on'} class:warn={status === 'not_ready' || status === 'blocking'}>
    <span class="badge"><Icon name={active ? 'lock' : 'unlock'} size={17} /></span>
    <span class="state">
      <strong>{t.title}</strong>
      <span role="status">{ru.quick.guardStatus[status]}</span>
    </span>
    <Button variant="ghost" onclick={() => ontoggle(!enabled)}>
      {enabled ? t.turnOff : t.turnOn}
    </Button>
  </div>
  {#if status === 'not_ready'}
    <p class="warning" role="alert">{ru.quick.guardNotReadyHint}</p>
  {/if}

  <div class="cards">
    {#each t.cards as card, i (card.title)}
      <section class="card" class:accent={i === 1}>
        <span class="ico"><Icon name={icons[i] ?? 'info'} size={16} /></span>
        <div class="text">
          <h3>{card.title}</h3>
          <p>{card.body}</p>
        </div>
      </section>
    {/each}
  </div>

  <p class="foot"><Icon name="info" size={14} /><span>{t.footnote}</span></p>

  {#snippet actions()}
    <Button variant="ghost" icon="settings" onclick={onsettings}>{t.settings}</Button>
    <Button onclick={onclose}>{t.close}</Button>
  {/snippet}
</Dialog>

<style>
  .intro {
    margin-top: -4px;
    color: var(--muted);
  }

  .status {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--bg);
  }

  .status.on {
    border-color: color-mix(in srgb, var(--vpn) 45%, var(--line));
  }

  .badge {
    display: grid;
    flex: none;
    place-items: center;
    width: 30px;
    height: 30px;
    border: 1px solid var(--line);
    border-radius: var(--r-ctl);
    background: var(--surface-2);
    color: var(--muted);
  }

  .status.on .badge {
    border-color: color-mix(in srgb, var(--vpn) 45%, var(--line));
    color: var(--vpn);
  }

  .state {
    display: grid;
    flex: 1;
    gap: 1px;
    min-width: 0;
  }

  .state strong {
    font-weight: 600;
  }

  .state span {
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  .status.on .state span {
    color: var(--vpn);
  }

  .status.warn .state span, .status.warn .badge, .warning {
    color: var(--warn);
  }

  .cards {
    display: grid;
    gap: 8px;
  }

  .card {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border: 1px solid var(--line);
    border-radius: var(--r-card);
    background: var(--bg);
    line-height: 1.45;
  }

  .card.accent {
    border-color: color-mix(in srgb, var(--text) 28%, var(--line));
  }

  .ico {
    display: grid;
    flex: none;
    place-items: center;
    width: 26px;
    height: 26px;
    margin-top: 1px;
    border-radius: var(--r-ctl);
    background: var(--surface-2);
    color: var(--muted);
  }

  .card.accent .ico {
    color: var(--text);
  }

  .text {
    display: grid;
    gap: 3px;
    min-width: 0;
  }

  h3 {
    font-size: var(--fs-body);
    font-weight: 600;
  }

  .text p {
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

  @media (max-height: 620px) {
    .intro {
      display: none;
    }

    .card {
      padding: 8px 10px;
      line-height: 1.35;
    }
  }
</style>
