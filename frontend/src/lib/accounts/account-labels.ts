import type { AccountResponse } from '#lib/api/accounts.ts';
import type { InstitutionResponse } from '#lib/api/institutions.ts';
import type { CurrencyResponse } from '#lib/api/currencies.ts';
import { m } from '#lib/paraglide/messages.js';
import { builtinCategoryLabel, categoryTypeLabel } from '#lib/categories/category-labels.ts';
import { optionLabelIn, optionReading } from '#lib/components/option-labels.ts';
import { instrumentOptionLabelByID, instrumentsAmong, type InstrumentOptionSource } from '#lib/investments/instrument-labels.ts';

export type AccountClass = AccountResponse['account_class'];
export type ManagedAccountClass = Exclude<AccountClass, 'income' | 'expense'>;
export type AccountKind = AccountResponse['account_kind'];
export type AccountStatus = AccountResponse['status'];
export type InstitutionKind = InstitutionResponse['kind'];

export type AccountKindGroup = {
  label: string;
  kinds: AccountKind[];
};

export function accountClassRank(accountClass: AccountClass): number {
  switch (accountClass) {
    case 'asset':
      return 1;
    case 'liability':
      return 2;
    case 'equity':
      return 3;
    case 'income':
      return 4;
    case 'expense':
      return 5;
  }
}

export function accountKindLabel(accountKind: AccountKind): string {
  switch (accountKind) {
    case 'cash':
      return m.account_kind_cash();
    case 'checking':
      return m.account_kind_checking();
    case 'savings':
      return m.account_kind_savings();
    case 'term_deposit':
      return m.account_kind_term_deposit();
    case 'other_money_account':
      return m.account_kind_other_money_account();
    case 'brokerage':
      return m.account_kind_brokerage();
    case 'brokerage_cash':
      return m.account_kind_brokerage_cash();
    case 'security_holding':
      return m.account_kind_security_holding();
    case 'fund_holding':
      return m.account_kind_fund_holding();
    case 'crypto_wallet':
      return m.account_kind_crypto_wallet();
    case 'property':
      return m.account_kind_property();
    case 'vehicle':
      return m.account_kind_vehicle();
    case 'rewards_balance':
      return m.account_kind_rewards_balance();
    case 'receivable':
      return m.account_kind_receivable();
    case 'other_asset':
      return m.account_kind_other_asset();
    case 'credit_card':
      return m.account_kind_credit_card();
    case 'line_of_credit':
      return m.account_kind_line_of_credit();
    case 'loan':
      return m.account_kind_loan();
    case 'mortgage':
      return m.account_kind_mortgage();
    case 'tax_liability':
      return m.account_kind_tax_liability();
    case 'payable':
      return m.account_kind_payable();
    case 'other_liability':
      return m.account_kind_other_liability();
    case 'equity':
      return m.account_kind_equity();
    case 'income':
      return m.account_kind_income();
    case 'expense':
      return m.account_kind_expense();
  }
}

export function accountKindClass(accountKind: AccountKind): ManagedAccountClass {
  switch (accountKind) {
    case 'credit_card':
    case 'line_of_credit':
    case 'loan':
    case 'mortgage':
    case 'tax_liability':
    case 'payable':
    case 'other_liability':
      return 'liability';
    case 'equity':
      return 'equity';
    default:
      return 'asset';
  }
}

export function accountKindGroups(): AccountKindGroup[] {
  return [
    {
      label: m.account_kind_group_everyday_money(),
      kinds: ['cash', 'checking', 'savings', 'term_deposit', 'other_money_account']
    },
    {
      label: m.account_kind_group_investing(),
      kinds: ['brokerage', 'brokerage_cash', 'security_holding', 'fund_holding', 'crypto_wallet']
    },
    {
      label: m.account_kind_group_other_assets(),
      kinds: ['property', 'vehicle', 'other_asset']
    },
    {
      label: m.account_kind_group_credit_loans_money_owed(),
      kinds: ['credit_card', 'line_of_credit', 'loan', 'mortgage', 'tax_liability', 'receivable', 'payable', 'other_liability']
    },
    {
      label: m.account_kind_group_non_monetary(),
      kinds: ['rewards_balance']
    }
  ];
}

export function accountKindGroupLabel(accountKind: AccountKind): string {
  return accountKindGroups().find((group) => group.kinds.includes(accountKind))?.label ?? m.account_kind_group_other_assets();
}

