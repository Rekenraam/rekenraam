# Bug classes — Imports, providers and background work

Part of the `validate-and-ship` review checklist. Import pipeline, provider
adapters, work queue, FX refresh. Every entry shipped as a real bug in this
repo. Numbers are stable IDs cited from code comments and docs; they are not
an order and are never reused.

## 5. Cursor boundaries

`<=` vs `<`, resume token vs incremental boundary (see `background-work`).

## 21. Order side mistaken for provider event type

BUY/SELL does not establish an ordinary execution. Preserve the provider fill
taxonomy and require explicit TRADE before native import, generic cash
fallback or source correction. Unknown/missing types fail closed. Order
lifecycle status cannot cancel an execution and must not create economic
revisions. Named regressions: `TestImportUnsupportedFillCannotPost`,
`TestUnsupportedSaleFillCannotUseCashFallback`,
`TestUnsupportedFillCannotCorrectAcceptedBuyOrSale`.

## 46. Missing defaults silently discarding known financial attribution

Trading 212's dividend writer used to fall back to ordinary cash when an
income default was absent, losing a payer already resolved (#242). Route known
dividends through explicit owner review and the named writer. Missing
gross/tax stays pending beside unrelated valid rows; cash does not prove gross
or zero tax. Historical repair must retain the same payment/source identity,
pin its current version inside the writer, and preserve unchanged
reconciliation. Test late identity failure, setup cleanup/retry and dedupe
after native owner correction. Named evidence:
`TestTrading212DividendOwnerReviewRetainsKnownPayerWithoutDefaults`,
`TestImportedDividendRepairKeepsTransactionCashSourceAndNativeCorrections`,
`TestImportedDividendRepairWriterPinsVersionAndSourceEligibility`.

## 50. Continuation deduplicated against itself

An FX continuation enqueued its identical successor before completing, so
active deduplication returned the running item and completion lost the
remaining horizon (#314). Complete and enqueue atomically, with lease fencing
and rollback; exercise more than two chunks
(`TestFXCoverageWorkerFinishesEveryContinuationChunk`). #315 also fixes
starvation at missing publication dates: persist scan progress separately from
observations, retry failed dates independently, count every attempt against
the budget, and test fresh posting demand while a cursor is queued
(`TestFXCoverageFreshDemandRevisitsLatePublicationAndEarlierDates`).

## 75. A loaded empty demand treated as uninitialized

nil is the FX triangulation fallback's signal to query demand, so an empty
repository result must remain a non-nil loaded set (#466). Count actual demand
reads across failed derivations, including an empty book. Capture the owner
day at run start and pass that context through demand and target selection;
midnight must not change the selected currency versions mid-run. Named checks:
`TestFXRefreshEmptyDemandIsReadOnceAcrossTriangulationAttempts` and
`TestFXRefreshDemandUsesOwnerDayCapturedAtRunStart`.

## 76. Completing future demand before it becomes due

A zero-work sweep must atomically retain an owner-date wakeup (#471), with no
provider attempts or early latest fetch from manual/scheduled refresh. Test
the real outbox and worker through database reopen, local midnight/DST,
cancellation and replacement, repeated sweeps and new current demand while
waiting. Include successor-publication rollback, other-currency chunk
exhaustion and the eight-attempt provider retry cap (`TestFXFutureDemand*`).

## 100. A long write bound to the request that started it

An import commit ran inside its HTTP request, on the request's context (#154).
A client that went away (closed tab, sleeping phone, proxy timeout) cancelled
it midway and left the batch partly committed but still `previewing`; a passed
`WriteTimeout` let it finish and lost the response, so the owner saw a network
error over committed rows. A write whose length grows with the owner's data
runs as durable work: the request records what was reviewed and enqueues one
run in one transaction, the worker renews its lease with its progress, and the
outcome is stored where any tab reads it. Check a run is unique while active,
resumes from what is not yet committed after a lost lease or crash, and that
edits to its reviewed inputs are refused while it runs, including any other
workflow that posts one of its rows or settles its batch (the Dividends
review did). A batch-wide check runs once, at acceptance, and refuses only
what the owner could see then; the worker does not repeat it. What changes
after acceptance (a checkpoint reconciled, a payee renamed) fails or holds
only the rows it affects through their own writers, never the whole run. The
run's last step
(the batch transition) commits with its stored result, or an interruption
between them leaves a committed batch that the next attempt refuses as not
open; counts come from durable row state, not from the attempt's memory. A
keyed start's fingerprint names the concrete path, and its answer can be
rebuilt from the run when the stored one is missing; both replays repeat the
first answer's `Location`. Named checks:
`TestImportCommitHTTPClientThatDisconnectsAfterStartingStillCommitsEveryRow`,
`TestImportCommitHTTPResponseDeadlineShorterThanTheCommitKeepsTheOutcome`,
`TestImportCommitRunResumesAfterAWorkerCrash`,
`TestImportCommitRunStopsWhenItsLeaseIsLost`,
`TestImportCommitRunInterruptedAtItsFinalWriteKeepsTheOutcome`,
`TestImportMatchResumedCommitCountsTheRowsAnEarlierAttemptLinked`,
`TestImportCommitHTTPKeyReusedOnAnotherBatchIsRefused`,
`TestImportCommitHTTPRetryAfterAnUnstoredStartRecoversTheSameRun`,
`TestImportCommitRunRefusesADividendReviewUntilItFinishes`,
`TestImportCommitRunHoldsOnlyTheCSVDividendACheckpointCoversAfterTheStart`,
`TestImportCommitRunFailsOnlyTheCSVDividendWhosePayeeChangedAfterTheStart`.

## 106. A fallback loop that reports its last failure

An FX refresh tries every active source for one rate and kept only the last
error ([#270](https://github.com/Rekenraam/rekenraam/issues/270)). Sources
are tried in name order, so on a new installation the prices-only Yahoo
Finance came last and every failure read "market data provider is unavailable:
yahoo_finance", including a failed save. A loop over alternatives must keep
the reason that explains the failure, not the most recent one: rank the
reasons (`clearerFXFailure`), with an ordinary refusal (no rate for that date,
a rate dated tomorrow) below anything that went wrong (a malformed date), or the first refusal hides a later outage or failed save. Skip alternatives
that could never have answered, and carry the first attempt's reason into the
error of the next strategy. Test with the seeded sources active: a fixture
that disables the others hides this. A reason that becomes visible must not
repeat provider response text, and decoder errors quote what they reject.
Named checks: `TestFXRefreshReportsTheReasonThatExplainsTheFailure`,
`TestFXRefreshOrdinaryRefusalDoesNotHideALaterFailure`,
`TestFXRefreshKeepsAFailedLegSaveOverALaterMissingRate` and
`TestFXAdapterErrorsDoNotRepeatResponseText`.

## 107. A provider fixture written from the adapter

The Frankfurter adapter read one object with a `rates` map while the live v2
API sends a list with one entry per quote, so every request failed
([#317](https://github.com/Rekenraam/rekenraam/issues/317)). Every test
passed, because each body was written by hand in the shape the adapter
expected, in the service tests too. A fixture for a provider's response is
captured from the live provider, with its date noted beside it, and covers its
refusals (status and body) and its empty answer as well as a success. When the
shape changes, change every stub that imitates that provider. An adapter that
could not be checked against the live provider says so in its pull request.

The Trading 212 fakes did the same with an address
([PR 336](https://github.com/Rekenraam/rekenraam/pull/336) review). The
documented `nextPagePath` repeats the `/api/v0` of the base URL; every fake left
it out and ran without that base path, so nothing showed that page 2 was asked
for at `/api/v0/api/v0/…`. Give a fake the provider's real base path and
documented example values, and let it answer 404 to any other address.
Named checks: `TestFrankfurterProviderParsesLiveResponses`,
`TestFrankfurterProviderClassifiesRefusals` and
`TestFetchFollowsTheDocumentedNextPagePath`.

## 108. A woken worker that stops before its queue is empty

The Trading 212 fetch worker claimed at most four items per run
([#309](https://github.com/Rekenraam/rekenraam/issues/309)). One fetch is three
items and the wake channel holds one signal, so a few scheduled refreshes left
a backlog, the owner's *Import* spent its wake on that backlog, and the
download waited up to a minute with nothing logged. It showed only as a flaky
browser test, because it needs other due work in the same book. A wake says
that something is due, not how much: claim until nothing is due, or signal
again when stopping early. Test with more due items than one run used to
claim, through a worker that is already running and idle, so the wake is what
starts the work.

Before removing a cap, look for what it was hiding. A continuation is due at
once, so without the cap a provider whose pages repeat was downloaded and
staged without pause ([#326](https://github.com/Rekenraam/rekenraam/issues/326));
the download now fails with `ErrPageLoop`. The first fix still counted a chunk
that was throttled throughout as progress, and each continuation started with a
fresh attempt count. List every way an item can queue its successor, and check
that each one is bounded. Named checks:
`TestStartOnlineImport_WakeReachesAnImportBehindScheduledRefreshes`,
`TestTrading212FetchFailsWhenProviderPagesRepeat`,
`TestTrading212FetchThrottledForAWholeChunkBacksOff`,
`TestTrading212FetchFailsWhenHistoryNeverEnds` and
`TestTrading212FetchChunkAndItsFollowUpAreRecordedTogether`.

## 110. A download that is larger than the provider's rate limit

The Trading 212 fetcher read up to 50 pages in one call, while the provider
allows 20 requests a minute
([#333](https://github.com/Rekenraam/rekenraam/issues/333)). It looked only for
`Retry-After`, which the provider does not document. A 429 without it failed the
call and dropped the pages already read, so every attempt met the same limit at
the same page and an account with more than about 400 rows of one kind could not
be imported. With the header it waited inside the work item and held up every
other import. The tests missed it because their provider refused one request and
then had no limit. Compare the size of one call with the published limit, keep
what was read, and queue the rest for the time the provider gives. Test with a
fake that counts requests against the real limit and sends only the documented
headers. Named checks:
`TestTrading212FetchFinishesAHistoryLongerThanTheRateLimit`,
`TestTrading212FetchThrottledDoesNotHoldUpAnotherImport`,
`TestTrading212FetchCancelledWhileThrottledStopsAsking`,
`TestTrading212FetchResumesWhenTheProviderAllowsIt`,
`TestTrading212FetchIsNotDueBeforeTheProviderAllowsIt`,
`TestFetchRateLimitedPartwayKeepsThePagesRead` and `TestRetryDelay`.

## 113. A download stored under a setting changed while it ran

A worker reads a setting, downloads outside the write transaction and stores the
answer without reading the setting again. The quote refresh fetched with the
instrument's provider ID; when the owner corrected a wrong ID during the
download, the wrong instrument's price was stored after the correction and
valued the holding, with source health ok
([#379](https://github.com/Rekenraam/rekenraam/issues/379)). The download
belongs outside the transaction, so check inside it that what the answer was
fetched with is still current, and let the retry fetch again. Read the setting
through one owner for the fetch and the check (`quoteProviderID`), or a trimmed
and an untrimmed copy of the same ID never match. Moving that read from Go to
SQL changed its meaning: of a repeated JSON name Go and the browser use the last
value and `json_extract` the first, so stored records fetched another coin
(`TestQuoteRefreshUsesTheLastOfRepeatedIdentifiers`). Test it by changing
the setting from inside the stub provider's handler:
`TestQuoteRefreshDoesNotStoreAnIDReplacedDuringTheDownload`.
`fetchSplitEvents` also reads its target again; the dividend fetch does not yet
([#386](https://github.com/Rekenraam/rekenraam/issues/386)).
