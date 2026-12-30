# Bug classes — Frontend

Part of the `validate-and-ship` review checklist. Anything under
`frontend/src`: forms, editors, dialogs, tokens, i18n, layout. Every entry
shipped as a real bug in this repo. Numbers are stable IDs cited from code
comments and docs; they are not an order and are never reused.

## 6. Unconsumed pagination

Frontend fetching page one and ignoring `next_cursor` (T-05).

## 9. i18n bypass

Hard-coded English in UI or in `lib/api/`.

## 16. Animating a control's disabled fade

`disabled:opacity-60` is safe on its own: the contrast rules exempt an
inactive control, and axe skips disabled elements for `color-contrast`
outright. Pairing it with a bare `transition` is not, because `transition`
covers opacity: clearing `disabled` removes the exemption one to three frames
before the 150ms ramp off 0.6 finishes, and an axe run that lands in that gap
measures an operable control at 4.37:1 (T-93, an intermittent failure of
`[acceptance] every report view is accessible`). Use `transition-colors` on
any control whose disabled state clears *on its own* — a query settling rather
than a click — so opacity stays a step function. Synchronising the test
instead only moves the race, and costs the check its view of the loading
state.
The shared object picker had it too, and failed the reconcile check in CI
(PR 215). Named check: *the reconcile account picker is fully opaque as soon
as it is enabled* (`accessibility.spec.ts`).
`transition-colors` has the same gap where a click swaps dark-on-light text for
light-on-dark: `SegmentedControl` faded between them and failed the dividend
review check in CI
([PR 304](https://github.com/Rekenraam/rekenraam/pull/304)). Such a control
gets no transition. The settings links, the rate direction buttons and the
default currency buttons in first-time setup had the same fade
([#320](https://github.com/Rekenraam/rekenraam/issues/320)). Named checks: *a
chosen view has its final colours at once* (`accessibility.spec.ts`),
`selected-colours.spec.ts`, and *never hovers or fades a selected control
through unreadable colours* (`theme-tokens.test.ts`), which reads every `class`
attribute but not class names built in a script constant, nor selected colours
set through a variant such as `aria-pressed:`.

## 28. Contrast measured in one palette only

axe checks the theme a browser case renders, and the R3a contrast pass
re-derived only the light default palette, so the warning and danger badges,
accent badges over row hover, and four alternative accent palettes sat below
4.5:1 unnoticed. Any token change runs `src/lib/theme-contrast.test.ts`, which
computes every theme × base × accent pairing from `app.css`; a new
text-on-tint pairing gets a line there. Named check: `theme-contrast.test.ts`
(30 combinations).

## 29. Position identity dropping cost currency

One holding and instrument can contain several separately denominated
positions. Svelte row keys, selection highlighting and lot-detail filters must
include cost currency; a two-field key crashes the whole overview after a
currency-changing correction. Browser regression: the currency-changing case
in `investments-cash-in-lieu.spec.ts` visits the overview afterward and opens
both positions, checking that each shows only its own lots. Entry requests
must carry that selection through the application and disposal command too,
including zero-proceeds write-offs with no cash currency. Named regression:
`TestWriteOffMixedCurrenciesEachMethodConsumesOnlySelectedCurrency` (#199);
historical entry and native correction retain the same pin.

## 52. Colour utility naming no token

Tailwind emits nothing for an unknown colour, so `text-destructive`,
`text-warning-foreground` or `bg-accent-soft` compile silently and leave the
element its inherited colour: 22 investment errors and negative gains lost
their danger colour, and the danger/warning confirmation buttons drew
foreground text on their own fill (1.6:1 dark) (#324). Use only `@theme
inline` tokens; text on a danger or warning fill is `text-background`. Named
check: `src/lib/theme-tokens.test.ts` parses every `.svelte`/`.ts` source and
reads markup attribute values (not `style`), `class:` directives and
string/template literals; CSS, comments and text are skipped, so
`border-radius: 0;` is not a colour (#462).

## 54. Hand-rolled modal overlay

A `fixed inset-0` div with `aria-modal` hides nothing from the keyboard: focus
stayed on the trigger, Tab walked the blurred page behind, Escape did nothing
and Cancel dropped focus on `<body>` (#327). Use `ModalDialog`; a native
`<dialog>` alone still lets Tab leave for the browser chrome, which the
component wraps. A window `keydown` Escape handler also fires under a nested
dialog — let the dialog's `cancel` own Escape. A panel that covers the page
only below `lg` attaches `phoneModal` (`modal-focus.ts`) instead (#342); a row
that opens it on Enter must `preventDefault`, or the key activates the panel
control that just took focus. A dialog that reads something before it opens
must not disable the pressed button for the read: a disabled button drops
focus, so the dialog finds no opener. Recurring uses `aria-disabled`
(`openAfter`), and enables the opener before a saved editor closes, still
`aria-disabled` until the refreshed row replaces the one it edited. A
confirmed action that removes the opener's row leaves the dialog nothing to
return focus to, and so does a direct button disabled while it runs
([#311](https://github.com/Rekenraam/rekenraam/issues/311)): the page
chooses a place after the refresh. Recurring notes the rows around the
pressed button first (`focusPlaces`, `recoverFocus`), so focus lands on the
row that takes the removed one's place. It scrolls there only when the
keyboard pressed the button: a mouse user may have scrolled on during the
write. A dialog that stays open after a failed action needs the same, since
its confirm button was disabled too. Do it in the `finally`: code after the
block is skipped by a refusal that returns early from the `try`. A review
that fails to open and a saved editor need it as well, when the refresh
removes the row. Named checks: `dialog-focus.spec.ts`, `panel-focus.spec.ts`,
`recurring.spec.ts` (*recurring dialogs give keyboard focus back* and the
tests after `onlyRowsNamed`).

## 55. Layout and hover states no sweep looked at

Categories scrolled 118px sideways at 1280px once its `xl:` toolbar row
applied, because the route sweep only measured 390/640px (#340).
`hover:opacity-90` on a warning fill read 4.2:1 (#341): contrast tests covered
the resting state only. Measure overflow at desktop too, and pin hovered
pairs. A hover fill on every item of a group replaces the selected one's fill
under its light text, right where the pointer has just clicked: Recurring's
views read 1.16:1, then the settings links and rate direction buttons 1.19:1
([#320](https://github.com/Rekenraam/rekenraam/issues/320)). Only unselected
items take it. A soft selected fill under ordinary text may be replaced;
`theme-contrast.test.ts` pins that pair. Named checks:
`recurring-view-toggle.spec.ts`, `selected-colours.spec.ts`, and the
`theme-tokens.test.ts` check named in 16. Interactive sub-views (dialogs, forms, panels, import review) are swept
by `subview-sweep.spec.ts`; add new ones to its list.

## 63. Date-shaped URL values mistaken for calendar dates

A YYYY-MM-DD regex admitted February 31 and month 13, causing shared
transaction links to fail API validation (#377). Reuse `isCalendarDate`, keep
valid leap days and exercise malformed links through the real list
(`url-selection.spec.ts`). URL selection journeys also check reload, Back and
sharing: SvelteKit 3 exposes shallow URL changes through `page.shallow.url`
(#326). Forecast history URL/form checks also share `isCalendarDate` (#380):
regex plus `Date.parse` normalizes impossible dates. Keep ordinary/leap round
trips and the no-forecast-request invalid-link control in
`forecast-learning.spec.ts` green.

A new link out of a screen makes Back its normal way in. Prices kept the chosen
pair only in component state, harmless until its rows linked to their trade
(PR 383 review). Before adding such a link, put the selection the row was
reached by in the URL, and test choosing on screen, leaving and going Back
(`pricing-management.spec.ts`); a test that opens the page with the selection
already in its URL passes without the fix.

Transactions, account registers, category activity and instrument activity
keep individually valid From and To values while a range is inverted (#628).
Their requests use `transactionRequestFilters` to omit the inverted pair.
The shared filter bar explains that the list is showing transactions without
a date range. `url-selection.spec.ts` covers keyboard entry, changing a valid
range to an inverted one, and reloading the resulting link.

## 69. New version token attached to old form fields

Imported-dividend repair captured its editable resolution once but read the
version token from reactive list props (#433). A reconnect preserved unsaved
input while silently accepting the newer version. Capture fields and token
together; reload both only deliberately. Exercise a concurrent category edit
followed by list refetch through the real browser/API, then require the stale
refusal and unchanged newer journal (`import-dividend-review.spec.ts`).

## 70. A new event source falling through to an old meaning

Forecast day details treated every non-posted/non-draft event as a recurring
template, including learned estimates with no saved record (#434). Map labels,
tone and navigation exhaustively over the API source union; an unknown source
must not silently acquire another source's meaning. Expand real learned events
in browser coverage, require an estimate label and no recurring link, and keep
the detail span aligned with visible columns (`forecast-learning.spec.ts`,
`forecast.spec.ts`).

## 71. Long identifiers setting a grid's intrinsic width

Pricing's pair button and native selects expanded the phone layout even when
cards used `min-w-0` (#387). Constrain controls and their grid labels, and use
`wrap-anywhere` for complete identifiers and exact price/unit text so their
minimum content width can shrink. Never mask it with page overflow hiding or
truncate financial evidence. `pricing-long-code.spec.ts` owns its book, seeds
long codes explicitly, and checks page, control and rendered-text bounds in
six locales and both themes, including correction review.

## 72. Translated accessible names splitting their visible label

The instruments list's Dutch and German activity links inserted the instrument
name between the words of the visible action, failing axe's `label-in-name`
rule (#455). Keep the visible phrase together in the accessible name in every
locale. Catalog parity cannot check this. Moving a view to its own route must
add it to the route sweep; the instruments list had previously lived behind
`?tab=instruments` and escaped that coverage. Named check:
`route-sweep.spec.ts` → `every route fits the phone and declares its language
in every locale`.

## 73. An active tab geometrically visible beneath an overflow fade

`scrollIntoView` placed a middle Investments tab at the scroller's edge,
beneath its 40px mask (#455). Match scroll padding to the fade width and keep
the active tab visible after resize and font changes. Named check:
`shell-navigation.spec.ts` → `the current tab stays visible when a desktop
page narrows to phone width` tests both a last and a middle tab against the
unmasked bounds.

## 77. Navigation completion clearing a newer interaction

Shared search's `afterNavigate` reset and post-`await goto` close erased a
query reopened on Spending while its default range was being repaired (#472).
Reset when leaving a pathname, preserve same-page query/fragment changes, and
never let an older selection's completion dismiss the next search. Control
input at actual history updates and check retained query/results after
rendering; also verify genuine page departure still dismisses search
(`shared-search.spec.ts`, `search entered during Spending range repair …
(#472)`).

In Reconcile, a late Finish or Discard response replaced the session opened
while the write was pending (#642). Refresh the affected reads after the
write and apply the view transition only when the responding session ID is
still active. `reconciliation-selection.spec.ts` holds both writes and checks
the newer session's selection, the saved outcome, and checkpoint history.
When the owner is still on the start form they returned to, show the earlier
statement's outcome without remounting the form (#647). A failed response
requires a fresh read of that session before offering to resume it. Status
retries only read. The same spec covers late success, failed status recovery,
and a committed Finish with a lost response. One page-level read serves both
views: on the session itself (#644) writes stay blocked until it answers.

A late answer can also change the browser's history. A price save put its pair
in the URL with `replaceState`, which writes whichever entry is current: after
Back, the overview's entry became a Prices link (PR 383 review). Checking that
the form is mounted, then the pathname, each missed a case: Back changes the
location before the earlier page has loaded, and Back between two views of one
page changes neither. Ask instead whether the browser left the entry the write
started on: clear a flag when it starts, set it in `beforeNavigate` and on
`popstate` (Back over a `#` link reports only that), and leave the URL alone
when it is set. The *a price save answered …* cases in
`pricing-management.spec.ts` hold the answer through each kind of Back.

Keying the account editor on each opening fixed a late answer landing in the
next account's form, and brought two new faults
([PR 315](https://github.com/Rekenraam/rekenraam/pull/315)): a late refusal was
set in a form that was gone, so nobody saw it, and pressing *Add account*
again emptied the form already open. Report a failure outside a view that can
be left, and open a record that is already open by doing nothing. Named checks:
the *left* and *already open* cases in `account-stale-version.spec.ts`.

## 78. A dismissal guard that sees only part of a write chain

The editor's busy state covered the save but not the payee it creates first,
so Escape closed the entry dialog mid-chain and the continuation still posted
it (#477). Busy (`aria-busy`, which `ModalDialog`/`phoneModal` honour) spans
every write that leads to the commit, and an unmounted form never continues to
its own save. Related in the same review: a write from a dialog over any page
refreshes every read it can change (`invalidateTransactionReads`, Prices
coverage included), and a shell error state must not unmount an open working
copy; a dialog that outlives its opener needs `fallbackFocus`. Suggestion-list
options are never Tab stops: one that closes on blur drops focus out of the
dialog. Named checks: `home-entry.spec.ts` (payee chain, report refresh,
failed session refresh, keyboard category), `invalidate.test.ts`,
`suggestion-keys.test.ts`.

## 79. An editor that restates more than the owner changed

#481 took three
reviews: a journal the server could rebuild exactly was still unsafe for
the form (a refund read as a fee), the fallback split dropped system
postings, mode switches rebuilt postings without their line keys (a
cleared posting came back uncleared, a reconciled one asked for an
override), and metadata round-tripped through JavaScript objects (an
integer above 2^53 rounded). Acceptance for an editor is the browser's own
read → edit → save and every mode switch, keeping amounts, days,
accounts, currencies, memos, line keys, reconciliation state and recorded
choices; each transition applies the same eligibility and carry rules as
the initial load. Data the form does not show stays on the server: an
omitted field on an edit keeps the stored value exactly (metadata by line
key, the #311 pattern), never a client copy. The account editor sent the whole
account except four fields no screen shows, so a rename erased them, and the
lifecycle commands' copy function left one out as well
([#314](https://github.com/Rekenraam/rekenraam/issues/314)): a copy of a stored
record has a test that fails when a new field is missing from it. A transition also applies
the checks Save applies: the Transfer form refused a fee with no Bank fees
category, but its switch to the split rebuilt the journal without that check,
and the split saved without the fee ([#83](https://github.com/Rekenraam/rekenraam/issues/83) review). A builder that cannot
carry an entered value returns no journal rather than one without it. A
write that follows a question (the payee confirmation, a suggested payee)
runs Save's checks again before anything is written, because the entry stays
editable while the question is open, and that includes the browser's own
`required` checks (`form.reportValidity()`): a button that does not submit
the form skips them, and a cleared Date was posted as today. Named checks:
`transfer-entry.spec.ts` (preservation gates; "confirming a new payee
rechecks a transfer edited while the question was open"), the transfer-fee case in
`transaction-held-references.spec.ts`,
`transaction-edit-preservation.spec.ts`,
`TestTransactionEditKeepsOmittedMetadataExactly`,
`TestUpdateAccountKeepsOmittedFieldsNoScreenShows`,
`TestAccountSpecFromStoredCopiesEveryField`, `account-kept-fields.spec.ts`.

## 85. A scrollable combobox popup that becomes a Tab stop

The Category option buttons already had `tabindex="-1"`, but Chromium still
tabbed to the overflowing listbox. The input's blur timeout removed the popup
and focus fell to the document body during the Home entry journey (PR #634).
Shared Search also had an extra Tab stop when its results overflowed.
When the input owns focus through `aria-activedescendant`, set
`tabindex="-1"` on the scroller and on the option buttons. Exercise real
overflow in `home-entry.spec.ts` and `header-search.spec.ts`. The source guard
`listbox-focus.test.ts` covers scrollable listbox utilities and exempts the
instrument pickers whose option buttons participate in the Tab sequence.
Keep focus on the input during pointer interaction with a popup that closes on
blur (`category-scrollbar.spec.ts` exercises the native drag). When selecting
replaces the input, move focus to the replacement control for both pointer and
keyboard selection (`home-entry.spec.ts`).

## 86. A final action enabled by an older saved selection

Creates that duplicate on retry (#660) are guarded by request keys
(`docs/conventions.md` → *Create Request Keys*): a retry resends the exact
unresolved save under the same key, including after a 5xx on an edited save
or `IDEMPOTENCY_KEY_RESULT_UNAVAILABLE` (committed, result not stored yet). A form that cannot reach that resend is the same bug: a
preview-first investment create reopened after a lost response demanded a new
preview, which refused what the lost save had already moved
([#84](https://github.com/Rekenraam/rekenraam/issues/84)). Identify the entry
by what the owner typed, not by a payload built from server state the save
changed, and compute a save's guards before `requestKey.send`, not inside its
callback: write-off entry read them from a preview discarded by the retry.
Keep the key where every remount finds it (a tab switch lost it), keep the
fields of every unanswered save, and never repeat one past the server's key
retention: the pruned key records it again (review of PR #217). Bind each
answer to the key it was sent under: a held response that failed after its
replay revived the recorded save under a fresh key, and a late success closed
a newer draft. State that depends on elapsed time needs its own refresh: a
`$derived` over `Date.now()` stays cached. A key that rotates under an open,
edited form turns a correction into a second record unless the form is told.
A suggested value in the identity must outlive what it was suggested from, and
a value the form took over must not be re-derived on a later edit.
Cases: *a lost … is replayed after the activity is reopened* in
`create-request-key.spec.ts`, `preview-review.test.ts`.

Reconcile could write a checkpoint while a posting deselection was still
being saved (#633). Use the same readiness check in the button and its
handler, and keep conflicting actions disabled through the write. A lost
response can follow a commit, so read the session again after a failed save
and bring the native checkbox back in sync before enabling Finish. The real
app cases in `reconciliation-selection.spec.ts` hold the PATCH, check that no
checkpoint is written, and cover failures before and after the server commits.

The rule holds for every write: a failed request may have committed. Before
offering the action again, read the saved state, or make the repeat harmless
on the server (a version guard as in #296, an "already corrected" refusal, an
idempotent void). Until the state is known, block writes that conflict with it. Make that
read a request of its own (`getReconciliationSession`), not
`queryClient.fetchQuery`. Another session's refresh cancels the cache's reads,
and a fetch cancelled with `revert` resolves with the cached state from
before the write, which reads as "still open" (#644 review, `an earlier
Finish refresh does not cancel a newer Discard recovery`).
Finish and Discard (#644) and the statement void
(`reconciliation-void-checkpoint.spec.ts`) follow the rule. A write that
returns a secret once cannot be repeated to see it, so after its failure the
page reads the saved state and says what was lost: an activation that
committed leads to new recovery codes, a regeneration with an unknown outcome
says the earlier codes may be gone, a token create lists the unheld token
(#661, `security-lost-responses.spec.ts`, which also covers MFA disable and
token revoke). A refusal can mean the lost write committed (activation answers
"already active"), so read after every failure, not only after a 5xx. Until
that read answers, claim no state from the cache (no On/Off badge), and write
its answer with `applySavedRead` (`#lib/api/saved-read.ts`), which cancels
older cached fetches first so a late one cannot restore the pre-write state.
A warning about lost codes stays through refused retries and failed status
reads (with a status-only retry) until a write succeeds, and nothing (Show
more) may cancel the list refresh that reveals an unheld token. Never name a
row as the lost create's: a newer row with the same name can come from
another tab, and marking it leads the owner to revoke a working token. Only
a server-side link to the attempt could attribute it; the guidance stays
neutral. A
revocation scrubs only its own credential's disclosure (#682 review). After a
reload the page cannot know the codes were replaced ([#87](https://github.com/Rekenraam/rekenraam/issues/87)). The #644
sweep classified 203 write call sites (64 read-only previews); its open
instances were #660 (creates that duplicate on retry, fixed), #661 (fixed) and
[#77](https://github.com/Rekenraam/rekenraam/issues/77) (rows left on screen after a guarded delete or correction). Not
mechanically detectable: whether a repeat is harmless depends on the endpoint.


Import review reads a chosen payee again before linking it, and the import
commit did not wait for that read: it saved the rows without the choice
(PR 112 review, [#64](https://github.com/Rekenraam/rekenraam/issues/64)).
In the same review, an earlier choice's refresh released the shared busy
state while a later choice was still being read, and the earlier answer then
overwrote it. A panel that makes a choice asynchronous reports it to the
screen's commit guard (`onpending`, as the split and short link panels do),
numbers its choices so only the latest may link or release busy, and awaits
nothing after releasing it. The numbering belongs to one panel instance while
the screen's resolutions outlive it: a check from before the batch was closed
and reopened still overwrote the new choice, so a destroyed panel retires its
choices and the screen remounts the panel per batch. Focus after a choice
finds its group by key, since groups move while it is checked. Named checks:
*a payee choice being checked holds the controls and Commit, and the latest
choice commits*, *a payee check from before the batch was reopened cannot
overwrite the new choice* and *a failed payee check returns focus to its own
group after another group is inserted above* in `import-payee-lookup.spec.ts`.
## 90. Cached figures rendered after a failed refresh

The Planning and Reports overviews rendered cached data before checking the
query's error state (#450 review). TanStack Query keeps the previous data when
a refetch fails, so the cards remained visible without any indication that
the new read had failed. Check the refresh error even when query data is
present. Hide the figures or identify them as stale and give the user a retry
for the read. The Planning and Reports refresh cases in
`section-overviews.spec.ts` load data, fail both attempts on return, and
verify recovery after Retry.

The same cache misleads during a refetch: TanStack Query reports `isSuccess`
with the last answer while it fetches again. Import review offered Create for
a name being rechecked (PR 112 review,
[#64](https://github.com/Rekenraam/rekenraam/issues/64)). An answer a decision
depends on is current only when the query is successful and its `fetchStatus`
is idle. Named check: *a 101-name statement is checked in two requests, and
Create waits for a recheck* in `import-payee-lookup.spec.ts`.

## 93. A browser copy of a server comparison under different Unicode rules

The transaction editor decides whether a typed payee name repeats the recorded
one with `normalizePayeeName`, a copy of the server's
`normalizePayeeNameForMatch` (PR #111 review,
[#66](https://github.com/Rekenraam/rekenraam/issues/66)). The copy used `\s`, `trim` and `toLocaleLowerCase`. Go
lowercases one code point at a time with the simple mapping and splits on
`unicode.IsSpace`, so the two disagreed on `İ` (Go `i`, browser `i̇`), final
sigma, U+0085 and U+FEFF. In a Turkish-locale browser they even disagreed on
ASCII `I`. Retyping an archived "İstanbul Shop" as "istanbul shop" looked new
to the editor, which linked the active namesake the server would have kept the
archived payee over (payees have no archive since
[#185](https://github.com/Rekenraam/rekenraam/issues/185); a renamed payee
and its namesake still show it). The next review found the same gap one step earlier:
`String.prototype.trim` strips U+FEFF, which Go's `TrimSpace` keeps, so a
retyped "kiosk\uFEFF" was looked up, saved and grouped in import review as
"kiosk". A browser copy of a server comparison must reproduce it exactly,
including every trim that feeds it (`trimPayeeName`): no locale-sensitive or
full-mapping case functions, the server's whitespace set, and conformance
vectors that both sides test. Write such a trim as an inward scan: the first
version's edge regex (`^X+|X+$` with the `g` flag) retried the trailing match
from every space in an interior run, and 60,000 spaces in the payee field
stalled a frame by about two seconds (*payee name trimming cost*). Named checks:
`TestPayeeNameNormalizationVectors` and `payee-matching.test.ts` (*agrees with
the server*), both on `backend/internal/app/testdata/payee_name_normalization.json`,
`payee-resolution.test.ts` (trailing byte-order mark), and the Unicode case and
trailing byte-order mark retypes in `transaction-payee-retention.spec.ts`.

## 94. A read-only POST treated as a write by the shell's cache refresh

The app shell refreshes shared caches after every successful non-GET response.
Import review's batched payee lookup is a POST that only reads, and its own
queries sat under the payee key the shell invalidates. Each answer re-asked
every name, so a 101-name statement sent five requests instead of two, and a
check never settled while answers kept arriving (PR 112 review,
[#64](https://github.com/Rekenraam/rekenraam/issues/64)). A POST that only
reads is marked `x-read-only: true` in the spec and listed in
`READ_ONLY_POSTS` (`frontend/src/lib/api/write-requests.ts`) in the change that
adds it; since [#113](https://github.com/Rekenraam/rekenraam/issues/113) every
preview and reconciliation-impact POST is. Do not infer reads from a path name:
`POST /reconciliations/{id}/preview` saves the selection. Before keying a
query, check whether the shell middleware invalidates that key after the
query's own request. Named checks: `read_only_posts_test.go` (spec and list
equal, no write claim in a marked operation, every preview-named POST marked
or a known write, no template overlapping a write), `write-requests.test.ts`,
*a 101-name statement is checked in two requests* in
`import-payee-lookup.spec.ts`, and *a schedule preview refetches no shared
shell reads* in `recurring.spec.ts`. The sub-view sweep passes POSTs through
the same `isAPIWrite`.

## 95. A read model that shows another record's state, missed by the shell's refresh

The import rules list shows its targets' names and states, but the shell
refreshed it only after payee writes. A payee rename first went missing (PR
112 review, [#64](https://github.com/Rekenraam/rekenraam/issues/64)). Then,
after [#74](https://github.com/Rekenraam/rekenraam/issues/74) added states,
archiving a tag or category on its own page and returning in the same tab
left the cached Rules view showing the target as active, with no skip reason
(PR 118 review). A query whose rows name or state records owned by another
API gets one path predicate covering every API that can change them
(`changesImportRuleTargets` in `#lib/api/import-rules.ts`), and the shell
middleware uses it. Do not grow a per-path branch for one owner at a time.
The refresh cancels that key's in-flight reads before invalidating: a read
that started before the write answers with the old state, and if it lands
after the invalidation it marks the cache fresh again (`refreshImportRules`;
PR 118 review, round 2). A first load is worse: `invalidateQueries` and
`refetch()` join it, so the screen that made the write shows the old answer.
An account saved while a long account list was still loading stayed out of it,
which showed up as a flaky journey
([#301](https://github.com/Rekenraam/rekenraam/issues/301)). `refreshReads`
(`#lib/api/refresh-reads.ts`) handles both for every key the shell refreshes
([#119](https://github.com/Rekenraam/rekenraam/issues/119)); use it for any
refresh after a write. The sweep for
[#321](https://github.com/Rekenraam/rekenraam/issues/321) found the same on
token, restore, reconcile, budget and currency pages;
`refresh-reads-owner.test.ts` now fails on a bare `invalidateQueries`. Look for
its relatives too: a cache key read after an `await`, when the owner may have
moved to another month, and a mark-stale-only refresh
(`refetchType: 'none'`), which a read already running clears.
The guard checks how keys are refreshed, not which: restore, recurring posts,
reorder and import commits each kept a short list of their own and left Budgets
stale (PR 330 review). Anything that writes a transaction calls
`invalidateTransactionReads` (or `invalidateInvestmentReads`, which includes
it) and adds only its own keys.
To tell this from a slow read in a failed browser run,
read the app log in the artifact: no request for the list follows the write.
Recurring Due names the archived tags that blocked an occurrence and missed
tag renames the same way (PR 121 review); it uses `changesRecurringDueTags`
and `refreshRecurringDue` in `#lib/api/recurring.ts`. Named checks:
`refresh-reads.test.ts`, *an account saved while the list is still loading
appears in it* in `reference-data-management.spec.ts`,
*the entry form does not offer a tag archived while its tag list was loading*
in `tags.spec.ts`, `refresh-after-write.spec.ts`,
`import-rules.test.ts`, `recurring.test.ts`, in `import-rule-repair.spec.ts`
*a cached Rules view shows a tag and category archived on their own pages* and
*an older Rules response cannot undo the refresh after an archive*, and in
`recurring.spec.ts` *an archived-tag reason wraps a maximum-length name on a
phone and follows a rename*. Import writes use raw `fetch`, which the
middleware never sees, and the four connection writes refreshed only their own
list, so a deleted connection stayed in the Review count until the next poll
([#252](https://github.com/Rekenraam/rekenraam/issues/252)). Every import write
calls `invalidateImportReads`, a connection write or online fetch also when
its reply is lost, and a list that import work changes belongs in its
`importMutationQueryKeys`. It cancels only first loads and reads of lists not on
screen: `cancelQueries` on a list that has data hands the old data to whoever
waits for that read, so an overlapping refresh decided from the old list. Named
checks: `invalidate.test.ts`, `attention.spec.ts` *online connections* and
*excluding the last row of an import lowers the Review count at once*.

## 97. Two choices in one list that read the same

The category switcher (PR 126,
[#19](https://github.com/Rekenraam/rekenraam/issues/19)) showed each option
as its name and parent path. Review found identical options three times: an
active and an archived namesake (round 1), two archived uncoded siblings with
one name, and same-named children of two same-named parents, one archived
(round 2). Picking one was a guess. An option list's visible text, which is
also its accessible name, must identify one object. Show what tells objects
apart where it helps (code, status, an archived ancestor's status), then
number whatever still reads the same (`numberNamesakes` in
`#lib/search/search-items.ts`). Check namesakes in the same state, not only
an active one beside an archived one. Compare the whole option as it is read,
title then detail, with spacing, case, accents and invisible characters set
aside: round 3 found *Home insurance* with one space and with two, and *Fees*
coded *invoice* beside an uncoded *Fees invoice*, each pair reading as one
name while the raw fields differed. The same review found the switcher
sorting *Utilities 10* before *Utilities 2* while the Categories page did
not: a list that mirrors a page sorts names with the page's collator
(`nameCollator` in `#lib/i18n/name-order.ts`). Named checks in
`search-items.test.ts`: *marks an archived ancestor in the path*, *numbers
same-kind options that still read the same, and only those*, *numbers options
whose whole text reads the same*, *numbers an option that reads like another
one already numbered*, *orders numbered
siblings by value* and *orders numbered institutions and accounts by value*.

The class sweep after PR 126 found 82 more option sites labelling each account or
category by its name alone: every account `<select>` in transaction entry,
reconciliation, imports, investment forms and the transaction filter, the
entry form's category list, the category and account parent selects, Home's
account pickers and checkboxes, the report filters and import rule targets.
Account names need not be unique, and a category's only among its siblings,
so each could show two identical choices. An account or category in a list is
named by `accountOptionLabel`, `categoryOptionLabel` or Home's
`layoutAccountOptionLabel`, and an institution by `institutionOptionLabel`
(the account editor's institution select was one more), given the list it
sits in (and, when the list
leaves out parents, the catalog). They keep a plain name until another option
reads the same, then add the parent, institution (where the picker has
institutions), category type, code and status that tell the options apart,
leave out what every namesake shares, and number the rest
(`distinctOptionLabels` in `#lib/components/option-labels.ts`; it and the
switcher share `optionReading`). A current value the list no longer offers
is labelled against that list too (`accountOptionLabelByID`), and ends with
its number when its label would still read like an option the select shows.
A chosen value keeps the label it had as an option, and long labels wrap
rather than cut off what tells them apart. The review of
[PR #128](https://github.com/Rekenraam/rekenraam/pull/128) found more, and
why the first pass missed them: the sweep and its guard read only the line
with `<option`, so an option whose text sat on the next line was invisible.
That hid eight position and holding pickers (split, share exchange, spin-off,
cash-and-stock merger, write-off, capital return, internal and external
transfer), which label each position's account against the accounts the
positions offer, and check the whole account · instrument · currency text,
numbering the account where two still read the same (`positionOptionLabels`:
an account named *Brokerage · US* holding *Equity* beside *Brokerage*
holding *US · Equity*). The review also found the corporate-action
destination builder (`receiving-holding.ts`), the provider payment-in-lieu
holding picker (a local alias of `accountLabelByID`), the import split-link
radios, transaction entry's chosen category (plain name, parent clipped on a
phone) and the report filters, whose truncated labels widened the page past
a phone screen. A held value whose numbered label still reads like a shown
option gets its number again (`apartFrom`), and so does the editor's archived
split-line account when an active account is named exactly like its status
label, so the guard now has no allow-list entries. A system account is
labelled by its role's name (`systemRoleLabel`), the text its option shows,
so an owner's account named *Transfer* differs from transfer clearing; its
internal code is never a detail, nor is the code the server gave a starter
account (`cash:USD`, `ownerAccountCode`) in account pickers, Home
customization or search, which still finds it by that code. Instrument
display names need not be unique either (two share classes, two listings), and
the share exchange, spin-off and cash-and-stock merger new-instrument selects
showed `display_name` alone
([#129](https://github.com/Rekenraam/rekenraam/issues/129)). An instrument
in a list is named by `instrumentOptionLabel`
(`#lib/investments/instrument-labels.ts`): the plain name, then the symbol,
exchange, ISIN and code, then the number. `positionOptionLabels` labels each
position's instrument among the instruments the positions offer
(`instrumentsAmong`), so holdings of two same-named listings name each
listing. A holding account holds one instrument (an asset posting account
needs a default commodity), so same-named instruments are always held in two
accounts. The review of [PR #141](https://github.com/Rekenraam/rekenraam/pull/141) found two places where the
distinction was lost after the pick. First, the exchange preview labelled the
old and new instrument only against each other, dropping the ticker the
picker had shown when the source had another name. `pickedInstrumentLabels`
now starts each name from the label its own picker showed, its number
included, and adds detail only when the two still read alike: a detail the
label already shows as a whole part, never a ticker hidden in a word of the
name (*EQ* in *Equity*). Relabelling
both among every picker's instruments was tried first and lost a picker's
number when the source read like the option it had been numbered against.
Second,
at 390 px a closed native select cut the label off before its ticker.
`SelectedChoice` (`#lib/components/selected-choice.svelte`) now repeats the
chosen label in full, wrapped, under each investment position and
new-instrument select. A ticker is not unique either: two listings of one
fund share name and symbol, and the five selects that always showed the
ticker beside the name (payment in lieu, transfer in, both dividend
correction selects, the Returns benchmark) offered two identical options
([#140](https://github.com/Rekenraam/rekenraam/issues/140)). They label
through `instrumentTickerOptionLabel`, which keeps each select's own label
exactly (a unique *VWRL* named *VWRL* still reads `VWRL · VWRL` in payment
in lieu) and adds the exchange (its code, else the MIC the editor records),
ISIN and code, then the number, only to options that still read the same,
with `SelectedChoice` beneath. Named checks: `option-labels.test.ts`,
`receiving-holding.test.ts`, the guard `option-label-owner.test.ts` (a whole
`<option>` element, or a `role="option"`, checkbox or radio labelled by a
single-object account or category label, after `{`, `?` or `:`, or by a local
alias of one, or an `{ id, name|label: … }` option built from one, fails it;
so does an option whose text is an object's `display_name` alone or with its
`symbol` (or the code standing in for it), or a call to a file-local function
that builds that text itself (`instrumentLabelWrappers`), read from
the markup's shown text so an opening tag spanning lines, a quoted brace
(`title={'{'}`) or an apostrophe in a comment hides nothing), and
`option-namesakes.spec.ts` (entry and report filters, desktop and phone; the
corporate-action and transfer pickers with three same-named listings at
390 px, their full chosen labels and the exchange preview; the four ticker
selects with two listings of one fund at 390 px).
The guard cannot see builders spread over several lines or other object
kinds; grep `(name|label): *(accountDisplayName|categoryDisplayName|\w+\.name)`
when adding one, and read a picker's whole option markup, not the line with
its tag.

## 98. Per-object UI state kept when the same page shows another object

The object switcher ([#19](https://github.com/Rekenraam/rekenraam/issues/19)) reopens the same route for another account, category or
instrument, and SvelteKit keeps the page mounted across a parameter change.
The transaction workspace's open detail panel lived in that page, so a buy
opened on one instrument stayed open, with *Reverse buy* and *Correct buy*,
beside the next instrument's activity. Registers and category pages had done
the same since their switchers shipped (PR 131 review). Back and forward
between two objects of one kind do it too. State that belongs to one object
(an open detail, a pending load, an action's error) is keyed on that object's
ID, around the whole component that holds it, not on the one child someone
noticed first: the register already keyed its lifecycle actions and still
leaked the workspace. A remount drops unsaved work too, so every editor it
can drop asks before a pathname change: only New transaction did, and the
review's second round found a changed edit or correction lost on Back
without a word. Its baseline is what the form loaded, so an untouched one
closes freely. Round three found three more ways around it: the New
transaction button wrote the panel directly instead of through the guard;
an edit discarded for another row's Edit left its `leaving` flag on the
reused editor, so the next edit's Back went unasked (each opening is now
keyed); and the dirty snapshot left out the transaction type, the edit
form's direction and the payee link (*Unlink payee* keeps the name), so
changing one alone was lost. Every way to replace a
panel goes through `replacePanel`, each editor opening is its own instance,
and the snapshot lists every control the form shows. A history test reaches the second object inside the app
(the switcher, a link): two `page.goto` calls are two documents, and Back
between them is a document load the guard never sees. Named check:
`switcher-open-detail.spec.ts` (register, category, instrument; Back with an
unsaved edit, correction and New transaction) and
`transaction-edit-discard.spec.ts` (New transaction over an edit, the next
edit after a discard, type, direction or payee link alone).

Reconcile's account picker (PR 147 review) added the URL's side of the rule.
A page whose URL names the object must keep the URL and the view naming the
same one: a view restored without a navigation (*Return to reconciliation*
after a picker changed the URL) writes its object back into the URL, and so
does a view that outlives a same-route history step: replacing the picker's
own entry still left an earlier Reconcile entry, naming another account,
one Back or Forward away from an open session (round 2). Reconcile keeps
the URL on the shown session with one effect, never per entry point, and
the effect waits while SvelteKit is navigating (`navigating.to`): the
pathname still reads Reconcile until a navigation away lands, so a Start
response arriving in between rewrote the URL and cancelled the owner's
navigation to Transactions (round 3). And a
pick of the object already shown is no change, because a freshly built href
drops what the URL carried (`&commodity=`). Named checks:
`reconciliation-selection.spec.ts` → *returning to a recovered session names
its account again after a pick*, `reconcile-account-picker.spec.ts` → *Back
and Forward over Reconcile entries keep the URL on the session shown* and
*a session arriving while the owner leaves Reconcile lets that navigation
finish*, and `reconcile-link.test.ts` → `pickedReconcileHref`.

## 99. An icon imported by a name its library has renamed

Lucide keeps a renamed icon's old path as a stub that re-exports the new
component, so `import CircleAlert from '@lucide/svelte/icons/circle-alert'`
still builds, type-checks and renders after the rename. Nothing warns, and
the old name goes away in a later major release. The 2026-12-09 dependency
update found two: `circle-alert` (now `circle-exclamation-point`) and
`link-2` (now `link-horizontal`). Import every icon from its own path,
`@lucide/svelte/icons/<name>`, by the name that has its own `.svelte`
component in the package. The package root exports the old names as aliases
too (`import { CircleAlert } from '@lucide/svelte'`), where nothing tells an
alias from a current name, so root, index and dynamic imports are refused
(PR 151 review). The guard reads module references from the syntax tree
(TypeScript's for modules, Svelte's for components, markup included), not
quoted text: a backtick `import(`…`)` is a reference, a comment naming the
package is not, and a computed Lucide path is refused because it cannot be
checked. Escaped spellings (`'@lucide/\u0073velte'`) name the same module,
so every hand-written file is parsed; only generated `src/lib/paraglide` is
skipped. Named check: `icon-imports.test.ts`.

## 103. A pending-write guard that dies with its view

The reconciliation session disabled Finish while a selection save was in
flight, but kept that flag inside the view. Back, or another page, unmounted
the view and not the request. Resume then opened the selection from before the
write with Finish enabled, and Finish created a checkpoint from a selection the
owner had already changed
([#71](https://github.com/Rekenraam/rekenraam/issues/71)). When a record can be
opened again, run its writes, and every read that reopens it or replaces its
cached copy, one at a time in a queue kept by record ID outside the view and
the page. Tracking only the writes someone thought of left more gaps in the same
review: a Discard sent from the list, a status retry whose late answer put an
older selection back, and a second button (*Return*) that opened the record from
an earlier read. List every way to open the record, not only every write. Named checks: `session-queue.test.ts` and the
*waits for* and *status retry* cases in `reconciliation-open-sessions.spec.ts`.

## 115. A one-time follow-up that depends on one answer

After a save that changed a provider ID, the instrument editor asks whether to
keep the prices stored under the old one. Only the answer to that save names the
IDs it replaced, and six review rounds of PR 388 found ways to lose or misdirect
the question ([#379](https://github.com/Rekenraam/rekenraam/issues/379)): the
editor compared with the values it had opened with, a retry after a lost answer
replaced nothing, a list it did not need was still loading, the read after the
save failed and the cached one was used, and one refused withdrawal dropped the
questions behind it. Resending the unanswered save to get its answer back was
worse: it could apply a draft the owner had already corrected, and it gave up
while that answer was still being stored. An unanswered save can also still be
on its way, so the newer save takes its key, or it lands later and overwrites
the newer one. Those keys lived in the open editor, so reselecting the
instrument forgot them. And the page refreshed the list again just as the
dialog looked, so the answer it had waited for counted as outdated and it kept
asking about prices that were gone. When a step follows once from a write,
take what it is about from the server's record of that write, let the next
request name the unanswered ones instead of repeating them, and keep the open
items until each one is decided. Named checks:
`TestInstrumentUpdateReportsWhatEarlierSavesReplaced`,
`instrument-edits.test.ts` and *survives a lost answer, a failed read and a
withdrawal elsewhere* in `replaced-provider-id.spec.ts`.