export function accountStatusLabel(status: AccountStatus): string {
  switch (status) {
    case 'active':
      return m.account_status_active();
    case 'closed':
      return m.account_status_closed();
    case 'archived':
      return m.account_status_archived();
  }
}

export function isCategoryAccount(account: AccountResponse): boolean {
  return account.account_class === 'income' || account.account_class === 'expense';
}

/**
 * An account's name, with its status when it is closed or archived. Lists
 * that can show inactive accounts (brokerage children, holdings, archived
 * accounts) use it so a status is never left for the owner to guess.
 */
export function accountLabelWithStatus(account: AccountResponse): string {
  const name = accountDisplayName(account);
  return account.status === 'active' ? name : `${name} (${accountStatusLabel(account.status)})`;
}

/**
 * What an account label needs from an account read: a full AccountResponse,
 * or a subset that keeps its metadata (the starter fields live there).
 */
export type AccountLabelSource = Pick<AccountResponse, 'id' | 'name' | 'code'> & {
  metadata?: AccountResponse['metadata'];
};

/**
 * The one label for an account the frontend holds as an AccountResponse.
 * Every screen names accounts through this or accountLabelFromParts, never
 * `name || code` or a bare `name`: an unnamed starter cash account reads as
 * the localized "Cash USD" and an unnamed starter category (an income or
 * expense account in a picker) by its built-in label, everywhere
 * (`account-label-owner.test.ts`).
 */
export function accountDisplayName(account: AccountLabelSource): string {
  const metadata = account.metadata ?? {};
  const category = metadata['category'];
  const builtinKey = category && typeof category === 'object' ? (category as Record<string, unknown>)['builtin_key'] : undefined;
  const text = (value: unknown) => (typeof value === 'string' ? value : null);
  return accountLabelFromParts({
    id: account.id,
    name: account.name,
    code: account.code,
    builtinKey: text(builtinKey),
    starterKey: text(metadata['starter_key']),
    currencyCode: text(metadata['currency_code'])
  });
}

/**
 * The label of the account with this ID in an account list, or undefined
 * when there is no ID or the list does not hold it (still loading, or
 * filtered out), so each screen keeps its own fallback.
 */
export function accountLabelByID(
  accounts: readonly AccountLabelSource[] | undefined,
  id: number | string | null | undefined
): string | undefined {
  if (id === null || id === undefined || id === '') return undefined;
  const account = accounts?.find((candidate) => String(candidate.id) === String(id));
  return account ? accountDisplayName(account) : undefined;
}

/**
 * The shared label for full accounts and summary rows: the owner's name, else
 * a seeded account's localized label (a built-in category's, or "Cash USD"
 * from the starter fields), else the code, else the account number.
 */
export function accountLabelFromParts(parts: {
  id: number;
  name?: string | null;
  code?: string | null;
  builtinKey?: string | null;
  starterKey?: string | null;
  currencyCode?: string | null;
}): string {
  const name = parts.name?.trim();
  if (name) return name;
  if (parts.builtinKey) return builtinCategoryLabel(parts.builtinKey);
  const currency = parts.currencyCode?.trim();
  if (parts.starterKey === 'cash' && currency) return m.accounts_starter_cash_name({ currency });
  return parts.code?.trim() || m.accounts_unnamed_account({ id: parts.id });
}

/**
 * An account's code unless it is the one the server gave a starter account
 * (`cash:USD`): that code is generated, not the owner's, so like a built-in
 * or system account's it is never shown as a detail (bug class 97). A code
 * the owner chose for the starter account still shows.
 */
export function ownerAccountCode(parts: { code?: string | null; starterKey?: string | null; currencyCode?: string | null }): string | undefined {
  const code = parts.code?.trim();
  const currency = parts.currencyCode?.trim();
  return parts.starterKey === 'cash' && currency && code === `cash:${currency}` ? undefined : code || undefined;
}

export function accountInstitutionLabel(
  account: AccountResponse,
  institutionsByID: ReadonlyMap<number, InstitutionResponse>
): string {
  if (!account.institution_id) {
    return m.accounts_group_no_institution();
  }

  return institutionsByID.get(account.institution_id)?.name ?? m.accounts_group_unknown_institution();
}

