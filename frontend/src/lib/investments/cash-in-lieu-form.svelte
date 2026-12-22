<script lang="ts">
  import { accountLabelByID, accountOptionLabel } from '#lib/accounts/account-labels.ts';
  import { autofocus } from '#lib/components/autofocus.ts';
  import { onDestroy, untrack } from 'svelte';
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { RequestKeyExpiredError } from '#lib/api/request-key.ts';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import { accountsQueryOptions } from '#lib/api/accounts.ts';
  import { currenciesQueryOptions } from '#lib/api/currencies.ts';
  import { cashInLieuLotsQueryKey, getCashInLieuLots, getCashInLieuLotsForOperation, previewCashInLieu, recordCashInLieu, previewCashInLieuReplacement, replaceCashInLieu,
    type CashInLieuRequest, type CashInLieuPreviewResponse, type InvestmentTradeCorrectionContextResponse } from '#lib/api/investments.ts';
  import { parseMagnitude, parseMoneyMagnitude } from './form-amounts';
  import { parseCorrectionLotChoices } from './trade-economics';
  import { COST_BASIS_METHODS, costBasisMethodLabel } from './investment-labels';
  import { compareScaledAmounts, formatEditableAmount } from '#lib/money/amount.ts';
  import { formatExactMoney, formatQuantity } from '#lib/money/format.ts';
  import { invalidateInvestmentReads } from './invalidate';
  import { checkpointOverride, gainAcknowledgement, gainImpactCurrency, gainImpactRows, hasGainChanges, impactNeedsReview, isStaleImpactRefusal, type ReviewedCheckpoints } from './gain-impact';
  import ReconciliationConfirm from './reconciliation-confirm.svelte';
  import { TranslatedFormError } from '#lib/form-errors.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import UnresolvedSave from './unresolved-save.svelte';
  import { enteredAllocations } from './lot-allocations';
  import { CashInLieuEntry, type CashInLieuValues } from './cash-in-lieu-entries';

  let { csrfToken, onSaved, onCancel, split, correction, kept }: {
    csrfToken: string; onSaved: () => void; onCancel: () => void;
    split?: { transactionID?: number; operationID?: number; holdingAccountID: number; commodityID: number; effectiveOn: string; historical?: boolean };
    correction?: InvestmentTradeCorrectionContextResponse;
    /** This split's entry, kept by the app shell so a lost save survives a reopened form (#84). */
    kept?: CashInLieuEntry;
  } = $props();
  const initial = untrack(() => correction);
  const initialSplit = untrack(() => split);
  const splitID = initial?.settled_transaction_id ?? initialSplit?.transactionID ?? 0;
  const splitOperationID = initial?.settled_operation_id ?? initialSplit?.operationID ?? 0;
  const holdingID = initial?.holding_account_id ?? initialSplit?.holdingAccountID ?? 0;
  // One key for every retry of this entry; a new one once it is saved (#660).
  const keptEntry = untrack(() => correction ? undefined : kept) ?? new CashInLieuEntry();
  const requestKey = keptEntry.requestKey;
  const queryClient = useQueryClient();
  const accountsQuery = createQuery(() => accountsQueryOptions(false, false));
  const currenciesQuery = createQuery(() => currenciesQueryOptions());
  let disposalOn = $state(initial?.event_date ?? initialSplit?.effectiveOn ?? '');
  let paymentOn = $state(initial?.settlement_date ?? initialSplit?.effectiveOn ?? '');
  let cashAccountID = $state(initial ? String(initial.cash_account_id) : '');
  let currencyID = $state(initial ? String(initial.cost_commodity_id) : '');
  let quantity = $state(initial ? formatEditableAmount(initial.quantity_value, initial.quantity_scale) : '');
  let proceeds = $state(initial ? formatEditableAmount(initial.net_value, initial.net_scale) : '');
  let method = $state<CashInLieuRequest['cost_basis_method']>(initial?.cost_basis_method as CashInLieuRequest['cost_basis_method'] ?? undefined);
  let memo = $state(initial?.memo ?? '');
  let reason = $state('');
  let quantities = $state<Record<number,string>>(Object.fromEntries((initial?.effective_elected_lots ?? []).map(e => [e.lot_id,formatEditableAmount(e.quantity_value,e.quantity_scale)])));
  const lost = keptEntry.lost;
  if (lost) untrack(() => {
    disposalOn = lost.disposalOn;
    paymentOn = lost.paymentOn;
    cashAccountID = lost.cashAccountID;
    currencyID = lost.currencyID;
    quantity = lost.quantity;
    proceeds = lost.proceeds;
    method = lost.method;
    memo = lost.memo;
    quantities = { ...lost.quantities } as Record<number, string>;
  });
  let pending = $state(false);
  let formError = $state<unknown>();
  let preview = $state.raw<{ result: CashInLieuPreviewResponse; payload: CashInLieuRequest } | null>(null);
  let reviewing = $state(false);
  let gainRefreshed = $state(false);
  /** The payment this form was opened on was recorded after the form was changed. */
  let superseded = $state(false);
  const locale = $derived(getLocale());
  const accounts = $derived(accountsQuery.data?.accounts ?? []);
  const cashAccounts = $derived(accounts.filter(a => a.account_class === 'asset' && a.allows_postings &&
    (a.status === 'active' || a.id === initial?.cash_account_id) && a.account_kind !== 'security_holding' && a.account_kind !== 'fund_holding'));
  const currencies = $derived(currenciesQuery.data?.currencies ?? []);
  const currency = $derived(currencies.find(c => c.id === Number(currencyID)));
  const currencyMap = $derived(new Map(currencies.map(c => [c.id,c])));
  const loading = $derived(accountsQuery.isPending || currenciesQuery.isPending);
  const loadError = $derived(accountsQuery.isError || currenciesQuery.isError);
  const lotsQuery = createQuery(() => ({
    queryKey: [...cashInLieuLotsQueryKey,splitOperationID ? 'operation' : 'transaction',splitOperationID || splitID,disposalOn,currencyID,initial?.transaction_id],
    queryFn: () => splitOperationID ? getCashInLieuLotsForOperation(splitOperationID,disposalOn,Number(currencyID),initial?.transaction_id) : getCashInLieuLots(splitID,disposalOn,Number(currencyID),initial?.transaction_id),
    enabled: method === 'specific_lot' && !!disposalOn && !!currencyID && (splitID > 0 || splitOperationID > 0)
  }));
  const availableLots = $derived(lotsQuery.data?.lots ?? []);
  const canPreview = $derived(!loading && !loadError && (splitID > 0 || splitOperationID > 0) && !!disposalOn && !!paymentOn && !!cashAccountID && !!currencyID && !!quantity.trim() && !!proceeds.trim() &&
    (!initial || !!reason.trim()) && (method !== 'specific_lot' || (!lotsQuery.isPending && !lotsQuery.isError && availableLots.length > 0)));
  const gainImpact = $derived(preview && hasGainChanges(preview.result.impact.gain_impact) ? preview.result.impact.gain_impact : null);
  const gainRows = $derived(gainImpact ? gainImpactRows(gainImpact.changes,gainImpactCurrency(currencyMap),locale) : []);

  function clearPreview() {preview=null;formError=undefined;}
  function selectCash() {
    const account=accounts.find(a => a.id===Number(cashAccountID));
    if (!currencyID && account?.default_commodity_id && currencies.some(c => c.id===account.default_commodity_id)) currencyID=String(account.default_commodity_id);
    clearPreview();
  }
  function money(value:string,scale:number) { return formatExactMoney(value,scale,currency?.standard_scale ?? 2,locale); }
  function buildPayload(): CashInLieuRequest | null {
    const q=parseMagnitude(quantity,{maxScale:24});
    if (!q.ok || q.field.value==='0' || compareScaledAmounts(q.field,{value:'1',scale:0})>=0) {
      formError=new TranslatedFormError(m.investments_cash_in_lieu_fraction_error());return null;
    }
    const p=parseMoneyMagnitude(proceeds,{maxScale:Math.max(currency?.standard_scale ?? 2,initial?.net_scale ?? 0)});
    if (!p.ok || p.field.value==='0') {formError=new TranslatedFormError(m.investments_capital_return_amount_error());return null;}
    if (paymentOn<disposalOn) {formError=new TranslatedFormError(m.investments_cash_in_lieu_dates_error());return null;}
    const choices=method==='specific_lot' ? parseCorrectionLotChoices(Object.entries(quantities).filter(([lot,q])=>q?.trim() && availableLots.some(a=>String(a.lot_id)===lot)).map(([lot,q])=>({lotID:lot,quantity:q})),availableLots,q.field):null;
    if (choices && !choices.ok) {formError=new TranslatedFormError(m.transactions_investment_replace_lot_mismatch());return null;}
    return {...(splitOperationID ? {settled_operation_id:splitOperationID} : {settled_transaction_id:splitID}),disposal_on:disposalOn,payment_on:paymentOn,cash_account_id:Number(cashAccountID),currency_id:Number(currencyID),quantity_value:q.field.value,quantity_scale:q.field.scale,
      proceeds_value:p.field.value,proceeds_scale:p.field.scale,cost_basis_method:method,lot_allocations:choices?.ok ? choices.allocations:undefined,memo:memo.trim() || undefined};
  }
  async function runPreview(payload:CashInLieuRequest) {
    const result=initial ? await previewCashInLieuReplacement(initial.transaction_id,{reason:reason.trim(),replacement:payload}) : await previewCashInLieu(payload);
    // Nothing may bring the review back once the form was told that its payment
    // is recorded: the owner decides first.
    if (!superseded) preview={result,payload};
  }
  async function handlePreview(event:SubmitEvent) {
    event.preventDefault(); if (!canPreview || superseded) return;
    formError=undefined;const payload=buildPayload();if (!payload) return;
    pending=true;
    try {await runPreview(payload);} catch(error){preview=null;formError=error;} finally{pending=false;}
  }
  const entry = (): CashInLieuValues => ({ disposalOn, paymentOn, cashAccountID, currencyID, quantity, proceeds, method, memo,
    quantities: enteredAllocations(quantities) });
  const unresolved = $derived(requestKey.isUnresolved(entry()));
  // An expired key blocks every entry of this split, changed or not.
  const expired = $derived(requestKey.expired);
  function restart() { requestKey.restart(); clearPreview(); }
  // The owner found the payment in the ledger: nothing is left to recover.
  function dismiss() { requestKey.restart(); onCancel(); }
  // The form can be closed and reopened while its save is in flight, so an
  // answer closes whichever form shows that payment now, not the one that asked.
  // A form changed since then is told instead, and records only once the owner
  // says that its values are another payment.
  const form = { values: entry, close: () => onSaved(), superseded: () => { superseded = true; reviewing = false; clearPreview(); } };
  keptEntry.form = form;
  onDestroy(() => { if (keptEntry.form === form) keptEntry.form = undefined; });
  async function save(send: (onRecorded: () => void) => Promise<unknown>) {
    const completed = await keptEntry.save(entry(), send);
    if (completed !== form) completed?.close();
    await invalidateInvestmentReads(queryClient);
    if (completed === form && keptEntry.form === form) form.close();
  }
  async function resend() {
    pending=true;formError=undefined;
    try {await save((onRecorded) => requestKey.resend(entry(), onRecorded));}
    catch(error){formError=error;} finally{pending=false;}
  }
  async function commit(reviewed:ReviewedCheckpoints) {
    if (!preview || superseded) return;pending=true;formError=undefined;
    try {
      const acknowledgement=gainAcknowledgement(gainImpact);
      const guards={...checkpointOverride(reviewed),gain_impact_acknowledgement:acknowledgement || undefined};
      const payload=preview.payload;
      if (initial) {
        await replaceCashInLieu(initial.transaction_id,{reason:reason.trim(),replacement:payload,...guards},csrfToken);
        await invalidateInvestmentReads(queryClient);onSaved();
      } else await save((onRecorded) => requestKey.send(entry(), (key) => recordCashInLieu({...payload,...guards},csrfToken, key), onRecorded));
    } catch(error) {
      if (isStaleImpactRefusal(error) && preview) {
        try {await runPreview(preview.payload);reviewing=!!preview && impactNeedsReview(preview.result.impact);gainRefreshed=reviewing;}
        catch(refreshError){preview=null;formError=refreshError;}
      } else formError=error;
    } finally{pending=false;}
  }
  function record() {
    if (superseded) return;
    // Nothing to review: the unchanged entry's lost save is sent again (#84).
    if (unresolved) {void resend();return;}
    if (!preview) return;
    if (impactNeedsReview(preview.result.impact)) {gainRefreshed=false;reviewing=true;} else void commit([]);
  }
  function confirm() {
    if (!preview) return;reviewing=false;void commit(preview.result.impact.affected_checkpoints);
  }
