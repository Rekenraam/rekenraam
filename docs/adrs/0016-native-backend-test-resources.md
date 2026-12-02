# ADR 0016: Native Backend Test Resources

## Status

Accepted (2026-10-12); amended 2026-10-24 by #402 (monitoring thresholds and
escalation order); remedy 1 measured and closed by #404 the same day. Supersedes ADR 0015 decision 5's retained serial-package
schedule and 20-minute deadline. FULL durability and native-driver admission
remain unchanged.

## Context

The owner clarified that the post-migration review should update the old test
resource limits. The modernc-era 20-minute deadline and serial-package schedule
were responses to translated-engine race costs. Those costs are gone.

With native SQLite and FULL, three four-CPU serial-package runs put application
race execution at 109.964–114.740 seconds. The corresponding CI run takes
56.508 seconds. A 20-minute package deadline now delays detection of hangs and
large regressions unnecessarily. The earlier four-to-six-core scaling advice
also described modernc, not the native implementation.

## Decision

1. The shared local/CI backend wrapper uses a **five-minute per-package
   deadline** for both race and ordinary coverage tests. All financial,
   migration, recovery and concurrency assertions remain; no faster test-only
   database setting is introduced.
2. Run **two packages concurrently** (`-p 2`) in both modes. Tests inside each
   package retain their isolated fixtures and ordinary Go parallelism. A
   matched native scheduling comparison must retain at least 30% application
   headroom under the new 300-second bound before this schedule is admitted.
3. Do not set a fixed `GOMAXPROCS`, test `-parallel` value or CPU affinity in
   normal validation. Use available Go CPU resources. Four CPUs describe the
   controlled scheduling comparison and historical driver comparison, not a
   minimum deployment requirement or a normal development cap. Retire the
   modernc-specific recommendation to restrict test concurrency to four cores.
4. Let CI's integrated-build job run independently of backend and frontend
   checks. It is a separate validation job with its own build prerequisites;
   all CI jobs still have to pass. This removes the serial wait without
   changing validation frequency or publishing any artifact.
5. Keep the source/feature configuration identical to production: bundled
   native SQLite, CGO, FTS5/netgo/osusergo, FULL and all Go race instrumentation.
   The native C engine remains outside Go race coverage.

## Validation and consequences

The [native gate review](../reviews/native-test-gate-2026-10-12.md) records the
matched scheduling runs, case-name digest, resource limits and local/CI results.
Command wall time and package execution are separate metrics: concurrency
shortens the gate while increasing some individual package times.

Five minutes is a failure bound, not an execution target. Future suite growth
or sustained runtime pressure should trigger measured optimization before
raising it. A CPU limit can still be used for a declared diagnostic comparison;
it must not quietly become the default developer command.

## Amendment — race-suite cost thresholds, 2026-10-24

