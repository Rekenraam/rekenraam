<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { getPendingImportArchiveImpact, type ImportArchiveReferenceKind } from '#lib/api/imports.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';

  let { kind, id, effectiveFrom = '', disabled = false }: {
    kind: ImportArchiveReferenceKind;
    id: number;
    effectiveFrom?: string;
    disabled?: boolean;
  } = $props();

  const impact = createQuery(() => ({
    queryKey: ['pending-import-archive-impact', kind, id, effectiveFrom] as const,
    queryFn: ({ queryKey: [, referenceKind, referenceId, date], signal }) =>
      getPendingImportArchiveImpact(referenceKind, referenceId, date, signal),
    gcTime: 0,
    retry: false
  }));

  const number = $derived(new Intl.NumberFormat(getLocale()));
</script>

<div class="space-y-2 text-sm text-muted" role="status">
  {#if impact.isFetching || impact.isPending}
    <p>{m.import_archive_warning_loading()}</p>
  {:else if impact.isError}
    <p>{m.import_archive_warning_error()}</p>
  {:else if impact.data}
    {@const result = impact.data}
    {#if result.affected_batches === 0}
      <p>{m.import_archive_warning_zero()}</p>
    {:else}
      <p>{m.import_archive_warning_batches({ count: number.format(result.affected_batches) })}</p>
      {#if result.newly_ineligible_rows > 0}
        <p>{m.import_archive_warning_ineligible({ count: number.format(result.newly_ineligible_rows) })}</p>
      {/if}
      {#if result.may_need_review_rows > 0}
        <p>{m.import_archive_warning_review({ count: number.format(result.may_need_review_rows) })}</p>
      {/if}
    {/if}
    {#if result.dividend_defaults_omitted}
      <p>{m.import_archive_warning_dividend_defaults()}</p>
    {/if}
  {/if}
  {#if impact.isError || (impact.data && (impact.data.affected_batches > 0 || impact.data.dividend_defaults_omitted))}
    <a href={disabled ? undefined : '/app/ledger/import'} aria-disabled={disabled || undefined}
      class="inline-flex min-h-11 items-center font-semibold underline underline-offset-2">{m.import_archive_warning_open_imports()}</a>
  {/if}
</div>
