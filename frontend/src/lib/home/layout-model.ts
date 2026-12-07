import { accountLabelFromParts, ownerAccountCode } from '#lib/accounts/account-labels.ts';
import type { HomeLayout, HomeLayoutAccount, HomeWidgetID } from '#lib/api/home.ts';
import { optionLabelIn } from '#lib/components/option-labels.ts';

export const wideWidgets: readonly HomeWidgetID[] = ['spending', 'net_worth_trend', 'cashflow', 'holdings', 'allocation'];

export function layoutAccountLabel(account: HomeLayoutAccount): string {
  return accountLabelFromParts({ id: account.id, name: account.name, code: account.code, starterKey: account.starter_key, currencyCode: account.currency_code });
}

const layoutAccountOptionLabels = new WeakMap<readonly HomeLayoutAccount[], Map<number, string>>();

/** An account offered by the Home layout editor, told apart from its namesakes by the owner's code, then number (bug class 97). */
export function layoutAccountOptionLabel(account: HomeLayoutAccount, list: readonly HomeLayoutAccount[]): string {
  return optionLabelIn(layoutAccountOptionLabels, () => item => {
    const title = layoutAccountLabel(item);
    const code = ownerAccountCode({ code: item.code, starterKey: item.starter_key, currencyCode: item.currency_code });
    return { id: item.id, title, details: [code === title ? undefined : code] };
  }, account, list, item => item.id);
}

export function moveHomeItem<T>(items: readonly T[], from: number, to: number): T[] {
  if (from < 0 || from >= items.length || to < 0 || to >= items.length) return [...items];
  const next = [...items];
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  return next;
}

export function focusHomeControl(id: string) {
  document.getElementById(id)?.focus();
}

export function sameFigureScopes(before: HomeLayout, after: HomeLayout): boolean {
  const sameIDs = (a: number[] = [], b: number[] = []) => a.length === b.length && a.every((id, index) => id === b[index]);
  return before.account_id === after.account_id &&
    sameIDs(before.account_set?.account_ids, after.account_set?.account_ids) &&
    sameIDs(before.widget_options.spending?.account_ids, after.widget_options.spending?.account_ids) &&
    (before.widget_options.cashflow?.period ?? 'this_month') === (after.widget_options.cashflow?.period ?? 'this_month');
}
