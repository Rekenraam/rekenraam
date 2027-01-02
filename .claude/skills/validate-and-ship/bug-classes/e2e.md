# Bug classes — Browser journeys and test fixtures

Part of the `validate-and-ship` review checklist. Playwright specs, sweeps,
provider stubs, worker books. Every entry shipped as a real bug in this repo.
Numbers are stable IDs cited from code comments and docs; they are not an
order and are never reused.

## 42. Browser journeys that depend on live providers or late handlers

The e2e app runs its background workers, so a real network call can add
evidence to a worker's book (#226: a live ECB fixing outranked a voided
fixture in evening CI runs). Every outbound provider goes through a
development-only stub override (`TRADING212_BASE_URL`, `MARKET_DATA_BASE_URL`)
refused outside `APP_ENV=development`. A `route.fetch()` handler still reading
a refetch when the page closes fails as "Response has been disposed" (#236):
unroute with `ignoreErrors` after each test. The once-a-minute recurring
scheduler likewise sweeps every enabled template, so a spec must not assume
nothing materializes between saving a template and its next API call (#282):
assert the occurrence the app recorded, not a `run-now` counter. Named
regressions: `TestDefaultRegistryAtSendsEveryProviderToTheOverrideHost`,
`TestLoadRefusesMarketDataBaseURLOutsideDevelopment`,
`TestRuntimeRefusesMarketDataBaseURLOutsideDevelopment`. Synthetic provider
dates must also be explicit scenario facts (#386): capture one calendar
reference and register its ex-date with the stub, rather than letting the stub
subtract elapsed UTC days independently. Keep midnight/DST stub controls and
exact provider-dividend browser dates; do not align deliberately opposite
browser/owner timezone controls.

## 49. Partial form labels matching data inside another control

The mobile account journey's `getByLabel('Name')` also matched the Parent
select when its wrapping label contained an account option with "name" in it.
Worker history made this intermittent. Match the Name field exactly on create
and edit, and seed a colliding account in the journey itself rather than
relying on another spec to expose it (`reference-data-management.spec.ts`).
Likewise, scope payment cards by a fixture's unique source identity rather
than amount/kind alone (`income-coverage.spec.ts`); repeated specs may retain
earlier equal-valued payments in the same worker's book.

## 53. Sweep that audits the sign-in screen

Every Playwright test has its own browser context, so a spec that seeds in one
test and visits routes in another is signed out and silently runs axe on the
entry screen. Sign in per test and assert the visited pathname before checking
(`route-sweep.spec.ts` `settle`).

## 57. CSP-blocked browser measurement

A screenshot helper's inline stylesheet passed isolated controls but
production `style-src 'self'` blocked it, leaving no measured glyphs (#361).
Run readable and deliberate low-contrast controls under the real policy. The
rendered-contrast helper uses CSSOM property writes and restores the original
styles; keep its 4.5:1 threshold and text-only border/icon controls. Named
cases: `rendered-contrast.spec.ts` and the real `subview-sweep.spec.ts`.

## 60. Test harness exception disclosure

A localhost provider stub returned parser input excerpts and implementation
diagnostics through `String(err)` (#373, CodeQL alert #84). Keep caught
exceptions out of HTTP responses, including development helpers. `pnpm --dir
e2e run test:stubs` exercises malformed JSON, account encoding and provider
transformation failures; both shared E2E wrappers run it before browser
journeys.

## 64. A generic heading certifying the wrong route fixture

The frontend sweep passed an instrument ID to a commodity-addressed route
(#378). Use the route's actual identity and assert the seeded instrument
heading and activity controls; an unchanged pathname and any visible heading
can still be a not-found screen. Keep these assertions locale-independent.

## 65. Cold compilation inside a browser startup deadline

The #385 fixed-clock fixture ran `go test` inside its readiness budget. A warm
local cache hid the compilation cost and both cases timed out on GitHub.
Compile test servers once in global setup, then launch their executables per
case. Retain startup limits and cache inheritance; verify with an empty
`GOCACHE`. Keep `global-setup.test.mjs` and `owner-current-reference.spec.ts`
green.

## 67. A spec finding its own entry by scanning a shared list page

The transfer-out journey looked for its bridge anywhere on `/app/transactions`
(#406). A worker's book is shared by every spec it runs, and the list's first
page holds 100 rows. Once other specs add later-dated entries, the bridge
moves to page 2 and the check fails. Locate the spec's own record through an
owned link: the POST response, then an operation or metadata link. Follow
every cursor, then assert on that record's detail view. Use `--repeat-each` to
verify, since it fills the same worker book.

## 68. A book-wide self-check read in a shared worker book

The cash-in-lieu and payment-in-lieu journeys required their own transaction
in a sample capped at 20, and the unknown-basis status journey branched on
whether the run came back `incomplete` or `failed` (#398). Other files'
findings decide both. Assert run status, counts and samples in a book the test
owns (`support/owned-book.ts`); assert a transaction's attribution through its
own diagnostic. `investments-payment-in-lieu.spec.ts` saturates an owned book
with 21 unrelated records to keep that evidence.

## 96. Numeric fixture suffixes under fuzzy search

The category switcher journey named its categories `Switch housing <suffix>`
with a millisecond timestamp suffix and counted the options a typed name found
(PR 126 review). Shared search is fuzzy, allowing about one edit per five
characters, so a desktop run's suffix one digit away from the phone run's in the
same worker book matched it: six options where four were expected. When a spec
counts or orders fuzzy search results, give its fixtures a word that stays apart
under that tolerance, such as ten random letters, never a timestamp. One
shared word behind a one-letter prefix is the same trap: the instrument
switcher's symbols `C<word>` and `W<word>` matched each other, as did the unit
fixtures *ZETA* and *BETA* (PR for [#19](https://github.com/Rekenraam/rekenraam/issues/19)'s instrument slice), so each searched value gets
its own random word. Assert within an exact group name where you can. Named
checks: `category-switcher.spec.ts` and `instrument-switcher.spec.ts` under
`--repeat-each=5 --workers=1`.

## 116. A past-dated fixture on a page that opens on the current year

Eight journeys recorded sales and receipts some days before today and read them
on Gains, which opens on the current calendar year. In the first days of January
those dates are in the previous year: the page correctly left them out and the
`app` suite went red for every pull request ([#402](https://github.com/Rekenraam/rekenraam/issues/402)).
The quiet half of the same gap is worse. A check that a record is *gone* passes
on the empty default period, and the route sweep kept passing while it audited a
Gains page without the reference book's 2026 sales.

Gains, Returns, Allocation and Reports open on the year to date; Budgets, Home
and the section overviews on the current month. A spec that dates a fixture
before today chooses a period that covers it: in the URL where the page reads
one, otherwise with `showGainsFrom` (`support/gains-period.ts`), again after
every visit. Home and the section overviews take no period at all, so a book
with fixed dates leaves them empty: seed today's activity with
`seedCurrentMonth` (`support/current-month.ts`), as the route sweep does, and
leave the reference book's own dates alone. Date a fixture today when its date
does not matter. Named checks: the specs that call `showGainsFrom`, its own
`gains-period.spec.ts`, and the figures `route-sweep.spec.ts` requires on Gains,
Returns, Allocation, Budgets, Home and the Planning and Reports overviews.
Require a figure wherever a period is chosen: the sweep first opened
Budgets on a month the book has nothing in, and nothing failed.
