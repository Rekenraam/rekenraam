import { formatEditableAmount } from '#lib/money/amount.ts';
import { defaultAccountToApply, defaultStillApplies } from './dividend-default-choice.ts';

type AccountLike = { id: number; status?: string };

/**
 * The dividend form fields a stored dividend default may fill, with the marks
 * that say which of them it filled (#664 review, #88). A default is an
 * automatic choice: what it filled is taken back when the instrument or date
 * changes or the server refuses it, re-filled from the current default, and
 * sent marked so the server checks the default still supplies it. Whatever
 * the owner chose or typed is theirs and stays.
 */
export type DividendDefaultFields = {
  incomeAccountID: string;
  withholdingAccountID: string;
  withholdingStr: string;
  showWithholding: boolean;
  /** The income account came from the default. */
  incomeFromDefault: boolean;
  /** The withholding account came from the default. */
  withholdingFromDefault: boolean;
  /** The withholding amount came from the default's fixed amount. */
  withholdingAmountFromDefault: boolean;
  /** The default, not the owner, switched withholding on. */
  withholdingShownByDefault: boolean;
  /** The owner toggled withholding: a later default leaves the switch alone. */
  withholdingVisibilityChosen: boolean;
};

export function emptyDividendDefaultFields(): DividendDefaultFields {
  return {
    incomeAccountID: '',
    withholdingAccountID: '',
    withholdingStr: '',
    showWithholding: false,
    incomeFromDefault: false,
    withholdingFromDefault: false,
    withholdingAmountFromDefault: false,
    withholdingShownByDefault: false,
    withholdingVisibilityChosen: false
  };
}

/** The fields a saved working copy holds, over the current ones (#508). */
export function restoreDividendDefaultFields(fields: DividendDefaultFields, saved: Partial<Record<keyof DividendDefaultFields, unknown>>): DividendDefaultFields {
  const next: Record<string, unknown> = { ...fields };
  for (const key of Object.keys(fields) as (keyof DividendDefaultFields)[]) {
    if (saved[key] !== undefined && typeof saved[key] === typeof fields[key]) next[key] = saved[key];
  }
  return next as DividendDefaultFields;
}

/**
 * Takes back what a default filled in, when the instrument or date changes or
 * the server refused the default (DIVIDEND_DEFAULT_CHANGED). Owner choices,
 * and whether the owner has toggled withholding, stay.
 */
export function takeBackDividendDefaults(fields: DividendDefaultFields): DividendDefaultFields {
  return {
    ...fields,
    incomeAccountID: fields.incomeFromDefault ? '' : fields.incomeAccountID,
    withholdingAccountID: fields.withholdingFromDefault ? '' : fields.withholdingAccountID,
    withholdingStr: fields.withholdingAmountFromDefault ? '' : fields.withholdingStr,
    showWithholding: fields.withholdingShownByDefault ? false : fields.showWithholding,
    incomeFromDefault: false,
    withholdingFromDefault: false,
    withholdingAmountFromDefault: false,
    withholdingShownByDefault: false
  };
}

type DefaultLike = {
  income_account_id: number;
  withholding_account_id?: number | null;
  default_withholding_value?: string | null;
  default_withholding_scale?: number | null;
};

type DefaultAccountLists = {
  /** Income accounts the dated picker offers. */
  income: readonly AccountLike[];
  /** Withholding accounts the dated picker offers. */
  withholding: readonly AccountLike[];
  /** The owner-day account list: an account archived today is not applied. */
  today: readonly AccountLike[];
};

/**
 * Fills the empty fields from the default that applies, and marks them. A
 * field the owner filled stays. A fixed withholding amount also switches
 * withholding on, unless the owner has toggled it themselves.
 */
