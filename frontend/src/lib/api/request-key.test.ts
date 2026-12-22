import { afterEach, describe, expect, it, vi } from 'vitest';
import { APIClientError } from '#lib/api/client.ts';
import { RequestKey, RequestKeyExpiredError, newRequestKey, saveOutcomeUnknown } from '#lib/api/request-key.ts';

const lost = () => new APIClientError({ status: 0 });

describe('request key (#660)', () => {
  it('is 32 lowercase hex characters, new each time', () => {
    const key = newRequestKey();
    expect(key).toMatch(/^[0-9a-f]{32}$/);
    expect(newRequestKey()).not.toBe(key);
  });

  it('knows which failures leave the outcome unknown', () => {
    expect(saveOutcomeUnknown(lost())).toBe(true);
    expect(saveOutcomeUnknown(new APIClientError({ status: 502 }))).toBe(true);
    expect(saveOutcomeUnknown(new TypeError('fetch failed'))).toBe(true);
    expect(saveOutcomeUnknown(new APIClientError({ status: 409, code: 'CONFLICT' }))).toBe(false);
  });

  /** A save whose first response is lost; the server answers the repeat. */
  function lostOnce(label: string, sent: Array<[string, string]>) {
    let calls = 0;
    return async (key: string) => {
      sent.push([label, key]);
      calls += 1;
      if (calls === 1) throw lost();
    };
  }

  it('sends the same key with every retry of one entry until it is saved, then a new one', async () => {
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    await expect(requestKey.send({ n: 1 }, lostOnce('first', sent))).rejects.toBeInstanceOf(APIClientError);
    await requestKey.send({ n: 1 }, lostOnce('rebuilt', sent));
    // Saved: the next entry, even with identical content, gets a new key.
    await requestKey.send({ n: 1 }, async (key) => { sent.push(['next', key]); });
    expect(sent[1][1]).toBe(sent[0][1]);
    expect(sent[2][1]).not.toBe(sent[0][1]);
  });

  it('resends the exact earlier save while the entry is unchanged', async () => {
    // The owner confirmed a checkpoint override; the save committed and its
    // response was lost. Save again rebuilds the body without the override.
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    await expect(requestKey.send({ n: 1 }, lostOnce('with override', sent))).rejects.toBeInstanceOf(APIClientError);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(true);
    await requestKey.send({ n: 1 }, lostOnce('rebuilt', sent));
    expect(sent.map(([what]) => what)).toEqual(['with override', 'with override']);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(false);
  });

  it('sends the new save once the owner changed the entry, under the same key', async () => {
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    await expect(requestKey.send({ n: 1 }, lostOnce('first', sent))).rejects.toBeInstanceOf(APIClientError);
    expect(requestKey.isUnresolved({ n: 2 })).toBe(false);
    await expect(requestKey.send({ n: 2 }, async (key) => {
      sent.push(['changed', key]);
      throw new APIClientError({ status: 409, code: 'IDEMPOTENCY_KEY_REUSED' });
    })).rejects.toBeInstanceOf(APIClientError);
    // Reused is a refusal: the key stays, so no later save can record the
    // entry a second time, and restoring the entry replays the first save.
    await requestKey.send({ n: 1 }, async (key) => { sent.push(['rebuilt', key]); });
    expect(sent.map(([what]) => what)).toEqual(['first', 'changed', 'first']);
    expect(new Set(sent.map(([, key]) => key)).size).toBe(1);
  });

  // Review of PR #669, round 2: the confirmed save committed and lost its
  // response, the owner changed the amount, and that edited save failed with
  // a 503. Restoring the amount must still replay the confirmed save.
  it('keeps the original unresolved save when an edited save also fails without an answer', async () => {
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    await expect(requestKey.send({ amount: '4.50' }, lostOnce('confirmed', sent))).rejects.toBeInstanceOf(APIClientError);
    await expect(requestKey.send({ amount: '5.00' }, async (key) => {
      sent.push(['edited', key]);
      throw new APIClientError({ status: 503, code: 'RESOURCE_BUSY' });
    })).rejects.toBeInstanceOf(APIClientError);
    expect(requestKey.isUnresolved({ amount: '4.50' })).toBe(true);
    expect(requestKey.isUnresolved({ amount: '5.00' })).toBe(true);
    await requestKey.send({ amount: '4.50' }, async (key) => { sent.push(['rebuilt', key]); });
    expect(sent.map(([what]) => what)).toEqual(['confirmed', 'edited', 'confirmed']);
    expect(new Set(sent.map(([, key]) => key)).size).toBe(1);
    // Saved: every unresolved save is settled, and the next entry is new.
    expect(requestKey.isUnresolved({ amount: '5.00' })).toBe(false);
  });

  // Review of PR #669, round 3: the write committed, but the server had not
  // stored its result yet when the retry arrived. Dropping the save then
  // rebuilt the body without the confirmed override, refused as REUSED.
  it('keeps the exact save while its committed result is not available yet, then replays it', async () => {
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    let calls = 0;
    const confirmed = async (key: string) => {
      sent.push(['confirmed', key]);
      calls += 1;
      if (calls === 1) throw lost();
      if (calls === 2) throw new APIClientError({ status: 409, code: 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE' });
      return 'replayed';
    };
    await expect(requestKey.send({ n: 1 }, confirmed)).rejects.toBeInstanceOf(APIClientError);
    await expect(requestKey.send({ n: 1 }, async (key) => { sent.push(['rebuilt', key]); })).rejects.toMatchObject({ code: 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE' });
    expect(requestKey.isUnresolved({ n: 1 })).toBe(true);
    await expect(requestKey.send({ n: 1 }, async (key) => { sent.push(['rebuilt', key]); })).resolves.toBe('replayed');
    expect(sent.map(([what]) => what)).toEqual(['confirmed', 'confirmed', 'confirmed']);
    expect(new Set(sent.map(([, key]) => key)).size).toBe(1);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(false);
  });

  it('settles only the refused save, keeping the others', async () => {
    const requestKey = new RequestKey();
    await expect(requestKey.send({ n: 1 }, async () => { throw lost(); })).rejects.toBeInstanceOf(APIClientError);
    await expect(requestKey.send({ n: 2 }, async () => {
      throw new APIClientError({ status: 409, code: 'IDEMPOTENCY_KEY_REUSED' });
    })).rejects.toBeInstanceOf(APIClientError);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(true);
    expect(requestKey.isUnresolved({ n: 2 })).toBe(false);
  });

  it('forgets the earlier save once it is refused, which wrote nothing', async () => {
    const requestKey = new RequestKey();
    let calls = 0;
    const save = async () => {
      calls += 1;
      throw calls === 1 ? lost() : new APIClientError({ status: 400, code: 'VALIDATION_FAILED' });
    };
    await expect(requestKey.send({ n: 1 }, save)).rejects.toBeInstanceOf(APIClientError);
    await expect(requestKey.send({ n: 1 }, async () => { throw new Error('not sent'); })).rejects.toBeInstanceOf(APIClientError);
    expect(calls).toBe(2);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(false);
  });

  it('resends only an unresolved save of exactly that entry (#84)', async () => {
    const requestKey = new RequestKey();
    const sent: Array<[string, string]> = [];
    await expect(requestKey.send({ n: 1 }, lostOnce('first', sent))).rejects.toBeInstanceOf(APIClientError);
    await expect(requestKey.resend({ n: 2 })).rejects.toThrow('no unresolved save');
    await requestKey.resend({ n: 1 });
    expect(sent).toEqual([['first', sent[0][1]], ['first', sent[0][1]]]);
    // Saved: nothing is left to resend, and the next entry has a new key.
    await expect(requestKey.resend({ n: 1 })).rejects.toThrow('no unresolved save');
    expect(requestKey.value).not.toBe(sent[0][1]);
  });

  /** A save answered when the test says so. */
  function held(sent: string[]) {
    const answer: { ok: () => void; fail: (error: unknown) => void } = { ok() {}, fail() {} };
    return { answer, save: (key: string) => new Promise<void>((resolve, reject) => {
      sent.push(key);
      answer.ok = resolve;
      answer.fail = reject;
    }) };
  }

  // Review of PR #217, round 2: a committed save's response was held, the
  // reopened form replayed it, and the held response then failed. That put
  // the recorded save back under the fresh key, and a retry recorded it again.
  it('ignores an answer that arrives after another attempt was saved', async () => {
    const requestKey = new RequestKey();
    const sent: string[] = [];
    const first = held(sent);
    const waiting = requestKey.send({ n: 1 }, first.save);
    // A reopened form sees the save in flight and repeats it exactly.
    expect(requestKey.isUnresolved({ n: 1 })).toBe(true);
    const drop = first.answer.fail;
    const repeat = requestKey.resend({ n: 1 });
    first.answer.ok();
    await repeat;
    expect(sent[1]).toBe(sent[0]);
    const fresh = requestKey.value;
    expect(fresh).not.toBe(sent[0]);

    drop(lost());
    await expect(waiting).rejects.toBeInstanceOf(APIClientError);
    expect(requestKey.isUnresolved({ n: 1 })).toBe(false);
    expect(requestKey.value).toBe(fresh);
  });

  it('a late success does not end the entry that followed it', async () => {
    const requestKey = new RequestKey();
    const sent: string[] = [];
    const first = held(sent);
    const recorded: string[] = [];
    const waiting = requestKey.send({ n: 1 }, first.save, () => recorded.push('first'));
    const arrive = first.answer.ok;
    const repeat = requestKey.resend({ n: 1 }, () => recorded.push('repeat'));
    first.answer.ok();
    await repeat;
    await expect(requestKey.send({ n: 2 }, async () => { throw lost(); })).rejects.toBeInstanceOf(APIClientError);
    const fresh = requestKey.value;
    arrive();
    await waiting;
    // Only the answer that ended the entry reports it.
    expect(recorded).toEqual(['repeat']);
    expect(requestKey.value).toBe(fresh);
    expect(requestKey.isUnresolved({ n: 2 })).toBe(true);
  });

  it('keeps an unanswered save when its repeat is refused before the key is read', async () => {
    const requestKey = new RequestKey();
    const refusals = [lost(), new APIClientError({ status: 401, code: 'UNAUTHENTICATED' })];
    const save = async () => { throw refusals.shift(); };
    await expect(requestKey.send({ n: 1 }, save)).rejects.toMatchObject({ status: 0 });
    await expect(requestKey.resend({ n: 1 })).rejects.toMatchObject({ status: 401 });
    expect(requestKey.isUnresolved({ n: 1 })).toBe(true);
    // A first save refused that way wrote nothing.
    await expect(requestKey.send({ n: 2 }, async () => { throw new APIClientError({ status: 401, code: 'UNAUTHENTICATED' }); })).rejects.toMatchObject({ status: 401 });
    expect(requestKey.isUnresolved({ n: 2 })).toBe(false);
  });

  // Review of PR #217: the server prunes a key after seven days, so a repeat
  // after that recorded the entry a second time.
  describe('when an unanswered save is older than the server keeps keys', () => {
    const day = 24 * 60 * 60 * 1000;
    afterEach(() => { vi.useRealTimers(); });

    it('sends nothing more under the key, changed entry or not, until the owner restarts', async () => {
      vi.useFakeTimers();
      const requestKey = new RequestKey();
      const sent: Array<[string, string]> = [];
      const alwaysLost = async (key: string) => { sent.push(['first', key]); throw lost(); };
      await expect(requestKey.send({ n: 1 }, alwaysLost)).rejects.toBeInstanceOf(APIClientError);
      vi.advanceTimersByTime(5 * day);
      expect(requestKey.expired).toBe(false);
      // A failed repeat does not renew the time: the first may have committed.
      await expect(requestKey.resend({ n: 1 })).rejects.toBeInstanceOf(APIClientError);
      vi.advanceTimersByTime(day);
      expect(requestKey.expired).toBe(true);
      await expect(requestKey.resend({ n: 1 })).rejects.toBeInstanceOf(RequestKeyExpiredError);
      await expect(requestKey.send({ n: 2 }, alwaysLost)).rejects.toBeInstanceOf(RequestKeyExpiredError);
      expect(sent).toHaveLength(2);
      expect(requestKey.isUnresolved({ n: 1 })).toBe(true);

      requestKey.restart();
      expect(requestKey.expired).toBe(false);
      expect(requestKey.isUnresolved({ n: 1 })).toBe(false);
      await requestKey.send({ n: 1 }, async (key) => { sent.push(['new', key]); });
      expect(sent[2][1]).not.toBe(sent[0][1]);
    });

    it('still expires after the wall clock was set back', async () => {
      vi.useFakeTimers();
      const requestKey = new RequestKey();
      await expect(requestKey.send({ n: 1 }, async () => { throw lost(); })).rejects.toBeInstanceOf(APIClientError);
      vi.advanceTimersByTime(8 * day);
      vi.setSystemTime(Date.now() - 8 * day);
      expect(requestKey.expired).toBe(true);
    });
  });
});