[#402](https://github.com/sergeyfarin/rekenraam/issues/402) measured the
application package at `1a315bc7` on a ten-CPU host. The
[record](../reviews/race-suite-cost-2026-10-24.md) has the matched runs and the
profile. Results:

- Single package: median 225.7 s.
- Full `-p 2` gate: 276.6–277.7 s.
- CI per package: about 183 s.

Migration replay is 4.5% of the package's CPU. Statement compilation is 32.7%,
and per-connection schema loading is 19.4%: every test pays for schema size.
The earlier 200-second trigger did not name a measurement scope, so it is
replaced by these thresholds.

- **Investigate** when either median exceeds **210 s**: three interleaved,
  uncached single-package runs of `./internal/app` on the reference ten-CPU
  host, or CI's per-package time over the latest six successful `main` runs.
- **Act before the next feature slice** when two uncached full-gate runs
  (`GOFLAGS=-count=1 GO_PHASE_TIMINGS=1 scripts/test-backend.sh`) both exceed
  **270 s** (90% of the deadline) for any package.
- Single runs, and CI jobs without a matched base, are observations, not
  triggers. The wrapper does not bypass Go's test cache, so timing runs set
  `-count=1`.

Remedies are taken in this order:

1. Reduce statement compilation cost, measured
   ([#404](https://github.com/sergeyfarin/rekenraam/issues/404)). First reuse
   statements explicitly at the hot production sites, then evaluate the native
   statement cache. Prefer explicit reuse when it recovers most of the gain;
   adopt the global cache only after its correctness review.
2. If the full-gate threshold still fires, choose between reducing schema load
   cost and raising the deadline. Reducing schema load means fewer or smaller
   triggers and views, preferably before v0.1.0 while migrations can still be
   rewritten. A deadline change needs a new amendment with matched evidence.
   Schema slimming is already scheduled as a v0.1.0 release gate
   ([#405](https://github.com/sergeyfarin/rekenraam/issues/405)), after #404.

Do not recover headroom by:

- splitting packages to fit the per-package bound;
- trimming coverage or upgrade paths;
- pooled or reset fixtures;
- faster test-only database settings;
- lowering `-p` or test parallelism.

At `1a315bc7` the single-package and full-gate thresholds have fired; the CI
threshold has not. #404 is the response.

**#404 result (2026-10-24).** Remedy 1 is done. Explicit statement reuse in
five hot loops lowered the single-package median from 223.3 s to 219.4 s and
moved the full-gate pair from 280.2/276.6 s to 255.5/274.1 s. The act
threshold no longer fires, by a thin margin; the investigate threshold still
does. The native statement cache measured −4.4% here, about 2.7% beyond
explicit reuse, and the owner declined it: `_stmt_cache_size=0` stays. Remedy
2, schema slimming in #405, is next. See the
[#404 record](../reviews/statement-compilation-2026-10-24.md).

**#405 result (2026-10-26).** Remedy 2 is delivered (`6fc13934`). Against the
R13-inclusive `2cca909e`, the slimmed baseline and obsolete-transition retirement
lowered the isolated application median 240.7 → 229.6 s. Both original full-gate
application runs exceed 270 s (271.8/289.0); both proposed runs are below it
(248.5/262.5). The act threshold no longer fires; investigate and the unmet 30%
headroom objective remain. These modest suite gains do not establish the same
gain for production requests. Concurrency, deadlines, FULL and cache policy
remain unchanged. The [review and evidence](../reviews/schema-baseline-review-2026-10-26.md#measurements-and-validation)
record native operations, spread, case changes and validation limits. Hosted
Backend Tests and Coverage pass at `8ba735ad`; hosted runners are not a timing
measurement. No further policy amendment is made. Reprofiling the new baseline
against the investigate threshold is #419.

**#419 result (2026-10-29).** At `f32f84fa`, three uncached isolated
application runs have median **226.3 s**; interleaved fresh #405 runs have
median **219.5 s**, with a large same-source spread. Both unchanged full gates
now **time out at 300 s** in the application package; all other packages pass.
The durations are censored, not completed timings. Both investigate and act
fire; the response is required before the next feature slice. The complete
profiled application run passes, separately from the timing median.

Explicit preparation is **30.69%** of sampled CPU and driver connection setup
(including schema load) **17.79%**. Migration work is **0.82%**; 19.33% is
unattributed external code, not safely assignable to those buckets. Ranked
recommendation: (1) a bounded, equivalence-preserving compilation experiment
on foundation self-check, effective lot movements and replay-intent reads;
(2) further trigger/view slimming only with a specific semantic-equivalence
case and measured gain; (3) an explicit owner resource/deadline decision if
bounded production optimization cannot clear act. The first candidate's
preparation union is 9.11% of CPU: halving it suggests 4.55% CPU savings,
roughly 10 isolated seconds only if wall time scales proportionally. It does
not promise 30% headroom. No deadline, concurrency, durability, cache or
coverage policy changes here; the global cache remains declined.

The [report and evidence](../reviews/race-suite-reprofile-2026-10-29.md)
record phase/package timings, case digests, profile attribution and probes.
The owner authorized publication on 2026-10-29; the chosen remedy is filed as
[#445](https://github.com/sergeyfarin/rekenraam/issues/445) with measurable
acceptance. This completes #419's measurement scope, not the remedy. The act
rule remains in force before the next feature slice.

**#445 result (2026-10-29).** The bounded read-query experiment reduces
preparation of one transfer replay statement by **26.9–27.6%** across three
alternating native measurements. Query results and observed execution plans
are unchanged. All six isolated application race runs retain the same 2,476
leaf cases; original/proposed medians are **215.5 / 221.9 s**. This does not
demonstrate a suite speedup. Both fresh original full gates are already below
270 s (254.8 / 260.6 s), so the difference from #419's historical timeouts
cannot be attributed to the query change.

Both proposed uncached full gates pass at **263.4 / 269.2 s** in the
application package. The #445 clearance criterion (both below 270 s) is met
on this pair, with only **0.8 s** to the threshold in the slower run. The act
trigger no longer fires on the measured pair; investigate and the unmet
**30% headroom** objective remain. Keep monitoring under the existing
thresholds. No deadline, scheduling, cache, durability, coverage or schema
policy changes. The [report](../reviews/investment-read-preparation-2026-10-29.md)
retains SQL, fixture/semantic controls, exact sources, all matched timings and
their limits.

**#356 driver recheck (2026-11-10).** The SQLite 3.54.1 candidate was measured
with the explicit uncached gate (`GOFLAGS=-count=1 GO_PHASE_TIMINGS=1
./scripts/test-backend.sh`) on a six-CPU workspace: baseline **225.1 / 232.3 s**,
candidate **245.7 / 293.6 / 271.3 s** in the application package. Two candidate
runs exceed the **270 s act threshold** while neither baseline run does, so the
act rule fires; all runs still finish under the 300 s deadline. A provisional
uncached gate on the Go 1.27.4 security-patch worktree measured **279.089 s**,
so the toolchain patch does not change the conclusion. Hosted runs
(**216.8 s** `f07b04f1`; **252.7 s** `29529ffb`; **253.2 s** `1eb92ee8`) are
cached-gate observations, not threshold evidence. The investigate threshold
also remains exceeded. Production-query cost is separately measured at **+16%
to +63%** on representative affected paths. **Owner amendment (2026-11-11):**
the owner accepted this act-threshold breach and the production cost for the
#356 driver admission, which satisfies the act rule for this change; a
speed-up follow-up is separate. No deadline, scheduling, cache, durability,
coverage or schema policy changes are made here. The investigate threshold
and the 30% headroom objective remain open. See the
[admission review](../reviews/sqlite-driver-admission-2026-11-10.md#owner-acceptance-2026-11-11).

**#356 speed-up follow-up (2026-11-11).** The 3.54.1 cost is a second
compilation of every joined statement whose bound equality takes part in
constant propagation. Building the engine with `SQLITE_ENABLE_QPSG`
(ADR 0014 amendment) removes it. Isolated uncached `internal/app` race runs on
a four-CPU workspace, alternating builds, measured **306.5 / 297.2 s** without
QPSG and **255.2 / 250.0 s** with it (−16% to −17%). Hosted pull-request CI
with QPSG ran the package in **167.1 s** (`f686873e`) and **182.2 s**
(`027b0e7b`), against 252.7 / 253.2 s for the candidate without QPSG. None
of these is threshold evidence. Act needs two uncached `-p 2` full gates on
the six-CPU threshold host. Investigate needs the `internal/app` median of
three interleaved uncached runs on the ten-CPU reference host, or of CI's
latest six successful `main` runs. Both were open under
[#560](https://github.com/sergeyfarin/rekenraam/issues/560) when this note was
written. Remedy order, deadline, scheduling, cache, durability and coverage
policy are unchanged. See the [QPSG review](../reviews/sqlite-qpsg-2026-11-11.md).

**#560 result (2026-11-12).** Two uncached `-p 2` full gates on the six-CPU
threshold host at `952790ee` measured the application package at **192.409 s**
and **212.753 s**; no package exceeded **270 s** in either run, so the act
threshold does not fire with QPSG. The same host's 3.54.1 candidate runs
without QPSG were 245.657 / 293.578 / 271.254 s, so QPSG removes the breach.
Investigate method (b) has **3 of 6** successful push-to-main CI runs with
QPSG (216.623 / 231.921 / 220.818 s; median **220.818 s**, above 210 s); the
six-run median is not yet available, and method (a) needs the ten-CPU
reference host. Investigate therefore remains open. No deadline, scheduling,
cache, durability, coverage or schema policy changes. See the [QPSG
review](../reviews/sqlite-qpsg-2026-11-11.md#adr-0016-threshold-results-560).

**[#94](https://github.com/Rekenraam/rekenraam/issues/94) result
(2026-11-29).** From 2026-11-29 every push-to-`main` Backend Tests run timed
out at 300 s in `internal/app`, at a tree whose only backend change since the
last green run (`c4db094a`) is one `internal/api` test file. Two uncached
`-p 2` full gates per tree (`GOFLAGS=-count=1 GO_PHASE_TIMINGS=1
./scripts/test-backend.sh`), interleaved base/main/base/main, ran on the #560
threshold VM class. It now has 8 vCPUs (AMD EPYC 3251, 16 GiB, Linux
7.0.0-44, Go 1.27.4), so each gate was pinned with `taskset -c 0-5`. That is a
declared diagnostic CPU limit (decision 3); Go reported `cpus=6 gomaxprocs=6`.
Host CPU counters attribute 20–46 CPU-seconds per gate to other processes. All
four gates passed; none reported `(cached)`.

| Run | Tree | `internal/app` | `internal/api` | race-tests wall / user / sys | CPU-s per wall-s |
|---|---|---:|---:|---|---:|
| 1 | `c4db094a` | 214.190 s | 140.231 s | 256.33 / 800.53 / 462.79 s | 4.93 |
| 2 | `ca543ab1` (main) | 235.478 s | 152.420 s | 278.05 / 880.32 / 501.27 s | 4.97 |
| 3 | `c4db094a` | 239.706 s | 159.454 s | 283.42 / 891.52 / 506.95 s | 4.93 |
| 4 | `ca543ab1` (main) | 234.649 s | 154.805 s | 277.91 / 883.80 / 492.14 s | 4.95 |

No package exceeded **270 s** in any run, so the **act threshold does not
fire** at current `main`. Both `main` runs fall inside the base pair's spread
in package time and user time, so this pair shows **no work regression**;
there is no commit to bisect.

The hosted slowdown is **capacity, not work**. The 39 green archive `main`
runs of 2026-11-15 to 2026-11-26 used about 3.2–3.6 CPU-seconds per
wall-second in race-tests (`c4db094a`: 260.32 s
wall, 598.17 s user, 274.37 s sys). The failing runs used 1.46–1.8 (canonical
`ca543ab1`: 352.27 s wall, 364.79 s user, 149.22 s sys) and spent *fewer* user
seconds than the green ones, on the same `ubuntu-26.04` image. Those ratios fit
a runner that went from four vCPUs to two. GitHub's standard Linux runner has
four vCPUs for public repositories and two for private ones. Both repositories
are private now; when the archive's visibility changed relative to its last
run is not recorded here. No earlier run logged its core count. From this
change on, the wrapper prints a `Go runtime capacity:` line on every run (see
*Go caches and measurements* in `docs/developer-workflow.md`). Its first hosted
run (PR 95 and its run 46291402981, in the repository as it was before the
2026-11-30 history rewrite, now private as `Rekenraam/rekenraam-old`)
reported `cpus=2 gomaxprocs=2 model="AMD EPYC 9V74 80-Core Processor"` in both Backend Tests and Backend Coverage, confirming two vCPUs.
Its Backend Tests timed out in `internal/app` at 300.1 s (race-tests 346.00 s
wall, 392.07 s user, 154.24 s sys: 1.58 CPU-seconds per wall-second).

At 1.46–1.8 CPU-seconds per wall-second, four of the six 2026-11-29 hosted
runs timed out in `internal/app`. Both runs of the cutover PR 93 (same
private pre-rewrite repository) passed, at 218.0 s and 270.2 s, so the bound
is marginal rather than certain to fail. The
deadline, `-p 2`, coverage, durability, cache and schema policies are
unchanged.

**Owner decision (2026-11-29).** The repository becomes public once this
result merges. GitHub's standard Linux runner for public repositories has four
vCPUs, the shape the green archive runs fit, at no charge. So `runs-on`, the
five-minute deadline and `-p 2` stay as they are: no paid plan, no larger
runner and no deadline amendment. A larger runner was considered and not
taken; it would need a paid organization plan and is billed per minute even on
a public repository. Rollout check, after publication: the Backend Tests and
Backend Coverage capacity lines on `main` report `cpus=4`, and three
consecutive push-to-`main` Backend Tests runs pass. If either fails, the
larger-runner or deadline choice returns to the owner with those logs.

**[#94](https://github.com/Rekenraam/rekenraam/issues/94) rollout result
(2026-12-02).** The repository is public. All seven push-to-`main` CI runs
from 2026-11-30 to 2026-12-01 passed Backend Tests. The first still reported
`cpus=2`; the six after it report `cpus=4 gomaxprocs=4` in both Backend Tests
and Backend Coverage. The CPU model varies by job, even between the two jobs
of one run: AMD EPYC 7763, AMD EPYC 9V74, Intel Xeon 6973P-C, Intel Xeon
6975P-C and Intel Xeon Platinum 8573C all appear. The table gives the Backend
Tests job's model, the job its times come from. `internal/app` and
`internal/api` ran uncached in every run; three runs served only small leaf
packages from Go's test cache.

| Run | Tree | Backend Tests capacity | `internal/app` | `internal/api` | race-tests wall / user / sys | CPU-s per wall-s |
|---|---|---|---:|---:|---|---:|
| 46372313633 | `15804380` | `cpus=2`, Xeon 6973P-C | 251.211 s | 180.414 s | 296.09 / 372.72 / 118.42 s | 1.66 |
| 46442289320 | `d29c4121` | `cpus=4`, EPYC 7763 | 219.889 s | 155.817 s | 264.32 / 612.27 / 276.24 s | 3.36 |
| 46446900260 | `5ec9bbf4` | `cpus=4`, EPYC 9V74 | 161.229 s | 123.019 s | 202.57 / 444.80 / 229.54 s | 3.33 |
| 46587454225 | `e7b3d249` | `cpus=4`, Xeon 6975P-C | 132.767 s | 90.371 s | 171.23 / 413.74 / 166.76 s | 3.39 |
| 46616378749 | `fc4b3470` | `cpus=4`, EPYC 7763 | 213.235 s | 147.209 s | 258.13 / 601.95 / 272.45 s | 3.39 |
| 46663010379 | `adb03aca` | `cpus=4`, Xeon Platinum 8573C | 218.734 s | 148.932 s | 264.56 / 610.15 / 254.85 s | 3.27 |
| 46704671935 | `9b038ee4` | `cpus=4`, EPYC 9V74 | 166.915 s | 119.390 s | 209.70 / 450.05 / 230.72 s | 3.25 |

Both rollout checks pass: the capacity lines report `cpus=4`, and six
consecutive four-vCPU runs passed, back at the 3.2–3.4 CPU-seconds per
wall-second of the green archive runs. The last two-vCPU run passed at 251 s,
which confirms the 2026-11-29 reading that two vCPUs make the bound marginal
rather than certain to fail. No larger runner or deadline amendment is needed.

These six four-vCPU runs are also the latest six successful `main` runs for
investigate method (b): `internal/app` median **190.075 s**, below 210 s, so
method (b) does not fire. Method (a) still needs the ten-CPU reference host.
The spread across four-vCPU runners of mixed CPU models is wide
(132.8–219.9 s). The two EPYC 7763 runs are among the slowest and the two
9V74 runs fall below the median, but one or two runs per model cannot separate
the model from other runner load. A single CI run therefore remains an
observation, and CI package times compare only between runs whose capacity
line matches in full, model included. No deadline, scheduling, cache,
durability, coverage or schema policy changes.

## References

- [ADR 0014](0014-native-sqlite-driver.md), native driver admission.
- [ADR 0015](0015-sqlite-commit-durability.md), FULL durability.
- [FULL timing evidence](../reviews/sqlite-full-durability-2026-10-12.md).
- [#164](https://github.com/sergeyfarin/rekenraam/issues/164), development feedback.
- [Race-suite cost investigation](../reviews/race-suite-cost-2026-10-24.md), #402 amendment.
- [Statement compilation cost](../reviews/statement-compilation-2026-10-24.md), #404 result.
- [Post-baseline race reprofile](../reviews/race-suite-reprofile-2026-10-29.md), #419 result.
- [Investment read preparation](../reviews/investment-read-preparation-2026-10-29.md), #445 result.
