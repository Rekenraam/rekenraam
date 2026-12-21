# SQLite 3.55.0 driver admission review

[Issue #149](https://github.com/Rekenraam/rekenraam/issues/149) evaluates
[go-sqlite3 v1.14.55](https://github.com/mattn/go-sqlite3/releases/tag/v1.14.55),
the version proposed in [#200](https://github.com/Rekenraam/rekenraam/pull/200).
The comparison baseline is canonical main at `4ea50c15`, with go-sqlite3
v1.14.53 and SQLite 3.54.1. The candidate preserves the existing native
features, durability settings and connection policy.

## Source verification

The cloud proxy denied the official amalgamation ZIP. Rebuilding the
amalgamation from SQLite's [tagged upstream source](https://github.com/sqlite/sqlite/tree/65ceee7c97b1ec3db2c2e76a78f3c254abc1d473)
produced the exact engine source bundled by the driver. To reproduce, extract
the upstream source and run `./configure --disable-shared` followed by
`make sqlite3.c`. Compare the generated file with the driver's binding
after stripping its leading five wrapper lines and trailing
`#else // USE_LIBSQLITE3` block.

| Artifact | Identity |
|---|---|
| Go module checksum | `h1:U2ipyCnQu8LPVzG8ukhA10DbSje3G/Dr9NOV4oGd31g=` |
| Rebuilt `sqlite3.c` SHA-256 | `d16663a4682aed21b2e595c68d94758b94c1efba655636093cf18f12b4c1df5a` |
| Bundled `sqlite3-binding.c` SHA-256 | `b73303adf89b7ecd923ce969838b37ab40a1fbc27c4144430c9578d9d8a4ec07` |
| SQLite source ID | `2026-12-07 14:18:39 c63252be05c68d554991a6c822b67595ea358916c16f2c27d1c611000e56a985` |

## Correctness

The retained C engine admission probe passed on the rebuilt upstream
amalgamation. The JSON, index, independent scan and update controls each
returned their expected count of one.

The FTS5 WAL probe exited **1** on the unmodified read path. The second and
third integrity checks on the reused reader reported an FTS5 checksum
mismatch on an undamaged file. With the refresh, all checks on the undamaged
file passed and the probe exited **0**. Both runs detected actual damage.
Keep `refreshFTS5StructuresTx` and the existing bare-pragma canary.
The upstream issue remains open. [#38](https://github.com/Rekenraam/rekenraam/issues/38)

The Go driver admission probe passed the same semantic controls. The database
fingerprint test reported SQLite 3.55.0 with `ENABLE_FTS3`, `ENABLE_FTS5`,
`ENABLE_QPSG`, `ENABLE_RTREE`, `MAX_SCHEMA=10000000` and `THREADSAFE=1`.
The native feature, migration-planner and reused-reader integrity tests passed.

## Production-query cost

Three alternating baseline and candidate runs on the same cloud machine.
Values are microseconds per operation. The
[retained fixture](fixtures/sqlite-driver-production-query-cost-2026-12-21.go.txt)
keeps the previous review's query paths and updates the removed register
repository call to the current register service. Compare the register only
within this review since the service includes additional work.

| Path | Baseline samples | Candidate samples | Median delta |
|---|---|---|---:|
| Accounts batch, 2 IDs | 328.25, 126.77, 115.34 | 102.79, 144.75, 213.00 | +14.2% |
| Commodities batch, 2 IDs | 88.20, 86.47, 71.61 | 58.18, 101.23, 87.18 | +0.8% |
| Enrich 2 transactions | 595.44, 295.49, 183.34 | 230.89, 1660.40, 224.38 | −21.9% |
| Transaction by ID | 210.09, 238.40, 190.90 | 191.44, 382.20, 187.50 | −8.9% |
| Transaction list, page 50 | 3223.41, 3124.16, 2599.54 | 2423.91, 4909.31, 2583.77 | −17.3% |
| Account register, page 50 | 3984.57, 3200.39, 3431.34 | 2890.03, 5127.89, 2892.51 | −15.7% |

The samples vary enough that individual median differences should be treated
as observations. They do not show a consistent production-query regression.
