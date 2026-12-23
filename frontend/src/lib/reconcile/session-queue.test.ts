import { describe, expect, it } from 'vitest';
import { runSessionWork } from './session-queue.ts';

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

describe('session queue', () => {
  it('runs one session\'s work in order, without overlap', async () => {
    const log: string[] = [];
    const first = Promise.withResolvers<void>();
    const a = runSessionWork(1, async () => { log.push('a starts'); await first.promise; log.push('a ends'); return 'a'; });
    const b = runSessionWork(1, async () => { log.push('b starts'); await tick(); log.push('b ends'); return 'b'; });
    const c = runSessionWork(1, async () => { log.push('c'); return 'c'; });
    await tick();
    expect(log).toEqual(['a starts']);
    first.resolve();
    await expect(Promise.all([a, b, c])).resolves.toEqual(['a', 'b', 'c']);
    expect(log).toEqual(['a starts', 'a ends', 'b starts', 'b ends', 'c']);
  });

  it('starts at once when the session is idle, whatever other sessions do', async () => {
    const other = Promise.withResolvers<void>();
    const held = runSessionWork(1, () => other.promise);
    let started = false;
    const own = runSessionWork(2, async () => { started = true; });
    expect(started).toBe(true);
    await own;
    other.resolve();
    await held;
  });

  it('goes on after failed work and leaves the failure to its caller', async () => {
    const failed = runSessionWork(1, async () => { await tick(); throw new Error('lost'); });
    const next = runSessionWork(1, async () => 'next');
    await expect(failed).rejects.toThrow('lost');
    await expect(next).resolves.toBe('next');
  });

  it('runs a status read queued by a failed write after that write and before later work', async () => {
    const log: string[] = [];
    let read: Promise<void> | undefined;
    const write = runSessionWork(1, async () => {
      await tick();
      read = runSessionWork(1, async () => { log.push('read'); });
      log.push('write ends');
    });
    await write;
    await runSessionWork(1, async () => { log.push('resume'); });
    await read;
    expect(log).toEqual(['write ends', 'read', 'resume']);
  });
});
