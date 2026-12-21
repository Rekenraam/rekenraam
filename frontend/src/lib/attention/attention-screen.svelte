<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import CircleExclamationPoint from '@lucide/svelte/icons/circle-exclamation-point';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import { useAttention } from './context.ts';
  import { attentionSummary } from './model.ts';
  import { formatInstant, needsActionLines, noteLines, refreshAllTargets, refreshKey, reviewAllClear, statusRows, type RefreshTarget, type ReviewLine } from './review.ts';
  import { authSessionQueryOptions } from '#lib/api/auth.ts';
  import { APIClientError } from '#lib/api/client.ts';
  import { refreshImportConnection } from '#lib/api/connections.ts';
  import { queueQuoteRefresh, runPricingRefresh } from '#lib/api/pricing.ts';
  import { getAPIClientErrorMessage } from '#lib/api-error-messages.ts';
  import { invalidateImportReads } from '#lib/imports/invalidate.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import Panel from '#lib/components/panel.svelte';

  const attention = useAttention();
  const queryClient = useQueryClient();
  const sessionQuery = createQuery(() => authSessionQueryOptions());
  const query = $derived(attention());
  const locale = $derived(getLocale());
  const summary = $derived(attentionSummary(query, locale));
  // The owner's zone, like the status rows; the browser's while the status is unreadable.
  const checkedAt = $derived(query.data ? formatInstant(query.data.checked_at, locale, query.data.status.time_zone || Intl.DateTimeFormat().resolvedOptions().timeZone) : '');
  const actions = $derived(query.data ? needsActionLines(query.data, locale) : []);
  const notes = $derived(query.data ? noteLines(query.data, locale) : []);
  const rows = $derived(query.data ? statusRows(query.data, locale) : []);
  const allClear = $derived(reviewAllClear(query.data, query.isError));

  type RefreshState = { state: 'running' } | { state: 'done'; message: string } | { state: 'failed'; message: string };
  let refreshes = $state<Record<string, RefreshState>>({});
  let refreshingAll = $state(false);
  const anyRefreshing = $derived(refreshingAll || Object.values(refreshes).some(entry => entry.state === 'running'));

  async function csrfToken(): Promise<string> {
    const token = sessionQuery.data?.csrf_token ?? (await sessionQuery.refetch()).data?.csrf_token;
    if (!token) throw new APIClientError({ status: 403, code: 'CSRF_INVALID' });
    return token;
  }

  async function start(target: RefreshTarget): Promise<string> {
    const token = await csrfToken();
    if (target.kind === 'connection') {
      await refreshImportConnection(target.id, token);
      // Connection writes are raw fetches the shell's write middleware never sees.
      await invalidateImportReads(queryClient);
      return m.review_refresh_done();
    }
    if (target.kind === 'source' && !target.fxRates) {
      const accepted = await queueQuoteRefresh(token, target.id);
      return m.review_refresh_queued({ count: accepted.queued_count, n: new Intl.NumberFormat(locale).format(accepted.queued_count) });
    }
    await runPricingRefresh(target.kind === 'source' ? { source_id: target.id, trigger: 'manual' } : { trigger: 'manual' }, token);
    return m.review_refresh_done();
  }

  /** A failed refresh stays visible on its row until the next attempt. */
  async function refresh(target: RefreshTarget) {
    const key = refreshKey(target);
    refreshes[key] = { state: 'running' };
    try {
      refreshes[key] = { state: 'done', message: await start(target) };
    } catch (error) {
      refreshes[key] = { state: 'failed', message: m.review_refresh_failed({ reason: getAPIClientErrorMessage(error) }) };
    }
  }

  async function refreshAll() {
    if (!query.data) return;
    refreshingAll = true;
    try {
      for (const target of refreshAllTargets(query.data.status)) await refresh(target);
    } finally {
      refreshingAll = false;
      await query.refetch();
    }
  }

  async function refreshOne(target: RefreshTarget) {
    await refresh(target);
    await query.refetch();
  }

  const toneClass = { failed: 'text-danger', attention: 'text-warning', checking: 'text-muted' } as const;
  const buttonClass = 'inline-flex min-h-11 items-center justify-center gap-2 rounded-(--radius-control) border border-border px-4 text-sm font-semibold text-foreground hover:bg-control-hover disabled:opacity-50';
</script>

