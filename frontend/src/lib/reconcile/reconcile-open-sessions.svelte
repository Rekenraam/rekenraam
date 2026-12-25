<script module lang="ts">
  /** One Resume, Return or Discard on the start view, asked again when its answer arrives. */
  export type StartAction = {
    /** Still the last thing the owner did there, so it may open a session. */
    isLatest: () => boolean;
    /** The form was not edited since, so a result may take focus. */
    formUntouched: () => boolean;
  };
</script>

<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { parseISO } from 'date-fns';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import ModalDialog from '#lib/components/modal-dialog.svelte';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import Panel from '#lib/components/panel.svelte';
  import { formatCalendarDate } from '#lib/dates/calendar-date.ts';
  import { formatQuantity } from '#lib/money/format.ts';
  import { invalidateClosedSessionReads } from '#lib/reconcile/invalidate.ts';
  import { readSessionToOpen } from '#lib/reconcile/open-session.ts';
  import { runSessionWork } from '#lib/reconcile/session-queue.ts';
  import {
    accountReconciliationQueryOptions,
    getReconciliationSession,
    reconciliationSessionQueryOptions,
    voidReconciliation,
    type ReconciliationSessionResponse
  } from '#lib/api/reconciliation.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';

  /**
   * The account's unfinished sessions in one commodity, to resume or discard
   * (https://github.com/Rekenraam/rekenraam/issues/71). It reads the lookup the start form already reads, so the start view
   * makes one request however many sessions are open. Mount it keyed by
   * account and commodity. Until the lookup answers, the form may not know the
   * commodity yet; the list then shows only that it is loading.
   */
  let { accountID, commodityID, csrfToken, disabled, claimAction, onResume, onStale, onClosed }: {
    accountID: number;
    commodityID: number | undefined;
    csrfToken: string | undefined;
    /** A start is being saved: it owns the next view change. */
    disabled: boolean;
    claimAction: () => StartAction;
    onResume: (session: ReconciliationSessionResponse) => void;
    /** The session is open but can no longer be finished, so it was not opened. */
    onStale: (session: ReconciliationSessionResponse, focus: boolean) => void;
    /** The session is finished or voided: discarded here, or closed elsewhere since the list loaded. */
    onClosed: (session: ReconciliationSessionResponse, focus: boolean) => void;
  } = $props();

  const queryClient = useQueryClient();
  const locale = $derived(getLocale());
  const lookupQuery = createQuery(() => accountReconciliationQueryOptions(accountID));
  const sessions = $derived((lookupQuery.data?.open_sessions ?? []).filter((session) => session.commodity_id === commodityID));
  const dateTime = $derived(new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }));

  let pending = $state<{ id: number; action: 'resume' | 'discard' } | undefined>(undefined);
  let actionError = $state<unknown>(undefined);
  // Discard clears the saved selection for good, so it asks first when there is one.
  let confirming = $state.raw<{ id: number; date: string; count: number } | undefined>(undefined);
  // A result that arrives after the owner moved on changes no view.
  let mounted = true;
  onDestroy(() => { mounted = false; });

  function refreshList() {
    return refreshReads(queryClient, accountReconciliationQueryOptions(accountID).queryKey);
  }

  async function closed(session: ReconciliationSessionResponse, action: StartAction) {
    // Announce first: the refresh can drop the commodity from the form, and
    // this list with it, when the session was all it had.
    if (mounted) onClosed(session, action.formUntouched());
    await invalidateClosedSessionReads(queryClient, session);
  }

  // Both run in the session's queue. The owner may have left the session, or
  // this list, while a write was in flight: read before it settles, the saved
  // session would be the one it replaces.
  function resume(id: number) {
    if (pending || disabled) return;
    pending = { id, action: 'resume' };
    actionError = undefined;
    const action = claimAction();
    void runSessionWork(id, () => openSaved(id, action));
  }

  async function openSaved(id: number, action: StartAction) {
    try {
      if (!mounted) return;
      // The list can be older than another device's Finish or Discard, of this
      // session or of another one, so the saved state decides whether there is
      // anything to resume.
      const { session, startIsCurrent } = await readSessionToOpen(accountID, id);
      if (session.status !== 'open') {
        await closed(session, action);
        return;
      }
      if (!startIsCurrent) {
        if (mounted) onStale(session, action.formUntouched());
        await refreshList();
        return;
      }
      if (!mounted || !action.isLatest()) return;
      // The session view prefers its cached copy, which can hold an earlier
      // selection from this tab.
      const { queryKey } = reconciliationSessionQueryOptions(id);
      await queryClient.cancelQueries({ queryKey, exact: true });
      queryClient.setQueryData(queryKey, session);
      if (mounted && action.isLatest()) onResume(session);
    } catch (error) {
      actionError = error;
    } finally {
      pending = undefined;
    }
  }

  function requestDiscard(session: { id: number; statement_date: string; selected_posting_count: number }) {
    if (pending || disabled || !csrfToken) return;
    if (session.selected_posting_count === 0) {
      discard(session.id, false);
      return;
    }
    // Asking is the owner's latest action: an earlier Return must not replace
    // the view under the question.
    claimAction();
    actionError = undefined;
    confirming = { id: session.id, date: session.statement_date, count: session.selected_posting_count };
  }

  function confirmDiscard() {
    if (!confirming) return;
    const { id } = confirming;
    confirming = undefined;
    discard(id, true);
  }

  function discard(id: number, confirmed: boolean) {
    if (pending || disabled || !csrfToken) return;
    const token = csrfToken;
    pending = { id, action: 'discard' };
    actionError = undefined;
    const action = claimAction();
    void runSessionWork(id, () => saveDiscard(id, token, action, confirmed));
  }

  async function saveDiscard(id: number, token: string, action: StartAction, confirmed: boolean) {
    try {
      if (!confirmed) {
        // The list can be older than a selection saved since, here just before
        // Back or on another device. Ask about that one too.
        const saved = await getReconciliationSession(id);
        if (saved.status === 'open' && saved.selected_postings.length > 0) {
          // The refreshed row shows the selection, and its Discard asks. Ask
          // now only if the owner has not gone on: the question takes focus.
          void refreshList();
          if (mounted && action.isLatest()) confirming = { id, date: saved.statement_date, count: saved.selected_postings.length };
          return;
        }
      }
      await closed(await voidReconciliation(id, { change_reason: 'discarded' }, token), action);
    } catch (error) {
      // The write may have committed, or the session was finished elsewhere:
      // its saved status says which before the list offers it again.
      const saved = await getReconciliationSession(id).catch(() => undefined);
      if (saved !== undefined && saved.status !== 'open') await closed(saved, action);
      else actionError = error;
    } finally {
      pending = undefined;
    }
  }

  const buttonClass =
    'inline-flex min-h-11 items-center rounded-(--radius-control) border border-border bg-control px-3 text-sm font-semibold transition-colors hover:bg-control-hover disabled:cursor-not-allowed disabled:opacity-60';
