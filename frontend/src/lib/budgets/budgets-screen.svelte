<script lang="ts">
  import { replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { accountLabelFromParts } from '#lib/accounts/account-labels.ts';
  import { authSessionQueryOptions } from '#lib/api/auth.ts';
  import { budgetMonthQueryOptions, budgetQueryKey, setBudgetTarget, setBudgetTreatment, type BudgetTreatment } from '#lib/api/budgets.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import { planningOverviewQueryKey } from '#lib/api/section-overviews.ts';
  import { getAPIClientErrorMessage } from '#lib/api-error-messages.ts';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import PageHeader from '#lib/components/page-header.svelte';
  import Panel from '#lib/components/panel.svelte';
  import StatePanel from '#lib/components/state-panel.svelte';
  import { TranslatedFormError } from '#lib/form-errors.ts';
  import { formatEditableAmount, parseDecimalAmount } from '#lib/money/amount.ts';
  import { formatQuantity, joinCommodityAmount } from '#lib/money/format.ts';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import { m } from '#lib/paraglide/messages.js';
  import { parseBudgetFilters } from './budget-url-filters.ts';

  // SvelteKit 3 keeps shallow URL changes separate from page.url.
  const filterURL = $derived(page.shallow?.url ?? page.url);

  const linkedFilters = $derived(parseBudgetFilters(filterURL.searchParams));
  type BudgetAccount = NonNullable<typeof query.data>['accounts'][number];
  let drafts = $state<Record<number, string>>({});
  let savingID = $state<number | null>(null);
  let mutationError = $state<unknown>(undefined);
  const requestedPeriodStart = $derived(linkedFilters.month ? `${linkedFilters.month}-01` : undefined);
  const query = createQuery(() => budgetMonthQueryOptions(requestedPeriodStart));
  const month = $derived(linkedFilters.month || query.data?.period_start.slice(0, 7) || '');
  const periodStart = $derived(month ? `${month}-01` : undefined);
  const session = createQuery(() => authSessionQueryOptions());
  const client = useQueryClient();
  const currency = $derived(query.data?.commodities.find((item) => item.id === linkedFilters.currencyID) ?? query.data?.commodities[0]);
  const currencyID = $derived(currency?.id ?? 0);
  const rows = $derived(query.data?.categories.filter((item) => item.allows_postings) ?? []);
  const selectedTotals = $derived(query.data?.totals.filter((item) => item.amount.commodity_id === currency?.id) ?? []);

  $effect(() => { month; currencyID; drafts = {}; });
  // Follows the filters, not the loaded currency: a save can fail while the
  // month the owner went to is still loading, and its message must stay.
  $effect(() => { linkedFilters.month; linkedFilters.currencyID; mutationError = undefined; });

  // No currency is loaded while a month loads or after it failed: the chosen
  // one stays, or the next month would open in the first currency instead.
  function setMonth(nextMonth: string) { setFilters(nextMonth, currencyID || linkedFilters.currencyID); }

  function setFilters(nextMonth: string, nextCurrencyID: number) {
    const url = new URL(filterURL.href);
    if (nextMonth) url.searchParams.set('month', nextMonth);
    else url.searchParams.delete('month');
    if (nextCurrencyID) url.searchParams.set('currency_id', String(nextCurrencyID));
    else url.searchParams.delete('currency_id');
    void replaceState(url, page.state);
  }

  function amountFor(category: (typeof rows)[number]) {
    return category.amounts.find((amount) => amount.commodity_id === currency?.id);
  }
  function display(amount: { quantity_value: string; quantity_scale: number } | undefined) {
    if (!amount || !currency) return '—';
    return joinCommodityAmount(currency.symbol || currency.code, formatQuantity(amount.quantity_value, amount.quantity_scale, getLocale()));
  }
  function targetInput(category: (typeof rows)[number]) {
    if (drafts[category.id] !== undefined) return drafts[category.id];
    const target = amountFor(category)?.target;
    return target ? formatEditableAmount(target.quantity_value, target.quantity_scale) : '';
  }
  function categoryLabel(category: (typeof rows)[number]) { return category.name || category.code || ''; }
  function accountLabel(account: BudgetAccount) {
    return accountLabelFromParts({ id: account.id, name: account.name, code: account.code, starterKey: account.starter_key, currencyCode: account.currency_code });
  }
  // The owner can open another month or currency before a save is answered. A
  // failure then says what it was about; the view on screen did not cause it.
  const view = $derived(`${month}:${currencyID}`);
  function saveError(error: unknown, savedView: string, name: string, period: string) {
    return view === savedView ? error : new TranslatedFormError(m.budgets_earlier_save_failed({ name, period, reason: getAPIClientErrorMessage(error) }));
  }
  // The Planning overview shows the same totals under its own key.
  async function refreshBudgets() {
    await Promise.all([refreshReads(client, budgetQueryKey), refreshReads(client, planningOverviewQueryKey)]);
  }
  async function saveTarget(category: (typeof rows)[number]) {
    const categoryID = category.id;
    if (!currency || !periodStart || !session.data?.csrf_token) return;
    const draft = drafts[categoryID];
    // Nothing was typed. Only a field the owner emptied removes its target.
    if (draft === undefined) return;
    const parsed = parseDecimalAmount(draft || '0', { maxScale: currency.scale });
    if (!parsed || parsed.value.startsWith('-')) { mutationError = new TranslatedFormError(m.budgets_invalid_amount()); return; }
    savingID = categoryID; mutationError = undefined;
    const savedMonth = requestedPeriodStart;
    const savedView = view;
    const name = categoryLabel(category);
    const period = `${month} ${currency.code}`;
    try {
      const data = await setBudgetTarget({ categoryID, commodityID: currency.id, periodStart, quantityValue: parsed.value, quantityScale: parsed.scale, csrfToken: session.data.csrf_token });
      client.setQueryData([...budgetQueryKey, savedMonth], data);
      void refreshBudgets();
      // Keep what was typed since: for another view, or over the saved amount.
      if (view !== savedView || drafts[categoryID] !== draft) return;
      const nextDrafts = { ...drafts };
      delete nextDrafts[categoryID];
      drafts = nextDrafts;
    } catch (error) { mutationError = saveError(error, savedView, name, period); } finally { savingID = null; }
  }
  async function treatmentChanged(account: BudgetAccount, select: HTMLSelectElement) {
    const treatment = select.value as BudgetTreatment;
    const accountID = account.id;
    if (!periodStart || !session.data?.csrf_token) return;
    savingID = -accountID; mutationError = undefined;
    const savedView = view;
    const name = accountLabel(account);
    const period = month;
    try {
      await setBudgetTreatment({ accountID, treatment, effectiveFrom: periodStart, csrfToken: session.data.csrf_token });
      // It applies from this month on, so later months already read change too.
      await refreshBudgets();
    } catch (error) { mutationError = saveError(error, savedView, name, period); } finally {
      savingID = null;
      // After a failure the choice on screen is not the stored one.
      const stored = query.data?.accounts.find((item) => item.id === accountID)?.treatment;
      if (stored) select.value = stored;
    }
  }
</script>

<PageHeader title={m.budgets_title()} copy={m.budgets_copy()} />
<div class="mt-6 space-y-6">
  <Panel>
    <div class="grid gap-4 sm:grid-cols-2">
      <label class="text-sm font-semibold">{m.budgets_month()}<input class="mt-2 w-full rounded-(--radius-control) border border-border bg-surface px-3 py-2" type="month" bind:value={() => month, setMonth} /></label>
      <label class="text-sm font-semibold">{m.budgets_currency()}<select class="mt-2 w-full rounded-(--radius-control) border border-border bg-surface px-3 py-2" bind:value={() => currencyID, (value) => setFilters(month, value)}>{#each query.data?.commodities ?? [] as item}<option value={item.id}>{item.code}</option>{/each}</select></label>
    </div>
  </Panel>

  <APIFormError error={mutationError} />
  {#if query.isPending}<StatePanel title={m.budgets_loading()} copy="" />
  {:else if query.isError}<StatePanel title={m.budgets_error()} copy=""><APIFormError error={query.error} /></StatePanel>
  {:else if !query.data?.commodities.length}<StatePanel title={m.budgets_no_currency()} copy="" />
  {:else if !rows.length}<StatePanel title={m.budgets_empty()} copy="" />
  {:else}
    <div class="grid gap-4 sm:grid-cols-2">
      {#each selectedTotals as total (total.category_type)}
        <Panel>
          <p class="text-sm font-semibold">{total.category_type === 'income' ? m.budgets_income() : m.budgets_expense()}</p>
          <dl class="mt-3 grid grid-cols-3 gap-2 text-sm">
            <div><dt class="text-muted">{m.budgets_target()}</dt><dd class="mt-1 font-semibold">{display(total.amount.target)}</dd></div>
            <div><dt class="text-muted">{m.budgets_actual()}</dt><dd class="mt-1 font-semibold">{display(total.amount.actual)}</dd></div>
            <div><dt class="text-muted">{m.budgets_remaining()}</dt><dd class="mt-1 font-semibold">{display(total.amount.remaining)}</dd></div>
          </dl>
        </Panel>
      {/each}
    </div>
    <Panel>
      <h2 class="text-lg font-semibold">{m.budgets_categories()}</h2>
      <p class="mt-1 text-sm text-muted">{m.budgets_no_rollover()}</p>
      <div class="mt-4 divide-y divide-border">
        {#each rows as category (category.id)}
          {const amount = $derived(amountFor(category))}
          {const archived = $derived(category.status === 'archived')}
          <form class="grid min-w-0 gap-3 py-4 md:grid-cols-[minmax(10rem,1fr)_repeat(3,minmax(8rem,0.7fr))_auto] md:items-end" onsubmit={(event) => { event.preventDefault(); if (!archived) void saveTarget(category); }}>
            <div class="min-w-0"><p class="break-words font-semibold">{category.name || category.code}</p><p class="text-xs text-muted">{category.category_type === 'income' ? m.budgets_income() : m.budgets_expense()}{#if archived} · {m.budgets_archived()}{/if}</p>{#if archived}<p class="mt-1 text-xs text-muted">{m.budgets_archived_help()}</p>{/if}</div>
            {#if archived}
              <div><p class="text-xs text-muted">{m.budgets_target()}</p><p class="mt-2 font-semibold">{display(amount?.target)}</p></div>
            {:else}
              <label class="text-sm">{m.budgets_target()}<input aria-label={m.budgets_target_for({ name: categoryLabel(category) })} class="mt-1 w-full rounded-(--radius-control) border border-border bg-surface px-3 py-2" inputmode="decimal" value={targetInput(category)} oninput={(event) => { drafts = { ...drafts, [category.id]: event.currentTarget.value }; }} /></label>
            {/if}
            <div><p class="text-xs text-muted">{m.budgets_actual()}</p><p class="mt-2 font-semibold">{display(amount?.actual)}</p></div>
            <div><p class="text-xs text-muted">{m.budgets_remaining()}</p><p class="mt-2 font-semibold">{display(amount?.remaining)}</p></div>
            {#if !archived}<button class="rounded-(--radius-control) bg-accent px-4 py-2 text-sm font-semibold text-accent-foreground disabled:opacity-50" disabled={savingID===category.id}>{savingID===category.id ? m.budgets_saving() : m.budgets_save()}</button>{/if}
          </form>
        {/each}
      </div>
    </Panel>

    <Panel>
      <h2 class="text-lg font-semibold">{m.budgets_accounts()}</h2><p class="mt-1 text-sm text-muted">{m.budgets_accounts_help()}</p>
      <div class="mt-4 grid gap-3 md:grid-cols-2">
        {#each query.data.accounts as account (account.id)}
          <label class="rounded-(--radius-control) border border-border p-3 text-sm"><span class="font-semibold">{accountLabel(account)}</span>
            <select class="mt-2 w-full rounded-(--radius-control) border border-border bg-surface px-3 py-2" value={account.treatment} disabled={savingID===-account.id} onchange={(event)=>void treatmentChanged(account, event.currentTarget)}>
              <option value="on_budget">{m.budgets_on_budget()}</option><option value="off_budget">{m.budgets_off_budget()}</option><option value="excluded">{m.budgets_excluded()}</option>
            </select>
          </label>
        {/each}
      </div>
    </Panel>
  {/if}
</div>
