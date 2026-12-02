/**
 * POST endpoints that only read. They use POST because their input does not
 * fit a URL, and the shell's write middleware must not refresh caches after
 * them: the batched payee lookup's own queries live under the payee key the
 * middleware invalidates, so every answer re-asked every name
 * (https://github.com/Rekenraam/rekenraam/issues/64, PR 112 review).
 */
const READ_ONLY_POSTS = new Set(['/api/v1/payees/suggestions/batch']);

/** Whether a successful request to `path` changed server state. */
export function isAPIWrite(method: string, path: string): boolean {
  if (['GET', 'HEAD', 'OPTIONS'].includes(method)) return false;
  return !(method === 'POST' && READ_ONLY_POSTS.has(path));
}
