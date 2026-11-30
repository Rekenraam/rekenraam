import type { Attention } from '#lib/api/attention.ts';

const run = { last_success_at: null, last_failure_at: null, latest_status: '', running: false };

/** Notes and status for a fresh book, for tests that only exercise counts. */
export function freshAttentionExtras(): Pick<Attention, 'notes' | 'status'> {
  return {
    notes: [{ id: 'reconciliation', state: 'ready', count: 0, never_count: 0, out_of_date_after_days: 60, oldest_date: null }],
    status: {
      state: 'ready', time_zone: 'UTC',
      backups: { ...run, enabled: true, retention_count: 14, retention_max_age_days: null },
      self_check: { ...run }, refresh: { ...run }, market_sources: [], connections: [], staged_file_batches: 0
    }
  };
}
