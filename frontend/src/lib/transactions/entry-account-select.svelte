<script lang="ts">
  import Search from '@lucide/svelte/icons/search';
  import { tick } from 'svelte';
  import { autofocus } from '#lib/components/autofocus.ts';
  import SelectedChoice from '#lib/components/selected-choice.svelte';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import { filterEntryAccountGroups, type EntryAccountGroup } from './entry-account-options.ts';

  let { label, groups, value, held, onchange, inputClass, labelClass, required, disabled, describedby }: {
    label: string;
    groups: readonly EntryAccountGroup[];
    value: string;
    held?: { label: string; disabled?: boolean };
    onchange: (value: string) => void;
    inputClass: string;
    labelClass: string;
    required?: boolean;
    disabled?: boolean;
    describedby?: string;
  } = $props();

  const id = $props.id();
  let filtering = $state(false);
  let query = $state('');
  let toggle = $state<HTMLButtonElement>();
  let select = $state<HTMLSelectElement>();
  const filterLabel = $derived(m.transactions_filter_account_options({ field: label }));
  const shown = $derived(filterEntryAccountGroups(groups, query, value));
  const number = $derived(new Intl.NumberFormat(getLocale()));
  const filterStatus = $derived(!filtering || disabled || !query.trim() ? '' : shown.matches === 0
    ? m.accounts_no_results_title()
    : m.transactions_filter_account_count({ count: shown.matches, n: number.format(shown.matches) }));

  function closeFilter() {
    filtering = false;
    query = '';
  }

  async function filterKeydown(event: KeyboardEvent) {
    if (event.isComposing) return;
    if (event.key === 'Enter') {
      event.preventDefault();
      select?.focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      closeFilter();
      await tick();
      toggle?.focus();
    }
  }
</script>

<div class="min-w-0">
  <label for={id} class={labelClass}>{label}</label>
  {#if filtering && !disabled}
    <input id={`${id}-filter`} type="search" bind:value={query} class={inputClass} aria-label={filterLabel}
      placeholder={m.transactions_filter_account_placeholder()} onkeydown={filterKeydown} {@attach autofocus} />
  {/if}
  <div class="flex min-w-0 items-end gap-1.5">
    <select {id} bind:this={select} {value} class={`${inputClass} min-w-0`} {required} {disabled}
      aria-invalid={describedby ? true : undefined} aria-describedby={describedby}
      onchange={(event) => {
        onchange(event.currentTarget.value);
        closeFilter();
      }}
    >
      <option value="">—</option>
      {#if held}
        <option {value} disabled={held.disabled}>{held.label}</option>
      {/if}
      {#each shown.groups as group (group.key)}
        <optgroup label={group.label}>
          {#each group.options as option (option.value)}
            <option value={option.value}>{option.label}</option>
          {/each}
        </optgroup>
      {/each}
    </select>
    {#if !disabled}
      <button bind:this={toggle} type="button" aria-label={filterLabel} title={filterLabel} aria-expanded={filtering}
        aria-controls={filtering ? `${id}-filter` : undefined}
        class="inline-flex h-10 w-11 shrink-0 items-center justify-center rounded-(--radius-control) border border-border bg-control text-foreground hover:bg-control-hover"
        onclick={() => { if (filtering) closeFilter(); else filtering = true; }}>
        <Search size={16} aria-hidden="true" />
      </button>
    {/if}
  </div>
  <!-- A held choice's status ends its label, where a phone's select cuts it off (https://github.com/Rekenraam/rekenraam/issues/79). -->
  <SelectedChoice for={id} label={held?.label} />
  <p role="status" class={['text-xs text-muted', { 'mt-1': filterStatus !== '' }]}>{filterStatus}</p>
</div>
