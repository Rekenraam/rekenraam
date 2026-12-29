# Bug classes — Ledger, reconciliation, dates and pricing

Part of the `validate-and-ship` review checklist. Postings, checkpoints,
drafts, dated reference records, owner-local dates, FX exposure. Every entry
shipped as a real bug in this repo. Numbers are stable IDs cited from code
comments and docs; they are not an order and are never reused.

## 7. Reconciliation guard bypass

Any new mutation path over postings must be guarded (see `ledger-invariants`).

## 12. Creation dates masquerading as financial facts

Stamping a record's `effective_from`/`opened_on` with "today" makes every
earlier posting fail, so installing the app now and importing years of history
breaks. Shipped three times: commodities (T-42), user-created categories
(T-43), import-created holding accounts (T-44), each fixed by opening the
record at the genesis date `0001-01-01`. Ask of any new dated container: is
this date a real financial fact (account `opened_on` — keep it, it should
reject earlier postings) or app bookkeeping (everything above — genesis)?

## 15. Producer drafts mistaken for posted ledger changes

R9 generation initially inherited a create/edit reconciliation guard that
checked dates without checking draft status (T-78). A test that creates the
draft before reconciling cannot catch this: create and edit a producer draft
after a checkpoint exists, prove no invalidation, then prove posting still
requires its override. Draft-edit preview is not a promotion preview. Also
test discard through the existing DELETE route: producer occurrence identity,
its audit, and deletion must commit or roll back together (T-77).

## 27. A self-check that reports damage on healthy books

`checkpoint_integrity` summed only the postings a session cleared, ignoring
the starting balance it carried from the previous checkpoint, so every second
reconciliation failed; and it called a snapshot posting superseded whenever
its transaction gained a version, so an unguarded description edit failed it
too. A diagnostic is only trusted if it passes on the ordinary workflows: test
each new check over chained and non-financially-edited data, and keep a
damaged-data case beside it. Judge staleness by financial facts and position,
never by version identity. Named regressions:
`TestCheckpointIntegrityPassesAcrossChainedReconciliations`,
`TestCheckpointIntegrityIgnoresNonFinancialEdits`,
`TestCheckpointIntegrityStillFlagsChangedReconciledFacts`.

## 39. Browser “today” and refreshes rewriting working copies

