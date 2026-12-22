# SQLite 3.55.0 driver admission review

[Issue #149](https://github.com/Rekenraam/rekenraam/issues/149) evaluates
[go-sqlite3 v1.14.55](https://github.com/mattn/go-sqlite3/releases/tag/v1.14.55),
the version proposed in [#200](https://github.com/Rekenraam/rekenraam/pull/200).
That dependency bump was closed without merging.
The matched comparison uses canonical main at `3937648c` (v1.14.53 / SQLite
3.54.1) and the original [PR #210](https://github.com/Rekenraam/rekenraam/pull/210)
head `23a56027` (v1.14.55 / SQLite 3.55.0). Both use the same schema, native
features, durability settings and connection policy.

## Source verification

Downloaded the [official 3.55.0 amalgamation](https://www.sqlite.org/2026/sqlite-amalgamation-3550000.zip)
and compared its `sqlite3.c` byte for byte with the module's
`sqlite3-binding.c` after removing the five leading wrapper lines and the
trailing `#else // USE_LIBSQLITE3` block. The files are identical. Their
SHA3-256 also matches the [SQLite release log](https://www.sqlite.org/releaselog/3_55_0.html).
The original review's rebuild from [SQLite's tagged source](https://github.com/sqlite/sqlite/tree/65ceee7c97b1ec3db2c2e76a78f3c254abc1d473)
has the same SHA-256. `go mod verify` passed on the candidate.

| Artifact | Identity |
|---|---|
| Go module checksum | `h1:U2ipyCnQu8LPVzG8ukhA10DbSje3G/Dr9NOV4oGd31g=` |
| Official and wrapper-stripped `sqlite3.c` SHA-256 | `d16663a4682aed21b2e595c68d94758b94c1efba655636093cf18f12b4c1df5a` |
| Official and wrapper-stripped `sqlite3.c` SHA3-256 | `0ec0baba5c3f7d2a1b50193495f90d4336bf218d7d10ee29af0c7dedf16d3156` |
| Wrapped `sqlite3-binding.c` SHA-256 | `b73303adf89b7ecd923ce969838b37ab40a1fbc27c4144430c9578d9d8a4ec07` |
| SQLite source ID | `2026-12-07 14:18:39 c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985` |

## Correctness

The retained [C engine admission probe](fixtures/native-sqlite-engine-admission-probe.c.txt)
and [Go driver probe](fixtures/native-sqlite-upstream-probe.go.txt) passed.
The C probes used the official amalgamation with GCC 15.2.0 and
`-O1 -DSQLITE_THREADSAFE=1 -DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_QPSG`.
The JSON, index, independent scan and update controls returned their expected
values. The candidate fingerprint reported SQLite 3.55.0 with `ENABLE_FTS3`,
`ENABLE_FTS5`, `ENABLE_QPSG`, `ENABLE_RTREE`, `MAX_SCHEMA=10000000` and
`THREADSAFE=1`. The native feature, migration-planner and reused-reader
integrity tests passed in the original evaluation.

The [FTS5 WAL probe](fixtures/fts5-integrity-stale-structure-probe.c.txt)
on the authenticated engine exited **1** without the refresh. The second and
third integrity checks on the reused reader reported an FTS5 checksum
mismatch on an undamaged file. With the refresh, all checks on the undamaged
file passed and the probe exited **0**. Both runs detected actual damage.
Keep `refreshFTS5StructuresTx` and the existing bare-pragma canary. The
upstream report remains open. [#38](https://github.com/Rekenraam/rekenraam/issues/38)

Provider split ratios use integer columns whose schema bounds are 1 to
1,000,000,000. SQLite 3.55.0's conversion of out-of-range JSON integers to
floating point leaves these comparisons unchanged.

## Go driver changes

The v1.14.53 to v1.14.55 driver update retains healthy connections after
transaction cancellation. If cleanup leaves a transaction open, the driver
invalidates the connection. Other wrapper changes reset successfully
executed statements promptly and release SQLite's locks before re-raising
panics from registered Go callbacks.
[Cancellation and rollback](https://github.com/mattn/go-sqlite3/pull/1464) ·
[Statement reset](https://github.com/mattn/go-sqlite3/pull/1469) ·
[Callback panics](https://github.com/mattn/go-sqlite3/pull/1477)

The [retained cancellation probe](fixtures/sqlite-driver-cancelled-transactions.go.txt)
uses a temporary file with WAL, FULL synchronous mode, the statement cache
disabled and one writer connection. It counts physical opens after 20
cancelled write transactions and verifies after each cancellation that the
original committed row is the only row present.

| Driver | Engine | Physical connections opened | Final committed rows |
|---|---|---:|---:|
| v1.14.53 | 3.54.1 | 21 | 1 |
| v1.14.55 | 3.55.0 | 1 | 1 |

This demonstrates less connection churn after successful rollback. It
measures connection reuse, with the same transactional result in both runs.
Copy the fixture to a temporary path ending in `.go` and use
`./scripts/go-backend.sh run <path>` with each module pin.

## Published advisories

| Advisory | Upstream version assessment |
|---|---|
| [CVE-2026-156329](https://security-tracker.debian.org/tracker/CVE-2026-156329) | VACUUM crash. The upstream fix is in 3.55.0. |
| [CVE-2026-156330](https://security-tracker.debian.org/tracker/CVE-2026-156330) | FTS5 memory leak. The upstream fix is in 3.55.0. |
| [CVE-2026-154740](https://security-tracker.debian.org/tracker/CVE-2026-154740) | FTS5 heap buffer overflow. The affected range includes 3.55.0. |

The 3.55.0 candidate narrows the set of known defects and still carries
published FTS5 issues. These are upstream version findings. For this
evaluation, the security improvements support prioritizing a tagged driver
that includes the later FTS5 fixes. The 3.55.0 candidate remains on hold
given that residual risk and the race-gate evidence.

## Uncached full backend gate

### Eight-CPU workspace

Ran `GOFLAGS=-count=1 GO_PHASE_TIMINGS=1 ./scripts/test-backend.sh` as a
non-root user with the normal `-race -p 2 -timeout=5m` gate. The workspace
reported eight AMD EPYC 3251 vCPUs, `GOMAXPROCS=8`, Go 1.27.5 on Linux
amd64, and no cgroup CPU quota. Test scratch files used tmpfs for both trees.
The first pair ran baseline then candidate. The second reversed that order.
The [structured evidence](sqlite-driver-admission-2026-12-21.json) records
package results and compile and test phase timings.

| Pair | Revision | Application (s) | API (s) | Full gate |
|---|---|---:|---:|---|
| 1 | Baseline | 273.213 | 186.911 | Pass |
| 1 | Candidate | 300.277 (timeout) | 293.678 | Fail |
| 2 | Candidate | 300.401 (timeout) | 214.447 | Fail |
| 2 | Baseline | 300.243 (timeout) | 255.093 | Fail |

The application package reached the 300 s deadline in both candidate runs
and in the second baseline run. Timeout values are lower bounds on
completion. The API timing difference reversed between pairs. CPU accounting
also shows substantial competing work. Across the two candidate test phases,
`/proc/stat` sampled roughly every five seconds puts estimated CPU
time outside the gate at about **1,626** and **1,119** CPU-seconds,
respectively, compared with about **1,642** and **1,564** CPU-seconds in the
gate itself (GNU time user plus system). The second baseline run had an
estimated **1,357** CPU-seconds outside the gate and **1,598** in it. The
first baseline run lacks a competing CPU estimate. Its starting one-minute
load average was **16.53**. The
variable load and timeouts prevent a reliable estimate of the driver's
relative race cost from these runs. The earlier admission used a six-CPU
reference host.

### Earlier cloud observations

The [PR reviewer](https://github.com/Rekenraam/rekenraam/pull/210#pullrequestreview-6447033753)
measured the same revisions in two matched pairs on a four-CPU cloud
container, reversing the engine order in the second pair. All four runs
reported the same three root-only backup failures tracked in
[#150](https://github.com/Rekenraam/rekenraam/issues/150).

| Package | Baseline (s) | Candidate (s) | Median change |
|---|---:|---:|---:|
| `internal/app` | 248.6, 262.6 | **288.5**, **274.8** | +10.2% |
| `internal/api` | 225.4, 233.2 | 259.2, 244.3 | +9.8% |

Both candidate application timings crossed 270 s on that host. Neither
baseline timing crossed it. The original evaluation used a different
four-CPU-quota cloud machine and older revisions (`4ea50c15` / `0b3d105b`).
Both pairs there hit the 300 s package deadline in the API and app packages
on each driver. Those timeouts give lower bounds. The single isolated
application run on that machine (326.129 s baseline, 311.184 s candidate)
used `-p 1 -timeout=10m` and has a different execution schedule from the
full gate.

Hosted runs are observations. The review found candidate application times
of 139.0 s, 193.1 s and 270.2 s, and a 152–242 s range across six successful
main runs (median 213.6 s). [#168](https://github.com/Rekenraam/rekenraam/issues/168)
tracks main's race-suite cost under ADR 0016's 210 s investigate threshold.

The [first hosted race failure](https://github.com/Rekenraam/rekenraam/actions/runs/50773299113/job/156681058504)
was `TestPayeeSuggestionsAllowConcurrentTransactionSave/runtime`. Its
writer-pool assertion ran after the save had already started. Main fixed the
test in [`929ad8d`](https://github.com/Rekenraam/rekenraam/commit/929ad8da33afd4215851fe857380121e1d271f6f),
which the candidate included through merge `1ed56200`. The
[hosted race gate on that code head](https://github.com/Rekenraam/rekenraam/actions/runs/50826382573/job/156862125459)
passed. The original integrated build, five release-preflight browser cases
and both hosted browser smoke jobs also passed.

## Production-query cost

The [retained fixture](fixtures/sqlite-driver-production-query-cost-2026-12-21.go.txt)
uses the production connection policy (WAL/FULL and statement cache off) and
the query paths from the 3.54.1 admission. Its register path uses the current
register service and includes additional work, so compare it within this
review. Copy the fixture into `backend/internal/app/sqlite_driver_production_query_cost_test.go`
in both trees and run:

```sh
SQLITE_DRIVER_COST=1 ./scripts/go-backend.sh test ./internal/app \
  -run '^TestSQLiteDriverProductionQueryCost$' -count=1 -v
```

Ran six consecutive pairs on the eight-CPU workspace, reversing engine
order each pair. The fixture warms each path with 100 calls. The timed
windows ranged from 2.4 to 10.8 seconds per path. Values are medians in
microseconds per operation. The structured evidence retains every sample
and elapsed window.

| Production path | Iterations per sample | Baseline (µs/op) | Candidate (µs/op) | Median change |
|---|---:|---:|---:|---:|
| Accounts batch, 2 IDs | 20,000 | 236.79 | 273.05 | +15.3% |
| Commodities batch, 2 IDs | 20,000 | 159.22 | 152.05 | −4.5% |
| Enrich 2 transaction records | 10,000 | 464.42 | 436.72 | −6.0% |
| Transaction by ID | 10,000 | 432.02 | 445.86 | +3.2% |
| List transactions, page 50 | 1,000 | 6,139.33 | 5,041.23 | −17.9% |
| Account register, page 50 | 1,000 | 5,525.56 | 4,056.83 | −26.6% |

Every path changed direction across pairs. For example, the list was 45.0%
slower in one pair and 47.1% faster in another. The medians describe this
fixture on this workspace; the spread leaves the direction of the driver's
effect unresolved.

The original cloud samples measured windows as short as 29 ms and showed
large between-run swings. The reviewer's five additional cloud pairs
produced median changes of +1.6%, +3.5%, +17.7%, −7.9%, +0.2% and −6.7% in
the path order above. In particular, the original list and enrichment
speedups failed to reproduce on that host.

## Large-book workloads

Ran the standard [large-book measurement](../developer-workflow.md#large-book-measurement)
on the same application revision (`3937648c`) for both drivers. A temporary
module override selected the candidate from `23a56027`. The 250,000-posting
fixture ran without race instrumentation on the eight-CPU workspace. The
first pair started with 3.54.1, the second with 3.55.0 and the third with
3.54.1. The structured evidence retains wall times, allocated memory, peak
heap and the test result for all six runs.

| Operation | Baseline per pair (s) | Candidate per pair (s) |
|---|---:|---:|
| Bundle export | 20.994, 12.822, 12.743 | 12.703, 12.722, 12.286 |
| Self-check | 16.421, 11.723, 11.244 | 11.430, 11.308, 11.094 |
| Home | 8.894, 4.403, 4.563 | 4.513, 4.507, 4.319 |

The first baseline exceeded the five-second Attention ceiling at 5.157 s.
The other five runs passed. The two later pairs show a small self-check
improvement and broadly comparable large-book timings. The larger differences
in the first pair show how much wall time varied on the shared host.

## Admission status

Hold go-sqlite3 v1.14.55 / SQLite 3.55.0. The official source and correctness
checks passed. The reviewer's four-CPU comparison showed two candidate
breaches of the 270 s act threshold and about a 10% median race cost. Both
candidate runs on the eight-CPU workspace hit the deadline under competing
load. The cancellation probe establishes a writer reliability benefit. The
measured large-book gains are modest, and published FTS5 advisories still
affect the candidate. Keep go-sqlite3 v1.14.53 / SQLite 3.54.1 as the
production pin.

[#149](https://github.com/Rekenraam/rekenraam/issues/149) remains open for a
tagged driver with the later FTS5 fixes, subject to the same admission
checks. Admitting 3.55.0 with the observed performance cost requires
explicit owner acceptance in the applicable ADRs, as for the 3.54.1
admission.
