<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { parseISO } from 'date-fns';
  import type { CurrencyResponse } from '#lib/api/currencies.ts';
  import type { Instrument } from '#lib/api/instruments.ts';
  import { pricingSourceHealthQueryKey } from '#lib/api/pricing.ts';
  import { invalidatePriceReads, replacedIDPricesQueryOptions, withdrawReplacedIDPrices, type ReplacedIDPrices } from '#lib/api/price-management.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import type { ReplacedID } from '#lib/investments/instrument-edits.ts';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import ModalDialog from '#lib/components/modal-dialog.svelte';
  import { formatQuantity } from '#lib/money/format.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';

  // Prices stored under a provider ID the owner has since changed
  // (https://github.com/Rekenraam/rekenraam/issues/379). Only the owner knows
  // whether the ID was wrong or the provider renamed it, so the editor asks
  // after each change, and lists what was kept.
  let { instrument, currencies, csrfToken }: { instrument: Instrument; currencies: CurrencyResponse[]; csrfToken: string } = $props();
  const client = useQueryClient();
  const options = $derived(replacedIDPricesQueryOptions(instrument.commodity_id));
  const query = createQuery(() => options);
  const groups = $derived(query.data?.replaced_ids ?? []);
  // The dialog keeps the set it opened with, so what the owner reads is what
  // the token they send stands for.
  let reviewing = $state.raw<ReplacedIDPrices | null>(null);
  // The IDs still to ask about. They wait here until their prices are read.
  let undecided = $state.raw<ReplacedID[]>([]);
  let checking = $state(false);
  const unread = $derived(query.isError || (undecided.length > 0 && !checking));
  let reason = $state('');
  let pending = $state(false);
  let error = $state<unknown>();
  // A withdrawal was refused and no price is left under this ID to ask about.
  let gone = $state.raw<{ id: string; error: unknown } | null>(null);
  let withdrawn = $state<number | null>(null);
  const locale = $derived(getLocale());

  /** Asks about the prices of each given ID that has any. */
  export async function ask(replaced: ReplacedID[]) {
    undecided = [...undecided, ...replaced];
    if (undecided.length > 0) await check();
  }
  /** Reads the prices and asks. Without them the question stays open, with a retry. */
  async function check() {
    if (checking) return;
    checking = true;
    try {
      await refreshReads(client, options.queryKey);
      const current = await latestGroups();
      if (current) { gone = null; next(current); }
    } finally { checking = false; }
  }
  /**
   * The groups as last read, or null when the latest read failed. The page may
   * refresh them again meanwhile, when a provider's health changes. That
   * answer is waited for: until it is here, the older one counts as outdated.
   */
  async function latestGroups() {
    while (client.getQueryState(options.queryKey)?.fetchStatus === 'fetching') await client.fetchQuery(options).catch(() => undefined);
    const state = client.getQueryState<{ replaced_ids: ReplacedIDPrices[] }>(options.queryKey);
    return state?.status === 'success' && !state.isInvalidated ? state.data?.replaced_ids ?? [] : null;
  }
  function isOf(item: ReplacedID, group: ReplacedIDPrices) { return item.identifier === group.identifier && item.provider_series_id === group.provider_series_id; }
  function next(current: ReplacedIDPrices[]) {
    const group = current.find((group) => undecided.some((item) => isOf(item, group)));
    if (group) open(group); else { reviewing = null; undecided = []; }
  }
  function open(group: ReplacedIDPrices) {
    reviewing = group; error = undefined; withdrawn = null;
    reason = m.quotes_replaced_reason_default({ id: group.provider_series_id }).slice(0, 500);
  }
  /** The owner answered about these prices, or none are left: on to the next ID. */
  function decided(group: ReplacedIDPrices, current: ReplacedIDPrices[] | null = null) {
    undecided = undecided.filter((item) => !isOf(item, group));
    next(current ?? groups);
  }
  function keep() {
    if (!reviewing) return;
    gone = null;
    decided(reviewing);
  }
  async function withdraw() {
    if (!reviewing || pending || !reason.trim()) return;
    pending = true; error = undefined; gone = null;
    const group = reviewing;
    try {
      const result = await withdrawReplacedIDPrices(instrument.commodity_id, group, reason, csrfToken);
      await refreshValuations();
      decided(group, await latestGroups());
      withdrawn = result.voided_count;
    } catch (failure) {
      // The set may have changed, or the answer to a withdrawal that was made
      // may have been lost: show what is there now, here and in valuations.
      // The error stays, in the dialog or, with its ID, after it.
      await refreshValuations();
      const current = await latestGroups();
      const left = current ? current.find((item) => item.source_id === group.source_id && item.provider_series_id === group.provider_series_id) : group;
      if (left) { reviewing = left; error = failure; }
      else { decided(group, current); gone = { id: group.provider_series_id, error: failure }; }
    } finally { pending = false; }
  }
  /** Every read a withdrawal changes, this list included. */
  async function refreshValuations() {
    await Promise.all([invalidatePriceReads(client), refreshReads(client, pricingSourceHealthQueryKey)]);
  }
  function date(value: string) { return new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(parseISO(value)); }
  function number(value: number) { return new Intl.NumberFormat(locale).format(value); }
  function summary(group: ReplacedIDPrices) {
    return { count: group.price_count, n: number(group.price_count), source: group.source_name, id: group.provider_series_id, first: date(group.first_valuation_date), last: date(group.last_valuation_date) };
  }
