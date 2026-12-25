<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { goto, replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import { ledgerOverviewQueryOptions } from '#lib/api/ledger.ts';
  import PageHeader from '#lib/components/page-header.svelte';
  import SegmentedControl from '#lib/components/segmented-control.svelte';
  import LedgerInstitutions from './ledger-institutions.svelte';
  import LedgerValue from './ledger-value.svelte';
  import { isHoldingAccount } from './brokerage.ts';
  import { childDependents } from './dependents.ts';
  import { addTransaction, addTransfer } from '#lib/transactions/add-transaction.svelte.ts';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import BuildingComplex from '@lucide/svelte/icons/building-complex';
  import Plus from '@lucide/svelte/icons/plus';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import WalletCards from '@lucide/svelte/icons/wallet-cards';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import Panel from '#lib/components/panel.svelte';
  import StatePanel from '#lib/components/state-panel.svelte';
  import { authSessionQueryOptions } from '#lib/api/auth.ts';
  import { APIClientError } from '#lib/api/client.ts';
  import { saveOutcomeUnknown } from '#lib/api/request-key.ts';
  import { currentBookQueryOptions } from '#lib/api/books.ts';
  import { forecastQueryKey } from '#lib/api/forecast.ts';
  import {
    accountsQueryKey,
    changeAccountLifecycle,
    deleteAccount,
    getAccount,
    type AccountResponse
  } from '#lib/api/accounts.ts';
  import { currenciesQueryOptions, currencyCatalogQueryOptions, type CurrencyResponse } from '#lib/api/currencies.ts';
  import {
    deleteInstitution,
    archiveInstitution,
    restoreInstitution,
    institutionsQueryKey,
    type InstitutionResponse
  } from '#lib/api/institutions.ts';
  import { getFormErrorState } from '#lib/form-errors.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { localizedCurrencyCatalog } from '#lib/install-gate/currency-options.ts';
  import AccountEditor from './account-editor.svelte';
  import AccountFilterBar from './account-filter-bar.svelte';
  import AccountSummaryStats from './account-summary-stats.svelte';
  import AccountTreeSection from './account-tree-section.svelte';
  import InstitutionEditor from './institution-editor.svelte';
  import {
    accountCountryLabel,
    accountDisplayName,
    accountKindGroupLabel,
    accountInstitutionLabel,
    accountKindLabel,
    institutionCountryLabel,
    institutionKindLabel,
    isCategoryAccount,
    accountLabelWithStatus
  } from './account-labels';
  import { accountLifecycleCommands, isAccountVersionStale } from './account-version.ts';
  import { parseStatusFilter, type AccountTypeFilter, type StatusFilter } from './account-list-options';

  type EditorState =
    | { type: 'none' }
    | { type: 'account-create' }
    | { type: 'account-edit'; account: AccountResponse }
    | { type: 'institution-create' }
    | { type: 'institution-edit'; institution: InstitutionResponse };

  let editor = $state<EditorState>({ type: 'none' });

  /**
   * Opens a form. One already open for the same record, or for the same kind
   * of new record, stays as it is with what was entered in it.
   */
  function openEditor(next: EditorState) {
    if (next.type === editor.type) {
      if (next.type === 'account-create' || next.type === 'institution-create') return;
      if (next.type === 'account-edit' && editor.type === 'account-edit' && next.account.id === editor.account.id) return;
      if (next.type === 'institution-edit' && editor.type === 'institution-edit' && next.institution.id === editor.institution.id) return;
    }
    editor = next;
  }

  // Saves that failed after their form was left. Each stays until dismissed:
  // no form is open to show it, and what was entered is gone.
  type LeftSaveFailure = { name: string; error: unknown };
  let leftSaveFailures = $state.raw<LeftSaveFailure[]>([]);
  let addAccountButton = $state<HTMLButtonElement>();

  async function handleSaveFailed(opened: EditorState, name: string, error: unknown) {
    if (editor === opened) {
      // The open form says so itself; the list must not go on offering it.
      if (error instanceof APIClientError && error.code === 'NOT_FOUND') await refreshAccounts();
      return;
    }
    leftSaveFailures = [...leftSaveFailures, { name, error }];
    // The record can have changed, or the save can have been applied.
    await refreshAccounts();
  }

  /** The usual text for a refused value points at the fields of an open form. */
  function leftSaveReason(error: unknown): string | undefined {
    if (error instanceof APIClientError && error.code === 'VALIDATION_FAILED') return m.accounts_left_save_invalid();
    return getFormErrorState(error)?.message;
  }

  async function dismissSaveFailure(failure: LeftSaveFailure) {
    leftSaveFailures = leftSaveFailures.filter((other) => other !== failure);
    await tick();
    addAccountButton?.focus();
  }

  const overview = createQuery(() => ledgerOverviewQueryOptions());
  // Each row account's reconciliation age, judged by the server against the
  // book's one window (#482); absent for accounts that cannot be reconciled.
  const reconciliations = $derived(
    new Map((overview.data?.accounts ?? []).flatMap((row) => (row.reconciliation ? [[row.account.id, row.reconciliation] as const] : [])))
  );
  // A brokerage folds its cash and other children into its row, so their
  // judgements travel on it, each named (#594 review). Accounts with nothing
  // to reconcile are left out.
  const foldedReconciliations = $derived(
    new Map(
      (overview.data?.accounts ?? []).map((row) => {
        const folded = new Map([...row.cash_accounts, ...row.other_accounts].map((account) => [account.id, account]));
        return [
          row.account.id,
          row.folded_reconciliations
            .filter((age) => age.state !== 'nothing_to_reconcile' && folded.has(age.account_id))
            .map((age) => ({ accountID: age.account_id, label: accountDisplayName(folded.get(age.account_id)!), age }))
        ] as const;
      })
    )
  );
  const accountsQuery = $derived({ data: overview.data ? { accounts: overview.data.accounts.map(row => row.account) } : undefined, error: overview.error, isError: overview.isError, isPending: overview.isPending, refetch: () => overview.refetch() });
  const institutionsQuery = $derived({ data: overview.data ? { institutions: overview.data.institutions } : undefined, error: overview.error, isError: overview.isError, isPending: overview.isPending, refetch: () => overview.refetch() });
  const currenciesQuery = createQuery(() => ({ ...currenciesQueryOptions(), enabled: editor.type === 'account-create' || editor.type === 'account-edit' }));
  const currencyCatalogQuery = createQuery(() => ({ ...currencyCatalogQueryOptions(), enabled: editor.type === 'account-create' || editor.type === 'account-edit' }));
  const currentBookQuery = createQuery(() => ({ ...currentBookQueryOptions(), enabled: editor.type === 'account-create' || editor.type === 'account-edit' }));
  const sessionQuery = createQuery(() => authSessionQueryOptions());
  const queryClient = useQueryClient();

  // The status filter lives in the URL (#326 convention), so Back from an
  // archived account's register returns to the Archived list (#567 review).
  const filterURL = $derived(page.shallow?.url ?? page.url);
  const statusFilter = $derived(parseStatusFilter(filterURL.searchParams.get('status')));
  function setStatusFilter(value: StatusFilter) {
    const url = new URL(filterURL.href);
    if (value === 'active') url.searchParams.delete('status');
    else url.searchParams.set('status', value);
    void replaceState(url, page.state);
  }
  let accountTypeFilter = $state<AccountTypeFilter>('all');
  let query = $state('');
  let actionError = $state<unknown>(undefined);
  let actionPendingKey = $state('');
  let collapsedNodeIDs = $state<Set<string>>(new Set());

  const view = $derived(filterURL.searchParams.get('view') === 'institutions' ? 'institutions' : 'accounts');
  function changeView(value: string) { const url = new URL(filterURL.href); url.searchParams.set('view', value); void goto(url, { reset: false }); }
  async function institutionAction(institution: InstitutionResponse, restore = false) {
    await runAccountAction(`institution:${institution.id}`, async token => { if (restore) await restoreInstitution(institution.id, token); else await archiveInstitution(institution.id, token); });
  }
  const countryNames = $derived(new Intl.DisplayNames(getLocale(), { type: 'region' }));
  const currencyDisplayNames = $derived(new Intl.DisplayNames(getLocale(), { type: 'currency' }));

  const institutionsByID = $derived.by(() => {
    return new Map<number, InstitutionResponse>(
      institutionsQuery.data?.institutions.map((institution) => [institution.id, institution]) ?? []
    );
  });

  const currenciesByID = $derived.by(() => {
    return new Map<number, CurrencyResponse>(
      currenciesQuery.data?.currencies.map((currency) => [currency.id, currency]) ?? []
    );
  });
  const currencyCatalog = $derived(localizedCurrencyCatalog(currencyCatalogQuery.data?.currencies ?? [], currencyDisplayNames));

  const allUserAccounts = $derived.by(() => {
    return accountsQuery.data?.accounts.filter((account) => !account.is_system) ?? [];
  });

  const userAccounts = $derived.by(() => {
    return allUserAccounts.filter((account) => !isCategoryAccount(account) && account.account_class !== 'equity' && !isHoldingAccount(account));
  });

  // Archived accounts stay out of every status filter, as before #448: their
  // institutions may be archived too, and the tree has no root for them.
  const manageableAccounts = $derived.by(() => {
    return userAccounts.filter((account) => account.status !== 'archived');
  });

  // Archived accounts have no tree root (their institution may be archived
  // too), so the Archived filter lists them flat, each linking to the
  // register where it is restored or deleted (#567 review).
  const archivedAccounts = $derived.by(() => {
    if (statusFilter !== 'archived') return [];
    const normalizedQuery = query.trim().toLocaleLowerCase();
    // Owner rows and the accounts folded into them: an archived holding under
    // an ordinary account is no row of its own (#567 review).
    const byID = new Map([...allUserAccounts, ...foldedAccounts].map((account) => [account.id, account]));
    return [...byID.values()].filter((account) => account.status === 'archived' && !isCategoryAccount(account) && account.account_class !== 'equity' && accountMatchesFilters(account, normalizedQuery));
  });

  // A brokerage row folds in its holdings, cash and other children, so they
  // are never tree rows. They are still children of their parent and members
  // of their institution: the server refuses to archive or delete a parent or
  // institution they depend on, so the actions must count them (#567 review).
  const foldedAccounts = $derived(overview.data?.accounts.flatMap((row) => [...row.holding_accounts, ...row.cash_accounts, ...row.other_accounts]) ?? []);
  // A holding with no parent account is its own Ledger row; it is shown
  // apart from the institution tree so its value is never missing.
  const allUnparentedHoldings = $derived(
    overview.data?.accounts.filter((row) => isHoldingAccount(row.account) && row.account.status !== 'archived') ?? []
  );
  // The panel follows the same search, status and type filters as the tree.
  const unparentedHoldings = $derived.by(() => {
    const normalizedQuery = query.trim().toLocaleLowerCase();
    return allUnparentedHoldings.filter((row) => accountMatchesFilters(row.account, normalizedQuery));
  });

  const activeInstitutions = $derived.by(() => {
    return institutionsQuery.data?.institutions.filter((institution) => institution.status === 'active') ?? [];
  });

  const institutionAccountCounts = $derived.by(() => {
    const counts = new Map<number, number>();

    for (const account of [...allUserAccounts, ...foldedAccounts]) {
      if (account.institution_id) {
        counts.set(account.institution_id, (counts.get(account.institution_id) ?? 0) + 1);
      }
    }

    return counts;
  });

  // Every child of a parent, including the accounts folded into brokerage
  // rows and the holdings listed apart (they are in allUserAccounts).
  const childDependentCounts = $derived(childDependents([...allUserAccounts, ...foldedAccounts]));

  const visibleAccounts = $derived.by(() => {
    const normalizedQuery = query.trim().toLocaleLowerCase();
    const matchedAccounts = manageableAccounts.filter((account) => accountMatchesFilters(account, normalizedQuery));
    const visibleByID = new Map(matchedAccounts.map((account) => [account.id, account]));

    if (normalizedQuery !== '') {
      addVisibleAccountAncestors(visibleByID);
    }

    return Array.from(visibleByID.values());
  });

  const visibleInstitutions = $derived.by(() => {
    const normalizedQuery = query.trim().toLocaleLowerCase();

    return activeInstitutions.filter((institution) => {
      const hasVisibleAccounts = visibleAccounts.some((account) => account.institution_id === institution.id);
      if (hasVisibleAccounts) {
        return true;
      }

      if (normalizedQuery !== '') {
        return institutionMatchesQuery(institution, normalizedQuery);
      }

      return accountTypeFilter === 'all' && statusFilter !== 'closed' && statusFilter !== 'archived';
    });
  });

  const visibleCount = $derived(statusFilter === 'archived' ? archivedAccounts.length : visibleAccounts.length);
  const activeCount = $derived(userAccounts.filter((account) => account.status === 'active').length);
  const closedCount = $derived(userAccounts.filter((account) => account.status === 'closed').length);
  const shellError = $derived(
    accountsQuery.error ??
      institutionsQuery.error ??
      currenciesQuery.error ??
      currencyCatalogQuery.error ??
      currentBookQuery.error ??
      sessionQuery.error
  );
  const csrfToken = $derived(sessionQuery.data?.csrf_token);

  const screenState = $derived.by<'loading' | 'error' | 'empty' | 'ready'>(() => {
    if (
      accountsQuery.isPending ||
      institutionsQuery.isPending ||
      sessionQuery.isPending
    ) {
      return 'loading';
    }

    if (
      accountsQuery.isError ||
      institutionsQuery.isError ||
      sessionQuery.isError
    ) {
      return 'error';
    }

    // A book whose only accounts are unparented holdings still shows them,
    // and one whose accounts are all archived still offers the Archived filter.
    const anyAccount = allUserAccounts.some((account) => !isCategoryAccount(account) && account.account_class !== 'equity');
    if (!anyAccount && (institutionsQuery.data?.institutions.length ?? 0) === 0) {
      return 'empty';
    }

    return 'ready';
  });

  function accountMatchesFilters(account: AccountResponse, normalizedQuery: string): boolean {
    if (statusFilter !== 'all' && account.status !== statusFilter) {
      return false;
    }

    if (accountTypeFilter !== 'all' && account.account_kind !== accountTypeFilter) {
      return false;
    }

    if (normalizedQuery === '') {
      return true;
    }

    const haystack = [
      accountDisplayName(account),
      account.code ?? '',
      accountKindLabel(account.account_kind),
      accountKindGroupLabel(account.account_kind),
      accountInstitutionLabel(account, institutionsByID),
      accountCountryLabel(account, countryNames),
      account.number_last4 ?? ''
    ]
      .join(' ')
      .toLocaleLowerCase();

    return haystack.includes(normalizedQuery);
  }

  function addVisibleAccountAncestors(visibleByID: Map<number, AccountResponse>) {
    const accountsByID = new Map(manageableAccounts.map((account) => [account.id, account]));

    for (const account of Array.from(visibleByID.values())) {
      let parentID = account.parent_account_id;
      const seen = new Set<number>([account.id]);

      while (parentID) {
        if (seen.has(parentID)) {
          break;
        }
        seen.add(parentID);

        const parent = accountsByID.get(parentID);
        if (!parent || parent.institution_id !== account.institution_id) {
          break;
        }
        if (statusFilter !== 'all' && parent.status !== statusFilter) {
          break;
        }
        if (accountTypeFilter !== 'all' && parent.account_kind !== accountTypeFilter) {
          break;
        }

        visibleByID.set(parent.id, parent);
        parentID = parent.parent_account_id;
      }
    }
  }

  function institutionMatchesQuery(institution: InstitutionResponse, normalizedQuery: string): boolean {
    const haystack = [
      institution.name,
      institutionKindLabel(institution.kind),
      institutionCountryLabel(institution, countryNames),
      institution.website ?? ''
    ]
      .join(' ')
      .toLocaleLowerCase();

    return haystack.includes(normalizedQuery);
  }

  function toggleNode(nodeID: string) {
    const next = new Set(collapsedNodeIDs);
    if (next.has(nodeID)) {
      next.delete(nodeID);
    } else {
      next.add(nodeID);
    }
    collapsedNodeIDs = next;
  }

  async function refreshAccounts() {
    await Promise.all([
      accountsQuery.refetch(),
      refreshReads(queryClient, accountsQueryKey),
      refreshReads(queryClient, institutionsQueryKey),
      currenciesQuery.refetch(),
      currencyCatalogQuery.refetch(),
      currentBookQuery.refetch(),
      sessionQuery.refetch(),
      refreshReads(queryClient, forecastQueryKey)
    ]);
  }

  /**
   * The lists the account editor chooses from. It reloads an account that
   * changed elsewhere, whose parent, institution or currency can be newer.
   */
  async function refreshEditorLists() {
    await Promise.all([overview.refetch({ throwOnError: true }), currenciesQuery.refetch({ throwOnError: true })]);
  }

  async function getCSRFToken(): Promise<string> {
    if (csrfToken) {
      return csrfToken;
    }

    const refreshedSession = await sessionQuery.refetch();
    const token = refreshedSession.data?.csrf_token;
    if (!token) {
      throw new Error(m.accounts_form_missing_session());
    }

    return token;
  }

  // A save can be answered after its form was left for another one, which
  // `opened` tells apart: only the form that saved is closed.
  async function handleSaved(opened: EditorState) {
    if (editor === opened) editor = { type: 'none' };
    await refreshAccounts();
  }

  async function handleInstitutionSaved(opened: EditorState) {
    await refreshAccounts();
    if (editor !== opened) return;
    editor = { type: 'none' };

    if (manageableAccounts.length === 0) {
      editor = { type: 'account-create' };
    }
  }

  const sendLifecycle = accountLifecycleCommands({ send: changeAccountLifecycle, read: getAccount });

  async function handleCloseAccount(account: AccountResponse) {
    await runAccountAction(`close:${account.id}`, async (token) => {
      await sendLifecycle(account, 'close', token);
    });
  }

  async function handleArchiveAccount(account: AccountResponse) {
    await runAccountAction(`archive:${account.id}`, async (token) => {
      await sendLifecycle(account, 'archive', token);
    });
  }

  async function handleDeleteAccount(account: AccountResponse) {
    if (!confirm(m.accounts_delete_confirm({ name: accountDisplayName(account) }))) {
      return;
    }

    await runAccountAction(`delete:${account.id}`, async (token) => {
      await deleteAccount(account.id, token);
    });
  }

  async function handleDeleteInstitution(institution: InstitutionResponse) {
    if (!confirm(m.institutions_delete_confirm({ name: institution.name }))) {
      return;
    }

    await runAccountAction(`institution-delete:${institution.id}`, async (token) => {
      await deleteInstitution(institution.id, token);
    });
  }

  async function runAccountAction(key: string, action: (csrfToken: string) => Promise<void>) {
    actionPendingKey = key;
    actionError = undefined;

    try {
      const token = await getCSRFToken();
      await action(token);
      await refreshAccounts();
    } catch (error) {
      actionError = error;
      // Show the account as it is now before it can be acted on again.
      if (isAccountVersionStale(error)) await refreshAccounts();
    } finally {
      actionPendingKey = '';
    }
  }
</script>

<PageHeader title={m.nav_ledger()}>
  {#snippet actions()}
    <button type="button" class="min-h-11 rounded-(--radius-control) bg-accent px-4 text-sm font-semibold text-accent-foreground" onclick={() => addTransaction()}>{m.transactions_form_create_title()}</button>
    <button type="button" class="min-h-11 rounded-(--radius-control) border border-border bg-control px-3 text-sm" onclick={() => addTransfer()}>{m.home_shortcut_transfer()}</button>
    <a class="inline-flex min-h-11 items-center rounded-(--radius-control) border border-border bg-control px-3 text-sm" href="/app/ledger/import">{m.import_title()}</a>
    <a class="inline-flex min-h-11 items-center rounded-(--radius-control) border border-border bg-control px-3 text-sm" href="/app/ledger/reconcile">{m.reconcile_title()}</a>
  {/snippet}
</PageHeader>
<div class="mb-4 overflow-x-auto pb-1"><SegmentedControl legend={m.nav_ledger()} label="" value={view} onChange={changeView} options={[{ value: 'accounts', label: m.accounts_title() }, { value: 'institutions', label: m.ledger_institutions() }]} /></div>
<div class="space-y-4">
  <Panel variant="toolbar">
    <div class="flex flex-col gap-4 xl:flex-row xl:items-end xl:justify-between">
      {#if view === 'accounts'}
      <AccountSummaryStats {activeCount} {closedCount} {visibleCount} />
      <div class="min-w-0 flex-1">
        <AccountFilterBar bind:query bind:statusFilter={() => statusFilter, setStatusFilter} bind:accountTypeFilter />
      </div>
      {/if}
      <div class="flex flex-wrap gap-2 xl:justify-end">
        <button
          bind:this={addAccountButton}
          type="button"
          class="inline-flex items-center gap-2 rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground transition hover:opacity-95"
          onclick={() => openEditor({ type: 'account-create' })}
        >
          <Plus size={16} aria-hidden="true" />
          {m.accounts_add_account()}
        </button>
        <button
          type="button"
          class="inline-flex items-center gap-2 rounded-(--radius-control) border border-border bg-control px-4 py-2.5 text-sm font-semibold text-foreground transition hover:bg-control-hover"
          onclick={() => openEditor({ type: 'institution-create' })}
        >
          <BuildingComplex size={16} aria-hidden="true" />
          {m.institutions_add_institution()}
        </button>
      </div>
    </div>
  </Panel>

  <APIFormError error={actionError} id="accounts-action-error" />

  {#each leftSaveFailures as failure (failure)}
    <div role="alert" class="rounded-(--radius-panel) border border-danger/25 bg-danger-soft px-4 py-3 text-sm">
      <p class="font-semibold wrap-anywhere text-foreground">
        {saveOutcomeUnknown(failure.error) ? m.accounts_left_save_unknown({ name: failure.name }) : m.accounts_left_save_failed({ name: failure.name })}
      </p>
      <p class="mt-1 leading-6 text-danger">{leftSaveReason(failure.error)}</p>
      <button
        type="button"
        class="mt-2 min-h-11 rounded-(--radius-control) border border-border bg-control px-4 text-sm font-semibold text-foreground transition hover:bg-control-hover"
        onclick={() => dismissSaveFailure(failure)}
        aria-label={m.accounts_left_save_dismiss_named({ name: failure.name })}
      >{m.accounts_left_save_dismiss()}</button>
    </div>
  {/each}

  {#if editor.type !== 'none'}
    <Panel>
      {#if (editor.type === 'account-create' || editor.type === 'account-edit') && (currenciesQuery.isPending || currencyCatalogQuery.isPending || currentBookQuery.isPending)}
        <p role="status" class="text-sm text-muted">{m.accounts_loading_copy()}</p>
      {:else if (editor.type === 'account-create' || editor.type === 'account-edit') && (currenciesQuery.isLoadingError || currencyCatalogQuery.isLoadingError || currentBookQuery.isLoadingError)}
        <!-- Only a first load: a failed refresh keeps the lists already read,
             and swapping the open form out would drop what was entered. -->
        <APIFormError error={currenciesQuery.error ?? currencyCatalogQuery.error ?? currentBookQuery.error} />
        <button type="button" class="min-h-11 text-sm underline" onclick={refreshAccounts}>{m.accounts_retry()}</button>
      {:else}
        <!-- Keyed on each opening: a load, save, notice or error that belongs
             to one record's form never reaches the form opened after it. -->
        {#key editor}
        {const opened = untrack(() => editor)}
        {#if editor.type === 'account-create'}
          <AccountEditor
            mode="create"
            accounts={manageableAccounts}
            institutions={institutionsQuery.data?.institutions ?? []}
            currencies={currenciesQuery.data?.currencies ?? []}
            {currencyCatalog}
            defaultCurrencyCommodityID={currentBookQuery.data?.default_currency_commodity_id ?? undefined}
            {csrfToken}
            onSaved={() => handleSaved(opened)}
            onSaveFailed={(name, error) => handleSaveFailed(opened, name, error)}
            onCancel={() => (editor = { type: 'none' })}
            onQuickInstitution={() => openEditor({ type: 'institution-create' })}
          />
        {:else if editor.type === 'account-edit'}
          <AccountEditor
            mode="edit"
            account={editor.account}
            refreshLists={refreshEditorLists}
            accounts={manageableAccounts}
            institutions={institutionsQuery.data?.institutions ?? []}
            currencies={currenciesQuery.data?.currencies ?? []}
            {currencyCatalog}
            defaultCurrencyCommodityID={currentBookQuery.data?.default_currency_commodity_id ?? undefined}
            {csrfToken}
            onSaved={() => handleSaved(opened)}
            onSaveFailed={(name, error) => handleSaveFailed(opened, name, error)}
            onCancel={() => (editor = { type: 'none' })}
            onQuickInstitution={() => openEditor({ type: 'institution-create' })}
          />
        {:else if editor.type === 'institution-create'}
          <InstitutionEditor
            mode="create"
            {csrfToken}
            onSaved={() => handleInstitutionSaved(opened)}
            onSaveFailed={(name, error) => handleSaveFailed(opened, name, error)}
            onCancel={() => (editor = { type: 'none' })}
          />
        {:else if editor.type === 'institution-edit'}
          <InstitutionEditor
            mode="edit"
            institution={editor.institution}
            {csrfToken}
            onSaved={() => handleInstitutionSaved(opened)}
            onSaveFailed={(name, error) => handleSaveFailed(opened, name, error)}
            onCancel={() => (editor = { type: 'none' })}
          />
        {/if}
        {/key}
      {/if}
    </Panel>
  {/if}

  {#if screenState === 'loading'}
    <StatePanel title={m.accounts_loading_title()} copy={m.accounts_loading_copy()} />
  {:else if screenState === 'error'}
    <StatePanel title={m.accounts_error_title()} copy={m.accounts_error_copy()}>
      <APIFormError error={shellError} id="accounts-error" />
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground transition hover:opacity-95"
        onclick={refreshAccounts}
      >
        <RefreshCw size={16} aria-hidden="true" />
        {m.accounts_retry()}
      </button>
    </StatePanel>
  {:else if screenState === 'empty' && view !== 'institutions'}
    <StatePanel title={m.accounts_empty_title()} copy={m.accounts_empty_copy()}>
      <div class="flex flex-wrap justify-center gap-2">
        <button
          type="button"
          class="inline-flex items-center gap-2 rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground transition hover:opacity-95"
          onclick={() => openEditor({ type: 'account-create' })}
        >
          <WalletCards size={16} aria-hidden="true" />
          {m.accounts_add_account()}
        </button>
        <button
          type="button"
          class="inline-flex items-center gap-2 rounded-(--radius-control) border border-border bg-control px-4 py-2.5 text-sm font-semibold text-foreground transition hover:bg-control-hover"
          onclick={() => openEditor({ type: 'institution-create' })}
        >
          <BuildingComplex size={16} aria-hidden="true" />
          {m.institutions_add_institution()}
        </button>
      </div>
    </StatePanel>
  {:else if view === 'institutions'}
    <LedgerInstitutions institutions={institutionsQuery.data?.institutions ?? []} accounts={overview.data?.accounts ?? []} onEdit={(institution) => openEditor({ type: 'institution-edit', institution })} onArchive={(institution) => institutionAction(institution)} onRestore={(institution) => institutionAction(institution, true)} pending={actionPendingKey} />
  {:else if statusFilter === 'archived'}
    {#if archivedAccounts.length === 0}
      <StatePanel title={m.accounts_no_results_title()} copy={m.accounts_no_results_copy()} />
    {:else}
      <Panel>
        <h2 class="font-semibold">{m.ledger_archived_accounts()}</h2>
        <p class="mt-1 text-sm text-muted">{m.ledger_archived_accounts_copy()}</p>
        <ul class="mt-3 divide-y divide-border">
          {#each archivedAccounts as account (account.id)}
            <li class="flex min-w-0 flex-wrap items-center justify-between gap-3 py-2 text-sm">
              <a class="inline-flex min-h-11 items-center wrap-anywhere font-semibold underline" href={`/app/ledger/accounts/${account.id}/register`}>{accountDisplayName(account)}</a>
              <span class="text-muted">{accountKindLabel(account.account_kind)}</span>
            </li>
          {/each}
        </ul>
      </Panel>
    {/if}
  {:else if visibleAccounts.length === 0 && visibleInstitutions.length === 0 && unparentedHoldings.length > 0}
    <!-- Only unparented holdings match: they are listed below. -->
  {:else if visibleAccounts.length === 0 && visibleInstitutions.length === 0}
    <StatePanel title={m.accounts_no_results_title()} copy={m.accounts_no_results_copy()} />
  {:else}
    <AccountTreeSection
      accounts={visibleAccounts}
      values={new Map(overview.data?.accounts.map(row => [row.account.id, row.value]) ?? [])}
      {reconciliations}
      {foldedReconciliations}
      commodities={overview.data?.commodities ?? []}
      institutions={visibleInstitutions}
      {currenciesByID}
      {countryNames}
      {collapsedNodeIDs}
      onToggle={toggleNode}
      onEditAccount={(account) => openEditor({ type: 'account-edit', account })}
      onCloseAccount={handleCloseAccount}
      onArchiveAccount={handleArchiveAccount}
      onDeleteAccount={handleDeleteAccount}
      onEditInstitution={(institution) => openEditor({ type: 'institution-edit', institution })}
      onDeleteInstitution={handleDeleteInstitution}
      {institutionAccountCounts}
      {childDependentCounts}
      {actionPendingKey}
    />
  {/if}
  {#if view === 'accounts' && screenState === 'ready' && unparentedHoldings.length > 0}
    <Panel>
      <h2 class="font-semibold">{m.ledger_unparented_holdings()}</h2>
      <p class="mt-1 text-sm text-muted">{m.ledger_unparented_holdings_copy()}</p>
      <ul class="mt-3 divide-y divide-border">
        {#each unparentedHoldings as row (row.account.id)}
          <li class="flex min-w-0 flex-wrap items-center justify-between gap-3 py-2 text-sm">
            <a class="inline-flex min-h-11 items-center wrap-anywhere font-semibold underline" href={`/app/ledger/accounts/${row.account.id}/register`}>{accountLabelWithStatus(row.account)}</a>
            <LedgerValue value={row.value} commodities={overview.data?.commodities ?? []} />
          </li>
        {/each}
      </ul>
    </Panel>
  {/if}
</div>
