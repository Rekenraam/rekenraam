import type { InvestmentEntryAccount } from '#lib/api/investment-entry.ts';
import { entryContext } from '#lib/transactions/entry-context.svelte.ts';
import type { InvestmentPrefill } from './investment-prefill.ts';
import { settlementCandidates, suggestedSettlement } from './settlement-candidates.ts';

/**
 * The settlement picker's selection rule (#507): the owner's choice wins,
 * and a sole valid candidate is suggested only while nothing was chosen.
 * Inside New transaction (#508) an explicit choice is shared: every
 * cash-moving activity opened afterwards starts on it, still validated by its
 * own form, and an automatic suggestion is never shared. Call during the
 * form's initialisation, after its settlement field exists.
 * `unanswered` is the account an unanswered save of the entry was sent with
 * (#84). It replaces the suggestion and a shared choice made elsewhere since,
 * so the reopened entry is the one that was sent, and stays until the owner
 * chooses another in this form.
 */
export function useSettlementCandidates(
  accounts: () => readonly InvestmentEntryAccount[] | undefined,
  holding: () => number | undefined,
  selected: () => string,
  setSelected: (id: string) => void,
  prefill: InvestmentPrefill | undefined,
  correction = false,
  currency?: () => number | undefined,
  unanswered?: () => string | undefined
): () => void {
  const context = correction ? undefined : entryContext();
  const chosen = context?.shared.settlementAccountID;
  if (chosen !== undefined) setSelected(String(chosen));
  /** The owner chose in this form, or it took over a sent account: nothing overrides it. */
  let explicit = $state(correction);
  // Read here rather than once on opening: a form restores its position in an
  // effect, and only then is the unanswered save recognised.
  $effect(() => {
    if (explicit) return;
    const sent = unanswered?.();
    if (sent !== undefined) {
      if (sent !== selected()) {
        setSelected(sent);
        // Kept from here on: an edit to another field, or a refusal, must not
        // move the entry to another account.
        explicit = true;
      }
      return;
    }
    const rows = accounts();
    if (!rows || chosen !== undefined) return;
    const next = suggestedSettlement(selected(), explicit,
      settlementCandidates(rows, holding(), prefill?.startingAccountID, currency?.()));
    if (next !== selected()) setSelected(next);
  });
  return () => {
    explicit = true;
    // After the select's own binding has stored the choice.
    if (context) queueMicrotask(() => {
      const value = selected();
      context.copies.setShared('settlementAccountID', value ? Number(value) : undefined, true);
    });
  };
}
