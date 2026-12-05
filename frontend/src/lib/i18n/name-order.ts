/**
 * The one order of owner-given names wherever a list sorts them: numbers by
 * value (*Utilities 2* before *Utilities 10*), case and accents aside. The
 * Categories and Accounts pages, the category parent picker and the shared
 * search all sort with it, so a switcher lists siblings as their page does
 * (review round 2, PR #126).
 */
export function nameCollator(locale?: string): Intl.Collator {
  return new Intl.Collator(locale, { sensitivity: 'base', numeric: true });
}