export function fillFromDividendDefault(
  fields: DividendDefaultFields,
  match: DefaultLike,
  accounts: DefaultAccountLists,
  locale?: Parameters<typeof formatEditableAmount>[2]
): DividendDefaultFields {
  const next = { ...fields };
  if (next.incomeAccountID === '') {
    next.incomeAccountID = defaultAccountToApply(match.income_account_id, accounts.income, accounts.today);
    next.incomeFromDefault = next.incomeAccountID !== '';
  }
  if (next.withholdingAccountID === '') {
    next.withholdingAccountID = defaultAccountToApply(match.withholding_account_id, accounts.withholding, accounts.today);
    next.withholdingFromDefault = next.withholdingAccountID !== '';
  }
  const value = match.default_withholding_value;
  const scale = match.default_withholding_scale;
  if (next.withholdingStr === '' && value && scale !== undefined && scale !== null) {
    next.withholdingStr = formatEditableAmount(value, scale, locale);
    next.withholdingAmountFromDefault = true;
    if (!next.withholdingVisibilityChosen) {
      next.withholdingShownByDefault = !next.showWithholding;
      next.showWithholding = true;
    }
  }
  return next;
}

/** The owner picked the income account: it is theirs now. */
export function ownerChoseIncomeAccount(fields: DividendDefaultFields): DividendDefaultFields {
  return { ...fields, incomeFromDefault: false };
}

/** The owner picked the withholding account: it is theirs now. */
export function ownerChoseWithholdingAccount(fields: DividendDefaultFields): DividendDefaultFields {
  return { ...fields, withholdingFromDefault: false };
}

/** The owner typed the withholding amount: it, and the shown switch, are theirs. */
export function ownerTypedWithholdingAmount(fields: DividendDefaultFields): DividendDefaultFields {
  return { ...fields, withholdingAmountFromDefault: false, withholdingShownByDefault: false };
}

/** The owner toggled withholding: a later default no longer flips the switch. */
export function ownerToggledWithholding(fields: DividendDefaultFields): DividendDefaultFields {
  return { ...fields, withholdingShownByDefault: false, withholdingVisibilityChosen: true };
}

/**
 * The default-filled accounts that no longer apply today (archived since,
 * say). Until today's list has loaded, a filled account is not known to
 * apply, so it counts as stale and blocks Record.
 */
export function staleDividendDefaults(fields: DividendDefaultFields, today: readonly AccountLike[] | undefined): { income: boolean; withholding: boolean } {
  const stale = (fromDefault: boolean, id: string) =>
    fromDefault && id !== '' && (today === undefined || !defaultStillApplies(id, today));
  return {
    income: stale(fields.incomeFromDefault, fields.incomeAccountID),
    withholding: stale(fields.withholdingFromDefault, fields.withholdingAccountID)
  };
}

/**
 * Takes back the default-filled accounts that no longer apply today; nothing
 * changes until today's list has loaded. A backdated entry can still choose
 * such an account by hand.
 */
export function dropStaleDividendDefaults(fields: DividendDefaultFields, today: readonly AccountLike[] | undefined): DividendDefaultFields {
  if (today === undefined) return fields;
  const stale = staleDividendDefaults(fields, today);
  if (!stale.income && !stale.withholding) return fields;
  return {
    ...fields,
    ...(stale.income ? { incomeAccountID: '', incomeFromDefault: false } : {}),
    ...(stale.withholding ? { withholdingAccountID: '', withholdingFromDefault: false } : {})
  };
}

/**
 * The request fields a mark vouches for. A mark is derived from the value the
 * request actually carries, never from what the form shows: a withholding
 * amount the owner switched off is left out, and so is its mark (PR #137
 * review).
 */
type SentFields = {
  income_account_id?: number | null;
  withholding_account_id?: number | null;
  /** The combined withholding amount of a cash dividend. */
  withholding_value?: string | number | null;
};

export type DividendDefaultMarks = {
  income_account_from_default?: true;
  withholding_account_from_default?: true;
  withholding_amount_from_default?: true;
};

/**
 * The provenance marks a request carries, so the server can tell a
 * default's value from an owner's and check the default still supplies it
 * when it writes (#664 review, #88). An unmarked value is the owner's and is
 * never refused because the default changed.
 */
export function dividendDefaultMarks(fields: DividendDefaultFields, sent: SentFields): DividendDefaultMarks {
  return {
    ...(present(sent.income_account_id) && fields.incomeFromDefault ? { income_account_from_default: true } : {}),
    ...(present(sent.withholding_account_id) && fields.withholdingFromDefault ? { withholding_account_from_default: true } : {}),
    ...(present(sent.withholding_value) && fields.withholdingAmountFromDefault ? { withholding_amount_from_default: true } : {})
  } as DividendDefaultMarks;
}

function present(value: unknown): boolean {
  return value !== undefined && value !== null;
}
