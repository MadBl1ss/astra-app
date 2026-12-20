<script lang="ts">
  import { tick, untrack } from 'svelte';
  import Button from '../../components/Button.svelte';
  import Dialog from '../../components/Dialog.svelte';
  import Field from '../../components/Field.svelte';
  import Icon from '../../components/Icon.svelte';
  import { importFlow } from '../../deeplink.svelte';
  import { ru } from '../../i18n/ru';
  import { readClipboardText } from '../../shell/clipboard';
  import { daemon } from '../../store.svelte';
  import { cleanLinkInput, linkKind, parseAstraDeepLink } from '../../sublink';

  // One field takes either kind of link: a single server (vless://…) is
  // added as is, anything else is a subscription, downloaded right away —
  // https://… or a link a provider made for its app (happ://add/…), which
  // the daemon unwraps. What the daemon objects to is shown under the
  // field, in its own words.
  let {
    onclose,
    onadded,
    initialLink = '',
    initialName = '',
    fromDeepLink = false,
    nonce = 0,
  }: {
    onclose: () => void;
    onadded: (id: string) => void;
    initialLink?: string;
    initialName?: string;
    fromDeepLink?: boolean;
    nonce?: number;
  } = $props();

  const t = ru.addDialog;
  let link = $state('');
  let name = $state('');
  let error = $state<string | null>(null);
  let pasteNote = $state<string | null>(null);
  let busy = $state(false);
  let input: HTMLInputElement | undefined = $state();

  // Re-apply prefilled link when opened from astra:// or clipboard hint
  // (including when a second deep link arrives while the dialog is open).
  $effect(() => {
    void nonce;
    const nextLink = initialLink;
    const nextName = initialName;
    untrack(() => {
      if (nextLink) {
        link = nextLink;
        name = nextName;
        error = null;
        pasteNote = null;
      }
    });
  });

  const isSub = $derived(linkKind(link) === 'sub');

  async function pasteFromClipboard(): Promise<void> {
    error = null;
    pasteNote = null;
    const raw = await readClipboardText(true);
    const cleaned = raw ? cleanLinkInput(raw) : '';
    if (!cleaned) {
      pasteNote = t.clipboardEmpty;
      return;
    }
    const deep = parseAstraDeepLink(cleaned);
    if (deep) {
      link = deep.url;
      if (deep.name && !name.trim()) name = deep.name;
    } else {
      link = cleaned;
    }
    importFlow.markSeen(cleaned);
    importFlow.markSeen(link);
    void tick().then(() => input?.focus());
  }

  async function submit(): Promise<void> {
    const value = link.trim();
    if (!value) {
      error = t.empty;
      return;
    }
    error = null;
    pasteNote = null;
    busy = true;
    try {
      // Not a link at all goes to subs.add too: its refusal explains what a
      // subscription link looks like, apps' links included.
      if (linkKind(value) === 'server') {
        const res = await daemon.call('subs.addLink', { link: value });
        importFlow.markSeen(value);
        onadded(res.id);
      } else {
        const res = await daemon.call('subs.add', name.trim() ? { url: value, name: name.trim() } : { url: value });
        importFlow.markSeen(value);
        onadded(res.id);
      }
      onclose();
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = false;
    }
    // The field was disabled while waiting and lost the focus; the fix is
    // typed there.
    if (error) void tick().then(() => input?.focus());
  }
</script>

<Dialog title={t.title} width={500} {onclose}>
  {#if fromDeepLink}
    <p class="deeplink"><Icon name="link" size={14} /><span>{t.deepLinkNote}</span></p>
  {/if}
  <Field
    label={t.link}
    bind:value={link}
    bind:input
    placeholder={t.placeholder}
    inputmode="url"
    mono
    {error}
    note={pasteNote ?? (isSub ? (busy ? t.busySub : t.privacy) : t.note)}
    disabled={busy}
    onkeydown={() => (pasteNote = null)}
    onenter={submit}
  />
  {#if isSub}
    <Field label={t.name} bind:value={name} placeholder={t.namePlaceholder} disabled={busy} onenter={submit} />
  {/if}
  {#snippet actions()}
    <span class="paste-act">
      <Button variant="ghost" icon="clipboard" disabled={busy} onclick={pasteFromClipboard}>{t.paste}</Button>
    </span>
    <Button variant="ghost" onclick={onclose}>{t.cancel}</Button>
    <Button icon="plus" {busy} onclick={submit}>{t.submit}</Button>
  {/snippet}
</Dialog>

<style>
  .deeplink {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 8px 10px;
    border: 1px solid color-mix(in srgb, var(--vpn) 35%, var(--line));
    border-radius: var(--r-ctl);
    background: color-mix(in srgb, var(--vpn) 8%, var(--surface-2));
    color: var(--text);
    font-size: var(--fs-cap);
    line-height: 1.4;
  }

  .deeplink :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--vpn);
  }

  .paste-act {
    margin-right: auto;
  }
</style>
