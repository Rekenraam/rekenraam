import { describe, expect, it } from 'vitest';
import { APIClientError } from '#lib/api/client.ts';
import { getFormErrorState } from './form-errors.ts';
import { getLocale, locales, overwriteGetLocale } from '#lib/paraglide/runtime.js';
import { m } from '#lib/paraglide/messages.js';
import { builtinCategoryLabel } from '#lib/categories/category-labels.ts';
import { formatCalendarDate } from '#lib/dates/calendar-date.ts';

describe('reference backdating refusal in category and institution forms', () => {
  it.each(locales)('shows translated guidance and request attribution in %s', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const state = getFormErrorState(new APIClientError({
        status: 409,
        code: 'REFERENCE_VERSION_BACKDATED',
        detail: 'server detail must not replace translated guidance',
        requestId: 'backdating-request'
      }));
      expect(state).toEqual({
        message: m.api_error_reference_version_backdated(),
        requestId: 'backdating-request'
      });
      expect(state?.message).not.toBe(m.api_error_generic());
      expect(state?.message).not.toBe(m.api_error_conflict());
      if (locale !== 'en') {
        expect(state?.message).not.toBe(m.api_error_reference_version_backdated({}, { locale: 'en' }));
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });
});

describe('dated reference conflicts name the rule, day and record (#552)', () => {
  const rules = [
    ['category_name_taken', m.api_error_reference_conflict_category_name_taken],
    ['payee_name_taken', m.api_error_reference_conflict_payee_name_taken],
    ['category_parent_archived', m.api_error_reference_conflict_category_parent_archived],
    ['category_parent_cycle', m.api_error_reference_conflict_category_parent_cycle],
    ['category_active_child', m.api_error_reference_conflict_category_active_child],
    ['institution_linked_account', m.api_error_reference_conflict_institution_linked_account]
  ] as const;

  it.each(locales)('explains each rule with a locale date in %s', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const date = formatCalendarDate('2026-09-01', locale);
      for (const [rule, message] of rules) {
        const state = getFormErrorState(new APIClientError({
          status: 409,
          code: 'REFERENCE_DATED_CONFLICT',
          detail: 'server detail must not replace translated guidance',
          requestId: 'dated-request',
          conflict: { rule, date: '2026-09-01', name: 'Groceries' }
        }));
        expect(state).toEqual({ message: message({ date, name: 'Groceries' }), requestId: 'dated-request' });
        expect(state?.message).toContain(date);
        expect(state?.message).toContain('Groceries');
        if (locale !== 'en') {
          expect(state?.message).not.toBe(message({ date, name: 'Groceries' }, { locale: 'en' }));
        }
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });

  it.each(locales)('names the earliest posting a disable would strand in %s (#664)', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const state = getFormErrorState(new APIClientError({
        status: 409,
        code: 'REFERENCE_DATED_CONFLICT',
        detail: 'server detail must not replace translated guidance',
        conflict: { rule: 'category_posting_after_disable', date: '2026-09-01' }
      }));
      const date = formatCalendarDate('2026-09-01', locale);
      expect(state?.message).toBe(m.api_error_reference_conflict_category_posting_after_disable({ date }));
      expect(state?.message).toContain(date);
      if (locale !== 'en') {
        expect(state?.message).not.toBe(m.api_error_reference_conflict_category_posting_after_disable({ date }, { locale: 'en' }));
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });

  it.each(locales)('names the earliest posting turning off posting would strand in %s (Rekenraam/rekenraam#86)', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const state = getFormErrorState(new APIClientError({
        status: 409,
        code: 'REFERENCE_DATED_CONFLICT',
        detail: 'server detail must not replace translated guidance',
        conflict: { rule: 'category_posting_not_allowed', date: '2026-09-01' }
      }));
      const date = formatCalendarDate('2026-09-01', locale);
      expect(state?.message).toBe(m.api_error_reference_conflict_category_posting_not_allowed({ date }));
      expect(state?.message).toContain(date);
      if (locale !== 'en') {
        expect(state?.message).not.toBe(m.api_error_reference_conflict_category_posting_not_allowed({ date }, { locale: 'en' }));
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });

  it('labels an unnamed built-in category by its key', () => {
    const state = getFormErrorState(new APIClientError({
      status: 409,
      code: 'REFERENCE_DATED_CONFLICT',
      conflict: { rule: 'category_parent_archived', date: '2026-09-01', builtinKey: 'expense.housing' }
    }));
    expect(state?.message).toContain(builtinCategoryLabel('expense.housing'));
  });

  it('falls back to the code message without details', () => {
    const state = getFormErrorState(new APIClientError({ status: 409, code: 'REFERENCE_DATED_CONFLICT' }));
    expect(state?.message).toBe(m.api_error_reference_dated_conflict());
  });

  it('names the earliest allowed date on a backdating refusal', () => {
    const state = getFormErrorState(new APIClientError({
      status: 409,
      code: 'REFERENCE_VERSION_BACKDATED',
      conflict: { date: '2026-06-01' }
    }));
    expect(state?.message).toBe(m.api_error_reference_version_backdated_from({ date: formatCalendarDate('2026-06-01', getLocale()) }));
  });

  it.each(locales)('names the first version date on a before-first refusal in %s', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const state = getFormErrorState(new APIClientError({
        status: 409,
        code: 'REFERENCE_VERSION_BEFORE_FIRST',
        conflict: { date: '2026-01-01' }
      }));
      const date = formatCalendarDate('2026-01-01', locale);
      expect(state?.message).toBe(m.api_error_reference_version_before_first_from({ date }));
      expect(state?.message).toContain(date);
      expect(state?.message).not.toBe(m.api_error_reference_version_backdated_from({ date }));
      if (locale !== 'en') {
        expect(state?.message).not.toBe(m.api_error_reference_version_before_first_from({ date }, { locale: 'en' }));
      }
      const bare = getFormErrorState(new APIClientError({ status: 409, code: 'REFERENCE_VERSION_BEFORE_FIRST' }));
      expect(bare?.message).toBe(m.api_error_reference_version_before_first());
    } finally {
      overwriteGetLocale(previous);
    }
  });
});

