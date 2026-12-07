/**
 * POST operations that only read, as OpenAPI path templates. They use POST
 * because their input does not fit a URL, and the shell's write middleware
 * must not refresh caches after them: the batched payee lookup's own queries
 * live under the payee key the middleware invalidates, so every answer
 * re-asked every name (https://github.com/Rekenraam/rekenraam/issues/64), and
 * every other preview cost a round of refetches
 * (https://github.com/Rekenraam/rekenraam/issues/113).
 *
 * The spec marks each of these `x-read-only: true`.
 * `TestReadOnlyPostsMatchTheFrontendExemptions` (backend/internal/api) keeps
 * this list equal to the marked set: mark an operation in the spec, then add
 * it here. Keep the entries as plain string literals: the test reads them
 * from this file.
 */
export const READ_ONLY_POSTS = [
  '/api/v1/imports/analyze',
  '/api/v1/imports/{batch_id}/preview-commit',
  '/api/v1/imports/{batch_id}/rows/{row_id}/correct-buy/reconciliation-impact',
  '/api/v1/imports/{batch_id}/rows/{row_id}/correct-sale/reconciliation-impact',
  '/api/v1/imports/{batch_id}/rows/{row_id}/review-dividend/reconciliation-impact',
  '/api/v1/investments/buy/reconciliation-impact',
  '/api/v1/investments/cash-and-stock-mergers/preview',
  '/api/v1/investments/cash-in-lieu/preview',
  '/api/v1/investments/dividend/reconciliation-impact',
  '/api/v1/investments/operations/{operation_id}/replace-split/preview',
  '/api/v1/investments/operations/{operation_id}/reverse-split/reconciliation-impact',
  '/api/v1/investments/payment-in-lieu/reconciliation-impact',
  '/api/v1/investments/reinvested-dividend/reconciliation-impact',
  '/api/v1/investments/return-of-capital/preview',
  '/api/v1/investments/sell/preview',
  '/api/v1/investments/sell/reconciliation-impact',
  '/api/v1/investments/share-exchanges/preview',
  '/api/v1/investments/short-cover/preview',
  '/api/v1/investments/short-cover/reconciliation-impact',
  '/api/v1/investments/short-sale/reconciliation-impact',
  '/api/v1/investments/spin-offs/preview',
  '/api/v1/investments/splits/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-basis-resolution/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-buy/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-cash-and-stock-merger/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-cash-in-lieu/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-dividend/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-payment-in-lieu/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-reinvested-dividend/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-return-of-capital/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-sale/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-share-exchange/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-short-cover/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-short-sale/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-spin-off/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-split/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-transfer-in/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/replace-transfer-out/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-transfer/preview',
  '/api/v1/investments/transactions/{transaction_id}/replace-write-off/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/resolve-basis/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-basis-resolution/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-buy/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-cash-and-stock-merger/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-cash-in-lieu/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-dividend/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-payment-in-lieu/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-reinvested-dividend/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-return-of-capital/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-sale/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-share-exchange/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-short-cover/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-short-sale/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-spin-off/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-split/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-transfer/reconciliation-impact',
  '/api/v1/investments/transactions/{transaction_id}/reverse-write-off/reconciliation-impact',
  '/api/v1/investments/transfers/external/in/reconciliation-impact',
  '/api/v1/investments/transfers/external/out/preview',
  '/api/v1/investments/transfers/external/out/reconciliation-impact',
  '/api/v1/investments/transfers/internal/preview',
  '/api/v1/investments/transfers/internal/reconciliation-impact',
  '/api/v1/investments/write-off/preview',
  '/api/v1/investments/write-off/reconciliation-impact',
  '/api/v1/payees/suggestions/batch',
  '/api/v1/recurring/preview',
  '/api/v1/transactions/reconciliation-impact',
  '/api/v1/transactions/{transaction_id}/reconciliation-impact',
] as const;

const readOnlyPatterns = READ_ONLY_POSTS.map(templatePattern);

/** A path template as an exact matcher: each `{param}` is one non-empty segment. */
function templatePattern(template: string): RegExp {
  const segments = template
    .split('/')
    .map((segment) => (/^\{[^/{}]+\}$/.test(segment) ? '[^/]+' : segment.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
  return new RegExp(`^${segments.join('/')}$`);
}

/** Whether a successful request to `path` changed server state. */
export function isAPIWrite(method: string, path: string): boolean {
  if (['GET', 'HEAD', 'OPTIONS'].includes(method)) return false;
  return !(method === 'POST' && readOnlyPatterns.some((pattern) => pattern.test(path)));
}
