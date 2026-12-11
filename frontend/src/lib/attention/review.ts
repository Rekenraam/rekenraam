import { importsPath } from '#lib/imports/views.ts';
import type { Attention, AttentionSource } from '#lib/api/attention.ts';
import type { components } from '#lib/api/schema.js';
import { formatCalendarDate } from '#lib/dates/calendar-date.ts';
import { valuationPageHref } from '#lib/home/briefing.ts';
import { m } from '#lib/paraglide/messages.js';
import { sourceDetails } from './model.ts';

type AttentionRun = components['schemas']['AttentionRun'];
type AttentionStatus = components['schemas']['AttentionStatus'];

/** A grouped Review line: one per kind of item, never one per row (Rekenraam/rekenraam#22). */
export type ReviewLine = {
  key: string;
  text: string;
  detail?: string;
  href: string;
  tone: 'failed' | 'attention' | 'checking';
};

export type RefreshTarget =
  | { kind: 'refresh' }
  | { kind: 'source'; id: number; fxRates: boolean }
  | { kind: 'connection'; id: number };

/** One worded fact on a status row; a failure carries a non-colour cue in its words. */
export type StatusLine = { text: string; failed?: boolean };

export type StatusRow = {
  key: string;
  title: string;
  href: string;
  /** What the row reports, already worded: last success, failure, running. */
  lines: StatusLine[];
  failed: boolean;
  running: boolean;
  refresh?: RefreshTarget;
};

const number = (value: number, locale: string) => new Intl.NumberFormat(locale).format(value);


function valuationLines(source: AttentionSource, locale: string): ReviewLine[] {
  const lines: ReviewLine[] = [];
  const rates = source.id === 'rates';
  const missing = source.missing_count ?? 0;
  const stale = source.stale_count ?? 0;
  // One item is named, several of a kind are counted (#437's wording).
  if (missing > 0) {
    const n = number(missing, locale);
    const code = source.missing_code;
    lines.push({
      key: `${source.id}-missing`, tone: 'attention', href: valuationPageHref(rates, 'missing'),
      text: code
        ? (rates ? m.briefing_missing_rate_named({ code }) : m.briefing_missing_price_named({ code }))
        : (rates ? m.briefing_missing_rates({ count: missing, n }) : m.briefing_missing_prices({ count: missing, n })),
      detail: m.review_missing_blocks()
    });
  }
  if (stale > 0) {
    const n = number(stale, locale);
    const code = source.stale_code;
    lines.push({
      key: `${source.id}-stale`, tone: 'attention', href: valuationPageHref(rates, 'stale'),
      text: code
        ? (rates ? m.briefing_stale_rate_named({ code }) : m.briefing_stale_price_named({ code }))
        : (rates ? m.briefing_stale_rates({ count: stale, n }) : m.briefing_stale_prices({ count: stale, n })),
      detail: source.oldest_stale_date
        ? m.review_stale_used({ date: formatCalendarDate(source.oldest_stale_date, locale) })
        : m.review_stale_used_undated()
    });
  }
  return lines;
}

function workText(source: AttentionSource, count: number, locale: string): string {
  const n = number(count, locale);
  switch (source.id) {
    case 'drafts': return m.briefing_work_drafts({ count, n });
    case 'transaction_review': return m.briefing_work_transactions({ count, n });
    case 'recurring_blocked': return m.briefing_work_recurring({ count, n });
    case 'imports': return source.failed ? m.briefing_failed_imports({ count, n }) : m.briefing_work_imports({ count, n });
    case 'suggestions': return m.briefing_work_suggestions({ count, n });
    case 'connections': return m.briefing_failed_connections({ count, n });
    case 'refresh': return m.briefing_failed_refresh({ count, n });
    case 'backups': return m.briefing_failed_backup();
    case 'self_check': return m.briefing_failed_self_check();
    default: return sourceDetails[source.id].title();
  }
}

/**
 * Needs action: each source that has something, as one grouped line. An
 * unreadable source and a running check say so; they are never a zero.
 */
export function needsActionLines(data: Attention, locale: string): ReviewLine[] {
  const lines: ReviewLine[] = [];
  for (const source of data.sources) {
    const href = sourceDetails[source.id].href;
    if (source.state === 'error') {
      lines.push({ key: source.id, tone: 'failed', href, text: sourceDetails[source.id].title(), detail: m.attention_source_error() });
      continue;
    }
    if (source.id === 'prices' || source.id === 'rates') {
      lines.push(...valuationLines(source, locale));
      continue;
    }
    const count = source.count ?? 0;
    if (count > 0) {
      const failed = source.failed || source.id === 'connections' || source.id === 'refresh';
      lines.push({ key: source.id, tone: failed ? 'failed' : 'attention', href, text: workText(source, count, locale) });
    }
    if (source.state === 'loading') {
      lines.push({ key: `${source.id}-running`, tone: 'checking', href, text: sourceDetails[source.id].title(), detail: m.attention_source_running() });
    }
  }
  // Failures first, then work, then checks still running.
  const rank = { failed: 0, attention: 1, checking: 2 } as const;
  return lines.sort((left, right) => rank[left.tone] - rank[right.tone]);
}

