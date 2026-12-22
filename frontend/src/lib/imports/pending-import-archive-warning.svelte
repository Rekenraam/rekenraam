<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { getReferenceArchiveImpact, type ImportArchiveReferenceKind } from '#lib/api/imports.ts';
  import { APIClientError } from '#lib/api/client.ts';
  import { getAPIClientErrorMessage } from '#lib/api-error-messages.ts';
  import { importsPath } from '#lib/imports/views.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';

  let { kind, id, effectiveFrom = '', disabled = false }: {
    kind: ImportArchiveReferenceKind;
    id: number;
    effectiveFrom?: string;
    disabled?: boolean;
  } = $props();

  const impact = createQuery(() => ({
    queryKey: ['reference-archive-impact', kind, id, effectiveFrom] as const,
    queryFn: ({ queryKey: [, referenceKind, referenceId, date], signal }) =>
      getReferenceArchiveImpact(referenceKind, referenceId, date, signal),
    gcTime: 0,
    retry: false
  }));

  const pendingImports = $derived(impact.data?.pending_imports);
  const number = $derived(new Intl.NumberFormat(getLocale()));
</script>

<div class="space-y-2 text-sm text-muted" role="status">
  {#if impact.isFetching || impact.isPending}
    <p>{m.import_archive_warning_loading()}</p>
  {:else if impact.isError}
    <p>{impact.error instanceof APIClientError && impact.error.code === 'REFERENCE_VERSION_BACKDATED'
      ? getAPIClientErrorMessage(impact.error)
      : m.import_archive_warning_error()}</p>
  {:else if pendingImports}
    {const result = $derived(pendingImports)}
    {#if result.affected_batches === 0}
      <p>{m.import_archive_warning_zero()}</p>
    {:else}
      <p>{m.import_archive_warning_batches({ count: number.format(result.affected_batches) })}</p>
      {#if result.newly_ineligible_rows > 0}
        <p>{m.import_archive_warning_ineligible({ count: number.format(result.newly_ineligible_rows) })}</p>
        <p>{m.import_archive_warning_repair()}</p>
      {/if}
      {#if result.may_need_review_rows > 0}
        <p>{m.import_archive_warning_review({ count: number.format(result.may_need_review_rows) })}</p>
      {/if}
    {/if}
    {#if result.dividend_defaults_omitted}
      <p>{m.import_archive_warning_dividend_defaults()}</p>
    {/if}
  {/if}
  {#if impact.isError || (pendingImports && (pendingImports.affected_batches > 0 || pendingImports.dividend_defaults_omitted))}
    <a href={disabled ? undefined : importsPath} aria-disabled={disabled || undefined}
      class="inline-flex min-h-11 items-center font-semibold underline underline-offset-2">{m.import_archive_warning_open_imports()}</a>
  {/if}
</div>
