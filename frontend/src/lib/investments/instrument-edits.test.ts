import { describe, expect, it } from 'vitest';
import { APIClientError } from '#lib/api/client.ts';
import type { Instrument } from '#lib/api/instruments.ts';
import { InstrumentEdits } from './instrument-edits.ts';

/** Answers like the server: a repeated key gets the first answer again. */
function server(current: string) {
  const answers = new Map<string, Instrument>();
  const state = { current, saves: [] as string[], fail: undefined as undefined | 'lost' | 'unsent' | APIClientError };
  const save = (id: string) => async (key: string) => {
    const { fail } = state;
    state.fail = undefined;
    if (fail === 'unsent') throw new APIClientError({ status: 0 });
    if (fail instanceof APIClientError) throw fail;
    let answer = answers.get(key);
    if (!answer) {
      answer = { replaced_provider_ids: state.current === id ? undefined : [{ identifier: 'coingecko_id', provider_series_id: state.current }] } as Instrument;
      answers.set(key, answer);
      state.current = id;
      state.saves.push(id);
    }
    if (fail === 'lost') throw new APIClientError({ status: 0 });
    return answer;
  };
  const edits = new InstrumentEdits();
  const run = async (id: string) => (await edits.save({ id }, save(id))).replaced.map((item) => item.provider_series_id);
  return { state, run };
}

describe('InstrumentEdits', () => {
  it('names what each save replaced once', async () => {
    const { run } = server('bitcoin');
    expect(await run('ethereum')).toEqual(['bitcoin']);
    expect(await run('ethereum')).toEqual([]);
    expect(await run('solana')).toEqual(['ethereum']);
  });

  it('gets the lost answer of a save that was made', async () => {
    const { state, run } = server('litecoin');
    state.fail = 'lost';
    await expect(run('ethereum')).rejects.toMatchObject({ status: 0 });
    expect(await run('ethereum')).toEqual(['litecoin']);
    expect(state.saves).toEqual(['ethereum']);
  });

  it('settles a lost save before a changed one', async () => {
    const { state, run } = server('litecoin');
    state.fail = 'lost';
    await expect(run('ethereum')).rejects.toMatchObject({ status: 0 });
    expect(await run('solana')).toEqual(['litecoin', 'ethereum']);
    expect(state.saves).toEqual(['ethereum', 'solana']);
  });

  it('keeps the lost save while the server stays out of reach', async () => {
    const { state, run } = server('litecoin');
    state.fail = 'lost';
    await expect(run('ethereum')).rejects.toMatchObject({ status: 0 });
    state.fail = 'unsent';
    await expect(run('solana')).rejects.toMatchObject({ status: 0 });
    expect(await run('solana')).toEqual(['litecoin', 'ethereum']);
  });

  it('does not let an earlier save that keeps failing block a changed one', async () => {
    const { state, run } = server('litecoin');
    state.fail = new APIClientError({ status: 500, code: 'INTERNAL_ERROR' });
    await expect(run('ethereum')).rejects.toMatchObject({ status: 500 });
    state.fail = new APIClientError({ status: 500, code: 'INTERNAL_ERROR' });
    expect(await run('solana')).toEqual(['litecoin']);
  });

  it('saves again when the first answer was never stored', async () => {
    const { state, run } = server('litecoin');
    state.fail = 'lost';
    await expect(run('ethereum')).rejects.toMatchObject({ status: 0 });
    state.fail = new APIClientError({ status: 409, code: 'IDEMPOTENCY_KEY_RESULT_UNAVAILABLE' });
    expect(await run('ethereum')).toEqual([]);
    expect(state.current).toBe('ethereum');
  });
});
