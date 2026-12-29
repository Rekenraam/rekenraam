# Roadmap

The single source of truth for **what to build next, in what order** —
initiatives and the current focus within them. Governed by
`docs/product-requirements.md`.

Other questions have exactly one home each:

- Ticket acceptance, state, priority and discussion: [GitHub Issues](https://github.com/Rekenraam/rekenraam/issues).
- What ships today: [implemented features](implemented.md).
- All R-number references, including completed initiatives: [initiative index](implemented.md#roadmap-initiative-index).
- Feature design contracts: `docs/plans/` and `docs/design/`. They never define a sequence.
- Resolving a historical local code to its issue: `docs/backlog.md`.

Do not restate shipped detail here; when a focus item ships, delete it and
record the capability in `implemented.md`. Retain a short reference only when
it explains remaining scope, a dependency or an unmet gate.

Reviewed 2026-10-28 against `3b61f350`, delivery records and live GitHub issue
state. Completed maintenance, R13 and satisfied release prerequisites are in
[the capability ledger](implemented.md). This cleanup preserves the accepted
order of remaining work; it does not infer owner release acceptance.

## Direction

Build a polished, self-hosted personal-finance daily driver, with trustworthy
migration, daily planning and multi-currency support for cross-border households
and investors. Repair trust-boundary defects before adding financial producers.
The remaining execution queue is under Current focus.

The product is deliberately single-user and self-hosted. Connections are
bring-your-own-key adapters, never guaranteed coverage. Native apps,
small-business accounting, a hosted service, and broker trade execution are out
of current scope. The trade-execution decision and market analysis are retained
in `docs/reviews/competitive-analysis-2026-07.md`.

## Provider independence decision (2026-10-15)

[ADR 0017](adrs/0017-provider-independent-features-and-incomplete-data.md)
separates app delivery from online automation. Build manual/file-based workflows
and explicit partial attribution without waiting for Trading 212, another API,
or live provider samples. Missing required financial effects still need manual
input or a supported unknown-state workflow; optional enrichment may remain
unresolved with visible coverage. Provider evidence gates apply only to their
adapter mappings. Later R15 placement is sequencing, not a hard dependency for
core features or the existing event/suggestion infrastructure.

## Current plan

Do not start a new roadmap initiative until the current one has met its
acceptance criteria. Priority labels on issues express urgency; the order
below is execution order, not a chain of hard dependencies.

### Order of work

Owner decision, 2026-12-27, revised 2026-12-29. Take the first step with work
that can start now. Steps 1 to 3 can overlap; step 4 starts when all of step 2
is done, the easy removals included, and the household blockers from step 3
are fixed (owner, 2026-12-29).
While step 4 waits for the owner, take [#19](https://github.com/Rekenraam/rekenraam/issues/19)
from step 5, then step 6. The rest of step 5 waits for the household run
([#10](https://github.com/Rekenraam/rekenraam/issues/10)). Work inside a step follows the
*Dependencies* section of each issue.

1. **Backend race time** ([#168](https://github.com/Rekenraam/rekenraam/issues/168)), before it stops merges.
2. **Schema work that is hard to change once real data exists:**
   - Decide first: [#340](https://github.com/Rekenraam/rekenraam/issues/340) and [#345](https://github.com/Rekenraam/rekenraam/issues/345). This step needs
     only the decision on [#340](https://github.com/Rekenraam/rekenraam/issues/340); its table conversion can land with [#199](https://github.com/Rekenraam/rekenraam/issues/199)
     in step 4. The decision on [#345](https://github.com/Rekenraam/rekenraam/issues/345) also says whether its implementation may
     delay the household run.
   - Removals, hardest first: [#228](https://github.com/Rekenraam/rekenraam/issues/228) and [#235](https://github.com/Rekenraam/rekenraam/issues/235) change guarded investment
     records, which would need a table rebuild later. Then [#227](https://github.com/Rekenraam/rekenraam/issues/227), [#232](https://github.com/Rekenraam/rekenraam/issues/232),
     slice 1 of [#233](https://github.com/Rekenraam/rekenraam/issues/233), [#234](https://github.com/Rekenraam/rekenraam/issues/234), [#236](https://github.com/Rekenraam/rekenraam/issues/236), and the unused columns in [#226](https://github.com/Rekenraam/rekenraam/issues/226).
     Slice 2 of [#233](https://github.com/Rekenraam/rekenraam/issues/233), the category suggestion, is an entry feature and
     belongs to step 6.
   - Table changes: [#343](https://github.com/Rekenraam/rekenraam/issues/343), and any CHECK move accepted under [#46](https://github.com/Rekenraam/rekenraam/issues/46).
3. **Wrong values and lost changes.** Fix provider price correction
   ([#379](https://github.com/Rekenraam/rekenraam/issues/379)), the two ways an instrument save can undo it, a
   concurrent edit ([#391](https://github.com/Rekenraam/rekenraam/issues/391)) and a form opened earlier
   ([#398](https://github.com/Rekenraam/rekenraam/issues/398)), and recurring template overwrites
   ([#396](https://github.com/Rekenraam/rekenraam/issues/396)) before the household run. Each bullet below gives its
   own order:
   - Other forms that overwrite a newer change: [#219](https://github.com/Rekenraam/rekenraam/issues/219), then
     [#363](https://github.com/Rekenraam/rekenraam/issues/363).
   - The owner's day: [#63](https://github.com/Rekenraam/rekenraam/issues/63) has to land before [#365](https://github.com/Rekenraam/rekenraam/issues/365), which would otherwise turn
     investment Returns into an error. [#365](https://github.com/Rekenraam/rekenraam/issues/365) covers [#56](https://github.com/Rekenraam/rekenraam/issues/56) and most of [#57](https://github.com/Rekenraam/rekenraam/issues/57).
   - Links to archived records: [#364](https://github.com/Rekenraam/rekenraam/issues/364), which includes [#54](https://github.com/Rekenraam/rekenraam/issues/54). It does not have to
     wait for step 2, but is smaller after [#232](https://github.com/Rekenraam/rekenraam/issues/232) and slice 1 of [#233](https://github.com/Rekenraam/rekenraam/issues/233).
   - Exchange rates: [#362](https://github.com/Rekenraam/rekenraam/issues/362), where a date can stay without a usable rate, then
     [#103](https://github.com/Rekenraam/rekenraam/issues/103), which changes no valuation.
   - Then [#82](https://github.com/Rekenraam/rekenraam/issues/82) and [#303](https://github.com/Rekenraam/rekenraam/issues/303).
4. **Release path:** the container image built from the candidate binary
   ([#47](https://github.com/Rekenraam/rekenraam/issues/47)), which can start at any time; collapse and re-freeze ([#199](https://github.com/Rekenraam/rekenraam/issues/199)); a
   signed candidate ([#8](https://github.com/Rekenraam/rekenraam/issues/8)); a new advisory scan of its image and the owner's
   decision on the result ([#11](https://github.com/Rekenraam/rekenraam/issues/11)); then the household run with Compose
   ([#10](https://github.com/Rekenraam/rekenraam/issues/10)). Owner, 2026-12-29.
5. **The `v0.1.0` tag, then the rest of the UI overhaul.** The tag needs the
   household run, pinned accounts with the Reset Home rules and the main journey
   at realistic book size ([#19](https://github.com/Rekenraam/rekenraam/issues/19)), any other slice the run shows is needed, and a
   [check of the final candidate](#before-the-v010-tag). It does not wait for the
   whole overhaul ([#18](https://github.com/Rekenraam/rekenraam/issues/18)). The other slices follow the tag, in the order of
   [their own section](#current-product-initiative--ui-overhaul). This changes the
   2026-11-20 decision to finish the overhaul first.
6. **Refactors, other bugs and small enhancements.** A refactor lands earlier
   when a step above changes the same code. This includes schema work that only
   adds to the database, which an ordinary migration can do after the re-freeze:
   [#342](https://github.com/Rekenraam/rekenraam/issues/342), [#184](https://github.com/Rekenraam/rekenraam/issues/184), [#344](https://github.com/Rekenraam/rekenraam/issues/344) and [#357](https://github.com/Rekenraam/rekenraam/issues/357).
   Shared fixes come first here too:
   - The guard for pages that read on the write connection, slice 1 of [#341](https://github.com/Rekenraam/rekenraam/issues/341).
   - Refresh after a lost answer: [#366](https://github.com/Rekenraam/rekenraam/issues/366) for saves that use the typed API client.
     Then [#250](https://github.com/Rekenraam/rekenraam/issues/250) and [#251](https://github.com/Rekenraam/rekenraam/issues/251), which bring imports and connections under it, and what
     remains of [#77](https://github.com/Rekenraam/rekenraam/issues/77) and [#306](https://github.com/Rekenraam/rekenraam/issues/306).
   - Shared buttons that keep keyboard focus ([#255](https://github.com/Rekenraam/rekenraam/issues/255)) and shared date
     formatting ([#265](https://github.com/Rekenraam/rekenraam/issues/265), with [#67](https://github.com/Rekenraam/rekenraam/issues/67)).

### Current focus

The [UI overhaul](#current-product-initiative--ui-overhaul) is the current
product initiative (owner decision 2026-10-29); its shell #436 closed on
2026-11-09. Its remaining slices are step 5 of the [order of work](#order-of-work).
The items below give the detail behind the release and maintenance steps.

1. **Resolve the remaining owner/release gates in parallel with maintenance.**
   The accepted gate issues are collected in the
   [`v0.1.0` milestone](https://github.com/Rekenraam/rekenraam/milestone/1).
   The milestone records which issues gate the release; this document keeps
   their order. Proposals are not gates and stay out of the milestone until
   the owner accepts them.
   [#7](https://github.com/Rekenraam/rekenraam/issues/7) remains open for
   actual owner deployment/household evidence
   [#10](https://github.com/Rekenraam/rekenraam/issues/10) and owner
   image-advisory disposition
   [#11](https://github.com/Rekenraam/rekenraam/issues/11). The signed candidate workflow passed in the
   archive repository before the 2026-11-29 cutover. A hosted candidate run in
   `Rekenraam/rekenraam` must still prove the new signing identity
   ([ADR 0020](adrs/0020-release-signing-and-platform-targets.md)).
   [#8](https://github.com/Rekenraam/rekenraam/issues/8) retains the
   owner-authorized public release cut. The SQLite driver prerequisite is
   complete: go-sqlite3 v1.14.53 / SQLite 3.54.1 is admitted and built with
   `SQLITE_ENABLE_QPSG` (outcome in the [capability ledger](implemented.md)).
   Its race-suite cost is tracked under item 2, and its one open follow-up,
   the upstream FTS5 report, is
   [#38](https://github.com/Rekenraam/rekenraam/issues/38).
   Release remains on hold; these gates do not block accepted
   maintenance. Adoption assets [#9](https://github.com/Rekenraam/rekenraam/issues/9) stay P3 for later release preparation.
   See [Public-release gates](#public-release-gates) for the remaining evidence.

   **Supported household preview.** The migration freeze is lifted until a
   database worth keeping exists
   ([#197](https://github.com/Rekenraam/rekenraam/issues/197), 2026-12-15;
   it changes [#45](https://github.com/Rekenraam/rekenraam/issues/45)
   decision 1, which froze the chain on 2026-11-26). It returns before the
   first household database
   ([#10](https://github.com/Rekenraam/rekenraam/issues/10)) is created or
   `v0.1.0` is cut, whichever comes first, right after the chain collapses
   into one baseline. [#199](https://github.com/Rekenraam/rekenraam/issues/199)
   owns the collapse and the re-freeze. Until then a CHECK change is a baseline edit; proving SQLite's
   CHECK-change procedure
   [#46](https://github.com/Rekenraam/rekenraam/issues/46) is preparation for
   after the re-freeze and blocks nothing. [#45](https://github.com/Rekenraam/rekenraam/issues/45) also
   covers the container image. The household runs Compose (owner, 2026-12-29), so
   the image built from the candidate binary
   ([#47](https://github.com/Rekenraam/rekenraam/issues/47)) is required before
   the dry run. Publishing it to GHCR at the release cut
   ([#48](https://github.com/Rekenraam/rekenraam/issues/48)) is still an open
   decision.
2. **Track the remaining bounded maintenance follow-ups.**

   - [#14](https://github.com/Rekenraam/rekenraam/issues/14), P3:
     investigate the capital-return reversal browser stall on recurrence.
     [Fresh bounds and scoped diagnostics](reviews/capital-return-stall-2026-10-29.md)
     retain the unconfirmed cause; failure traces include DOM/network evidence
     for this spec and separate reversal-phase timings.

   Backend race cost stays under
   [ADR 0016](adrs/0016-native-backend-test-resources.md) monitoring. Its
   latest results:

   - **Act** does not fire: in the latest matched uncached `-p 2` full gates
     (2026-11-29, threshold host pinned to six CPUs), every package in both
     `main` runs stayed below 270 s.
   - **Investigate, method (b)** fires: on 2026-12-27 the latest six
     successful `main` CI runs put `internal/app` at a median of 217.827 s,
     above 210 s, as on 2026-12-12 (225.012 s). One `main` run hit the
     five-minute deadline on 2026-12-24.
     [#168](https://github.com/Rekenraam/rekenraam/issues/168) owns the
     investigation.
   - **Investigate, method (a)** has not run: three interleaved uncached
     `internal/app` runs on the ten-CPU reference host. Either median above
     210 s is enough, so it is no longer needed to decide the trigger.

   The 30% headroom objective also remains open.

3. **Continue independent readiness work.**
   Translation-specific testing and native terminology review
   ([#1](https://github.com/Rekenraam/rekenraam/issues/1)) follow `v0.1.0`.
   Use the [review packet](reviews/localization-native-review-2026-10-13.md)
   for each shipped non-English locale. Spanish, French and German stay in
   source until each is complete and reviewed.
   The TypeScript 7 upgrade
   ([#2](https://github.com/Rekenraam/rekenraam/issues/2)) still waits for
   `openapi-typescript`: on 2026-12-27 its latest release, 7.13.0, accepts only
   TypeScript 5. `svelte-check` 4.8.2 now accepts 7.1. Recheck when considering
   the upgrade.

### Current product initiative — UI overhaul

Implement the owner-approved [Home and navigation design](design/home-and-navigation.md)
recorded in [commit `892099d`](https://github.com/Rekenraam/rekenraam/commit/892099d994a7c3458d525e34f221e9913c645a74),
with its [v3 mockup](design/home-mockup/README.md). The design is approved;
its header, registry, tab-route, hide-amounts, shared-search and attention slices
#455–#459 and section-owned paths #460 are delivered. Home #437 is closed,
and the shell #436 closed on 2026-11-09. The owner made the overhaul the
current initiative on 2026-10-29, after the maintenance items then remaining were judged not to
block it. [#19](https://github.com/Rekenraam/rekenraam/issues/19) comes before the `v0.1.0` tag; the
other remaining slices follow it, unless the household run
([#10](https://github.com/Rekenraam/rekenraam/issues/10)) shows that one is needed sooner
(owner, 2026-12-29; see [Order of work](#order-of-work)).
[#14](https://github.com/Rekenraam/rekenraam/issues/14), owner-dependent
readiness and release evidence continue meanwhile.

Deliver incrementally, tracked in [#18](https://github.com/Rekenraam/rekenraam/issues/18), in this order:

1. **Shell and search (#436, closed 2026-11-09):** replace the sidebar and duplicate top bar with
   a light header (Home, section links that open each section's Overview, a
   Review button, settings menu), a tab row of real page routes driven by one
   route registry, hide amounts, compact shared search and one attention read
   for counts. Header, registry and tab routes #455 are delivered (see the
   capability ledger). Hide amounts #456, search #457 and attention read/Review
   count #458 are delivered. Its posted-currency pricing-discovery follow-up
   #464, durable posted-only historical targets #465 and their shared demand
   read #466 and restart-safe future-demand deferral #471 are delivered;
   report-specific conversion coverage remains the
   consumer's responsibility.
   Section-owned Ledger and Planning paths #460 are delivered with legacy
   redirects; #448 has replaced the temporary Accounts list with Ledger
   Overview. Page actions, widths and `?` help #459 are delivered and closed;
   the shared Home → register → reconciliation journey is [#19](https://github.com/Rekenraam/rekenraam/issues/19)'s acceptance.
   The last acceptance item, menus and search passing axe in every locale,
   closed #436 on 2026-11-09.
2. **Home (#437):** two-line briefing, central command bar, shortcut tiles led
   by Add transaction, compact default My Home and real-size More to explore
   widgets, backed by a composed Home read and a shared transaction-entry
   dialog. Its status line links to the **Review page** ([#22](https://github.com/Rekenraam/rekenraam/issues/22),
   delivered 2026-11-30), which lists everything needing attention and the status of
   background work. Split into
   #476 (composed read and briefing), #477 (command bar, shortcuts and entry
   dialog), #478 (My Home widgets) and #479 (More to explore), all delivered;
   #437 closed 2026-10-31. The Transfer tile and transfer entry (#481: same-
   and cross-currency, posting days and a fee on Bank fees) were delivered
   2026-11-01, reopened on review and repaired twice the same day (fee and
   conversion days, server transfer shape and restatement, stored transfer
   choices, journals no editor restates locked to what they describe).
   Linking a statement row to a transfer entered by hand (#485) was delivered
   2026-11-01 (±5-day window). Pairing two imported rows into one transfer is
   its own issue with its correction and provenance contract ([#25](https://github.com/Rekenraam/rekenraam/issues/25)). Currency
   sub-accounts on demand for multi-currency providers ([#24](https://github.com/Rekenraam/rekenraam/issues/24)) follow once its
   parent-posting, migration, historical-reconciliation and report-total
   questions are decided. The reconciliation out-of-date rule with its
   account-list state and Home widget (#482) was delivered 2026-11-18. Pinned
   accounts on the Accounts widget arrive with [#19](https://github.com/Rekenraam/rekenraam/issues/19) and entered values in the
   briefing with [#23](https://github.com/Rekenraam/rekenraam/issues/23).
3. **Shell look (owner, 2026-11-01):** olive two-tint header rows
   with the current section as a joined tab (#489, delivered 2026-11-08) and
   a *Search Ctrl K* button opening the centred search (#490, delivered
   2026-11-08). One selected style for chips and view toggles ([#32](https://github.com/Rekenraam/rekenraam/issues/32)), found
   while delivering #489, waits for the owner's choice of style. The
   task rail was withdrawn on 2026-11-05: where a right-hand panel earns its
   place is under [side panels](design/home-and-navigation.md#side-panels),
   and report filters ([#26](https://github.com/Rekenraam/rekenraam/issues/26)) moved to *Deliberately later*.
   **Transaction entry (owner, 2026-11-05), tracked in #491:** one *New
   transaction* workflow from every entry point, with modes chosen by
   account context ([design](design/home-and-navigation.md#transaction-entry)).
   Slices in order: shell, four stable tabs, shared entry context and editable account (#506, delivered 2026-11-05);
   Investment mode and settlement candidates (#507, delivered 2026-11-07); preservation across
   changes (#508, delivered 2026-11-08); #491 is closed. *Move to account…* for posted transactions ([#27](https://github.com/Rekenraam/rekenraam/issues/27)) is
   independent and starts with an audit of the existing edit and correction
   paths.
4. **Pages in their new places**, in any order after #436: settings in five
   pages with Trash moved to Transactions › Deleted and export to Reports
   (#446) delivered 2026-10-31; Import views (#447) and Ledger overview,
   Institutions and brokerages (#448) delivered 2026-11-13. Ledger › Payees
   (#443) delivered 2026-11-21, and tag management under Categories (#444)
   delivered 2026-11-22. Planning and Reports overviews (#450) delivered
   2026-11-25.
5. **Object navigation ([#19](https://github.com/Rekenraam/rekenraam/issues/19)):** the switcher as scoped search, pinned
   accounts and breadcrumbs, after #448. Review D11 (decided 2026-11-28,
   #449) sets six pins for everyday accounts, brokerages in their own group,
   and a switcher search that covers institution and country. The account
   switcher on registers, grouped and searchable by institution and country,
   was delivered first (2026-12-04), then the category switcher as a tree with
   hierarchy breadcrumbs (2026-12-05) and the instrument switcher, held
   first (2026-12-06), and Reconcile's account picker (2026-12-08). Pins
   follow, before the `v0.1.0` tag. *Recent*, balances in the switcher and the
   brokerage breadcrumbs ([#394](https://github.com/Rekenraam/rekenraam/issues/394)) come after it (owner, 2026-12-29).
6. **Personalization (#438):** delivered.
7. **Search depth ([#16](https://github.com/Rekenraam/rekenraam/issues/16)):** prefilled expense entry from a payee result with
   its last-used category, and full-text transaction search.
8. **Widget depth ([#17](https://github.com/Rekenraam/rekenraam/issues/17)):** lazy expanded returns, allocation and forecast
   charts, then further widgets for existing capabilities: the forecast's
   lowest balance and first negative date ([#34](https://github.com/Rekenraam/rekenraam/issues/34)), savings rate ([#35](https://github.com/Rekenraam/rekenraam/issues/35)) and
   cash runway ([#36](https://github.com/Rekenraam/rekenraam/issues/36)), each from an existing read with no widget-only rule.
9. **Power use**, any time after #436: compact and comfortable density for
   registers and transactions ([#20](https://github.com/Rekenraam/rekenraam/issues/20)) and two-key navigation shortcuts ([#21](https://github.com/Rekenraam/rekenraam/issues/21)).

Navigation decisions (#435) are recorded in the design, and the
[navigation prototype](design/navigation-prototype/README.md) shows the
result after two owner reviews. Preserve every existing route (kept or
redirected) and financial contract, explicit scope/completeness,
localization, both themes and usable phone/keyboard flows. README
screenshots ([#9](https://github.com/Rekenraam/rekenraam/issues/9)) follow #436 and #437.
R7a's broader entry helpers and configurable shortcut presets remain separate.

## Deliberately later

These are valuable, but they are not allowed to displace the current plan:

- R6: XLSX and OFX/QFX adapters, import matching, per-split mapping, batch
  rollback, and richer import history. `docs/plans/import-plan.md` retains the detailed
  data, lifecycle, and acceptance design.
- Import rules **beyond the R5 v1 fence**: regex and amount predicates,
  retroactive re-run over committed transactions, and a rule audit trail.
  Also duplicate payee merge, bulk recategorization and a dedicated import
  review inbox beyond the existing `needs_review` filter/approval flow.
- R15 connections expansion, in this order (adopted 2026-08-05):
  **IBKR Flex Query → GoCardless EU/UK banks**, then SimpleFIN Bridge (US)
  later. Further event-family mappings extend the existing dividend producer;
  adapter evidence gates are listed below. CSV mapping-profile presets for
  API-less brokers (Trade Republic, DeGiro, Raisin, HL/AJ Bell/ii) are R5
  documentation-plus-fixtures tasks, not adapters. All bring-your-own-key;
  assessment matrix, free-vs-paid verdicts, and slice designs in
  `docs/plans/connections-plan.md`. Both first slices carry blocking
  provider-verification preconditions for their online adapters — see that plan.
  These do not block shared manual/file workflows or unrelated app features.
- R7a daily-entry convenience: transaction templates, payee defaults, saved
  views, and keyboard-first entry plus general entry review/edit helpers such
  as previous/next entry, open/edit, save-and-next, duplicate, split, and
  audit-safe bulk changes. Add user-customizable action bindings and selectable
  shortcut presets modelled on Rekenraam, Quicken, Microsoft Money, and other
  documented schemes (for example, an MS Money-style `Ctrl+M` reconciled
  action). Presets are starting points rather than claims of full compatibility:
  conflicts and platform differences must be visible, commands must remain
  discoverable and have mouse/touch equivalents, and no shortcut may bypass
  reconciliation guards, confirmations, or audit history.
- R14 receipts & attachments: proposed durable attachment storage (requires
  accepting the open attachment product decision), receipt capture with in-browser OCR, and a
  match-or-draft inbox using the reserved draft-producer workflow —
  `docs/plans/receipts-plan.md`. R14a remains outside announcement gates;
  its historical placement decision is recorded in the capability ledger.
- General report snapshots beyond R18’s saved operational investment
  gains/statement documents, multi-user, and household features. Core
  reporting-currency conversion remains part of the existing report surface.
- Geographic allocation [#29](https://github.com/Rekenraam/rekenraam/issues/29),
  constituent look-through [#28](https://github.com/Rekenraam/rekenraam/issues/28)
  and advisory rebalancing [#12](https://github.com/Rekenraam/rekenraam/issues/12)
  remain independent P3 extensions requiring accepted contracts. #411 delivers
  direct instrument targets and the named Investment pool independently, at
  the owner's request on 2026-11-06. Rebalancing depends on its target model;
  no trade execution is implied. Bounded allocation revision-history reads
  remain a P3 follow-up in [#30](https://github.com/Rekenraam/rekenraam/issues/30).
- Large-investment-book returns measurement
  [#13](https://github.com/Rekenraam/rekenraam/issues/13), P3: measure the
  live read (including `instruments=true`) and saved runs against the #405
  baseline. The current large-book harness seeds no investments; this is
  evidence work, not a gate for accepted R13 delivery.
- Values you enter [#23](https://github.com/Rekenraam/rekenraam/issues/23):
  house, vehicle and pension values with a per-account update interval, so
  net worth reports them as missing or out of date like prices. Storage is
  decided ([ADR 0021](adrs/0021-entered-asset-values.md): dated values beside
  the ledger, never postings); ready in three slices. #437 and [#22](https://github.com/Rekenraam/rekenraam/issues/22) (both delivered) did not
  wait for it; its values join the Review page's lines when it lands.
- Savings goals [#37](https://github.com/Rekenraam/rekenraam/issues/37):
  targets and progress over account balances, never postings. Needs an
  accepted plan and a product-requirements change before any slice.
- Report filters taking less space above the figures
  [#26](https://github.com/Rekenraam/rekenraam/issues/26): a compact
  filter bar or a right-hand panel, chosen after a task check. Other
  side-panel candidates (import row review, budget totals) are listed under
  [side panels](design/home-and-navigation.md#side-panels).
- Original maintainability candidates 7–13 remain
  [explicitly deferred without issues](reviews/maintainability-audit-2026-10-24.md#explicitly-deferred-inventory-original-ranks-713).
  Revisit only on the recorded trigger and refreshed evidence; open a bounded
  issue then if justified.

### Reference history after household testing

Prepare the v0.1 testing candidate on the shipped dated-edit contracts (owner
decision, 2026-11-20). The household run does not wait for the UI
overhaul (owner, 2026-12-27; see [Order of work](#order-of-work)). Record examples
encountered during the household dry run ([#10](https://github.com/Rekenraam/rekenraam/issues/10)). After testing, resume on
[#58](https://github.com/Rekenraam/rekenraam/issues/58) with the candidate
revision, any changed behavior, and what the household actually needed.
[#43](https://github.com/Rekenraam/rekenraam/issues/43) and [#44](https://github.com/Rekenraam/rekenraam/issues/44) await that decision. The unchanged-link fix in [#54](https://github.com/Rekenraam/rekenraam/issues/54)
and the existing release gates can proceed independently. Keeping the model,
changing a particular reader or editor, and a targeted storage change remain
open outcomes. [Research, alternatives and June experiment](reviews/reference-history-after-v0.1-testing.md)

### Adapter evidence gates

These follow-ups need verified provider semantics before automatic admission:

| Adapter-only follow-up | Required evidence |
|---|---|
| [#3](https://github.com/Rekenraam/rekenraam/issues/3), Trading 212 execution cancellations | Execution identity, cancellation/revision relationship and financial effects |
| [#4](https://github.com/Rekenraam/rekenraam/issues/4), Trading 212 splits | Ratio, effective date and entitlement payloads |
| [#5](https://github.com/Rekenraam/rekenraam/issues/5), provider short/cover rows | Explicit provider side semantics and representative payloads |
| [#6](https://github.com/Rekenraam/rekenraam/issues/6), Twelve Data splits | Unambiguous forward/reverse ratio and effective-date semantics |

These gates apply to those mappings alone. Manual operations, file workflows,
other adapters and existing reviewed suggestions retain their own acceptance.

## Competitor and parity check

Keep `docs/competitor-comparison.md` as the maintained parity matrix and
`docs/reviews/competitive-analysis-2026-07.md` as the dated deep dive. Before declaring
each roadmap initiative complete, update the comparison's implication section
and record either the parity gained or the deliberate gap retained.

The [comparison's 2026-10-26 local status update](competitor-comparison.md)
records the delivery boundaries at that review date. #411 now adds direct
instrument targets independently; geographic exposure ([#29](https://github.com/Rekenraam/rekenraam/issues/29)), constituent
look-through ([#28](https://github.com/Rekenraam/rekenraam/issues/28)), advisory rebalancing ([#12](https://github.com/Rekenraam/rekenraam/issues/12)), R6 import depth and R7a
convenience remain deliberate gaps.
The UI overhaul's shell, Home and moved pages have shipped; object navigation,
search and widget depth remain in [#18](https://github.com/Rekenraam/rekenraam/issues/18).
It changes no financial metric or tax parity claims.
Actual's import/rules and PocketSmith's planning workflows justify auditing
everyday migration and planning usability. Verify the core journeys before
expanding integrations; provider signup/coverage claims need fresh
adapter-specific evidence. These are product inferences from the dated review,
not market-wide uniqueness or full metric/tax parity claims.

## Public-release gates

Release readiness is a parallel track; announcement and marketplace listing
remain separate from local daily-driver delivery. Completed prerequisites are
recorded in [the capability ledger](implemented.md#completed-announcement-prerequisites).
Dated engineering reviews establish their recorded scenarios; a release
candidate needs fresh evidence for its actual baseline.

### Household preview

- Fix another instrument's price in valuations
  ([#379](https://github.com/Rekenraam/rekenraam/issues/379)), a corrected provider ID undone by a simultaneous edit
  ([#391](https://github.com/Rekenraam/rekenraam/issues/391)) or by a form opened earlier
  ([#398](https://github.com/Rekenraam/rekenraam/issues/398)), and recurring amounts reverting on a stale save
  ([#396](https://github.com/Rekenraam/rekenraam/issues/396)).
- Collapse the migration chain into one baseline, then re-freeze it
  ([#199](https://github.com/Rekenraam/rekenraam/issues/199)): set
  `migrationsFrozen` in `backend/migrations/freeze_test.go` and take a new
  upgrade seed from the frozen baseline.
- Install a signed candidate built at or after the re-freeze commit. The
  household database must upgrade in place through `v0.1.0`. The household
  runs Compose, so install the image from [#47](https://github.com/Rekenraam/rekenraam/issues/47): the development Dockerfile
  compiles its own binary, not the signed one.
- Scan the exact image that will run in Compose and record its digest, scan
  evidence and the owner's advisory decision ([#11](https://github.com/Rekenraam/rekenraam/issues/11)) before
  entering real data (owner, 2026-12-29).
- Verify the backup and restore workflow on the intended deployment before
  entering real data. Note any wording problems you meet under [#1](https://github.com/Rekenraam/rekenraam/issues/1);
  the native review itself comes after `v0.1.0`.

### Before the v0.1.0 tag

Accepted gate issues carry the
[`v0.1.0` milestone](https://github.com/Rekenraam/rekenraam/milestone/1).

- Run the documented release preflight and record candidate/deployment identity.
- Complete the actual owner household dry run, including import, entry,
  reconciliation, reports, export, backup and tested restore ([#10](https://github.com/Rekenraam/rekenraam/issues/10)).
  Synthetic automated acceptance does not substitute for that dry run.
- Deliver pinned accounts, the Reset Home rules and the main journey ([#19](https://github.com/Rekenraam/rekenraam/issues/19)):
  Home → register → entry → reconciliation, at realistic book size, on desktop,
  phone and keyboard. Run these checks and the accessibility acceptance in
  one enabled locale. The release may ship English alone or with Dutch,
  Russian or both. Translation-specific testing follows the tag. Deliver any
  other UI slice the household run shows is needed. The rest of the UI overhaul
  ([#18](https://github.com/Rekenraam/rekenraam/issues/18)) does not hold the tag (owner, 2026-12-29).
- Check the final candidate when it differs from the build used in the household
  run, and record the exact artifact tested. First upgrade a copy restored from
  a verified household backup and run the [self-check](upgrades.md#upgrade). Then
  repeat entry, reconciliation, export, backup and restore, and every other
  workflow changed since the run, such as CSV import or reports. A short repeat
  of each is enough.
- Record an explicit list of investment limits. Record the final candidate's
  image digest alongside the advisory decision ([#11](https://github.com/Rekenraam/rekenraam/issues/11)). Carry forward the
  household evidence and decision if the digest matches. If it differs, scan
  the final image and record a new owner decision for that digest before the tag.
- Confirm the migration chain is re-frozen ([#199](https://github.com/Rekenraam/rekenraam/issues/199); at this cut if the
  household database has not done it first) and every migration's checksum is
  pinned.

### Public repository hygiene

Maintain `LICENSE`, `SECURITY.md`, dependency scanning and private disclosure
paths. Confirm complete-history secret-scan evidence and GitHub secret-scanning
and push-protection settings for the candidate; a checkout alone cannot
establish remote settings. The
[dated deployment audit](reviews/deployment-audit-2026-10-18.md) supplies bounded
historical evidence; actual settings/custody acceptance remains [#10](https://github.com/Rekenraam/rekenraam/issues/10) and
runtime-image disposition remains [#11](https://github.com/Rekenraam/rekenraam/issues/11).

### Before public announcement or marketplace listings

1. Complete native terminology sign-off for each shipped non-English locale
   ([#1](https://github.com/Rekenraam/rekenraam/issues/1)) after the `v0.1.0` tag. Use the
   [review packet](reviews/localization-native-review-2026-10-13.md).
2. Produce signed release artifacts with checksums and reproducibility notes
   [#8](https://github.com/Rekenraam/rekenraam/issues/8). The owner accepted
   Sigstore keyless GitHub Actions OIDC/Cosign and initial Linux amd64/arm64
   targets on 2026-10-28 ([ADR 0020](adrs/0020-release-signing-and-platform-targets.md)).
   Complete the manual candidate workflow's native-platform, signature/tamper
   and preflight evidence; preserve the
   [reproducibility conditions](developer-workflow.md#reproducibility).
   Actual publication remains a separate owner-authorized release cut, with
   all migration checksums pinned.
   Future Wails/Windows packaging can add Authenticode before final checksums;
   no desktop implementation or Windows signing-provider choice is implied.
   Proposed in [#45](https://github.com/Rekenraam/rekenraam/issues/45) and not accepted: a public multi-architecture image
   ([#48](https://github.com/Rekenraam/rekenraam/issues/48)), published at
   the release cut, as the artifact marketplace listings consume.
3. Prepare adoption assets [#9](https://github.com/Rekenraam/rekenraam/issues/9):
   seeded demo, README screenshots and a short migration walkthrough, leading
   with exact decimals, append-only versions and trial balance for the
   plain-text-accounting audience.

Deployment acceptance remains required ([#10](https://github.com/Rekenraam/rekenraam/issues/10)). An internet-exposed installation
requires HTTPS, retained secret-key configuration and actual owner MFA enrollment,
plus the current operator/security checks in
[deployment guidance](deployment-security.md). Trusted-device management and
authentication-event APIs lack management screens; record those limits rather
than inferring a deployment's safety from closed implementation issues.

## Open product decisions

Resolve these only when their related slice becomes current work:

- The highest-priority mobile workflow, beyond the required responsive core.
- Whether to run the one-OS desktop spike now that a stable Wails v3 exists
  ([#50](https://github.com/Rekenraam/rekenraam/issues/50), proposed
  2026-11-14, after the `v0.1.0` tag). Native desktop apps stay out of scope
  until an ADR supersedes that requirement; see the
  [feasibility review](reviews/desktop-application-feasibility-2026-09-19.md).
- Whether an optional read-only MCP server fits the product direction
  ([#49](https://github.com/Rekenraam/rekenraam/issues/49), proposed
  2026-11-14).
- Attachment storage, retention, access-control, backup and encryption model.
  A proposed resolution exists in [the receipts plan](plans/receipts-plan.md)
  (R14a); accepting it is required before changing the current attachment scope.
