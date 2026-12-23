import type { ImportStagedRow } from '#lib/api/imports.ts';
import { parseDecimalAmount } from '#lib/money/amount.ts';
import { formatQuantity, joinCommodityAmount, maskFinancialText } from '#lib/money/format.ts';
import { m } from '#lib/paraglide/messages.js';

/** The fee and tax codes in Trading 212's published API document. */
const chargeNames: Record<string, () => string> = {
  COMMISSION_TURNOVER: () => m.import_source_charge_commission_turnover(),
  CURRENCY_CONVERSION_FEE: () => m.import_source_charge_currency_conversion_fee(),
  FINRA_FEE: () => m.import_source_charge_finra_fee(),
  FRENCH_TRANSACTION_TAX: () => m.import_source_charge_french_transaction_tax(),
  PTM_LEVY: () => m.import_source_charge_ptm_levy(),
  STAMP_DUTY: () => m.import_source_charge_stamp_duty(),
  STAMP_DUTY_RESERVE_TAX: () => m.import_source_charge_stamp_duty_reserve_tax(),
  TRANSACTION_FEE: () => m.import_source_charge_transaction_fee()
};

export type SourceChargeView = { name: string; amount: string };

/**
 * The fees and taxes the provider sent with a fill, ready to show. Evidence
 * only: an unknown code and an amount that is not a plain decimal are shown as
 * sent, and every amount respects the owner's hidden-amounts choice.
 */
export function sourceChargeViews(row: Pick<ImportStagedRow, 'source_charges'>, locale: string): SourceChargeView[] {
  return (row.source_charges ?? []).map((charge) => {
    const parsed = parseDecimalAmount(charge.amount, { locale: 'en', maxScale: 24 });
    const amount = parsed ? formatQuantity(parsed.value, parsed.scale, locale) : maskFinancialText(charge.amount);
    return {
      name: Object.hasOwn(chargeNames, charge.name) ? chargeNames[charge.name]() : charge.name,
      amount: joinCommodityAmount(charge.currency, amount)
    };
  });
}

/** Only the fees or rate differ: worth telling, but there is no trade to correct. */
export function onlySourceChargesChanged(row: Pick<ImportStagedRow, 'source_changed' | 'source_charges_changed'>): boolean {
  return row.source_charges_changed && !row.source_changed;
}
