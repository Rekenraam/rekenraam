<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { untrack } from 'svelte';
  import { payeeSuggestionsQueryOptions, type PayeeSuggestion } from '#lib/api/payees.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { trimPayeeName } from '#lib/transactions/payee-matching.ts';

  /**
   * Finds an active payee by name among all of them, not only the first page
   * of the payee list (https://github.com/Rekenraam/rekenraam/issues/64).
   * Uses the ranked lookup the transaction editor uses, so typos and other
   * word orders still find the payee.
   */
  let {
    id,
    label,
    disabled = false,
    focusOnMount = false,
    onselect
  }: {
    id: string;
    label: string;
    disabled?: boolean;
    /** Focus the field when it appears, as after the owner clears a chosen payee. */
    focusOnMount?: boolean;
    onselect: (payee: PayeeSuggestion) => void;
  } = $props();

  let search = $state('');
  let debounced = $state('');
  const term = $derived(trimPayeeName(search));
  const tooLong = $derived(new TextEncoder().encode(term).length > 200);

  $effect(() => {
    const next = tooLong ? '' : term;
    const timer = setTimeout(() => { debounced = next; }, 250);
    return () => clearTimeout(timer);
  });

  const query = createQuery(() => payeeSuggestionsQueryOptions(debounced));
  const settled = $derived(debounced !== '' && debounced === term && query.fetchStatus === 'idle');
  const results = $derived(settled && query.isSuccess && query.data.q === debounced ? query.data.payees : []);

  function choose(payee: PayeeSuggestion) {
    search = '';
    debounced = '';
    onselect(payee);
  }
</script>

<div>
  <label class="text-xs font-medium text-muted" for={id}>{label}</label>
  <input
    {id}
    type="search"
    autocomplete="off"
    class="mt-1 w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-foreground disabled:opacity-60"
    placeholder={m.payees_search_placeholder()}
    {disabled}
    bind:value={search}
    {@attach (node) => { if (untrack(() => focusOnMount)) node.focus(); }}
  />
  <div aria-live="polite">
    {#if term !== '' && tooLong}
      <p class="mt-1 text-xs text-muted">{m.payees_search_too_long()}</p>
    {:else if term !== '' && !settled}
      <p class="mt-1 text-xs text-muted">{m.payees_search_searching()}</p>
    {:else if settled && query.isError}
      <p class="mt-1 text-xs text-danger" role="alert">
        {m.payees_search_error()}
        <button type="button" class="ml-1 font-medium text-foreground underline" onclick={() => query.refetch()}>
          {m.payees_search_retry()}
        </button>
      </p>
    {:else if settled && results.length === 0}
      <p class="mt-1 text-xs text-muted">{m.payees_search_empty()}</p>
    {/if}
  </div>
  {#if results.length > 0}
    <ul class="mt-1 rounded-(--radius-control) border border-border bg-surface text-sm" aria-label={m.payees_search_results()}>
      {#each results as payee (payee.id)}
        <li>
          <button
            type="button"
            class="w-full px-3 py-2 text-left text-foreground wrap-anywhere hover:bg-row-hover disabled:opacity-60"
            {disabled}
            onclick={() => choose(payee)}
          >
            {payee.name}
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>
