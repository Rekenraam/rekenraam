import { describe, expect, it } from 'vitest';
import type { Attention, AttentionSource } from '#lib/api/attention.ts';
import { freshAttentionExtras } from './attention-fixture.ts';
import { formatInstant, needsActionLines, noteLines, refreshAllTargets, reviewAllClear, statusRows } from './review.ts';

const ready = (id: AttentionSource['id'], count: number, extra: Partial<AttentionSource> = {}): AttentionSource =>
  ({ id, unit: 'transaction', state: 'ready', status: '', count, failed: false, ...extra });

function attention(sources: AttentionSource[], overrides: Partial<Attention> = {}): Attention {
  const total = sources.reduce((sum, source) => sum + (source.count ?? 0), 0);
  return { checked_at: '2026-10-30T04:00:00Z', total_known: total, complete: true, has_failures: false, sources, ...freshAttentionExtras(), ...overrides };
}

describe('Review needs action', () => {
  it('groups each kind into one counted line linking where it is resolved', () => {
    const lines = needsActionLines(attention([ready('drafts', 3), ready('imports', 0), ready('suggestions', 180, { unit: 'provider_event' })]), 'en');
    expect(lines.map(line => [line.text, line.href])).toEqual([
      ['3 drafts', '/app/planning/recurring'],
      ['180 investment suggestions', '/app/investments?tab=suggestions']
    ]);
  });

  it('splits missing values that block totals from out-of-date ones used at their last value', () => {
    const lines = needsActionLines(attention([
      ready('prices', 182, { unit: 'pair', missing_count: 2, stale_count: 180, oldest_stale_date: '2026-09-01' }),
      ready('rates', 1, { unit: 'pair', missing_count: 1, stale_count: 0 })
    ]), 'en');
    expect(lines.map(line => [line.text, line.href])).toEqual([
      ['2 prices missing', '/app/investments/prices?status=unusable'],
      ['180 prices out of date', '/app/investments/prices?status=stale'],
      ['1 exchange rate missing', '/app/settings/currencies']
    ]);
    expect(lines[0].detail).toContain('not shown');
    expect(lines[1].detail).toBe('Used at their last value; the oldest is from Sep 1, 2026.');
  });

  it('names a single missing or out-of-date value, as Home does', () => {
    const lines = needsActionLines(attention([
      ready('prices', 1, { unit: 'pair', missing_count: 0, stale_count: 1, stale_code: 'ACME', oldest_stale_date: '2026-10-27' }),
      ready('rates', 1, { unit: 'pair', missing_count: 1, stale_count: 0, missing_code: 'USD' })
    ]), 'en');
    expect(lines.map(line => line.text)).toEqual(['Price for ACME out of date', 'Exchange rate missing for USD']);
  });

  it('shows unreadable and running sources, failures first, never as zero', () => {
    const lines = needsActionLines(attention([
      ready('drafts', 1),
      { id: 'backups', unit: 'latest_run', state: 'error', status: '', count: null, failed: false, error_code: 'INTERNAL_ERROR' },
      { id: 'self_check', unit: 'latest_run', state: 'loading', status: 'running', count: null, failed: false },
      { id: 'connections', unit: 'connection', state: 'loading', status: 'running', count: 1, failed: true }
    ]), 'en');
    expect(lines.map(line => [line.tone, line.text])).toEqual([
      ['failed', 'Latest backup'],
      ['failed', '1 connection download failed'],
      ['attention', '1 draft'],
      ['checking', 'Latest ledger self-check'],
      ['checking', 'Failed connection downloads']
    ]);
  });

  it('says All clear only after every count and the status were read', () => {
    expect(reviewAllClear(attention([ready('drafts', 0)]), false)).toBe(true);
    expect(reviewAllClear(attention([ready('drafts', 0)]), true)).toBe(false);
    const statusFailed = attention([ready('drafts', 0)]);
    statusFailed.status = { ...statusFailed.status, state: 'error', error_code: 'INTERNAL_ERROR', backups: null, self_check: null, refresh: null };
    expect(reviewAllClear(statusFailed, false)).toBe(false);
    expect(reviewAllClear(attention([ready('drafts', 0)], { complete: false }), false)).toBe(false);
    const noteFailed = attention([ready('drafts', 0)]);
    noteFailed.notes = [{ id: 'reconciliation', state: 'error', count: null, never_count: null, out_of_date_after_days: 0, oldest_date: null, error_code: 'INTERNAL_ERROR' }];
    expect(reviewAllClear(noteFailed, false)).toBe(false);
  });
});

