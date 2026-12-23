/**
 * One queue per reconciliation session. Every request that changes a session,
 * and every read that replaces its cached copy or opens it, runs here with its
 * cache updates, one after the other. Overlapping ones go wrong in both
 * directions: a session read during a write opens with the selection the write
 * replaces and Finish enabled, and a read answered after a later write puts
 * the older selection back.
 *
 * The queue is kept outside the session view, the open-session list and the
 * page, because leaving them does not stop a request.
 */
const lastInQueue = new Map<number, Promise<void>>();

/**
 * Runs `work` once the session's earlier work has settled, or at once when
 * there is none. Work must not await other queued work of the same session.
 * It can start late, so it checks then whether it is still wanted.
 */
export function runSessionWork<T>(sessionID: number, work: () => Promise<T>): Promise<T> {
  const earlier = lastInQueue.get(sessionID);
  const { promise: settled, resolve } = Promise.withResolvers<void>();
  lastInQueue.set(sessionID, settled);
  const running = earlier === undefined ? work() : earlier.then(work);
  const done = () => {
    if (lastInQueue.get(sessionID) === settled) lastInQueue.delete(sessionID);
    resolve();
  };
  running.then(done, done);
  return running;
}