</script>

{#if reviewing && preview}
  <ReconciliationConfirm impacts={preview.result.impact.affected_checkpoints} {gainRows} {gainRefreshed} {pending} onCancel={()=>reviewing=false} onConfirm={confirm} />
{/if}
<form onsubmit={handlePreview} class="space-y-4" aria-busy={pending}>
  <h2 class="text-base font-semibold text-foreground">{initial ? m.investments_cash_in_lieu_correct() : m.investments_cash_in_lieu_title()}</h2>
  <p class="text-sm text-muted">{m.investments_cash_in_lieu_help()}</p>
  <p class="text-sm text-foreground">{accountLabelByID(accounts, holdingID) ?? `#${holdingID}`} · <a class="text-accent underline" href={splitID ? `/app/ledger/transactions?transaction_id=${splitID}` : `/app/investments?tab=splits&split_operation_id=${splitOperationID}`}>{m.investments_cash_in_lieu_split({id:String(splitOperationID || splitID)})}</a></p>
  {#if initialSplit?.historical}
    <p role="status" class="rounded-(--radius-control) border border-warning/40 bg-warning-soft p-3 text-sm text-foreground">{m.investments_cash_in_lieu_historical_parent()}</p>
  {/if}
  {#if initial?.effective_settled_operation_id && initial.effective_settled_operation_id !== splitOperationID}
    <p class="text-sm text-foreground"><a class="text-accent underline" href={initial.effective_settled_transaction_id ? `/app/ledger/transactions?transaction_id=${initial.effective_settled_transaction_id}` : `/app/investments?tab=splits&split_operation_id=${initial.effective_settled_operation_id}`}>{m.investments_cash_in_lieu_current_parent({id:String(initial.effective_settled_operation_id)})}</a></p>
  {/if}
  {#if loading}<p class="text-sm text-muted" role="status">{m.investments_loading()}</p>
  {:else if loadError}<p class="text-sm text-danger" role="alert">{m.investments_transfer_load_error()}</p>
  {:else}
    <fieldset disabled={pending} class="space-y-4">
      {#if initial}<div><label for="cil-reason" class="mb-1 block text-sm font-medium text-foreground">{m.transactions_investment_replace_reason()}</label>
        <input id="cil-reason" type="text" bind:value={reason} required maxlength="500" oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>{/if}
      <div><label for="cil-quantity" class="mb-1 block text-sm font-medium text-foreground">{m.investments_cash_in_lieu_quantity()}</label>
        <input id="cil-quantity" {@attach autofocus} type="text" inputmode="decimal" bind:value={quantity} required oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div><label for="cil-disposal" class="mb-1 block text-sm font-medium text-foreground">{m.investments_cash_in_lieu_disposal()}</label><input id="cil-disposal" type="date" bind:value={disposalOn} required oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>
        <div><label for="cil-payment" class="mb-1 block text-sm font-medium text-foreground">{m.investments_capital_return_payment_date()}</label><input id="cil-payment" type="date" bind:value={paymentOn} required oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>
      </div>
      <div><label for="cil-cash" class="mb-1 block text-sm font-medium text-foreground">{m.investments_capital_return_cash_account()}</label><select id="cil-cash" bind:value={cashAccountID} required onchange={selectCash} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground"><option value="">{m.investments_form_select_account()}</option>{#each cashAccounts as a(a.id)}<option value={String(a.id)}>{accountOptionLabel(a, cashAccounts)}</option>{/each}</select></div>
      <div><label for="cil-currency" class="mb-1 block text-sm font-medium text-foreground">{m.investments_trade_settlement_currency()}</label><select id="cil-currency" bind:value={currencyID} required onchange={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground"><option value="">{m.accounts_field_choose_currency()}</option>{#each currencies as c(c.id)}<option value={String(c.id)}>{c.code}</option>{/each}</select></div>
      <div><label for="cil-proceeds" class="mb-1 block text-sm font-medium text-foreground">{m.investments_cash_in_lieu_proceeds()}</label><input id="cil-proceeds" type="text" inputmode="decimal" bind:value={proceeds} required oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>
      <div><label for="cil-method" class="mb-1 block text-sm font-medium text-foreground">{m.investments_form_cost_basis_method()}</label><select id="cil-method" bind:value={method} onchange={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground"><option value={undefined}>{m.investments_cash_in_lieu_default_method()}</option>{#each COST_BASIS_METHODS as choice (choice)}<option value={choice}>{costBasisMethodLabel(choice)}</option>{/each}</select></div>
      {#if method==='specific_lot'}
        {#if lotsQuery.isPending}<p role="status" class="text-sm text-muted">{m.investments_loading()}</p>
        {:else if lotsQuery.isError}<APIFormError error={lotsQuery.error} />
        {:else if availableLots.length===0}<p role="status" class="text-sm text-muted">{m.investments_cash_in_lieu_no_lots()}</p>
        {:else}{#each availableLots as lot(lot.lot_id)}<div><label for={`cil-lot-${lot.lot_id}`} class="mb-1 block text-sm text-foreground">{m.investments_cash_in_lieu_lot_quantity({lot:String(lot.lot_id),quantity:formatQuantity(lot.quantity_value,lot.quantity_scale,locale)})}</label><input id={`cil-lot-${lot.lot_id}`} type="text" inputmode="decimal" bind:value={quantities[lot.lot_id]} oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>{/each}{/if}
      {/if}
      <div><label for="cil-memo" class="mb-1 block text-sm font-medium text-foreground">{m.investments_form_memo()}</label><input id="cil-memo" type="text" bind:value={memo} maxlength="500" oninput={clearPreview} class="w-full rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm text-foreground" /></div>
      {#if preview}
        <section aria-labelledby="cil-preview-title" aria-live="polite" class="space-y-2 rounded-(--radius-control) border border-border p-3">
          <h3 id="cil-preview-title" class="text-sm font-semibold text-foreground">{m.investments_cash_in_lieu_preview_title()}</h3>
          <p class="text-sm text-foreground">{m.investments_cash_in_lieu_result({basis:preview.result.disposed_basis_value !== null && preview.result.disposed_basis_scale !== null ? money(preview.result.disposed_basis_value,preview.result.disposed_basis_scale) : m.investments_basis_unknown(),gain:preview.result.realized_gain_value !== null && preview.result.realized_gain_scale !== null ? money(preview.result.realized_gain_value,preview.result.realized_gain_scale) : m.investments_gain_unresolved(),currency:currency?.code ?? '',method:costBasisMethodLabel(preview.result.cost_basis_method)})}</p>
          <ul class="space-y-1 text-sm text-foreground">{#each preview.result.allocations as a(a.lot_id)}<li>{m.investments_cash_in_lieu_allocation({lot:String(a.lot_id),quantity:formatQuantity(a.quantity_value,a.quantity_scale,locale),basis:a.cost_basis_value !== null && a.cost_basis_scale !== null ? money(a.cost_basis_value,a.cost_basis_scale) : m.investments_basis_unknown(),currency:currency?.code ?? ''})}</li>{/each}</ul>
        </section>
      {/if}
    </fieldset>
  {/if}
  {#if superseded}
    <div role="alert" class="space-y-2 rounded-(--radius-control) border border-warning/40 bg-warning-soft p-3 text-sm text-foreground">
      <p>{m.investments_cash_in_lieu_superseded()}</p>
      <button type="button" onclick={() => { superseded = false; clearPreview(); }} disabled={pending}
        class="min-h-11 rounded-(--radius-control) border border-border bg-control px-3 py-2 text-sm font-semibold text-foreground hover:bg-control-hover">
        {m.investments_cash_in_lieu_superseded_continue()}
      </button>
    </div>
  {:else if expired || (unresolved && !preview)}<UnresolvedSave {expired} onRestart={restart} onDismiss={dismiss} />{/if}
  <!-- The notice above already says that the save expired. -->
  <APIFormError error={formError instanceof RequestKeyExpiredError ? undefined : formError} />
  <div class="flex flex-wrap justify-end gap-3">
    <button type="button" onclick={onCancel} disabled={pending} class="rounded-(--radius-control) border border-border bg-control px-4 py-2.5 text-sm font-semibold text-foreground">{m.investments_form_cancel()}</button>
    {#if preview || unresolved}<button type="button" onclick={record} disabled={pending || !csrfToken || expired || superseded} class="rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground disabled:opacity-50">{pending ? m.investments_transfer_pending() : initial ? m.investments_cash_in_lieu_correct_submit() : m.investments_cash_in_lieu_submit()}</button>
    {:else}<button type="submit" disabled={!canPreview || pending || superseded} class="rounded-(--radius-control) bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground disabled:opacity-50">{pending ? m.investments_transfer_internal_previewing() : m.investments_cash_in_lieu_preview()}</button>{/if}
  </div>
</form>
