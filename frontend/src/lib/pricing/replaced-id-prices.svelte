<script lang="ts">
  import { createQuery, useQueryClient } from '@tanstack/svelte-query';
  import { parseISO } from 'date-fns';
  import type { CurrencyResponse } from '#lib/api/currencies.ts';
  import type { Instrument } from '#lib/api/instruments.ts';
  import { pricingSourceHealthQueryKey, type MarketDataSourceResponse } from '#lib/api/pricing.ts';
  import { invalidatePriceReads, replacedIDPricesQueryOptions, withdrawReplacedIDPrices, type ReplacedIDPrices } from '#lib/api/price-management.ts';
  import { refreshReads } from '#lib/api/refresh-reads.ts';
  import APIFormError from '#lib/components/api-form-error.svelte';
  import ModalDialog from '#lib/components/modal-dialog.svelte';
  import { formatQuantity } from '#lib/money/format.ts';
  import { m } from '#lib/paraglide/messages.js';
  import { getLocale } from '#lib/paraglide/runtime.js';
  import type { ReplacedID } from './replaced-ids.ts';

  // Prices stored under a provider ID the owner has since changed
  // (https://github.com/Rekenraam/rekenraam/issues/379). Only the owner knows
  // whether the ID was wrong or the provider renamed it, so the editor asks
  // after each change, and lists what was kept.
  let { instrument, sources, currencies, csrfToken }: {
    instrument: Instrument; sources: MarketDataSourceResponse[]; currencies: CurrencyResponse[]; csrfToken: string;
  } = $props();
  const client = useQueryClient();
  const options = $derived(replacedIDPricesQueryOptions(instrument.commodity_id));
  const query = createQuery(() => options);
  const groups = $derived(query.data?.replaced_ids ?? []);
  // The dialog keeps the set it opened with, so what the owner reads is what
  // the token they send stands for.
  let reviewing = $state.raw<ReplacedIDPrices | null>(null);
  let waiting = $state.raw<ReplacedIDPrices[]>([]);
  let reason = $state('');
  let pending = $state(false);
  let error = $state<unknown>();
  let withdrawn = $state<number | null>(null);
  const locale = $derived(getLocale());

  /** Asks about the prices of each given ID that has any. */
  export async function ask(replaced: ReplacedID[]) {
    if (replaced.length === 0) return;
    await refreshReads(client, options.queryKey);
    waiting = groups.filter((group) => replaced.some((item) => item.id === group.provider_series_id && item.sourceCode === sourceOf(group)?.code));
    next();
  }
  function next() {
    const [group, ...rest] = waiting;
    waiting = rest;
    if (group) open(group); else reviewing = null;
  }
  function open(group: ReplacedIDPrices) {
    reviewing = group; error = undefined; withdrawn = null;
    reason = m.quotes_replaced_reason_default({ id: group.provider_series_id }).slice(0, 500);
  }
  async function withdraw() {
    if (!reviewing || pending || !reason.trim()) return;
    pending = true; error = undefined;
    const { source_id, provider_series_id } = reviewing;
    try {
      const result = await withdrawReplacedIDPrices(instrument.commodity_id, reviewing, reason, csrfToken);
      await refreshValuations();
      next();
      withdrawn = result.voided_count;
    } catch (failure) {
      // The set may have changed, or the answer to a withdrawal that was made
      // may have been lost: show what is there now, here and in valuations.
      // The error stays, in the dialog or beside the list.
      await refreshValuations();
      if (!query.isError) reviewing = groups.find((group) => group.source_id === source_id && group.provider_series_id === provider_series_id) ?? null;
      error = failure;
    } finally { pending = false; }
  }
  /** Every read a withdrawal changes, this list included. */
  async function refreshValuations() {
    await Promise.all([invalidatePriceReads(client), refreshReads(client, pricingSourceHealthQueryKey)]);
  }
  function sourceOf(group: ReplacedIDPrices) { return sources.find((source) => source.id === group.source_id); }
  function date(value: string) { return new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(parseISO(value)); }
  function number(value: number) { return new Intl.NumberFormat(locale).format(value); }
  function summary(group: ReplacedIDPrices) {
    return { count: group.price_count, n: number(group.price_count), source: sourceOf(group)?.name ?? '', id: group.provider_series_id, first: date(group.first_valuation_date), last: date(group.last_valuation_date) };
  }
</script>

{#if groups.length > 0 || query.isError || error || withdrawn !== null}
  <section aria-labelledby="replaced-id-prices-title" class="mt-6 space-y-3 border-t border-border pt-5">
    <h3 id="replaced-id-prices-title" class="font-semibold">{m.quotes_replaced_title()}</h3>
    {#if query.isError}<APIFormError error={query.error} />{/if}
    {#if error && !reviewing}<APIFormError {error} />{/if}
    {#if withdrawn !== null}<p role="status" class="text-sm">{m.quotes_replaced_done({ count: withdrawn, n: number(withdrawn) })}</p>{/if}
    {#if groups.length > 0}
      <p class="text-sm text-muted">{m.quotes_replaced_scope()}</p>
      <ul>{#each groups as group (`${group.source_id}:${group.provider_series_id}`)}<li class="flex flex-wrap items-center gap-x-3 py-2 text-sm">
        <span class="min-w-0 wrap-anywhere">{m.quotes_replaced_row(summary(group))}</span>
        <button type="button" onclick={() => open(group)} aria-label={m.quotes_replaced_review_aria({ id: group.provider_series_id })} class="min-h-11 font-semibold underline">{m.quotes_replaced_review()}</button>
      </li>{/each}</ul>
    {/if}
  </section>
{/if}

{#if reviewing}
  <!-- A second question replaces the first one, with its own focus. -->
  {#key reviewing}
    <ModalDialog labelledby="replaced-id-question" describedby="replaced-id-summary" {pending} onCancel={next} class="max-w-lg p-4 sm:p-6">
      <form aria-busy={pending} onsubmit={(event) => { event.preventDefault(); void withdraw(); }} class="space-y-4">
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
          <button type="button" data-initial-focus onclick={next} disabled={pending} class="min-h-11 rounded-(--radius-control) border border-border px-4 py-2 font-semibold disabled:opacity-50">{m.quotes_replaced_keep()}</button>
          <button type="submit" disabled={pending || !reason.trim() || !csrfToken} class="min-h-11 rounded-(--radius-control) bg-danger px-4 py-2 font-semibold text-background disabled:opacity-50">{pending ? m.pricing_saving() : m.quotes_replaced_withdraw()}</button>
        </div>
      </form>
    </ModalDialog>
  {/key}
{/if}
