<script lang="ts">
  import { accountLabelByID } from '#lib/accounts/account-labels.ts';
  import { navigating, page } from '$app/state';
  import { goto } from '$app/navigation';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { onDestroy, untrack } from 'svelte';
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import { m } from '#lib/paraglide/messages.js';
  import Panel from '#lib/components/panel.svelte';
  import { authSessionQueryOptions } from '#lib/api/auth.ts';
  import { accountsQueryOptions } from '#lib/api/accounts.ts';
  import { accountReconciliationQueryOptions, getReconciliationSession, reconciliationSessionQueryOptions, type ReconciliationSessionResponse } from '#lib/api/reconciliation.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import { invalidateClosedSessionReads } from '#lib/reconcile/invalidate.ts';
  import { readSessionToOpen } from '#lib/reconcile/open-session.ts';
  import { runSessionWork } from '#lib/reconcile/session-queue.ts';
  import ReconcileStartForm from '#lib/reconcile/reconcile-start-form.svelte';
  import ReconcileOpenSessions, { type StartAction } from '#lib/reconcile/reconcile-open-sessions.svelte';
  import ReconcileStartOutcome, { type CloseFailure, type StartOutcome } from '#lib/reconcile/reconcile-start-outcome.svelte';
  import ReconcileSession from '#lib/reconcile/reconcile-session.svelte';
  import ReconcileCheckpoints from '#lib/reconcile/reconcile-checkpoints.svelte';
  import { parseReconcileRequest, reconcileHref, reconcilePath } from '#lib/reconcile/reconcile-link.ts';

  // ── Session + CSRF ────────────────────────────────────────────────
  const sessionQuery = createQuery(() => authSessionQueryOptions());
  const csrfToken = $derived(sessionQuery.data?.csrf_token);

  // ── Accounts (for resolving the active account's label) ───────────
  const accountsQuery = createQuery(() => accountsQueryOptions(false, false));

  // `?account=` preselects an account, including a holding, which the
  // default picker leaves out. `&commodity=` (a register statement row's
  // link) reconciles that commodity instead of the account's default.
  const request = $derived(parseReconcileRequest(page.url.searchParams));
  const requestedAccountID = $derived(request.accountID);
  const requestedCommodityID = $derived(request.commodityID);

  // ── View state machine ────────────────────────────────────────────
  type View =
    | { type: 'start'; fromSessionID?: number }
    | { type: 'session'; session: ReconciliationSessionResponse; resumed?: boolean; initialReason?: string; initialError?: unknown }
    | { type: 'finished'; session: ReconciliationSessionResponse };

  const queryClient = useQueryClient();
  let view = $state<View>({ type: 'start' });
  // The latest close result for the session on screen, or for the one the
  // owner left with Back. A failed Finish or Discard may have committed, so its
  // saved status is read again before either view offers another write.
  let closeOutcome = $state.raw<StartOutcome | undefined>(undefined);
  // The latest session closed from the open-session list. Kept apart from
  // closeOutcome, whose Return, typed reason or status retry can belong to
  // another session.
  let listOutcome = $state.raw<StartOutcome | undefined>(undefined);
  let startPending = $state(false);
  let mounted = true;
  onDestroy(() => { mounted = false; });

  // The account picked in the start form, so its open sessions and its
  // checkpoints can be shown (and voided, #248) before a new reconciliation
  // starts. The commodity can follow later, from the account's lookup.
  let startSelection = $state<{ accountID: number; commodityID: number | undefined } | undefined>(undefined);

  // Resume and Return wait for their session's read while the start view stays
  // usable, so a read can answer after the owner has gone on to something else.
  // A session opens only for the owner's latest action: a form edit (opening
  // would throw the new draft away), a Start, or another Resume, Return or
  // Discard, of any session, supersedes it.
  let latestAction = 0;
  let latestFormEdit = 0;

  function claimStartAction(): StartAction {
    const action = ++latestAction;
    return {
      isLatest: () => mounted && view.type === 'start' && !startPending && latestAction === action,
      formUntouched: () => latestFormEdit < action
    };
  }

  function formEdited() {
    latestFormEdit = ++latestAction;
  }

  function handleAccountChange(accountID: number | undefined, commodityID: number | undefined) {
    // The form settling on its first account is not an edit. Untracked: the
    // form calls this from an effect, which must not follow what it writes.
    untrack(() => {
      if (startSelection !== undefined && startSelection.accountID !== accountID) formEdited();
    });
    startSelection = accountID !== undefined ? { accountID, commodityID } : undefined;
  }

  const activeAccountID = $derived(
    view.type === 'start' ? undefined : view.session.account_id
  );

  function accountLabel(accountID: number): string {
    return accountLabelByID(accountsQuery.data?.accounts, accountID) ?? String(accountID);
  }

  function handleStarted(session: ReconciliationSessionResponse) {
    closeOutcome = undefined;
    listOutcome = undefined;
    view = { type: 'session', session };
  }

  function isStartFor(sessionID: number) {
    return mounted && view.type === 'start' && view.fromSessionID === sessionID;
  }

  function isSessionFor(sessionID: number) {
    return mounted && view.type === 'session' && view.session.id === sessionID;
  }

  function handleClosed(session: ReconciliationSessionResponse, focus = false) {
    if (isStartFor(session.id)) {
      closeOutcome = { state: 'closed', session, focus };
    } else if (isSessionFor(session.id)) {
      closeOutcome = undefined;
      if (session.status === 'finished') view = { type: 'finished', session };
      else showStart(session);
    }
  }

  // `returning`: the Return that asked to open the session if it is still open.
  function checkCloseOutcome(failure: CloseFailure, returning?: StartAction) {
    const sessionID = failure.session.id;
    if (!isStartFor(sessionID) && !isSessionFor(sessionID)) return;
    closeOutcome = { ...failure, state: 'checking' };
    void runSessionWork(sessionID, () => readCloseOutcome(failure, returning));
  }

  async function readCloseOutcome(failure: CloseFailure, returning: StartAction | undefined) {
    const sessionID = failure.session.id;
    const shown = () => isStartFor(sessionID) || isSessionFor(sessionID);
    // While this waited its turn, a Resume or a Discard from the list may have
    // opened or closed the session already.
    if (!shown() || closeOutcome?.state !== 'checking' || closeOutcome.session.id !== sessionID) return;

    let saved: ReconciliationSessionResponse;
    let startIsCurrent = true;
    try {
      // A request of its own, not the cache's fetch: another session's refresh
      // cancels the cache's reads, and a cancelled fetch resolves with the
      // cached state from before this write (#644 review).
      if (returning) ({ session: saved, startIsCurrent } = await readSessionToOpen(failure.session.account_id, sessionID));
      else saved = await getReconciliationSession(sessionID);
    } catch {
      if (shown()) closeOutcome = { ...failure, state: 'unknown' };
      return;
    }
    const { queryKey } = reconciliationSessionQueryOptions(sessionID);
    await queryClient.cancelQueries({ queryKey, exact: true });
    queryClient.setQueryData(queryKey, saved);

    if (saved.status === 'open') {
      // The open session keeps its selection, reason and error and can retry.
      if (isStartFor(sessionID) && !startIsCurrent) {
        closeOutcome = { state: 'stale', session: saved, reason: failure.reason, focus: returning?.formUntouched() };
        await refreshReads(queryClient, accountReconciliationQueryOptions(saved.account_id).queryKey);
      } else if (isStartFor(sessionID)) {
        closeOutcome = { ...failure, session: saved, state: 'open' };
        if (returning?.isLatest()) resumeSession(saved);
      }
      else if (isSessionFor(sessionID)) closeOutcome = undefined;
    } else {
      await invalidateClosedSessionReads(queryClient, saved);
      handleClosed(saved, returning?.formUntouched());
    }
  }

  function retryStatus() {
    if (closeOutcome?.state === 'unknown') checkCloseOutcome(closeOutcome);
  }

  // While a session's saved result is unknown, the session blocks its writes.
  const sessionCheck = $derived(
    view.type === 'session' && closeOutcome?.session.id === view.session.id &&
      (closeOutcome.state === 'checking' || closeOutcome.state === 'unknown')
      ? closeOutcome.state
      : undefined
  );

  // The status that offered Return can be older than a Discard sent from the
  // list since, so Return reads the session again, in its queue, like Resume.
  function returnToSession() {
    if (startPending || closeOutcome?.state !== 'open' || !isStartFor(closeOutcome.session.id)) return;
    checkCloseOutcome(closeOutcome, claimStartAction());
  }

  // Return (after a failed Finish or Discard) and Resume (the open-session
  // list) open a saved session here. A failed close of the same session gives
  // back its typed reason and error.
  function resumeSession(session: ReconciliationSessionResponse) {
    const failed = closeOutcome !== undefined && closeOutcome.state !== 'closed' && closeOutcome.session.id === session.id ? closeOutcome : undefined;
    closeOutcome = undefined;
    listOutcome = undefined;
    view = { type: 'session', session, resumed: true, initialReason: failed?.reason, initialError: failed && 'error' in failed ? failed.error : undefined };
  }

  function handleListedStale(session: ReconciliationSessionResponse, focus: boolean) {
    if (closeOutcome?.session.id === session.id) {
      // One result per session: its Return would find the same.
      closeOutcome = { state: 'stale', session, reason: 'reason' in closeOutcome ? closeOutcome.reason : undefined, focus };
    } else {
      listOutcome = { state: 'stale', session, focus };
    }
  }

  function handleListedClosed(session: ReconciliationSessionResponse, focus: boolean) {
    listOutcome = { state: 'closed', session, focus };
    // Settled, or about the session that is closed now: nothing left to offer.
    if (closeOutcome?.state === 'closed' || closeOutcome?.session.id === session.id) closeOutcome = undefined;
  }

  // While a session (open or finished) is shown, the URL names it: its
  // account and statement currency. A start, a return to a recovered session,
  // or Back and Forward onto another Reconcile entry (whose account the
  // picker may have set) would otherwise leave the URL naming another account
  // beside this session (PR 147 review, bug class 98). The session keeps the
  // page: history never drops an open session from view, and its Reconcile
  // button returns to the start form. Only Reconcile's own URL is rewritten,
  // and never while a navigation is in flight: a session that arrives while
  // the owner is leaving would otherwise supersede the navigation away (PR
  // 147 review, round 3). A navigation that is cancelled, or one that lands
  // on Reconcile, ends that wait and the effect runs again.
  $effect(() => {
    if (view.type === 'start' || navigating.to || page.url.pathname !== reconcilePath) return;
    const href = reconcileHref(view.session.account_id, view.session.commodity_id);
    if (`${page.url.pathname}${page.url.search}` !== href) void goto(href, { replace: true, reset: false });
  });

  // The account's lookup was read before this session changed. Dropping it
  // makes the start form's open-session list wait for a fresh one.
  function showStart(session: ReconciliationSessionResponse, fromSessionID?: number) {
    queryClient.removeQueries({ queryKey: accountReconciliationQueryOptions(session.account_id).queryKey, exact: true });
    view = { type: 'start', fromSessionID };
  }

  function backToStart() {
    if (view.type !== 'start') showStart(view.session, view.type === 'session' ? view.session.id : undefined);
  }
