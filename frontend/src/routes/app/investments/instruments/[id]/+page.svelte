<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery } from '@tanstack/svelte-query';
  import { m } from '#lib/paraglide/messages.js';
  import { breadcrumbs, routeFor } from '#lib/navigation/routes.ts';
  import { switchedInstrumentHref } from '#lib/navigation/switched-page.ts';
  import PageHeader from '#lib/components/page-header.svelte';
  import ObjectSwitcher from '#lib/search/object-switcher.svelte';
  import type { SearchResult } from '#lib/search/search-model.ts';
  import { accountsQueryOptions } from '#lib/api/accounts.ts';
  import { isHoldingAccount, nearestBrokerage } from '#lib/accounts/brokerage.ts';
  import { accountLabelWithStatus } from '#lib/accounts/account-labels.ts';
  import { investmentInstrumentsQueryOptions } from '#lib/api/investments.ts';
  import Panel from '#lib/components/panel.svelte';
  import StatePanel from '#lib/components/state-panel.svelte';
  import InstrumentActivity from '#lib/investments/instrument-activity.svelte';
  import InstrumentIncomeSummary from '#lib/investments/instrument-income-summary.svelte';
  import { instrumentPrefill } from '#lib/investments/investment-prefill.ts';
  import TransactionWorkspace, { type TransactionWorkspaceCreate } from '#lib/transactions/transaction-workspace.svelte';

  // An instrument's view (#186): its activity, entered in its context the way
  // a category's transactions are. The route parameter is the commodity ID,
  // the identity postings and positions carry.
  const commodityID = $derived(Number(page.params.id));

  const instrumentsQuery = createQuery(() => investmentInstrumentsQueryOptions());
  // Archived holdings are listed too, labelled: their register is where they
  // are restored or deleted. New transaction prefill takes active ones only.
  const accountsQuery = createQuery(() => accountsQueryOptions(true, false));
  const instrument = $derived(instrumentsQuery.data?.instruments.find((item) => item.commodity_id === commodityID));
  const instrumentName = $derived(instrument
    ? `${instrument.display_name} (${instrument.symbol || instrument.commodity_code})` : m.quotes_instruments());
  // *Instruments › Name*: the crumb leads back to the tab this page belongs to.
  const pageBreadcrumbs = $derived(breadcrumbs(routeFor(page.url.pathname)));

  // The name switches to another instrument, keeping the activity's filters
  // ([#19](https://github.com/Rekenraam/rekenraam/issues/19)). The list writes them shallowly (#326).
  async function switchInstrument(item: SearchResult) {
    if (item.objectId === undefined) return;
    await goto(switchedInstrumentHref(page.shallow?.url ?? page.url, item.objectId));
  }

  // Each holding of this instrument, with its register and its broker (the
  // nearest brokerage ancestor, as Ledger Overview groups it).
  const holdings = $derived.by(() => {
    const accounts = accountsQuery.data?.accounts ?? [];
    const byID = new Map(accounts.map(account => [account.id, account]));
    return accounts
      .filter(account => account.default_commodity_id === commodityID && isHoldingAccount(account))
      .map(account => ({ account, brokerage: nearestBrokerage(account, byID) }));
  });

  // New transaction opens on its Investment tab with this instrument (#506).
  const create = $derived<TransactionWorkspaceCreate>({
    kind: 'entry',
    defaults: { tab: 'investment', investment: instrumentPrefill(commodityID, accountsQuery.data?.accounts ?? []) }
  });
</script>

{#snippet switcher()}
  <ObjectSwitcher label={instrumentName} scope="instrument" description={m.search_switch_instrument()} onSelect={switchInstrument} />
{/snippet}

{#if instrumentsQuery.isPending}
  <PageHeader title={instrumentName} breadcrumbs={pageBreadcrumbs} />
  <Panel><p role="status" class="text-sm text-muted">{m.investments_instrument_view_loading()}</p></Panel>
{:else if instrumentsQuery.isError}
  <PageHeader title={instrumentName} breadcrumbs={pageBreadcrumbs} />
  <StatePanel alert title={m.investments_error_title()} copy={m.investments_error_copy()} />
{:else if !instrument}
  <PageHeader title={instrumentName} breadcrumbs={pageBreadcrumbs} />
  <StatePanel title={m.investments_instrument_view_not_found_title()} copy={m.investments_instrument_view_not_found_copy()} />
{:else}
  <!-- Keyed: the switcher and history move between instruments on this same
       page, and a transaction opened beside one instrument's list, with its
       correction and reversal actions or a pending load, is not the next's
       ([#19](https://github.com/Rekenraam/rekenraam/issues/19), PR 131 review). -->
  {#key commodityID}
  <TransactionWorkspace title={instrumentName} heading={switcher} breadcrumbs={pageBreadcrumbs} {create}>
    {#snippet header()}
      {#if holdings.length > 0}
        <ul class="flex flex-col gap-x-6 sm:flex-row sm:flex-wrap" aria-label={m.investments_instrument_holdings()}>
          {#each holdings as { account, brokerage } (account.id)}
            <li class="flex min-w-0 flex-wrap items-center gap-x-3">
              <a class="inline-flex min-h-11 items-center text-sm font-semibold underline" href={`/app/ledger/accounts/${account.id}/register`}>{accountLabelWithStatus(account)}</a>
              {#if brokerage}<a class="inline-flex min-h-11 items-center text-sm text-muted underline" href={`/app/ledger/accounts/${brokerage.id}/register`}>{accountLabelWithStatus(brokerage)}</a>{/if}
            </li>
          {/each}
        </ul>
      {/if}
      <InstrumentIncomeSummary {commodityID} />
    {/snippet}
    {#snippet list(actions, csrfToken)}
      <InstrumentActivity {commodityID} {csrfToken} {actions} />
    {/snippet}
  </TransactionWorkspace>
  {/key}
{/if}