Financial defaults come from session `owner_today` (#101), including report
years, investment discovery and provider-assignment dates. Search the whole
frontend for private current-date helpers. Editable initializer effects must
not track the shared date. Keep dialogs outside loading branches and retain
their opening snapshot, so a refreshed workspace date cannot remount them and
discard selected dates/amounts. Check an opposite-midnight browser, year
rollover and refresh followed by reopening; see `owner-local-dates.spec.ts`
and `owner-local-date-contract.spec.ts`. A valuation's date must also
constrain holding events: current lot state can include recorded future buys,
sales or covers. Omitting a gains date must match explicit owner-local today.
Named regressions: `TestDatedValuationDefaultExcludesFutureInvestmentEvents`,
`TestInvestmentGainsDefaultTodayKeepsFutureSaleOutOfValuation`. The backend
has the same trap: grep `UTC().Format(time.DateOnly)` and bound/default
owner-entered dates through `SettingsService.OwnerTodayAt` (#339,
`TestOwnerEnteredDatesFollowOwnerDay`). Current reference reads must use that
owner day too (#385): pass the application's reference-date context before
repository transactions, preserve explicit historical dates, and date schema
guards by source effective date. The UTC current-version views can hide a
valid owner-today write or expose tomorrow's version. Keep
`TestCurrentReference*`,
`TestReferenceDateRefreshesPreferencesWithoutLeakingAcrossOperations`,
`TestReferenceDateBaselineGuardsUseSourceDates`,
`TestOwnerCurrentReferenceHTTPCreateListAndFutureExclusion` and
`owner-current-reference.spec.ts` green. Carry the authenticated owner into
blank transaction and ledger-read defaults too (#343); undated FX source
assignments use the owner's day at refresh start
(`TestBlankTransactionAndLedgerDatesFollowOwnerDay`,
`TestUndatedFXRefreshSelectsAssignmentsOnOwnerDay`).

## 74. Account defaults mistaken for currencies actually held

A multi-currency account can hold a posted currency with no default or price
series (#464). Current Pricing/attention discovery streams exact posted
balances per account/currency at the selected date; closed nonzero balances
still count, while exact zero, drafts, voids, deleted and superseded versions
do not add exposure. Compare the real reporting consumer and manual-rate
recovery; counts are not a certificate of historical or reporting-currency
coverage. Named checks: `TestPricingPostedCurrency*` and `attention.spec.ts`.

## 81. A raw debit-positive balance in a class-normalized field

`BalanceQuantity.normal_quantity_value` is the account's normal sign:
liability, equity and income balances are negated, so a card owing 500 reads
500. The account register built its running balance with the raw value, and
its screen trusted the field, so a card owing 500 showed −500 in the danger
colour beside the Ledger screens' 500 (#598). An account-scoped balance gets
its normal value from `normalBalanceValue` (`app/ledger.go`) with the
account's class, and a row shown beside it (a statement balance) uses the same
field. Net, expense and valuation totals may keep the raw value. Reconciliation
normalizes session totals, candidate and selected postings, and checkpoint
responses on the server. The start form converts account-normal input to the
API's debit-positive sign (#600). Named checks:
`TestRegisterLiabilityBalancesAreClassNormalized`,
`TestReconciliationBalanceQuantitiesUseAccountNormalSign`,
`register-statements.test.ts` (`registerBalanceView`), and
`statement-balance.test.ts`.

## 87. An archive check applied to an assignment the record already has

Archiving a tag made every transaction carrying it fail to save with 409,
even for a description-only edit, and the editor could not show or clear the
hidden archived tag (#650). Validation checked every restated tag against the
active list, and the writer deleted and reinserted the assignments, so the
active-tag insert triggers fired on rows that were only being kept. Import rule
updates and the imported-dividend repair inherited the same check; the rule's
category and payee kept it until [#72](https://github.com/Rekenraam/rekenraam/issues/72), and the rules screen named
targets from the active catalogs, so a retired one showed as a bare ID or not
at all until [#74](https://github.com/Rekenraam/rekenraam/issues/74) (rules now carry each target's name and state). Judge kept
against the stored set read inside the write transaction: a rule update that
read the rule first wrote back an archived payee a concurrent update had just
cleared (PR 116 review, `TestImportRules_ConcurrentEditCannotReattachAClearedTarget`; item 3). Archiving
reference data stops *new* use: a restated record keeps what it already
carries (transaction tags by transaction, posting tags by kept line key), and
only a fresh assignment must name an active record. A writer that replaces a
set by delete-and-reinsert turns every kept row into a fresh insert for its
triggers; diff instead. A form that filters a record's archived assignment
out "because it would be fresh" silently removes it from the saved record: the
recurring template editor did that until #656, so a form's notion of fresh must
match the server's (only a new record is). Resolve assignments by ID, never from
the capped catalog, which archived rows can crowd (#657, item 1), and in
batches no larger than the lookup accepts: a record can carry more tags than one
request may name, and one refused lookup hid every tag control. The editor
names an assigned category or account from the posting read, which carries
`account_status` ([#83](https://github.com/Rekenraam/rekenraam/issues/83)): a split line on an archived account read
from the active catalog was not an account at all, so a description-only edit
dropped its posting day. Classify a held line by its posting, and give it its
own option on that line only. The editor's catalogs are cached and can be
older than the transaction read, so a closed or archived status on the posting
wins over a catalog that still lists the account active, for its label and for
every choice list, including a default such as a new transfer fee's Bank fees
category ("a cached catalog that still lists a retired category and
account active" in `transaction-held-references.spec.ts`). The
archived-account template pause (#283) is the same shape. A transaction's
payee is a snapshot as well as a link: before [#66](https://github.com/Rekenraam/rekenraam/issues/66) an edit restating it was
refused after archive and rewrote the recorded name after a rename, and a
name-only edit repeating the recorded name unlinked it or moved it to an
active namesake. The kept assignment is the server's stored link, compared by
ID or by the normalized recorded name, and keeps the exact recorded spelling.
Keeping a name while unlinking needs its own explicit signal (`payee_id:
null`), never an inferred one, and the reverse holds too: nothing may infer a
link the owner did not choose. The PR #111 review found three such paths: the
editor linked an active namesake when the owner retyped the recorded name in
other capitals or edited the text after *Unlink payee*, an unrelated save or a
draft promotion matched stored free text again, and the dividend repair judged
a staged copy of the original's archived payee as a fresh link. Restating
stored free text sends or sets the unlink signal; a write that keeps the
original's payee does not validate a staged one. Payees left this class with
[#185](https://github.com/Rekenraam/rekenraam/issues/185): they have no archive, so
no archive check can refuse a restated link or skip a rule.
Dropping a state must not drop the *in effect on the owner's day* check it
was joined to (`TestImportRules_SkipPayeeNotYetInEffect`, PR 215 review). A corrected or
reversed transaction whose payee had been archived was the last copy
([#110](https://github.com/Rekenraam/rekenraam/issues/110)). What stays for a
payee is the recorded name. Before adding an archive to reference data, count
the operations that restate it. A recurring template kept its tags but not its
accounts and categories until [#79](https://github.com/Rekenraam/rekenraam/issues/79): kept means the
stored line's own key and account, so a swap, an added line or a missing key is
a new choice. An editor restates every field, so `enabled: true` is a new enable
only when the stored template is paused. A category still accepts its disable
day: a test that retires and edits on one day passes without the fix. Do not add
read-only fields to an object the client sends back; the strict decoder then
refuses a plain read-and-resend (`posting_accounts` stands beside `postings`).
Allow postings off leaves the status `active`: a screen that tests only closed
or archived names nothing and offers a form that refuses the save.
The open sibling is archived tags on a
correction ([#73](https://github.com/Rekenraam/rekenraam/issues/73)). Named checks: `TestArchivedTagAssignmentsSurviveEdits`,
`TestTransactionEditKeepsItsPayeeSnapshot`, `TestDraftPromotionKeepsItsPayeeSnapshot`,
`TestImportedDividendRepairKeepsItsPayeeSnapshot`, `TestDraftPromotionKeepsAFreeTextPayeeUnlinked`,
`TestImportedDividendRepairIgnoresThePayeeInTheResolution`, `payee-matching.test.ts`,
`transaction-payee-retention.spec.ts`, `TestReverseSaleLinkedToAPayeePreviewsAndCommits`,
`TestImportRules_ArchivedCategorySurvivesRuleEdits`,
`TestImportRules_ArchivedTagSurvivesRuleEdits`,
`TestImportedDividendRepairKeepsArchivedTagAssignments`,
`TestRecurringTemplateKeepsArchivedTagUntilRemoved`,
`TestRecurringTemplateKeepsRetiredTargetsOnUnrelatedEdits`,
`TestRecurringTemplateRefusesARetiredTargetAsANewChoice`,
`TestRecurringTemplateAPIKeepsAndNamesRetiredTargets`,
`TestTagListByIDResolvesAssignmentsPastTheCatalogLimit`,
`tags.test.ts` (`getTagsByID`), `transaction-archived-tags.spec.ts` (201 tags
and a long archived line tag at 320 px), `recurring.spec.ts`,
`TestPostingsCarryTheirAccountsCurrentStatus`, `held-references.test.ts`,
`transaction-held-references.spec.ts`.

## 88. A one-step lifecycle version that refuses its own last day

Disabling a category archives it in one step, with `effective_from` and
`closed_on` both on the disable date. The posting rule honoured `closed_on`
only for `closed` versions (#292), so the archived version refused its own
date: an entry on that day could no longer be edited with its journal kept,
voided or unvoided (#664). The category write also skipped
`requirePostingsStayEligibleTx`, so a disable dated before a later posting,
including a future-dated one, succeeded and stranded it. A status that carries
`closed_on` must accept that day wherever eligibility is decided: the Go rule
(`PostingAccountRule.AcceptsPostingsOn`), the posting trigger and the in-write
guard are three copies, so change them together and test them at D−1, D and
D+1. Every write that appends a version to an existing posting target runs
the guard before commit, descriptive edits included: the category edit that
turns off *Allow postings* skipped it and stranded postings on and after its
date ([#86](https://github.com/Rekenraam/rekenraam/issues/86),
`TestCategoryTurnOffPostingsRefusesLaterAndFuturePostings`). The guard compares the version that governed each posting before
the write with the new one: a posting already refused is not the new
version's doing (`TestCategoryDisableIgnoresPostingsAlreadyRefused`). Accepting
the last day in the ledger makes a stale picker the only thing between the
owner and a posting on an archived category, so a disable or delete is applied to
every cached category and account list before its response returns, with
in-flight reads cancelled; invalidating alone leaves the stale row selectable
until the refetch lands (`category-cache.test.ts`,
`category-disable-day.spec.ts` with the refetch held), leaving dated
snapshots from before the disable alone. A stored default that names the
target is applied only while it is not archived, on the server
(`TestDividendDefaultSkipsAnArchivedTarget`), with the write bound to the
version the status came from (`TestDividendDefaultDecisionIsBoundToTheVersionItRead`).
In the form a default is an automatic choice: it checks today's status, not
only the dated options, belongs to the instrument still selected, and stays
marked as automatic so a later archive takes it back
(`dividend-default-choice.test.ts`). On the server only a target the posting
uses binds the write (`TestUnusedDividendDefaultDoesNotBindTheWrite`). The
automatic mark travels with the request, so the server checks a displayed
default at commit (`TestDividendAccountFromDefaultIsCheckedAtWrite`), and
every field a default fills is marked, amounts included: an unmarked default
withholding amount survived an instrument switch and posted the previous
instrument's tax. Mark each field separately: toggling the switch is not
editing the amount. The client resolves a default by the server's own rule
(date and precedence, `applicableDividendDefault`), or a backdated entry
loops on a refusal; and the write re-resolves the default in its transaction
(`TestDividendDefaultEditedBeforeCommitIsRefused`), because a guard on account
versions cannot see an edit to the default row. Every producer that fills
from a default must mark it, not only the form: import review passed its
default as an explicit choice until `TestImportedDividendDefaultArchivedBeforeWriteIsHeld`,
and a review list that fills an account must send its mark to the browser and
back. Check the dependency in every writer that commits a journal, not only
the shared create: repairs and a command's later journals bypass it
(`TestDividendDefaultRepointedBeforeRepairOrReplacementCommitIsRefused`).
The commit compares every marked field, not only accounts: a default
withholding amount was marked in the form but its mark never reached the
server, so an amount edited while Save was in flight posted the old figure
([#88](https://github.com/Rekenraam/rekenraam/issues/88),
`TestDividendWithholdingAmountFromDefaultIsCheckedAtCommit`,
`dividend-default-form.test.ts`); compare amounts scale-aware, and check the
scale is in the posting range first, since the comparison runs before posting
validation (`TestDividendWithholdingAmountFromDefaultScaleOutOfRange_HTTP`).
Derive each mark from the value the request carries, not the form's state: a
withholding switched off is `null`, and its marks sent alone were a 400 that
blocked the save (`dividend-default-form.test.ts`). An owner's choice
that stops being offered stays visible and blocks the save; clearing it
silently lets the server substitute the stored default. Named checks: `TestCategoryDisableKeepsItsLastPostingDay`,
`TestCategoryDisableRefusesALaterPosting`,
`TestCategoryDisableDayAllowanceLeavesOtherContracts`,
`TestCategoryDisableDayMigrationUpgradesAnExistingDatabase`,
`category-disable-day.spec.ts`. Re-entry through unvoid and restore is item 92.

## 92. A flag flip that skips the trigger guarding the rows it brings back

Restore cleared `transactions.deleted_at` and inserted no posting version, so
the posting trigger that refuses an account or category on an entry date it
does not accept never saw the postings it put back: after a close or category
disable dated before a deleted entry, restore returned 200 and left a posted
entry the ledger itself refuses, and its next edit failed. Unvoid inserts
versions, so the trigger fired, but as an anonymous 400 naming neither the
account nor the date ([#78](https://github.com/Rekenraam/rekenraam/issues/78)).
Lifecycle guards that skip voided and deleted entries
(`requirePostingsStayEligibleTx`) are only sound if re-entry asks the question
itself. Any write that re-activates stored rows by flipping a flag
(`deleted_at`, a status, an active link) runs the insert-time rule on the rows
it brings back, against their own dates, inside its transaction, and its
preview calls the same check. The reverse holds too: a flag flip on rows
that are out of the ledger (a voided entry deleted or restored) changes no
balance, so it gets no reconciliation candidates; the Deleted view's restore
flag and the write once planned this separately and disagreed. Name each
refusal by the repair it needs (closed, archived, disabled, Allow postings
off), and point the owner at a control that can carry the repair's date.
A check run before the write (outside it) answers for the version the request
reviewed, or a request overtaken by another gets a refusal about a version it
never saw instead of the stale-version answer; every later read it makes is
bounded by that version (the unvoid source is the last non-voided version
*before* it), since an unbounded "latest" read sees versions appended after
the check. A refusal from such a check is confirmed against the current
version before it is returned: advice about an overtaken version can be
needless. Named regressions:
`TestReentryRefusalForAnOvertakenVersionIsStale`,
`TestUnvoidSourceIsBoundToTheVerifiedVersion`,
`TestDeletedListRestoreFlagAgreesWithPreviewAndWrite`,
`TestReentryPrecheckIsBoundToTheReviewedVersion`,
`TestDeletingOrRestoringAVoidedEntryLeavesReconciliationAlone`,
`TestRestoreAfterAllowsPostingsWasTurnedOffNamesThatRule`,
`TestReentryEligibilityChangedAfterPreviewIsCheckedAtCommit`,
`TestRestoreNamesTheSplitPostingADisabledCategoryRefuses`,
`TestUnvoidAfterTheAccountClosedIsRefusedUntilARepairOnThePostingDate`.

## 105. A finished state relabelled by a second command

Discard returned early for a `voided` session and updated any other status, so
a finished session became voided while its checkpoint stayed active
([#70](https://github.com/Rekenraam/rekenraam/issues/70)). Voiding a checkpoint
had the same shape: an `invalidated` one became *Voided*, with an audit event
for an undo that undid nothing
([#212](https://github.com/Rekenraam/rekenraam/issues/212)). A command that ends
a record names the one status it starts from and checks it inside the write
transaction; "not already done" is not that check. Repeating the same command
returns the saved record and records nothing, and any other finished state is
refused. The refusal is half the fix: the screen that sent it was showing an old
state, so it reads the record again and shows what that read says, whether the
refusal arrived or was lost. Reconcile acted only on the status its own command
produces, so a refused void would have left the dialog open over a list that
still showed the statement as reconciled. What ended the record may have ended
others: a change invalidates every later statement too, in each currency it
moves, so the recovery clears all of them from the cached register, not only the
one it asked about (PR 310 review). Named checks:
`TestVoidReconciliationRefusesFinishedSession`,
`TestVoidReconciliationCheckpointRefusesInvalidatedCheckpoint`,
`TestVoidReconciliationCheckpointIdempotencyReturnsRecord` and *voiding a
statement invalidated meanwhile …* in `reconciliation-void-checkpoint.spec.ts`.

## 109. A dedupe lookup that hands back a voided record

An FX refresh looks up the provider's observation ID to avoid storing a rate
twice. The ID stays taken after a void, so the lookup found the row the owner
had voided and returned it as the current rate: the refresh reported success
for a date with no usable rate, and a later one calculated a live rate from the
rejected value ([#324](https://github.com/Rekenraam/rekenraam/issues/324)).
A void retires what was derived before it, not what is derived after. A lookup
by identity answers "have I seen this", never "may I use this": check the
lifecycle before returning the row, and refuse a voided source again in the
insert's own transaction. When the owner has put their own record in its place,
that record is the answer; refusing it would report a failure for a date they
had already corrected, or let another source's rate in beside it. Then look for
every other route to the same value: the first fix went on to the next source
and to a calculation, and both brought the rejected number back as a live rate,
because two sources republish one ECB rate and a chain through a third currency
rebuilds it (PR 334 review). Its tests gave each source another value and
turned calculation off; test a rejection with the shipped defaults and a source
that agrees. A calculated rate is dated by its oldest leg, so a check on that
date alone let the voided day's number return under the day before: check the
date of every input. Named checks:
`TestFXRefreshNeverStoresAVoidedRateUnderAnOlderLegsDate`,
`TestFXRefreshNeverUsesAVoidedRate`,
`TestFXRefreshNeverBringsAVoidedRateBackByAnotherRoute`,
`TestFXRefreshDoesNotAskAVoidedRatesSourceAgainForThatDate`,
`TestFXRefreshRecalculatesARateVoidedWithItsSource`,
`TestFXRefreshCalculatesFromACorrectionMadeAfterAVoid`,
`TestFXRefreshUsesTheOwnersCorrectionOfAVoidedRate`,
`TestFXRefreshTriesTheNextSourceAfterAVoidedRate`,
`TestFXRefreshDoesNotReturnAVoidedCalculatedRate` and
`TestFXCalculationRefusesASourceVoidedMeanwhile`. The security and crypto quote
refresh had the same lookup
([#332](https://github.com/Rekenraam/rekenraam/issues/332)); its checks are
`TestQuoteRefreshReportsAVoidedQuoteAsFailed`,
`TestQuoteRefreshAcceptsTheOwnersCorrectionOfAVoidedQuote` and
`TestQuoteRefreshAcceptsOnlyAnOwnPriceThatCanValueTheHolding`. Its first version
had a shorter copy of the rule for which prices can value a holding, so a manual
bid price passed for a usable one (PR 356 review). Ask that question with
`compatibleObservationSQL` and `ownerPriceSQL`;
`TestOwnerPriceOnDateFollowsTheValuationRule` compares the lookup with the
selection itself. Nor does a lookup by identity answer "is this the current
one": a provider that revised a quote and went back to its first value found
that row and stored nothing, so the revision it had taken back stayed in
valuations ([#355](https://github.com/Rekenraam/rekenraam/issues/355)). Compare
with the row valuations use, read with the selection's own order
(`observationRecencySQL`). The first fix took the highest id for one provider
timestamp instead, which is another row when the clock was set back or the date
has quotes of several moments (PR 368 review):
`TestQuoteRefreshFollowsAProviderBackToAnEarlierValue`,
`TestQuoteRefreshFollowsTheProviderAfterTheClockMovedBack` and
`TestQuoteRefreshKeepsANewerQuoteWhenAnOlderOneReturns`. Storing a value twice
also means a void has two rows to retire: with one left live, the rejected
number came back into valuations
(`TestVoidingAQuoteWithdrawsEveryRowOfItsValue`). Observation times compare only
within one provider ID: after an ID is corrected, the wrong instrument's later
time must not hold back the right one's quote
(`TestQuoteRefreshFollowsACorrectedProviderID`).

## 111. A fact looked up on the current version of its transaction

An investment operation's journal link names the transaction version it was
recorded on, and is immutable. Net worth, returns, allocation and the system
label looked for that link on the transaction's *current* version. Finishing a
reconciliation, clearing a posting by hand or reordering within a day appends a
version that changes no fact, so the link was no longer found and the
transaction counted as an ordinary one: cash of an unsettled trade came back
into net worth, and a dividend paid outside the portfolio stopped being a
withdrawal ([#337](https://github.com/Rekenraam/rekenraam/issues/337)). The
self-check passed, because every stored row was right.

A version id says which row a fact was recorded on. It is evidence, never an
address for the transaction as it is now. Go from the link to its version, to
the transaction, to the current version; `operationJournals` in
`internal/db/investment_operation_journals.go` is that step for operation
links. Test a new reader of version-keyed facts by reading it before and after
a workflow that appends a version without changing a fact. Named regressions:
`TestReportsKeepASettlingTradeAfterAVersionThatChangesNoFact`,
`TestReportsKeepADividendReceivableAfterAVersionThatChangesNoFact`,
`TestReversingAReconciledTradeRemovesItFromReportsOnce`,
`TestSystemLabelSurvivesAVersionThatChangesNoFact`,
`TestSelfCheckFindsATransactionLinkedToTwoOperations` and the guard
`TestOperationLinksAreNeverJoinedToACurrentVersion`, which follows equal version
ids from a link, so a join through postings or an `IN` fails too. It reads one
string literal at a time. Entry 27 is the same mistake inside a self-check.

The export bundle repeated it outside the app ([#347](https://github.com/Rekenraam/rekenraam/issues/347)):
investment files named only a version, `ledger.csv` lists current versions, and
the README told readers to join the two. A file or response that names a
version carries `transaction_id` beside it, and `posting_line_key` for a
posting. The audit that checked every id passed, because no investment in its
book had a second version. The price response was the last to name only a
version ([#380](https://github.com/Rekenraam/rekenraam/issues/380)), so its
details screen could show a number but not open the trade. Named regressions:
`TestBundleRowsJoinTheLedgerAfterAVersionThatChangesNoFact`,
`TestTradePriceNamesItsTradeAfterAVersionThatChangesNoFact`,
`TestPriceHistoryNamesTheTradeOnlyForATradePrice` and the guards
`TestEveryBundleFileThatNamesAVersionHasAStableKey` and
`TestEverySchemaThatNamesATransactionVersionNamesTheTransaction`, which takes a
bare `version_id` for a transaction's unless its schema is listed. In a fresh
fixture every version id equals its transaction id, so give an earlier
transaction a second version first, or either id passes for the other.
