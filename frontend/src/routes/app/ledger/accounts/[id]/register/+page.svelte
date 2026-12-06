<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { m } from '#lib/paraglide/messages.js';
  import { breadcrumbs, routeFor } from '#lib/navigation/routes.ts';
  import { accountQueryOptions, accountsQueryKey, accountsQueryOptions, getAccount } from '#lib/api/accounts.ts';
  import { ledgerAccountQueryOptions } from '#lib/api/ledger.ts';
  import { findBrokerageAncestor, isHoldingAccount } from '#lib/accounts/brokerage.ts';
  import { accountDisplayName, isCategoryAccount } from '#lib/accounts/account-labels.ts';
  import BrokerageSummary from '#lib/accounts/brokerage-summary.svelte';
  import AccountLifecycleActions from '#lib/accounts/account-lifecycle-actions.svelte';
  import AccountRegister from '#lib/transactions/account-register.svelte';
  import TransactionWorkspace, { type TransactionWorkspaceCreate } from '#lib/transactions/transaction-workspace.svelte';
  import { accountEntryKind } from '#lib/transactions/entry-account.ts';
  import { investmentInstrumentsQueryOptions } from '#lib/api/investments.ts';
  import { holdingAccountPrefill } from '#lib/investments/investment-prefill.ts';
  import ObjectSwitcher from '#lib/search/object-switcher.svelte';
  import type { SearchResult } from '#lib/search/search-model.ts';
  import { switchedRegisterHref } from '#lib/navigation/switched-page.ts';

  const accountID = $derived(Number(page.params.id));
  const queryClient = useQueryClient();

  // The register's own account, read by id: an archived account or one far
  // down a large catalog still names the page and seeds New transaction (#518).
  // Every register, including income, equity and system accounts, needs only
  // this one-account read.
  const accountQuery = createQuery(() => ({ ...accountQueryOptions(accountID), enabled: Number.isInteger(accountID) && accountID > 0 }));
  const account = $derived(accountQuery.data);
  const loadError = $derived(accountQuery.isError);
  const holding = $derived(isHoldingAccount(account));
  // The composed Ledger read (cash, positions, values) is a book-wide
  // valuation, so only a brokerage register, whose summary needs it, asks
  // for it; an ordinary register never pays for it or refetches it on writes.
  const summaryQuery = createQuery(() => ({ ...ledgerAccountQueryOptions(accountID), enabled: account?.account_kind === 'brokerage' }));
  const summary = $derived(summaryQuery.data?.accounts[0]);
  // A register of an account inside a brokerage (a holding, a cash or other
  // child) leads back to that brokerage: the nearest brokerage ancestor, as
  // Ledger Overview owns it. Usually one read, the direct parent; never more
  // than that and one catalog read.
  const brokerageQuery = createQuery(() => ({
    queryKey: [...accountsQueryKey, 'brokerage-of', accountID] as const,
    queryFn: () => findBrokerageAncestor(account!, getAccount, async () => (await queryClient.fetchQuery(accountsQueryOptions(true, false))).accounts),
    enabled: !!account?.parent_account_id && account.account_kind !== 'brokerage',
    staleTime: 10_000
  }));
  // Every account the Ledger index manages has its lifecycle actions here:
  // folded and unparented accounts have no tree row, and a closed or archived
  // account is reopened or restored here (#567 review). Categories and equity
  // keep their own management.
  const managed = $derived(!!account && !account.is_system && !isCategoryAccount(account) && account.account_class !== 'equity');
  // After a delete, the page goes to the brokerage the account was folded
  // into, else to its parent, else to the Ledger index.
  const afterDelete = $derived(
    brokerageQuery.data ? `/app/ledger/accounts/${brokerageQuery.data.id}/register`
      : account?.parent_account_id ? `/app/ledger/accounts/${account.parent_account_id}/register`
      : '/app/ledger'
  );
  const pageBreadcrumbs = $derived.by(() => {
    const base = breadcrumbs(routeFor(page.url.pathname));
    const brokerage = brokerageQuery.data;
    return brokerage ? [...base, { label: accountDisplayName(brokerage), href: `/app/ledger/accounts/${brokerage.id}/register` }] : base;
  });
  // The h1 names the account once it has loaded; until then, the page.
  const accountName = $derived(account ? accountDisplayName(account) : m.accounts_title());
  // The name switches to another account's register ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). Categories and
  // system accounts are not in the account scope, so they keep a plain title.
  const switchable = $derived(!!account && !account.is_system && !isCategoryAccount(account));
  async function switchAccount(item: SearchResult) {
    if (item.objectId === undefined) return;
    // The register writes its filters shallowly (#326).
    await goto(switchedRegisterHref(page.shallow?.url ?? page.url, item.objectId));
  }
  const instrumentsQuery = createQuery(() => ({
    ...investmentInstrumentsQueryOptions(),
    enabled: !!account && accountEntryKind(account) === 'investments'
  }));

  // New transaction starts in this account (#185). A holding account starts
  // on the Investment tab with the holding and its instrument pre-selected
  // (#186); its cash tabs ask for a cash account, never posting to the
  // holding (#506).
  const create = $derived.by<TransactionWorkspaceCreate>(() => {
    if (!account) return { kind: 'none' };
    switch (accountEntryKind(account)) {
      case 'editor':
        return { kind: 'entry', defaults: { accountID: account.id } };
      case 'investments':
        return {
          kind: 'entry',
          defaults: { accountID: account.id, tab: 'investment', investment: holdingAccountPrefill(account, instrumentsQuery.data?.instruments ?? []) }
        };
      default:
        return { kind: 'none' };
    }
  });