</script>

<!-- Without a commodity, a failed lookup shows in the start form, which needs it to go on. -->
{#if (lookupQuery.isError && commodityID !== undefined) || (lookupQuery.data === undefined && !lookupQuery.isError) || sessions.length > 0 || actionError !== undefined}
  <Panel>
    <section aria-labelledby="reconcile-open-title">
      <h3 id="reconcile-open-title" class="text-sm font-semibold text-foreground">{m.reconcile_open_title()}</h3>
      {#if lookupQuery.isError}
        <div class="mt-2 space-y-2">
          <APIFormError error={lookupQuery.error} id="reconcile-open-load-error" />
          <button type="button" class={[buttonClass, 'text-foreground']} onclick={() => lookupQuery.refetch()}>{m.reconcile_session_retry()}</button>
        </div>
      {:else if lookupQuery.data === undefined}
        <p role="status" class="mt-2 text-sm text-muted">{m.reconcile_open_loading()}</p>
      {:else}
        <p class="mt-1 text-sm leading-6 text-muted">{m.reconcile_open_copy()}</p>
        <APIFormError error={actionError} id="reconcile-open-error" />
        <ul class="mt-3 divide-y divide-border/50">
          {#each sessions as session (session.id)}
            {const detailsID = $derived(`reconcile-open-${session.id}`)}
            <li class="py-3 first:pt-0 last:pb-0">
              <div id={detailsID}>
                <p class="text-sm font-semibold text-foreground">{m.reconcile_open_statement({ date: formatCalendarDate(session.statement_date, locale) })}</p>
                <dl class="mt-1 space-y-0.5 text-sm">
                  <div class="flex justify-between gap-3">
                    <dt class="text-muted">{m.reconcile_summary_statement_balance()}</dt>
                    <dd class="tabular-nums text-foreground">{formatQuantity(session.statement_balance.normal_quantity_value, session.statement_balance.quantity_scale, locale)}</dd>
                  </div>
                  {#if session.start_is_current}
                    <div class="flex justify-between gap-3">
                      <dt class="text-muted">{m.reconcile_summary_difference()}</dt>
                      <dd class="tabular-nums text-foreground">{formatQuantity(session.difference.normal_quantity_value, session.difference.quantity_scale, locale)}</dd>
                    </div>
                  {/if}
                </dl>
                <p class="mt-1 text-xs text-muted">
                  {m.reconcile_open_selected({ count: session.selected_posting_count, n: session.selected_posting_count.toLocaleString(locale) })}
                  · {m.reconcile_open_started({ when: dateTime.format(parseISO(session.created_at)) })}
                </p>
                {#if !session.start_is_current}
                  <p class="mt-1 text-sm text-warning">
                    {session.reconciled_through !== null && session.statement_date < session.reconciled_through
                      ? m.reconcile_open_stale_later({ date: formatCalendarDate(session.reconciled_through, locale) })
                      : m.reconcile_open_stale()}
                  </p>
                {/if}
              </div>
              <div class="mt-2 flex flex-wrap gap-2">
                <!-- Finish refuses a stale start, so resuming it would only cost the owner's work. -->
                {#if session.start_is_current}
                  <button type="button" class={[buttonClass, 'text-foreground']} aria-describedby={detailsID}
                    disabled={disabled || pending !== undefined} onclick={() => resume(session.id)}>
                    {pending?.id === session.id && pending.action === 'resume' ? m.reconcile_open_resuming() : m.reconcile_open_resume()}
                  </button>
                {/if}
                <button type="button" class={[buttonClass, 'text-muted']} aria-describedby={detailsID}
                  disabled={disabled || pending !== undefined || !csrfToken} onclick={() => requestDiscard(session)}>
                  {pending?.id === session.id && pending.action === 'discard' ? m.reconcile_voiding() : m.reconcile_void()}
                </button>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  </Panel>
{/if}

{#if confirming}
  <ModalDialog role="alertdialog" labelledby="reconcile-discard-title" describedby="reconcile-discard-copy" onCancel={() => (confirming = undefined)}
    fallbackFocus={() => document.getElementById('main-content')} class="max-w-md p-5">
    <h3 id="reconcile-discard-title" class="text-base font-semibold text-foreground">{m.reconcile_discard_title({ date: formatCalendarDate(confirming.date, locale) })}</h3>
    <p id="reconcile-discard-copy" class="mt-2 text-sm leading-6 text-muted">{m.reconcile_discard_copy({ count: confirming.count, n: confirming.count.toLocaleString(locale) })}</p>
    <div class="mt-5 flex flex-wrap justify-end gap-2">
      <button type="button" data-initial-focus class={[buttonClass, 'text-foreground']} onclick={() => (confirming = undefined)}>{m.reconcile_discard_keep()}</button>
      <button type="button" class="inline-flex min-h-11 items-center rounded-(--radius-control) bg-danger px-3 text-sm font-semibold text-background transition-colors hover:ring-2 hover:ring-danger/40" onclick={confirmDiscard}>{m.reconcile_void()}</button>
    </div>
  </ModalDialog>
{/if}