{#snippet lineList(lines: ReviewLine[], label: string)}
  <ul class="mt-3 divide-y divide-border" aria-label={label}>
    {#each lines as line (line.key)}
      <li class="flex items-start gap-3 py-3">
        <CircleExclamationPoint size={18} aria-hidden="true" class="mt-3 shrink-0 {toneClass[line.tone]}" />
        <div class="min-w-0">
          <a href={line.href} class="inline-flex min-h-11 items-center text-sm font-medium text-foreground underline decoration-border underline-offset-4 hover:decoration-foreground">{line.text}</a>
          {#if line.detail}<p class="text-sm text-muted">{line.detail}</p>{/if}
        </div>
      </li>
    {/each}
  </ul>
{/snippet}

<div class="space-y-4">
  <Panel>
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div aria-live="polite">
        <h2 class="text-lg font-semibold">{summary.label}</h2>
        {#if checkedAt}<p class="mt-1 text-sm text-muted">{m.attention_checked_at({ when: checkedAt })}</p>{/if}
        {#if allClear}<p class="mt-2 text-sm text-muted">{m.attention_clear()}</p>{/if}
      </div>
      <div class="flex flex-wrap gap-2">
        <button type="button" disabled={query.isFetching} onclick={() => query.refetch()} class={buttonClass}>{m.attention_retry()}</button>
        {#if query.data && refreshAllTargets(query.data.status).length > 0}
          <button type="button" disabled={anyRefreshing} onclick={refreshAll} class={buttonClass}>
            <RefreshCw size={16} aria-hidden="true" />{refreshingAll ? m.review_refreshing() : m.review_refresh_all()}
          </button>
        {/if}
      </div>
    </div>
    {#if query.isError}<p role="alert" class="mt-3 text-sm text-danger">{m.attention_source_error()}</p>{/if}
  </Panel>

  <!-- A failed refresh keeps TanStack's last data; never show it as current (validate-and-ship item 90). -->
  {#if query.data && !query.isError}
    <Panel>
      <section aria-labelledby="review-needs-action">
        <h2 id="review-needs-action" class="text-base font-semibold">{m.review_needs_action()}</h2>
        {#if actions.length > 0}
          {@render lineList(actions, m.review_needs_action())}
        {:else if query.data.complete}
          <p class="mt-2 text-sm text-muted">{m.review_needs_action_empty()}</p>
        {/if}
        {#if !query.data.complete}<p class="mt-2 text-sm text-muted">{m.review_needs_action_checking()}</p>{/if}
      </section>
    </Panel>

    <Panel>
      <section aria-labelledby="review-notes">
        <h2 id="review-notes" class="text-base font-semibold">{m.review_notes()}</h2>
        {#if notes.length > 0}
          {@render lineList(notes, m.review_notes())}
        {:else}
          <p class="mt-2 text-sm text-muted">{m.review_notes_empty()}</p>
        {/if}
      </section>
    </Panel>

    <Panel>
      <section aria-labelledby="review-status">
        <h2 id="review-status" class="text-base font-semibold">{m.review_status()}</h2>
        {#if query.data.status.state !== 'ready'}
          <p role="alert" class="mt-2 text-sm text-danger">{m.review_status_error()}</p>
        {:else}
          <ul class="mt-3 divide-y divide-border" aria-label={m.review_status()}>
            {#each rows as row (row.key)}
              {const local = $derived(refreshes[row.refresh ? refreshKey(row.refresh) : ''])}
              <li class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3">
                <div class="min-w-0">
                  <a href={row.href} class="inline-flex min-h-11 items-center text-sm font-medium text-foreground underline decoration-border underline-offset-4 hover:decoration-foreground">{row.title}</a>
                  {#each row.lines as line, index (index)}
                    <p class="text-sm {line.failed ? 'text-danger' : 'text-muted'}">{line.text}</p>
                  {/each}
                  {#if local?.state === 'running'}
                    <p class="text-sm text-muted" role="status">{m.review_refreshing()}</p>
                  {:else if local}
                    <p class="text-sm {local.state === 'failed' ? 'text-danger' : 'text-muted'}" role={local.state === 'failed' ? 'alert' : 'status'}>{local.message}</p>
                  {/if}
                </div>
                {#if row.refresh}
                  {const target = $derived(row.refresh)}
                  <button type="button" disabled={anyRefreshing || row.running} onclick={() => refreshOne(target)} aria-label={m.review_refresh_named({ name: row.title })} class={buttonClass}>
                    <RefreshCw size={16} aria-hidden="true" />{m.review_refresh()}
                  </button>
                {/if}
              </li>
            {/each}
          </ul>
          {#if query.data.status.market_sources.length === 0}<p class="mt-2 text-sm text-muted">{m.review_status_sources_empty()}</p>{/if}
          {#if query.data.status.connections.length === 0}<p class="mt-2 text-sm text-muted">{m.review_status_connections_empty()}</p>{/if}
        {/if}
      </section>
    </Panel>
  {/if}
</div>