export function accountCountryLabel(account: AccountResponse, countryNames: Intl.DisplayNames): string {
  if (!account.country_code) {
    return m.accounts_group_no_country();
  }

  return countryNames.of(account.country_code) ?? account.country_code;
}

export function accountCommodityLabel(
  account: AccountResponse,
  currenciesByID: ReadonlyMap<number, CurrencyResponse>
): string {
  if (!account.default_commodity_id) {
    return m.accounts_no_default_commodity();
  }

  const currency = currenciesByID.get(account.default_commodity_id);
  if (!currency) {
    return m.accounts_unknown_commodity();
  }

  return `${currency.code} ${currency.display_symbol}`;
}

export function institutionKindLabel(value: InstitutionKind): string {
  switch (value) {
    case 'bank':
      return m.institution_kind_bank();
    case 'credit_union':
      return m.institution_kind_credit_union();
    case 'brokerage':
      return m.institution_kind_brokerage();
    case 'card_issuer':
      return m.institution_kind_card_issuer();
    case 'lender':
      return m.institution_kind_lender();
    case 'insurance':
      return m.institution_kind_insurance();
    case 'employer':
      return m.institution_kind_employer();
    case 'rewards_program':
      return m.institution_kind_rewards_program();
    case 'government':
      return m.institution_kind_government();
    case 'other':
      return m.institution_kind_other();
  }
}

export function institutionCountryLabel(institution: InstitutionResponse, countryNames: Intl.DisplayNames): string {
  if (!institution.country_code) {
    return m.accounts_group_no_country();
  }

  return countryNames.of(institution.country_code) ?? institution.country_code;
}

/** A system account's name in the owner's language, by its role. */
export function systemRoleLabel(role: string): string {
  switch (role) {
    case 'import_imbalance': return m.account_system_role_import_imbalance();
    case 'retained_earnings': return m.account_system_role_retained_earnings();
    case 'unassigned_income': return m.account_system_role_unassigned_income();
    case 'unassigned_expense': return m.account_system_role_unassigned_expense();
    case 'commodity_trading': return m.account_system_role_commodity_trading();
    case 'external_investment_transfer_equity': return m.account_system_role_external_investment_transfer_equity();
    case 'transfer_clearing':
      return m.account_system_role_transfer_clearing();
    case 'opening_balance':
      return m.account_system_role_opening_balance();
    default:
      return role;
  }
}

/** What an account option's label needs: its label source, plus what the read has of class, status and parent. */
export type AccountOptionSource = AccountLabelSource & {
  account_class?: AccountResponse['account_class'];
  status?: AccountStatus;
  parent_account_id?: number;
  institution_id?: number;
  system_role?: string | null;
};

const accountOptionLabels = new WeakMap<readonly AccountOptionSource[], Map<number, string>>();

/**
 * An account's label in a list of accounts: its name, and when another
 * option reads the same, its parent, institution, category type, code and status, then
 * its number (bug class 97). Every account `<option>` names its account
 * through this (`option-label-owner.test.ts`). `list` is what that select
 * offers; `catalog`, when the list leaves out parents (a category that takes
 * no postings), is where parents are looked up. `institutions`, where the
 * picker has them, name an account's bank before its code. One list is
 * always labelled with one catalog and one set of institutions, so labels
 * are kept per list.
 */
export function accountOptionLabel(
  account: AccountOptionSource,
  list: readonly AccountOptionSource[] | undefined,
  catalog?: readonly AccountOptionSource[],
  institutions?: readonly Pick<InstitutionResponse, 'id' | 'name'>[]
): string {
  return optionLabelIn(accountOptionLabels, options => {
    const byID = new Map([...(catalog ?? []), ...options].map(option => [option.id, option]));
    const institutionByID = new Map((institutions ?? []).map(institution => [institution.id, institution]));
    return item => {
      // A system account is shown by its role's name, so that is what must
      // differ from an owner's account named like it (*Transfer*).
      const title = item.system_role ? systemRoleLabel(item.system_role) : accountDisplayName(item);
      const category = item.metadata?.['category'];
      const builtin = category && typeof category === 'object' && (category as Record<string, unknown>)['builtin_key'];
      // A built-in, system or starter account's code is internal, never shown.
      const text = (value: unknown) => (typeof value === 'string' ? value : null);
      const code = builtin || item.system_role ? undefined
        : ownerAccountCode({ code: item.code, starterKey: text(item.metadata?.['starter_key']), currencyCode: text(item.metadata?.['currency_code']) });
      const parent = item.parent_account_id ? byID.get(item.parent_account_id) : undefined;
      const type = item.account_class === 'income' || item.account_class === 'expense' ? categoryTypeLabel(item.account_class) : undefined;
      return {
        id: item.id, title,
        details: [
          parent ? accountDisplayName(parent) : undefined,
          item.institution_id ? institutionByID.get(item.institution_id)?.name.trim() : undefined,
          type,
          code === title ? undefined : code,
          item.status && item.status !== 'active' ? accountStatusLabel(item.status) : undefined
        ]
      };
    };
  }, account, list, item => item.id);
}

