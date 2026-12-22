import type { RequestKey } from '#lib/api/request-key.ts';
import type { GainImpact } from '#lib/api/investments.ts';
import {
  checkpointOverride,
  gainAcknowledgement,
  impactNeedsReview,
  isStaleImpactRefusal,
  type ReviewedCheckpoints
} from '#lib/investments/gain-impact.ts';

/**
 * The preview-then-record review protocol shared by the investment forms whose
 * preview names both affected checkpoints and changed gains (#400): split,
 * capital return, spin-off, share exchange, cash-and-stock merger, internal
 * transfer, external transfer out and write-off. Correction, resolution and
 * provider completion flows review at commit instead and keep their own
 * protocols.
 *
 * The server recomputes everything at commit. A stale refusal previews the
 * same payload again and re-opens the review with the current figures; it
 * never retries the write or reuses an acknowledgement. The host keeps its own
 * reactive state: this only moves it.
 *
 * A create whose outcome is unknown needs no preview (#84). While the owner's
 * entry is unchanged, `record` sends that save again as it was, with the guards
 * it was confirmed with. A new preview would be refused for what the lost save
 * already moved.
 */
export type ReviewablePreview<P> = {
  impacts: ReviewedCheckpoints;
  gainImpact: GainImpact | null;
  payload: P;
};

export type ReviewModal = { gainRefreshed: boolean };

/** What the write sends: exactly the reviewed checkpoints and gain set. */
export type ReviewGuards = {
  reconciliation_override?: boolean;
  reconciliation_override_checkpoint_ids?: number[];
  gain_impact_acknowledgement?: string;
};

export type PreviewReviewHost<P, T extends ReviewablePreview<P>> = {
  readonly preview: T | null;
  /** Previews the payload again, replacing the host's preview. */
  refresh(payload: P): Promise<void>;
  /** The entry's request key; a correction's key simply never holds a save. */
  readonly requestKey: RequestKey;
  /**
   * What the owner entered, as typed: the identity `write` saves under. Never
   * the payload, which is built from holdings the lost save may have emptied.
   */
  entry(): unknown;
  /** Records the reviewed preview once; a create through `requestKey.send(entry(), …)`. */
  write(preview: T, guards: ReviewGuards): Promise<void>;
  /** After a save: refreshes the reads it changed and closes the form. */
  saved(): Promise<void>;
  discardPreview(): void;
  setPending(pending: boolean): void;
  setError(error: unknown): void;
  setModal(modal: ReviewModal | null): void;
};

export function reviewGuards(reviewed: ReviewedCheckpoints, gainImpact: GainImpact | null): ReviewGuards {
  const acknowledgement = gainAcknowledgement(gainImpact);
  return {
    ...checkpointOverride(reviewed),
    ...(acknowledgement ? { gain_impact_acknowledgement: acknowledgement } : {})
  };
}

function needsReview<P>(preview: ReviewablePreview<P>): boolean {
  return impactNeedsReview({ affected_checkpoints: preview.impacts, gain_impact: preview.gainImpact });
}

export function previewReview<P, T extends ReviewablePreview<P>>(host: PreviewReviewHost<P, T>) {
  const unresolved = () => host.requestKey.isUnresolved(host.entry());

  async function commit(save: () => Promise<void>) {
    host.setPending(true);
    host.setError(undefined);
    try {
      await save();
      await host.saved();
    } catch (error) {
      if (isStaleImpactRefusal(error) && host.preview) {
        try {
          await host.refresh(host.preview.payload);
          const refreshed = host.preview;
          if (refreshed && needsReview(refreshed)) host.setModal({ gainRefreshed: !!refreshed.gainImpact });
        } catch (previewError) {
          host.discardPreview();
          host.setError(previewError);
        }
      } else {
        host.setError(error);
      }
    } finally {
      host.setPending(false);
    }
  }

  function write(current: T, reviewed: ReviewedCheckpoints) {
    const guards = reviewGuards(reviewed, current.gainImpact);
    void commit(() => host.write(current, guards));
  }

  return {
    /** The unchanged entry's last save has an unknown outcome: `record` sends it again. */
    unresolved,
    /** Opens the review when the preview needs a decision; otherwise records. */
    record() {
      if (unresolved()) {
        void commit(() => host.requestKey.resend(host.entry()));
        return;
      }
      const current = host.preview;
      if (!current) return;
      if (needsReview(current)) {
        host.setModal({ gainRefreshed: false });
        return;
      }
      write(current, []);
    },
    /** Records with exactly the checkpoints and gain set the review showed. */
    confirm() {
      const current = host.preview;
      if (!current) return;
      const reviewed = current.impacts;
      host.setModal(null);
      write(current, reviewed);
    },
    cancel() {
      host.setModal(null);
    }
  };
}