</script>

{#snippet goneNotice()}
  {#if gone}<div class="space-y-2 text-sm"><p class="wrap-anywhere">{m.quotes_replaced_gone({ id: gone.id })}</p><APIFormError error={gone.error} /></div>{/if}
{/snippet}

{#if groups.length > 0 || unread || gone || withdrawn !== null}
  <section aria-labelledby="replaced-id-prices-title" class="mt-6 space-y-3 border-t border-border pt-5">
    <h3 id="replaced-id-prices-title" class="font-semibold">{m.quotes_replaced_title()}</h3>
    {#if query.isError}<APIFormError error={query.error} />{/if}
    {#if unread && !reviewing}
      <button type="button" onclick={() => void check()} disabled={checking} class="min-h-11 text-sm font-semibold underline disabled:opacity-50">{m.quotes_replaced_retry()}</button>
    {/if}
    {#if !reviewing}{@render goneNotice()}{/if}
    {#if withdrawn !== null}<p role="status" class="text-sm">{m.quotes_replaced_done({ count: withdrawn, n: number(withdrawn) })}</p>{/if}
    {#if groups.length > 0}
      <p class="text-sm text-muted">{m.quotes_replaced_scope()}</p>
      <ul>{#each groups as group (`${group.source_id}:${group.provider_series_id}`)}<li class="flex flex-wrap items-center gap-x-3 py-2 text-sm">
        <span class="min-w-0 wrap-anywhere">{m.quotes_replaced_row(summary(group))}</span>
        <button type="button" onclick={() => { gone = null; open(group); }} aria-label={m.quotes_replaced_review_aria({ id: group.provider_series_id })} class="min-h-11 font-semibold underline">{m.quotes_replaced_review()}</button>
      </li>{/each}</ul>
    {/if}
  </section>
{/if}

{#if reviewing}
  <!-- A second question replaces the first one, with its own focus. -->
  {#key reviewing}
    <ModalDialog labelledby="replaced-id-question" describedby="replaced-id-summary" {pending} onCancel={keep} class="max-w-lg p-4 sm:p-6">
      <form aria-busy={pending} onsubmit={(event) => { event.preventDefault(); void withdraw(); }} class="space-y-4">
        {@render goneNotice()}
        <h2 id="replaced-id-question" class="wrap-anywhere text-lg font-semibold">{m.quotes_replaced_question({ id: reviewing.provider_series_id })}</h2>
        <div id="replaced-id-summary" class="space-y-2 text-sm">
          <p class="wrap-anywhere">{m.quotes_replaced_summary(summary(reviewing))}</p>
          <p>{m.quotes_replaced_help()}</p>
        </div>
        <div class="text-sm">
          <h3 class="font-semibold">{m.quotes_replaced_latest()}</h3>
          <ul class="mt-1 space-y-1">{#each reviewing.latest_prices as price (price.id)}<li class="wrap-anywhere">{date(price.valuation_date)} · {m.pricing_amount_pair({
            price: formatQuantity(price.price_value, price.price_scale, locale), quote: currencies.find((currency) => currency.id === price.quote_commodity_id)?.code ?? '',
            base: formatQuantity(price.base_quantity_value, price.base_quantity_scale, locale), instrument: instrument.commodity_code })}</li>{/each}</ul>
        </div>
        {#if reviewing.affected_count > reviewing.price_count}
          {const calculated = $derived(reviewing.affected_count - reviewing.price_count)}
          <p class="text-sm">{m.quotes_replaced_calculated({ count: calculated, n: number(calculated) })}</p>
        {/if}
        <label class="grid gap-1 text-sm">{m.pricing_reason()}<textarea required maxlength="500" bind:value={reason} class="min-h-20 w-full rounded-(--radius-control) border border-border bg-control p-3"></textarea></label>
        <p class="text-sm text-muted">{m.pricing_mutation_copy()}</p>
        <APIFormError {error} />
        <div class="flex flex-wrap gap-3">
          <button type="button" data-initial-focus onclick={keep} disabled={pending} class="min-h-11 rounded-(--radius-control) border border-border px-4 py-2 font-semibold disabled:opacity-50">{m.quotes_replaced_keep()}</button>
          <button type="submit" disabled={pending || !reason.trim() || !csrfToken} class="min-h-11 rounded-(--radius-control) bg-danger px-4 py-2 font-semibold text-background disabled:opacity-50">{pending ? m.pricing_saving() : m.quotes_replaced_withdraw()}</button>
        </div>
      </form>
    </ModalDialog>
  {/key}
{/if}
