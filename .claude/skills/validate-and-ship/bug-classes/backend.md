# Bug classes — Backend, SQLite and API contract

Part of the `validate-and-ship` review checklist. Services, repositories,
schema, HTTP decoding, uploads, process locks. Every entry shipped as a real
bug in this repo. Numbers are stable IDs cited from code comments and docs;
they are not an order and are never reused.

## 1. Silent limit clamping

Internal full-set reads using a paginated repo method whose limit gets clamped
(import commit processed only 200 of 201 rows). Internal reads use explicit
`ListAll*` methods.

Ranked search also needs the full candidate set before applying its response
limit. Transaction entry once searched only the first 2,000 payees
(#627). `TestPayeeSuggestionsSearchPastTheLegacyListLimit` and
`transaction-payee-lookup.spec.ts` exercise the late exact and near matches.
Import review and the import-rule editor kept reading the capped
`GET /api/v1/payees` after that fix, so Vendor 2000 showed as unknown
([#64](https://github.com/Rekenraam/rekenraam/issues/64)); grep every caller of
a capped list, not only the one a ticket names. They now use
`POST /api/v1/payees/suggestions/batch` and the ranked lookup
(`TestPayeeSuggestionBatchSearchesPastTheLegacyListLimit`,
`import-payee-lookup.spec.ts`). Reports still read the capped list
([#65](https://github.com/Rekenraam/rekenraam/issues/65)).

## 2. PATCH omission overwrites

Optional update fields must be pointer types end-to-end; a plain `bool` made
every rename silently disable auto-refresh.

Pointers alone are not enough: a service that fills the omitted field from an
earlier read overwrites what another request saved since, for seconds when a
provider call sits in between. Resolve "keep" in the write itself
(`COALESCE(?, column)`), and let the client send only what it changed
([#153](https://github.com/Rekenraam/rekenraam/issues/153),
`TestImportConnectionRotationKeepsSettingsSavedDuringItsProbe`,
`import-connection-stale-list.spec.ts`).

## 4. Split-transaction crash holes

A row and its idempotency marker written in different transactions (T-06, T-26
— both closed; the pattern recurs).

## 8. Error-envelope drift

New error codes not added to the OpenAPI enum; raw Go errors leaking to
clients.

## 10. Logging financial content

Forbidden at every level.

## 36. Canonical text CHECKs that inspect only a valid prefix

SQLite text `length` and `GLOB` stop at an embedded NUL, so a digit-only CHECK
admitted `1\0abc` and trailing NULs in every coefficient column (#192).
Canonical ASCII coefficient CHECKs also require `instr(value, char(0)) = 0`,
outside any zero allowance; this works across SQLite text encodings. Test
installed CHECKs through actual insertions, including embedded/trailing NULs,
signed boundaries and nullable amounts. Named regression:
`TestExactNumberColumnChecks`.

## 40. Checking a process lock without holding it through replacement

`CheckAvailable` releases its lock immediately; it cannot protect a later
restore from concurrent startup (#227). A destructive file replacement needs
ownership throughout the operation, and lock handoffs must preserve one
lock-file inode: unlinking after unlock can split contenders across different
files. #227 retains ownership and keeps the file in place.
`TestTwoProcessRestoreOwnsLockThroughoutReplacement` pauses before/after
replacement and refuses startup and another restore;
`TestTwoProcessLockHandoffsKeepOneFileIdentity` stages pre-opened contenders;
`TestRestoreCommandReleasesLockOnFailure` preserves error-path recovery.

## 41. Upload limits that silently return a prefix

`ParseMultipartForm`'s argument is a memory threshold, not a request limit,
and `LimitReader` alone silently truncates oversized files (#228). Bound the
entire request with `MaxBytesReader`, including unknown-length bodies and
multipart epilogues; check file size and read at most limit + 1 before
accepting. Remove multipart spill files on every path. Prove the exact
supported size works and one byte over an independently parseable prefix
refuses without durable changes. Both staging and CSV analysis must show the
translated size envelope. Named regressions:
`TestImportUploadFileSizeBoundary`, `TestImportUploadMultipartResourceLimits`,
`import-upload-limit.spec.ts`.

## 45. Filesystem paths treated as SQLite URI syntax

Concatenating `file:` with a path lets `#`, `?` and percent escapes select a
different file (#128, #239). Build file URIs with `db.SQLiteFileURL` before
adding query options, including template and auxiliary test connections.
Exercise unnamed subtests (`#00`) and punctuation in the temporary root;
assert migration, copy isolation and reopening the returned URL. Point
`GOTMPDIR` at that root as well as `TMPDIR`, `TMP` and `TEMP`, since
`t.TempDir` follows `GOTMPDIR`, and assert each fixture path lies under it.
Without both, a caller's `GOTMPDIR` moves the files out and the test fails
or passes without exercising the root ([#172](https://github.com/Rekenraam/rekenraam/issues/172)).
Pass the root through `filepath.Abs` and `filepath.EvalSymlinks` before
comparing: SQLite reports absolute paths with symlinks resolved. Named
regressions: `TestOpenEscapesFixturePaths`,
`TestTemplateAndFixturesEscapeTemporaryRoot`,
`TestFreshDatabaseHelpersEscapeTemporaryRoot`,
`TestRecoveryAndRestoreHelpersEscapeTemporaryRoot` and
`TestRestoreDrillMatchesSourceTrialBalance`.

## 56. Empty data bypassing a native parser negative control

Native text parsers may treat embedded NUL as end-of-input even when Go
strings and SQL bindings retain it. Transaction search rejects NUL before
quoting its literal FTS phrase (#355). Exercise parser refusals against a
**populated** index: an empty FTS table returned 200 without reaching the
failing parser. Named regression:
`TestNativeSQLiteAuditSearchRejectsNULBeforeFTS`.

## 58. Generated types mistaken for runtime schema evidence

OpenAPI 3.1 ignored `nullable: true`, setup omitted implemented-step enum
members, posting tags emitted null arrays, and spending disclosed stale role
aliases (#367–#369). Use explicit null unions, normalize empty response
collections, and check actual HTTP JSON against resolved schemas. The bounded
`scripts/audit-api-contract.py` audit now rejects the repaired #350/#370
discrepancies without exceptions. Generation alone cannot prove requiredness,
enum, status or nullability conformity.

## 59. Mutation journals bypassing display enrichment

Investment and reconciliation responses converted raw records directly, losing
account class, names, commodity codes and symbols (#370). Use the shared owner
for singles and a two-lookup batch for compound results. Compare real HTTP
mutation postings with canonical GETs, including journal-free/null results.
Inject display read failures after COMMIT and preserve the saved operation
exactly once. Internal import receipts need IDs, not display metadata; leave
their commit outcome independent from optional enrichment reads.

## 61. JSON decoder limits drifting from operations and EOF checks

A raw backup-policy decoder bypassed the 1 MiB cap and strictness (#375), and
the shared decoder mapped a trailing-whitespace size error to 400 (#374). Use
the shared required/optional readers, map size errors at both decode steps,
and document 413 only on operations that read capped JSON (#350). Preserve
multipart's distinct 50/51 MiB limits. Keep
`TestCappedJSONOperationsDeclare413`, `TestCappedJSONOperationRefusals`,
`TestJSONBodyLimitTrailingWhitespace`, `TestOptionalJSONBodyLimitBoundary` and
`TestBackupPolicyStrictJSONRefusals` green. Check exact limits and unknown
content lengths through real consumers, including no-write refusal.

## 66. A fresh connection per call hiding connection-lifetime state

Tests opened a new read-only pool per self-check, while the server keeps one
for its lifetime. SQLite 3.53.4's FTS5 `integrity_check` hook then reported a
false checksum mismatch on the reused reader after new searchable entries
(#403). Test helpers reuse a pool for a test's lifetime, as production does.
Lifetime tests need writes that change the state: a transaction without payee
or description leaves the FTS5 index unchanged. Keep
`TestSQLiteIntegrityOnAReusedReaderAfterSearchWrites` (with its canary) and
`TestRepeatedSelfCheckRunsPassAfterNewEntries` green.

## 82. A reference read before the owner's day is pinned

Current account, category, institution, commodity, payee and instrument
versions are selected on the owner's local day (#385), but only when the
context carries it; without one the SQL falls back to `date('now')`, SQLite's
UTC day. The register's account-class lookup (#598) ran before
`enrichRegisterPostings` pinned the day, so just after midnight in Amsterdam
a card created today was invisible and the register returned 500. The
statement rows' commodity lookup (#595) had the same gap. A service method
that makes reference reads pins the day once at its top with
`s.settings.referenceContext(ctx, s.now())` and passes that context to every
read; a helper pinning it for itself does not cover reads made before it.
An unpinned read uses SQLite's real UTC day, not the test's frozen Go clock,
so a test of this class freezes an instant derived from the real day, never a
hard-coded date: a fixed future instant stops exposing the fallback once the
calendar passes it (#601 review). It reads the real day once
(`testdb.RealUTCToday`, or `realUTCToday` in
`e2e/playwright/support/reference-date.ts`) and derives the instant and every
expected date from that reading (`testdb.UTCDayInstant`, `testdb.UTCDay`);
separate clock reads disagree when UTC midnight falls between them. Leave
headroom (owner day a week past the real day) so the gap the test relies on
survives a run that crosses midnight, and check that every case fails with
`referenceContext` disabled: an owner day before SQLite's day is visible to
an unpinned read, so such a case catches nothing without a later version. Named checks:
`TestAccountRegisterReadsTheCardCreatedJustAfterOwnerMidnight`,
`TestOwnerCurrentReferenceHTTPCreateListAndFutureExclusion`,
`TestPayeeSuggestionsUseTheOwnersCurrentDay`,
`TestCurrentReferenceReadsFollowOwnerDay`,
`TestCurrentReferenceSiblingsAndComposedReadsUseOwnerDay`,
`owner-current-reference.spec.ts`.

Gains snapshots also need the pin before their first reference read (#617).
Resolve it from the snapshot's saved zone at the captured instant and give
every reader the resulting context. `TestGainsSnapshotsUseTheOwnerDayForCapitalReturnLabels`
derives an Amsterdam midnight boundary from the real UTC day. It checks the
current holding label, valuation date and UTC cutoff in live and saved gains
and statements.

Home's category-label and currency-descriptor lookups ran with an unpinned
context even though the briefing pinned its own day (#606). Both lookups now
use the day pinned by the composition attempt.
`TestHomeEnrichmentUsesThePinnedOwnerDay` checks that Home uses the built-in
category key and currency display symbol effective just after owner-local
midnight in Amsterdam.

## 83. A second clock reading after the owner day is pinned

A write pinned the owner day for its reads with `referenceContext`, then
resolved "today" again with `OwnerTodayAt(ctx, …, s.now())` for date
validation and defaults (#566 review, PR #604). A request that crossed
midnight between the two readings accepted, or defaulted to, a date its own
reads treated as the future. An ordinary rename with no date then wrote and
returned a version dated the 16th, while a read pinned to the 15th still
returned the previous version, so the response disagreed with the day the
request was pinned to. Validate and default on the pinned
day (`pinnedOwnerDay(ctx)`), and keep `s.now()` only for instants such as
`recorded_at`. A test arms a clock that crosses midnight right before the
service call and asserts all three effects: a date of tomorrow is refused, an
omitted date defaults to the pinned day, and the response equals the read on
that day. A helper that resolves "today" reads its caller's day:
`pinnedOwnerDay` alone when every caller pins (`cleanLedgerAsOfAndStatus`,
whose ledger overview caller now pins first), or `referenceContext` then
`pinnedOwnerDay` when some caller does not (`AccountReconciliationAges`)
(#605). Named checks:
`TestAccountWritesUseThePinnedOwnerDay`,
`TestCategoryWritesUseThePinnedOwnerDay`,
`TestPayeeWritesUseThePinnedOwnerDay`,
`TestInstitutionWritesUseThePinnedOwnerDay`,
`TestInstrumentWritesUseThePinnedOwnerDay`,
`TestTransactionDefaultDateUsesThePinnedOwnerDay`,
`TestLedgerReadsDefaultAsOfToThePinnedOwnerDay`,
`TestReconciliationAgesJudgeOnTheCallersPinnedDay`,
`TestUndatedFXSourceSelectionUsesTheDayTheRunPinned`,
`TestUndatedFXCutoffUsesTheDayTheRunPinned`,
`TestFXRefreshDemandEligibilityUsesTheDayTheRunPinned` and
`TestFXCoverageUsesTheZoneTheWorkerReadAtEntry`. Resolving the day again
from a captured instant can reread the owner's zone (`OwnerTodayAt` or a
direct `BookOwnerTimeZone` read), so a zone change mid-run moves the day. The FX
refresh did this for source selection, demand eligibility and its
future-date cutoff, and the FX coverage worker for due dates and wakeups
(#605 review). A caller that also needs the zone, for example to schedule a
wakeup at the owner's midnight, takes day and zone from one read with
`referenceContextInZone`. When two checks guard one outcome, test each with
inputs the other accepts: a selection test whose fallback provider answers
with a future date passes on the cutoff alone. A zone-change test changes the
saved zone after the code under test read it (the worker test uses a trigger
on its run row); a pre-pinned context with the new zone already saved cannot
tell one zone read from two. With settings wired, `referenceContext` uses
`db.WithOwnerToday` to pin current reference selection and the live
valuation ceiling together.
`db.WithReferenceDate` changes reference selection alone. Call
`pinnedOwnerDay` with the operation context before applying such an override.
Live observation boundaries keep the supplied recording instant (#609,
`TestRateTableUsesThePinnedOwnerDay`). Blank pricing workspace diagnostics use
the same ceiling, and an explicit diagnostic date retains its meaning
(`TestPricingWorkspaceUsesThePinnedOwnerDay`). [#56](https://github.com/Rekenraam/rekenraam/issues/56) (transaction response
enrichment) and [#57](https://github.com/Rekenraam/rekenraam/issues/57) (other services' own zone reads) track the remaining
instances. Guard:
`TestOwnerTodayCallersHaveNoPinnedDay` fails when a function both pins and
calls `OwnerTodayAt`, and requires every other `OwnerTodayAt` caller to be
listed with why it has no pinned day to share. It scans one function at a
time, so a helper reached from a pinned caller still needs review.
A composed read pins before calling any child that could resolve the day
independently. Home pins once per composition attempt, so the briefing and
reconciliation agree across midnight and a retry after a book change can
take the new day (#606, `TestHomeWidgetsShareThePinnedOwnerDay`).

## 84. Date-shaped text mistaken for a calendar date in SQLite CHECKs

Shape checks admitted impossible dates into storage, where text comparisons
could place a version in the wrong effective window (#584). In a SQLite
CHECK, `date(col) IS NOT NULL` also admits overflow that SQLite normalizes,
and `date(col) = col` lets an unparseable input yield NULL and pass. Use
`CASE WHEN length(col) = 10 THEN date(col, '+0 days') END IS col`. The length
guard excludes special values such as `now`, and `IS` compares the result to
the full stored value while allowing SQL NULL for nullable columns.
`TestInstalledCalendarDateChecks` matches named calendar-date columns to the
inventory regardless of declared type or CHECK, then exercises each installed
calendar-date CHECK in UTF-8, UTF-16le and UTF-16be.
`TestPayeeVersionsRequireCalendarExactDates` exercises raw version writes,
`TestRecurringTemplateEndDateIsOptionalAndOrdered` covers a nullable date
with an ordering invariant, and `TestBudgetTargetsRequireRealMonthStarts`
covers the first-of-month rule (#635).

## 89. A NULL-valued SQL predicate composed under NOT

`categoryAccountPredicate` compared `json_extract(metadata_json,
'$.category.type') = account_class`. For an income or expense account without
category metadata that is NULL, not false. In a positive `WHERE` the two
behave alike, so every read was right; inside the eligibility guard's
`NOT (... OR (archived AND <predicate>) ...)` the whole condition became NULL
and the row was skipped, so archiving a plain expense account on its closing
day was no longer refused (#664, caught by the control case before release).
A predicate meant to be reused, or placed under `NOT`, `<>` or a `CASE`, must
be two-valued: compare with `IS`, or wrap with `COALESCE(..., 0)`. Give every
such guard a control row that the predicate does *not* match, alongside the
row it does. Named check:
`TestCategoryDisableDayAllowanceLeavesOtherContracts` (an archived ordinary
expense account refused on its closing day).

## 91. Overlapping writes ordered by whole-second timestamps

Refresh state guarded overlapping refreshes by comparing their attempt times,
stored as RFC 3339 whole seconds (Rekenraam/rekenraam#22 review). Two
refreshes started in the same second tied, so an older run's late failure
replaced a newer success and raised the Review count. Every item of one
backfill run shares its start time, so a strict comparison kept the first day
served. A stored time is a label, not an order: order concurrent writes by a
durable sequence (a run or row id assigned when the work starts) and let
writes within one sequential run win in write order. Test the same-second tie
and the many-writes-one-run case, not only well-separated times. Named checks:
`TestAttentionStatusKeepsAProviderSuccessAfterAFailure` and
`TestFXCoverageBackfillAdvancesSourceHealthToTheLastDayServed`.

## 101. Long read snapshots holding the single writer connection

Home opened its ledger snapshot on the single-connection writer pool, so a
transaction save had to wait for the full fold even though SQLite WAL supports
concurrent readers. Use the existing read-only pool for long read snapshots and
keep all inputs to the fold on one transaction.
`TestHomeLedgerFoldAllowsConcurrentTransactionSave` pauses an authenticated
Home read after its snapshot is established, saves and reads back a journal
through the API, then checks that the paused response keeps its balances and a
fresh one agrees with the ledger. Its writer-pool control waits for the save to
join the occupied connection's queue.
`TestHomeKeepsItsSnapshotThroughSeveralSaves` saves three times during one
paused read. A lookup that reads the whole history is a long read too: payee
suggestions rank by use and read it from the WAL reader
(`TestPayeeSuggestionsAllowConcurrentTransactionSave`, with the same
writer-pool control).

A page composed from several services' reads needs one snapshot for all of
them, not one per fold
([#162](https://github.com/Rekenraam/rekenraam/issues/162)): Home read each
summary on its own and retried when a change marker moved. `WithBookSnapshot`
gives a composed read a `*sql.DB` pinned to one read transaction, and the
service builds copies of its dependencies over it (`HomeService.readingFrom`).
`TestHomeSnapshotServicesReadOnlyTheSnapshot` walks the copies and fails on any
database handle that is not the snapshot. A reader that leaves rows, a prepared
statement or a transaction open keeps SQLite's WAL read mark after `ROLLBACK`.
Discarding the connection does not release it: `sqlite3_close_v2` leaves a
zombie that the late `Rows.Close` can no longer finalize, so the WAL can never
be truncated. The helper tracks every native rows and statement it hands out,
closes those still open before the rollback, and refuses later use
(`TestBookSnapshotReleasesTheWALWhenAReaderLeavesStatementsOpen` checks
`wal_checkpoint(TRUNCATE)` afterwards). The cleanup is deferred inside
`Conn.Raw`, so a panicking reader releases the WAL too
(`TestBookSnapshotReleasesTheWALWhenAReaderPanics`). A statement prepared in a
reader's transaction outlives the read in `database/sql`, and running its
finalized native statement crashes the process with SIGSEGV; the driver
wrapper checks the snapshot is live under the lock `finish` takes
(`TestBookSnapshotRefusesAStatementKeptPastTheRead`). Kept rows' column
metadata reads the same finalized statement, so it is guarded the same way
(`TestBookSnapshotKeptRowsAnswerColumnTypes`). `read` receives a context that
ends with the snapshot, so `database/sql` rolls back a nested transaction a
reader forgot to end instead of keeping its waiter goroutine alive
(`TestBookSnapshotEndsForgottenNestedTransactions`). A nested transaction must
begin with a context sharing that context's `Done` channel, the only proof Go
offers that it ends with the snapshot; anything else is refused, including
plain `Begin()` and `WithCancel(WithoutCancel(ctx))`, which keeps context
values but not cancellation, and a commit after the snapshot ended errors
(`TestBookSnapshotRefusesTransactionsOutsideItsContext`).

The Ledger overview and Net worth folds had the same pool contention.
`TestLedgerSnapshotsAllowConcurrentTransactionSave` covers Ledger overview,
Ledger account detail, point-in-time Net worth, the Net worth series, and the
Net worth card on Reports overview. It pauses each authenticated read after
its ledger snapshot is established and verifies that the save and journal
read-back finish before release. The paused fold keeps its original balances
and a fresh request sees the new journal. A writer-pool control for each
route verifies that the save queues until release.

The Reports and Planning overviews composed their cards the way Home once did,
one read after another, with Spending, Cashflow, budget and recurring on the
writer ([#180](https://github.com/Rekenraam/rekenraam/issues/180)). They now
read through `TransactionService.withBookSnapshot` and the shared
`snapshotViews` (`internal/app/book_snapshot_views.go`), which build the bound
service copies for Home too; a new composed page uses the same views rather
than a fresh copy of the rebinding. `TestReportsOverviewReadsEveryCardFromOneSnapshot`
and `TestPlanningOverviewReadsBudgetAndRecurringFromOneSnapshot` commit
between two cards through a context hook and expect both cards on the earlier
state; `TestSectionOverviewsAllowConcurrentTransactionSave` pauses each
authenticated overview between two cards on the WAL reader, with a writer-pool
control; `TestSectionOverviewSnapshotServicesReadOnlyTheSnapshot` walks the
bound services. Moving cards into a shared snapshot must not widen a failure:
pin the owner day before opening it, and let a snapshot that fails fail only
the cards that read from it, so a card with its own snapshot (Planning's
Forecast) still reads (`TestSectionOverviewSnapshotFailureStaysOnItsCards`).

The reconciliation-age facts read that Ledger overview, the Reconcile form's
account lookup, Home and Attention share stayed on the writer after the folds
moved ([#169](https://github.com/Rekenraam/rekenraam/issues/169)). A shared read reached through several callers
moves once, at the service that opens its snapshot.
`TestReconciliationAgeSnapshotAllowsConcurrentWrites` pauses each route once
the facts transaction has enumerated eligible accounts, then saves and reads
back a journal and finishes a reconciliation before release. The paused read
keeps *never reconciled* and a fresh request sees the new checkpoint; a
writer-pool control queues the save.

The Prices workspace (which Attention also reads) and the account register page
still opened their snapshots on the writer
([#171](https://github.com/Rekenraam/rekenraam/issues/171)). A service that
writes through one repository needs a second, read-only one for its snapshot:
`PricingService.SetSnapshotRepository` beside the ledger snapshot reader. Find
the remaining cases by searching for `ReadOnly: true` transactions and checking
which pool the runtime gives each repository; a short, bounded read may stay
when its pull request records why.
`TestPricingAndRegisterSnapshotsAllowConcurrentWrites` pauses each route after
the posting read that fixes its snapshot, and the register again at its
correction-chain read. A journal is then saved and read back before release.
The paused read keeps the old coverage, rate count, or register rows, and a
fresh request shows the new ones. A writer-pool control verifies that the save
queues.

Moving the snapshot is not enough when the read goes on to judge what it read.
The workspace first judged coverage with rate tables read after its snapshot
closed. A price boundary pinned by recording time does not exclude a later
void, so a paused read could show a pair as *missing* beside the quote it had
voided. Every read that annotates or judges the snapshot's rows belongs in the
same transaction. For pricing, `PricingRepository.WithReadSnapshot` binds the
rate-table reads to it.
`TestPricingReadsKeepTheirSnapshotAcrossAVoid` voids the quote while the
workspace and the price-impact preview are paused.

A repository bound to a transaction must read only through it. On a
single-connection pool, one fallback read on the pool waits forever for the
connection the snapshot holds. `WithReadSnapshot` therefore hands its callback
the narrow `PricingSnapshot` interface, whose methods all read through the
transaction, including the owner time-zone fallback.
`TestPricingReadSnapshotReadsOnlyThroughItsTransaction` runs them without a
boundary on a one-connection pool. A register page likewise reads running
balances and correction chains only for the postings it shows
(`TestRegisterStatementPageReadsNoBalancesOrChains`).

A copy through SQLite's online backup API is a long read too: it holds its
source connection from the first step to the last. The investment reports'
private input image was copied from the writer pool
([#161](https://github.com/Rekenraam/rekenraam/issues/161)), so a save waited
for the whole copy. `InvestmentRepository.SetSnapshotSource` gives the copy the
read-only pool. Search for `OnlineBackupSQLiteDatabase` callers as well as
`ReadOnly: true` transactions. A concurrent write makes the copy restart, so
assert that the report matches one committed state, not which one.
`TestInvestmentReportCaptureAllowsConcurrentTransactionSave` pauses each
report between native steps with pages still to copy (pausing after the copy
would miss the bug), saves and reads back a journal, then records a sale so
the gains figures move too (a cash journal cannot reach them). The report must
equal one committed state, and the no-write baseline is taken before release,
so a commit the report makes after its copy is caught. Its writer-pool control
queues the save. `TestInvestmentReportCaptureCancellationRemovesPrivateCopy` and
`TestInvestmentSavedRunsCaptureOnTheReader` cover cancellation and saved runs.

## 102. A join the planner drives from the whole book instead of the page's rows

An account register page took 1.3–2.0 s on the large book, almost all of it
the correction-chain read
([#174](https://github.com/Rekenraam/rekenraam/issues/174)). The recursive
step `transactions t JOIN down ON t.correction_of_transaction_id = down.id
WHERE t.book_id = ?` gave SQLite two equality lookups. It chose
`transactions_book_idx (book_id=?)` over the partial
`transactions_correction_idx`, so every chain member scanned the book. The
final join likewise scanned every current transaction version and then probed
the chain rows. The member-postings read that follows started from
`posting_versions_account_idx (account_id=?)` and filtered by member
afterwards, so it walked the register account's whole posting history (review
of [#176](https://github.com/Rekenraam/rekenraam/pull/176)). Adding an index
does not fix either: the indexes already existed. A unique column such as
`correction_of_operation_id` is safe because the planner always prefers a
unique lookup. A non-unique or partial index competes with `book_id` or
`account_id` and can lose.

A correlated subquery can hide the same cost. The reconciliation lock asked
`NOT EXISTS` of the checkpoint links for each posting, and SQLite found the
links by checkpoint, so every check walked all reconciled postings: 93 s at
10,000 of them, inside a write transaction
([#349](https://github.com/Rekenraam/rekenraam/issues/349)). When the set does
not depend on the row, write `NOT IN (SELECT ...)` without naming the outer
row, on a `NOT NULL` column (entry 89), and SQLite reads it once.
`TestCoveredPostingsAreReadOncePerStatement` fails when that read sits under a
`CORRELATED` step.

Start a page-sized read from the page's rows: `FROM down CROSS JOIN
transactions t ON ...` or `FROM json_each(?) member CROSS JOIN ...` fixes the
join order in SQLite (`instrument_splits.go` does the same). An `IN (SELECT
value FROM json_each(?))` filter does not: the planner may still drive from a
wider index. Pin the plan with a test: run `EXPLAIN QUERY PLAN` on every
statement of the read. Allow `SCAN` only of the requested IDs and the
recursive queues, and reject any `SEARCH` by `book_id` alone: an index walk of
the book passes a scan-only check (review of #176). Assert the lookup each
join should make, not only the last one.
`TestRegisterCorrectionChainsDescendByCorrectionIndex` does this for both
register chain statements. The large-book register ceiling
(500 ms; 11 ms measured) catches a book-wide walk at size, but not an
account-wide one: the large book spreads its postings over 3,020 accounts.
Small test books catch neither, since a scan of ten rows is free.

The same plan inside a correlated `EXISTS` runs once per transaction, so a page
costs the square of the book
([#338](https://github.com/Rekenraam/rekenraam/issues/338)): the transaction
list's account filter took 2.3 s and its category-type filter 45 s at 10,000
transactions, the spending report's account filter 1.2 s, a scoped export's
totals 2.4 s and the self-check's checkpoint read 4.1 s. `CROSS JOIN` alone did
not fix these. It sets the join order, but SQLite still has to choose an index
for `pv.journal_entry_id = je.id AND pv.account_id = ?`, rates both equally
without statistics, and took the account. Write `+pv.account_id = ?` as well,
also in an `EXISTS` with no join of its own; never `ANALYZE`, which makes plans
depend on each book's data. One bound account is an equality and several are
not, so check both. `TestPerTransactionClausesReadOnlyTheirOwnPostings` requires
every such lookup to go through its own entry or version; add a new clause
there.

A plain join over a set of items has the same choice to make, and costs items
times postings ([#385](https://github.com/Rekenraam/rekenraam/issues/385)):
`JOIN posting_versions pv ON pv.transaction_version_id = d.transaction_version_id
AND pv.commodity_id = d.cost_commodity_id` took `posting_versions_commodity_idx`,
so 1,000 disposals took 4.7 s and 1,000 imported dividends 6.6 s of every Home
load. When a join names the owning version, put a unary `+` on every other
indexed column of the same table. An `AUTOMATIC ... INDEX` step on
`posting_versions` is the same fault: SQLite read the whole table to build it.
`FROM page JOIN investment_operations o` lost its page too, and scanned every
operation; `page CROSS JOIN` keeps it. A correlated `SELECT MIN(id) ... WHERE
owner_id = i.id` with no index on `owner_id` is a bare `SEARCH alias` step in
the plan: it walks the table from the first row for every item. Look the row up
by an indexed column that identifies it as well. Grouping the whole table once
also ends the walk, but then every book pays for that scan, also one with no
such items (review of
[#390](https://github.com/Rekenraam/rekenraam/pull/390)).
`TestPerItemReadsUseOnlyTheirOwnPostings` pins these; add a new per-item read
there.

## 104. A failed row read passing for a complete one

`rows.Next()` returns false at the end and on an error, and on an error it
closes the rows itself, so a later `rows.Close()` returns nil. Eight loops
checked only `Close`
([#269](https://github.com/Rekenraam/rekenraam/issues/269)). A budget month
whose third target could not be read came back with two targets and no error.
The other loops reported the error only by accident: a sorted query reads
everything before its first row, and the driver runs that first step inside
`QueryContext` (v1.14.53 does, v1.14.50 did not).

In a write transaction it is worse. SQLite can roll the whole transaction back
on an out-of-memory or I/O error, after which the next write commits alone.

Check `rows.Err()` after every loop and every single-row `Next`, before the
rows are used or the variable is reused; `errors.Join(rows.Err(),
rows.Close())` does both. `TestEveryRowReadChecksItsError` enforces it for all
backend code outside tests. To test a read that fails partway, hide its table
behind a temporary view that raises an error on one row, and assert that
earlier rows arrived, as `TestBudgetSnapshotReportsATargetReadThatFailsPartway`
does: a sorted query fails before its first row and never reaches the loop.
For a sorted query, fail the read in the driver instead, with
`openWithRowReadFault`. `TestDisposalReportsALotReadThatFailsPartway` stops the
FIFO, LIFO and average-cost lot reads after two of three lots. Checking only
`Close`, each sale commits, and average cost books a basis of 116.67 instead of
124.44.

## 112. A unique index narrower than the lookup in front of it

A find-or-create reads by one key, finds nothing and inserts, but the unique
index covers fewer columns, so the insert is refused. `ensurePriceSeriesTx`
looked a price series up by pair, source, quote type, basis, market and
provider ID, and the index covered only source and provider ID
([#374](https://github.com/Rekenraam/rekenraam/issues/374)). It worked for FX,
whose IDs contain the pair. Quote refreshes store the provider's own ID, so one
coin in two currencies, one symbol on two exchanges, or two swapped IDs after
their correction failed on every refresh, and the swapped ones kept the wrong
prices in valuations.

Give the index the columns of the lookup, with the same treatment of NULL. An ID
that another party assigns is unique only in that party's terms: ask what it
leaves out, such as currency, exchange or the local record. Test the
find-or-create with two records that differ in one key column at a time, as
`TestPriceSeriesPairKeyMigration` does, and through the real caller
(`TestQuoteRefreshPricesOneCoinInTwoCurrencies`,
`TestQuoteRefreshPricesBothCoinsAfterSwappedIDsAreCorrected`).

## 114. A caller-supplied field used as proof of origin

A bulk command picked its rows by a marker that its own producer writes but that
the public API accepts as well. Withdrawing the prices of a replaced provider ID
took every `quote:` observation ID for a refreshed quote, so it also voided a
price added through `POST /api/v1/pricing/prices` with such an ID
([#379](https://github.com/Rekenraam/rekenraam/issues/379)). Source, provider IDs
and flags are all input. The audit event is not: select on its operation, with
the producer and the reader sharing one constant
(`QuoteRefreshStoreOperation`). The tests hid it by adding their "refreshed"
prices through the API. Seed them through the producer, and put a caller's row
that carries every marker beside them
(`TestReplacedIDPricesLeaveEveryOtherPriceAlone`,
`TestReplacedIDPrices_ListedReportedAndVoidedOverHTTP`).