/**
 * The option label of the account with this ID, held in `accounts`, among
 * `list`: a current value its select no longer offers (closed, or of another
 * kind) is still told apart from the options beside it.
 */
export function accountOptionLabelByID(
  accounts: readonly AccountOptionSource[] | undefined,
  id: number | string | null | undefined,
  list: readonly AccountOptionSource[] | undefined
): string | undefined {
  if (id === null || id === undefined || id === '') return undefined;
  const account = accounts?.find((candidate) => String(candidate.id) === String(id));
  return account ? accountOptionLabel(account, list) : undefined;
}

/**
 * The accounts behind a list of positions or holdings, in catalog order: the
 * list a position option's account is labelled against, so two holdings in
 * same-named accounts read differently (bug class 97). Keep the result in a
 * `$derived` so its labels are worked out once.
 */
export function accountsAmong<T extends { id: number }>(accounts: readonly T[] | undefined, ids: Iterable<number>): T[] {
  const wanted = new Set(ids);
  return (accounts ?? []).filter(account => wanted.has(account.id));
}

/**
 * Labels for options that each name an account and what it holds there
 * (account · instrument · cost currency), keyed by item. The account part is
 * told apart among the accounts the items offer, and the instrument part
 * among the instruments they offer, so holdings of two same-named listings
 * name each listing ([#129](https://github.com/Rekenraam/rekenraam/issues/129)). When a whole label still reads
 * like another (an account named *Brokerage · US* holding *Equity* beside
 * *Brokerage* holding *US · Equity*), each such label ends with its
 * account's number (bug class 97). `rest` adds what follows the instrument.
 */
export function positionOptionLabels<T>(
  items: readonly T[],
  accounts: readonly AccountOptionSource[] | undefined,
  accountID: (item: T) => number,
  instruments: readonly InstrumentOptionSource[] | undefined,
  commodityID: (item: T) => number,
  rest: (item: T) => readonly string[] = () => []
): Map<T, string> {
  const offered = accountsAmong(accounts, items.map(accountID));
  const offeredInstruments = instrumentsAmong(instruments, items.map(commodityID));
  const labels = new Map(items.map(item => {
    const id = accountID(item);
    return [item, [
      accountOptionLabelByID(accounts, id, offered) ?? m.search_object_number({ id }),
      instrumentOptionLabelByID(instruments, commodityID(item), offeredInstruments),
      ...rest(item)
    ].join(' · ')] as const;
  }));
  const numbered = new Set<T>();
  for (let changed = true; changed;) {
    changed = false;
    const readings = new Map<string, number>();
    for (const label of labels.values()) readings.set(optionReading(label), (readings.get(optionReading(label)) ?? 0) + 1);
    for (const [item, label] of labels) {
      if (numbered.has(item) || readings.get(optionReading(label))! < 2) continue;
      labels.set(item, `${label} (${m.search_object_number({ id: accountID(item) })})`);
      numbered.add(item);
      changed = true;
    }
  }
  return labels;
}

const institutionOptionLabels = new WeakMap<readonly InstitutionResponse[], Map<number, string>>();

/**
 * An institution's label in a list of institutions: its name, and when
 * another reads the same, its country and kind, then its number (bug class
 * 97; institution names need not be unique).
 */
export function institutionOptionLabel(institution: InstitutionResponse, list: readonly InstitutionResponse[]): string {
  return optionLabelIn(institutionOptionLabels, () => item => ({
    id: item.id, title: item.name, details: [item.country_code, institutionKindLabel(item.kind)]
  }), institution, list, item => item.id);
}
