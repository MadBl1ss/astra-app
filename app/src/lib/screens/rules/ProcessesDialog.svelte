<script lang="ts">
  import Button from '../../components/Button.svelte';
  import Dialog from '../../components/Dialog.svelte';
  import Empty from '../../components/Empty.svelte';
  import Field from '../../components/Field.svelte';
  import Icon from '../../components/Icon.svelte';
  import Loading from '../../components/Loading.svelte';
  import { ru } from '../../i18n/ru';
  import { matchesProcess, mergeProcesses, type ProcessItem } from '../../procs';
  import type { RuleListName } from '../../proto';
  import { enrichProcesses } from '../../shell/procs';
  import { daemon } from '../../store.svelte';

  // Running programs from the daemon, enriched in the user's session with open
  // window titles, human-readable exe descriptions, and real .exe icons. A
  // click adds the process name (.exe) to the active rule list; the dialog
  // stays open so several can be added in one go.
  let {
    list,
    listTitle,
    have,
    onadd,
    onclose,
  }: {
    list: RuleListName;
    listTitle: string;
    /** Programs already in this list, lowercased. */
    have: Set<string>;
    onadd: (name: string) => Promise<boolean>;
    onclose: () => void;
  } = $props();

  const t = ru.processes;
  let all = $state<ProcessItem[] | null>(null);
  let failed = $state<string | null>(null);
  let query = $state('');
  let brokenIcons = $state<Set<string>>(new Set());

  $effect(() => {
    let alive = true;
    void (async () => {
      try {
        const r = await daemon.call('rules.processes');
        if (!alive) return;
        // Show the daemon's process list immediately, then fill in icons and
        // window titles once Win32 enrichment finishes.
        all = mergeProcesses(r.processes, null);
        const enriched = await enrichProcesses(r.processes);
        if (!alive) return;
        all = mergeProcesses(r.processes, enriched);
      } catch (err) {
        if (!alive) return;
        all = [];
        failed = (err as Error).message;
      }
    })();
    return () => {
      alive = false;
    };
  });

  function markBroken(key: string): void {
    const next = new Set(brokenIcons);
    next.add(key);
    brokenIcons = next;
  }

  const shown = $derived((all ?? []).filter((p) => matchesProcess(p, query)));
</script>

<Dialog title={t.title} width={560} {onclose}>
  <Field label={t.search} hideLabel icon="search" placeholder={t.search} bind:value={query} />
  <div class="box" data-list={list}>
    {#if all === null}
      <Loading label={t.loading} rows={5} />
    {:else if failed}
      <Empty compact icon="alert" title={failed} />
    {:else if all.length === 0}
      <Empty compact icon="app" title={t.empty} />
    {:else if shown.length === 0}
      <Empty compact icon="search" title={t.nothing} />
    {:else}
      <ul>
        {#each shown as p (p.path || p.name)}
          {@const key = p.path || p.name}
          {@const inList = have.has(p.name.toLowerCase())}
          {@const showExe = p.label.toLowerCase() !== p.name.toLowerCase()}
          {@const spoken = showExe ? `${p.label} (${p.name})` : p.name}
          <li>
            <button
              type="button"
              disabled={inList}
              aria-label={inList ? `${spoken}: ${t.inList}` : t.addTo(spoken, listTitle)}
              onclick={() => onadd(p.name)}
            >
              <span class="ico">
                {#if p.icon && !brokenIcons.has(key)}
                  <img src={p.icon} alt="" width="20" height="20" onerror={() => markBroken(key)} />
                {:else}
                  <Icon name="app" size={18} />
                {/if}
              </span>
              <span class="text">
                <span class="head">
                  <span class="name" title={p.label}>{p.label}</span>
                  {#if showExe}<span class="exe">{p.name}</span>{/if}
                </span>
                {#if p.path}<span class="path" title={p.path}>{p.path}</span>{/if}
              </span>
              {#if inList}<span class="mark"><Icon name="check" size={14} />{t.inList}</span>{:else}<Icon name="plus" size={15} />{/if}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
  {#snippet actions()}
    <Button variant="ghost" onclick={onclose}>{t.close}</Button>
  {/snippet}
</Dialog>

<style>
  .box {
    height: min(360px, 54vh);
    margin: 0 -6px;
    overflow-y: auto;
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 46px;
    padding: 5px 8px;
    border: 0;
    border-radius: var(--r-ctl);
    background: transparent;
    text-align: left;
  }

  button:hover:not(:disabled) {
    background: var(--surface-2);
  }

  button:focus-visible {
    outline-offset: -2px;
  }

  button:disabled {
    cursor: default;
  }

  .ico {
    display: grid;
    place-items: center;
    flex: none;
    width: 24px;
    height: 24px;
    color: var(--muted);
  }

  .ico img {
    display: block;
    width: 20px;
    height: 20px;
    border-radius: 4px;
    object-fit: contain;
  }

  .text {
    display: grid;
    flex: 1;
    gap: 1px;
    min-width: 0;
  }

  .head {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .name,
  .path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .name {
    min-width: 0;
  }

  .exe {
    flex: none;
    color: var(--muted);
    font-family: var(--font-mono);
    font-size: var(--fs-cap);
  }

  .path {
    color: var(--muted);
    font-size: var(--fs-cap);
  }

  button :global(svg) {
    color: var(--muted);
  }

  .mark {
    display: flex;
    align-items: center;
    gap: 4px;
    color: var(--muted);
    font-size: var(--fs-cap);
  }
</style>