</script>

{#snippet switcher()}
  <ObjectSwitcher label={accountName} scope="account" description={m.search_switch_account()} onSelect={switchAccount} />
{/snippet}

<!-- Keyed: the switcher and history move between registers on this same
     page, and a transaction opened beside one account's list, with its
     correction and reversal actions or a pending load, is not the next's
     ([#19](https://github.com/Rekenraam/rekenraam/issues/19), PR 131 review). -->
{#key accountID}
<TransactionWorkspace title={accountName} heading={switchable ? switcher : undefined} breadcrumbs={pageBreadcrumbs} {create}>
  {#snippet list(actions, csrfToken)}
    {#if loadError}<p role="alert" class="mb-4 text-sm text-warning">{m.accounts_error_copy()}</p>{/if}
    {#if summary && summaryQuery.data}
      <div class="mb-4"><BrokerageSummary {summary} commodities={summaryQuery.data.commodities} asOf={summaryQuery.data.as_of} /></div>
    {:else if summaryQuery.isError}
      <p role="alert" class="mb-4 text-sm text-warning">{m.accounts_error_copy()}</p>
    {/if}
    {#if holding && account}
      <div class="mb-4 flex flex-wrap gap-x-4">
        {#if account.default_commodity_id}<a class="inline-flex min-h-11 items-center text-sm font-semibold underline" href={`/app/investments/instruments/${account.default_commodity_id}`}>{m.ledger_holding_instrument()}</a>{/if}
        <!-- Reconcile starts only for active accounts. -->
        {#if account.status === 'active'}<a class="inline-flex min-h-11 items-center text-sm font-semibold underline" href={`/app/ledger/reconcile?account=${account.id}`}>{m.ledger_holding_reconcile()}</a>{/if}
      </div>
    {/if}
    {#if managed && account}
      <div class="mb-4">
        <!-- One account's open state, pending action or error is not
             another's: the keyed workspace around it remounts it. -->
        <AccountLifecycleActions {account} {csrfToken} {afterDelete} />
      </div>
    {/if}
    <AccountRegister {accountID} {csrfToken} {actions} onRowClick={(entry) => actions.showTransaction(entry.transaction_id)} />
  {/snippet}
</TransactionWorkspace>
{/key}