describe('Review notes', () => {
  it('reports out-of-date and never-reconciled accounts without counting them', () => {
    const data = attention([]);
    data.notes = [{ id: 'reconciliation', state: 'ready', count: 2, never_count: 1, out_of_date_after_days: 60, oldest_date: '2026-04-30' }];
    expect(noteLines(data, 'en').map(line => [line.text, line.detail])).toEqual([
      ["2 accounts' reconciliations are out of date", 'Last reconciled more than 60 days ago; the oldest statement is from Apr 30, 2026.'],
      ['1 account never reconciled', undefined]
    ]);
    data.notes = [{ id: 'reconciliation', state: 'error', count: null, never_count: null, out_of_date_after_days: 0, oldest_date: null, error_code: 'INTERNAL_ERROR' }];
    expect(noteLines(data, 'en')[0].tone).toBe('failed');
  });
});

describe('Review status', () => {
  it('reads a fresh book as setup prompts with retention, not failures', () => {
    const rows = statusRows(attention([ready('imports', 0, { unit: 'batch' })]), 'en');
    expect(rows.map(row => [row.title, row.lines.map(line => line.text), row.failed])).toEqual([
      ['Backups', ['No backup yet.', 'Keeps the latest 14 backups.'], false],
      ['Ledger self-check', ['Not run yet.'], false],
      ['Price and exchange-rate refresh', ['No refresh yet.'], false],
      ['File imports', ['Nothing staged.'], false]
    ]);
  });

  it('shows the last success and a newer failure in the owner time zone, with refresh controls', () => {
    const data = attention([]);
    data.status = {
      ...data.status, time_zone: 'Asia/Tokyo',
      market_sources: [{ id: 7, name: 'Twelve Data', prices: true, fx_rates: false, last_success_at: '2026-10-29T23:30:00Z', last_failure_at: '2026-10-30T01:00:00Z', latest_status: 'failed', running: false }],
      connections: [{ id: 3, name: 'Broker', source_kind: 'trading212', last_success_at: null, last_failure_at: null, latest_status: 'fetching', running: true }]
    };
    const rows = statusRows(data, 'en');
    const source = rows.find(row => row.key === 'source-7')!;
    expect(source.lines).toEqual([
      { text: 'Prices' },
      { text: 'Last succeeded Oct 30, 2026, 8:30 AM' },
      { text: 'Failed Oct 30, 2026, 10:00 AM', failed: true }
    ]);
    expect(source.failed).toBe(true);
    expect(source.refresh).toEqual({ kind: 'source', id: 7, fxRates: false });
    const connection = rows.find(row => row.key === 'connection-3')!;
    expect(connection.running).toBe(true);
    expect(connection.lines.map(line => line.text)).toEqual(['Running now']);
    // Every provider is asked itself: the general sweep stops at the first
    // provider that serves a pair.
    expect(refreshAllTargets(data.status)).toEqual([{ kind: 'refresh' }, { kind: 'source', id: 7, fxRates: false }, { kind: 'connection', id: 3 }]);
  });

  it('counts only file imports under File imports, never a staged broker download', () => {
    const data = attention([ready('imports', 3, { unit: 'batch' })]);
    data.status = { ...data.status, staged_file_batches: 1 };
    expect(statusRows(data, 'en').find(row => row.key === 'imports')!.lines).toEqual([{ text: '1 batch waiting to review.' }]);
    expect(needsActionLines(data, 'en').map(line => line.text)).toEqual(['3 imports']);
  });

  it('has no rows or refresh targets when the status could not be read', () => {
    const data = attention([]);
    data.status = { ...data.status, state: 'error', backups: null, self_check: null, refresh: null, staged_file_batches: null };
    expect(statusRows(data, 'en')).toEqual([]);
    expect(refreshAllTargets(data.status)).toEqual([]);
  });

  it('falls back to UTC for an unknown time zone', () => {
    expect(formatInstant('2026-10-30T01:00:00Z', 'en', 'Not/AZone')).toBe('Oct 30, 2026, 1:00 AM');
  });
});