/** Notes are informational: they add nothing to the counts (#482). */
export function noteLines(data: Attention, locale: string): ReviewLine[] {
  const lines: ReviewLine[] = [];
  for (const note of data.notes) {
    if (note.state === 'error') {
      lines.push({ key: note.id, tone: 'failed', href: '/app/ledger', text: m.review_note_reconciliation_error(), detail: m.attention_source_error() });
      continue;
    }
    const outOfDate = note.count ?? 0;
    if (outOfDate > 0) {
      const days = note.out_of_date_after_days;
      lines.push({
        key: `${note.id}-out-of-date`, tone: 'attention', href: '/app/ledger',
        text: m.review_note_reconciliation_out_of_date({ count: outOfDate, n: number(outOfDate, locale) }),
        detail: note.oldest_date
          ? m.review_note_reconciliation_window_since({ count: days, n: number(days, locale), date: formatCalendarDate(note.oldest_date, locale) })
          : m.review_note_reconciliation_window({ count: days, n: number(days, locale) })
      });
    }
    const never = note.never_count ?? 0;
    if (never > 0) {
      lines.push({ key: `${note.id}-never`, tone: 'attention', href: '/app/ledger', text: m.review_note_reconciliation_never({ count: never, n: number(never, locale) }) });
    }
  }
  return lines;
}

/** An instant in the owner's time zone, as the acceptance asks; UTC if the zone is unknown. */
export function formatInstant(value: string, locale: string, timeZone: string): string {
  const instant = new Date(value);
  try {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone }).format(instant);
  } catch {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC' }).format(instant);
  }
}

function runLines(run: AttentionRun, never: string, locale: string, timeZone: string): StatusLine[] {
  const lines: StatusLine[] = [];
  if (run.running) lines.push({ text: m.review_status_running() });
  if (run.last_success_at) lines.push({ text: m.review_status_last_success({ when: formatInstant(run.last_success_at, locale, timeZone) }) });
  if (run.last_failure_at) lines.push({ text: m.review_status_last_failure({ when: formatInstant(run.last_failure_at, locale, timeZone) }), failed: true });
  if (lines.length === 0) lines.push({ text: never });
  return lines;
}

function run(key: string, title: string, href: string, value: AttentionRun, never: string, locale: string, timeZone: string, refresh?: RefreshTarget): StatusRow {
  return { key, title, href, lines: runLines(value, never, locale, timeZone), failed: value.last_failure_at !== null, running: value.running, refresh };
}

function sourceKind(prices: boolean, fxRates: boolean): string {
  if (prices && fxRates) return m.review_status_source_both();
  return fxRates ? m.review_status_source_rates() : m.review_status_source_prices();
}

/**
 * Status: background work whether or not anything is wrong. A fresh book
 * reads as setup prompts, never as failures.
 */
export function statusRows(data: Attention, locale: string): StatusRow[] {
  const status: AttentionStatus = data.status;
  if (status.state !== 'ready') return [];
  const zone = status.time_zone;
  const rows: StatusRow[] = [];
  if (status.backups) {
    const backups = status.backups;
    const row = run('backups', m.review_status_backups(), '/app/settings/data', backups, m.review_status_backups_never(), locale, zone);
    if (!backups.enabled) {
      row.lines.push({ text: m.review_status_backups_off() });
    } else {
      row.lines.push({ text: m.review_status_backups_retention({ count: backups.retention_count, n: number(backups.retention_count, locale) }) });
      if (backups.retention_max_age_days !== null) {
        const days = backups.retention_max_age_days;
        row.lines.push({ text: m.review_status_backups_max_age({ count: days, n: number(days, locale) }) });
      }
    }
    rows.push(row);
  }
  if (status.self_check) {
    rows.push(run('self_check', m.review_status_self_check(), '/app/settings/data', status.self_check, m.review_status_self_check_never(), locale, zone));
  }
  if (status.refresh) {
    rows.push(run('refresh', m.review_status_refresh(), '/app/settings/currencies', status.refresh, m.review_status_refresh_never(), locale, zone, { kind: 'refresh' }));
  }
  for (const source of status.market_sources) {
    const row = run(`source-${source.id}`, source.name, source.fx_rates ? '/app/settings/currencies' : '/app/investments/prices', source,
      m.review_status_source_never(), locale, zone, { kind: 'source', id: source.id, fxRates: source.fx_rates });
    row.lines.unshift({ text: sourceKind(source.prices, source.fx_rates) });
    rows.push(row);
  }
  for (const connection of status.connections) {
    rows.push(run(`connection-${connection.id}`, connection.name, '/app/ledger/import?view=connections', connection,
      m.review_status_connection_never(), locale, zone, { kind: 'connection', id: connection.id }));
  }
  // File imports only; staged broker downloads belong to their connection.
  if (status.staged_file_batches !== null) {
    const waiting = status.staged_file_batches;
    rows.push({
      key: 'imports', title: m.review_status_imports(), href: importsPath, failed: false, running: false,
      lines: [{ text: waiting > 0 ? m.review_status_imports_waiting({ count: waiting, n: number(waiting, locale) }) : m.review_status_imports_none() }]
    });
  }
  return rows;
}

/**
 * Refresh all: every row's own refresh, in row order. The general refresh
 * tries one provider per pair and stops at the first that serves it, so it
 * can leave a listed provider untouched; each provider is then asked
 * explicitly, as its own row would ask it (Rekenraam/rekenraam#22 review).
 */
export function refreshAllTargets(status: AttentionStatus): RefreshTarget[] {
  if (status.state !== 'ready') return [];
  const targets: RefreshTarget[] = [];
  if (status.refresh) targets.push({ kind: 'refresh' });
  for (const source of status.market_sources) targets.push({ kind: 'source', id: source.id, fxRates: source.fx_rates });
  for (const connection of status.connections) targets.push({ kind: 'connection', id: connection.id });
  return targets;
}

export function refreshKey(target: RefreshTarget): string {
  return target.kind === 'refresh' ? 'refresh' : `${target.kind}-${target.id}`;
}

/** The page may say "All clear" only when every count and the status were read. */
export function reviewAllClear(data: Attention | undefined, isError: boolean): boolean {
  return Boolean(data && !isError && data.complete && !data.has_failures && data.total_known === 0 && data.status.state === 'ready'
    && data.notes.every(note => note.state === 'ready'));
}