</script>

{#if view.type === 'start'}
  <div class="lg:grid lg:grid-cols-[minmax(0,1fr)_22rem] lg:gap-6 xl:grid-cols-[minmax(0,1fr)_26rem]">
    <div class="min-w-0">
      {#if listOutcome}
        <div class="mb-4">
          <ReconcileStartOutcome outcome={listOutcome} accountLabel={accountLabel(listOutcome.session.account_id)} {startPending} onRetry={retryStatus} onReturn={returnToSession} />
        </div>
      {/if}
      {#if closeOutcome}
        <div class="mb-4">
          <ReconcileStartOutcome outcome={closeOutcome} accountLabel={accountLabel(closeOutcome.session.account_id)} {startPending} onRetry={retryStatus} onReturn={returnToSession} />
        </div>
      {/if}
      <Panel>
        <div oninput={formEdited} onsubmit={formEdited}>
          <ReconcileStartForm {csrfToken} {requestedAccountID} {requestedCommodityID} bind:pending={startPending} onStarted={handleStarted} onAccountChange={handleAccountChange} />
        </div>
      </Panel>
    </div>
    {#if startSelection}
      <div class="mt-6 min-w-0 space-y-6 lg:mt-0">
        {#key `${startSelection.accountID}:${startSelection.commodityID}`}
          <ReconcileOpenSessions
            accountID={startSelection.accountID}
            commodityID={startSelection.commodityID}
            {csrfToken}
            disabled={startPending}
            claimAction={claimStartAction}
            onResume={resumeSession}
            onStale={handleListedStale}
            onClosed={handleListedClosed}
          />
          {#if startSelection.commodityID !== undefined}
            <ReconcileCheckpoints
              accountID={startSelection.accountID}
              commodityID={startSelection.commodityID}
              {csrfToken}
            />
          {/if}
        {/key}
      </div>
    {/if}
  </div>
{:else if view.type === 'session'}
  <div class="mb-4">
    <button
      type="button"
      class="inline-flex items-center gap-1.5 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-semibold text-foreground transition hover:bg-control-hover"
      onclick={backToStart}
    >
      <ArrowLeft size={14} aria-hidden="true" />
      {m.reconcile_title()}
    </button>
  </div>

  <ReconcileSession
    reconciliationID={view.session.id}
    accountLabel={accountLabel(view.session.account_id)}
    {csrfToken}
    initialSession={view.session}
    focusTitle={view.resumed}
    initialReason={view.initialReason}
    initialError={view.initialError}
    closeCheck={sessionCheck}
    onClosed={handleClosed}
    onCloseFailed={(session, reason, error) => { void checkCloseOutcome({ session, reason, error }); }}
    onRetryCloseCheck={retryStatus}
  />

  {#if activeAccountID !== undefined}
    <div class="mt-6 max-w-md">
      <ReconcileCheckpoints accountID={activeAccountID} commodityID={view.session.commodity_id} voidable={false} />
    </div>
  {/if}
{:else if view.type === 'finished'}
  <div class="max-w-xl space-y-6">
    <Panel>
      <h2 class="text-sm font-semibold text-foreground">{m.reconcile_finished_title()}</h2>
      <p class="mt-2 text-sm leading-6 text-muted">{m.reconcile_finished_copy()}</p>
      <button
        type="button"
        class="mt-5 inline-flex items-center gap-2 rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground transition hover:opacity-95"
        onclick={backToStart}
      >
        {m.reconcile_finished_again()}
      </button>
    </Panel>

    <ReconcileCheckpoints accountID={view.session.account_id} commodityID={view.session.commodity_id} {csrfToken} />
  </div>
{/if}