describe('a refused unvoid or restore names the account, the day and the repair (Rekenraam/rekenraam#78)', () => {
  const account = { id: 7, name: 'Old checking' };
  const refusal = (postingReentry: NonNullable<APIClientError['postingReentry']>) =>
    getFormErrorState(new APIClientError({
      status: 409,
      code: 'POSTING_REENTRY_INELIGIBLE',
      detail: 'server detail must not replace translated guidance',
      postingReentry
    }))?.message;

  // es, fr and de are partial catalogs that may lack new keys (#579).
  it.each(['en', 'nl', 'ru'] as const)('gives a dated repair for a closed account in %s', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const message = refusal({
        rule: 'account_closed', entry_date: '2025-03-10', latest_change_date: '2025-03-05', repair_date: '2025-03-10', account
      });
      const date = formatCalendarDate('2025-03-10', locale);
      expect(message).toBe(m.api_error_posting_reentry_account_closed_repair({ account: 'Old checking', date, repairDate: date }));
      expect(message).toContain('Old checking');
      if (locale !== 'en') {
        expect(message).not.toBe(m.api_error_posting_reentry_account_closed_repair({ account: 'Old checking', date, repairDate: date }, { locale: 'en' }));
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });

  it('tells the owner to restore and then reopen an account archived after it closed', () => {
    const date = formatCalendarDate('2025-03-10', getLocale());
    const message = refusal({
      rule: 'account_archived_after_close', entry_date: '2025-03-10', latest_change_date: '2025-03-05', repair_date: '2025-03-10', account
    });
    expect(message).toBe(m.api_error_posting_reentry_account_archived_after_close_repair({ account: 'Old checking', date, repairDate: date }));
  });

  it("asks only for a restore when the archived account's close date covers the entry", () => {
    const date = formatCalendarDate('2025-03-10', getLocale());
    const message = refusal({
      rule: 'account_archived', entry_date: '2025-03-10', latest_change_date: '2025-03-10', repair_date: '2025-03-10', account
    });
    expect(message).toBe(m.api_error_posting_reentry_account_archived_repair({ account: 'Old checking', date, repairDate: date }));
    expect(message).not.toBe(m.api_error_posting_reentry_account_archived_after_close_repair({ account: 'Old checking', date, repairDate: date }));
  });

  it('names Allow postings, not currency or precision, when postings were turned off (Rekenraam/rekenraam#86)', () => {
    const date = formatCalendarDate('2025-06-10', getLocale());
    const message = refusal({
      rule: 'postings_disabled', entry_date: '2025-06-10', latest_change_date: '2025-06-01', repair_date: '2025-06-10', account
    });
    expect(message).toBe(m.api_error_posting_reentry_postings_disabled_repair({ account: 'Old checking', date, repairDate: date }));
    expect(message).not.toBe(m.api_error_posting_reentry_posting_rules({ account: 'Old checking', date }));
  });

  it('uses the category wording for a disabled category, labelled by its built-in key', () => {
    const message = refusal({
      rule: 'category_inactive', entry_date: '2025-06-10', latest_change_date: '2025-06-01', repair_date: '2025-06-10',
      account: { id: 9, builtin_key: 'expense.housing' }
    });
    const date = formatCalendarDate('2025-06-10', getLocale());
    expect(message).toBe(m.api_error_posting_reentry_category_repair({ account: builtinCategoryLabel('expense.housing'), date, repairDate: date }));
  });

  it('explains why no dated change reaches the day once a later change exists', () => {
    const message = refusal({
      rule: 'category_inactive', entry_date: '2025-06-10', latest_change_date: '2025-07-01', account
    });
    const locale = getLocale();
    expect(message).toBe(m.api_error_posting_reentry_no_dated_repair({
      account: 'Old checking', date: formatCalendarDate('2025-06-10', locale), latestDate: formatCalendarDate('2025-07-01', locale)
    }));
    expect(message).not.toBe(m.api_error_posting_reentry_category_repair({
      account: 'Old checking', date: formatCalendarDate('2025-06-10', locale), repairDate: formatCalendarDate('2025-06-10', locale)
    }));
  });

  it.each(['en', 'nl', 'ru'] as const)('keeps every fallback on the posting date in %s', (locale) => {
    const previous = getLocale;
    try {
      overwriteGetLocale(() => locale);
      const date = formatCalendarDate('2025-12-31', locale);
      for (const rule of ['not_open', 'posting_rules', 'account_closed'] as const) {
        const message = refusal({ rule, entry_date: '2025-12-31', latest_change_date: '2026-01-05', account });
        // The fallback never offers another date for the entry: moving it
        // across a period end changes balances and reports.
        expect(message?.split(date).length, `${rule} names the posting date where it should be recorded`).toBeGreaterThan(2);
      }
    } finally {
      overwriteGetLocale(previous);
    }
  });

  it('names the account for the rules no lifecycle change repairs', () => {
    const date = formatCalendarDate('2025-02-01', getLocale());
    expect(refusal({ rule: 'not_open', entry_date: '2025-02-01', latest_change_date: '2025-03-01', account }))
      .toBe(m.api_error_posting_reentry_not_open({ account: 'Old checking', date }));
    expect(refusal({ rule: 'posting_rules', entry_date: '2025-02-01', latest_change_date: '2025-01-01', account }))
      .toBe(m.api_error_posting_reentry_posting_rules({ account: 'Old checking', date }));
  });

  it('falls back to the code message without details', () => {
    const state = getFormErrorState(new APIClientError({ status: 409, code: 'POSTING_REENTRY_INELIGIBLE' }));
    expect(state?.message).toBe(m.api_error_posting_reentry_ineligible());
  });
});
