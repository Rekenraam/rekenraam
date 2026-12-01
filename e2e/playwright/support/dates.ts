/**
 * Ledger dates for e2e runs.
 *
 * Accounts created during a run get `effective_from` set to the run date, and
 * `PostingAccountRule` resolves the account version as-of the posting's entry
 * date. A hard-coded posting date therefore starts failing with a
 * `VALIDATION_FAILED` date rejection (`posting date is before account opened
 * date`, or `posting account has no version effective on …`) as soon as
 * wall-clock time passes it — so every posting date must be derived from today.
 */

import type { Page } from '@playwright/test';
import { apiJSON } from './api';

function pad(n: number): string {
  return String(n).padStart(2, '0');
}

/** Today as `YYYY-MM-DD`, the format the date inputs and API expect. */
export function todayISO(date: Date = new Date()): string {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** A local calendar date a fixed number of days from today. */
export function daysFromTodayISO(days: number, date: Date = new Date()): string {
  const result = new Date(date);
  result.setDate(result.getDate() + days);
  return todayISO(result);
}

/** Today as `MM/DD/YYYY`, the format QIF `D` records use. */
export function todayQIF(date: Date = new Date()): string {
  return `${pad(date.getMonth() + 1)}/${pad(date.getDate())}/${date.getFullYear()}`;
}

/** First day of the current month as `YYYY-MM-DD`, for `opened_on` values. */
export function monthStartISO(date: Date = new Date()): string {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-01`;
}

/**
 * The owner's day, not the runner's: the server dates lifecycle changes and
 * date defaults on it, and the two differ near midnight or across time zones
 * (#664 review).
 */
export async function ownerToday(page: Page): Promise<string> {
  return (await apiJSON<{ owner_today: string }>(page, 'GET', '/api/v1/auth/session')).owner_today;
}

/** A `YYYY-MM-DD` calendar day shifted by whole days, with no time zone involved. */
export function addDays(day: string, days: number): string {
  const [year, month, date] = day.split('-').map(Number);
  return new Date(Date.UTC(year, month - 1, date + days)).toISOString().slice(0, 10);
}
