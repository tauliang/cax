# Local resource baseline

This measures resource use, not carbon emissions. No energy/carbon factor, cloud
hosting, external ID.me, or human-device energy measurement was available.

## Environment and workload

Observed host: Mac15,10, Darwin/arm64,14 logical CPUs,36GiB memory. Go1.26.10,
Node25.6.1, native PostgreSQL14.23; container smoke uses pinned PostgreSQL17.
Other development/test processes ran on the same host, so this is a reproducible
development baseline rather than an isolated hardware capacity certification.

```sh
go run ./tests/performance \
  -base-url http://cax.localhost:18080 -duration 10m \
  -sessions 200 -rps 20 -idle 10s \
  -pid-file "$CAX_LOCAL_DIR/processes.txt" -output /tmp/cax-performance.json
python3 scripts/performance-audit.py --report /tmp/cax-performance.json \
  --database-env "$CAX_LOCAL_DIR/database.env" --output /tmp/cax-call-counts.json
```

Each of200 independent cookie jars signs in through the real local fixture
protocol, selects/consents to both services, then participates in a10-minute
20-dashboard-requests/sec workload. The first5minutes allow cache use; the second
5minutes explicitly bypass it. A separate10-second idle interval precedes login
setup/warmup. The fixture uses synthetic Person A and establishes no assurance
level. These are200 sessions, not200 independently verified people.

The tool records every request's latency/outcome and samples cumulative CPU/RSS
at phase boundaries. RSS is the maximum **observed sample**, not a continuous
peak. Combined RSS can double-count shared pages. PostgreSQL/fixture/load-tool
overhead is reported separately. Login setup timing is automated local fixture
throughput; it does not estimate real ID.me verification or human interaction.

## Repeated measurements

| Measure | First run | Repeat run | Proposed budget |
|---|---:|---:|---:|
| Completed status requests |12,000; zero errors |12,000; zero errors |20/sec for 10 min |
| Cache-enabled phase p95 |8.41 ms |9.26 ms |300 ms warmed local API |
| Explicitly uncached phase p95 |11.05 ms |11.10 ms |reported separately |
| Maximum sampled combined four-service RSS |113.49 MiB |113.75 MiB |1 GiB |
| Four-service cumulative CPU delta |90.61 sec |108.48 sec |reported, no carbon conversion |
| Initial JS+CSS, precomputed gzip |74.18 KiB |same assets |200 KiB |

Each run observed 2,800 agency status decisions in its cache-enabled phase versus
12,000 in its uncached phase. The corresponding 9,200 avoided calls are inferred
cache/coalescing hits (76.7% of selected-service opportunities). Both runs had
zero failures, unavailable responses, or dropped scheduled work.

Separate point samples: PostgreSQL processes totaled 135.05 MiB RSS (shared pages
can be counted more than once); the local OIDC fixture used 18.30 MiB. A distinct
45-second/200-session client calibration sampled the load tool at 19.83 MiB and
0.25 CPU seconds near startup; that is not its ten-minute peak. Raw per-process
and interval details are in the evidence files. The 10-second idle baseline
reported zero CPU in the first run; the repeat observed approximately 0.1% of one
core in one application process, with the others at zero.

The final browser journey completed 131 page requests totaling 1,185,257 HTTP
bytes, with none unmeasured. This includes the local OIDC fixture and repeated
journey navigation, excludes real ID.me, backend/operator/APIRequestContext
traffic, and excludes TLS/transport overhead. It is not a network-wide footprint.

Cache-enabled p95 includes genuine misses when the agency's30-second decision
validity expires; it is not a claim that every response was a cache hit. Exact
agency calls come from aggregate agency-local `decisions` counts in the benchmark
time windows. Saved call reduction is inferred from two selected service results
per successful dashboard; no subjects/claims/records are exported.

Raw and summarized evidence, repeated-run results, process overhead, and journey
bytes are recorded under [evidence](evidence/2026-10-31). The initial run predates
the final reset-retry/hostname hardening; those initialization/configuration
changes do not alter status routing. Both ten-minute builds predate those final
hardening edits; final-source race/browser tests and container builds are
separate evidence.
Report source/build boundaries explicitly when comparing results.

## Efficiency behavior and limits

There is no background status poll. Public metadata lives in signed immutable
process state. Authorized cache lifetime is min(120sec, agency validity, session,
consent, config). Identical requests coalesce within a session; calls are bounded
at4 concurrent,2sec per agency and3sec composition. Repeated dashboard refresh
is limited to60/min/session. Precompressed static assets are generated at build
time and served only when the client accepts gzip.

All measured local latency/memory/bundle budgets pass. A scheduled shutdown and
the platform/database/ingress footprint of real staging remain unmeasured and
unchecked. Do not extrapolate these local figures into a national-scale system
or a carbon-savings claim.
