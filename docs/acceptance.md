# Acceptance ledger

This page records the historical 28-story MVP baseline and its 218/245 count;
it is not the consolidated E9–E13 total. For the current 15 enrichment stories,
see the [enrichment acceptance ledger](enrichment-acceptance.md), the
[169-criterion matrix](evidence/enrichment/criterion-matrix.csv), and
[integrated E13.3 evidence](evidence/enrichment/E13.3.md). Their counts are not
added to this historical baseline. Actual-provider, independent human, hosted CI
and private-deployment gates remain open where their records say so; ID.me live
work remains on hold.

The [roadmap](roadmap.md), eight epics and all 28 [story checklists](stories)
include the Login.gov integration directly in their acceptance criteria. The
versioned files and linked GitHub issues are synchronized. Login.gov additions
extend the existing requirements; no pending ID.me criterion was closed or
removed. ID.me live-provider work remains on hold.

**218/245 story criteria are verified**: 180/201 from the prior checklist plus
38/44 Login.gov-specific additions. The six new open criteria explicitly cover
real repeat-login/second-account behavior, certificate rotation, the remaining
real protected-action journey, private staging, a provider-specific workload and
independent handoff. Existing screen-reader/privacy/CI/deployment gates remain.

Checked boxes mean implemented/tested local behavior or the named sanitized
real-provider evidence. They do not imply every deployment or provider scenario
has run. Login.gov basic login/MFA, consent, both agency status queries, simulated
request/cancel and logout passed; mock approval/launch/revocation/rediscovery
are distinguished from pending real-account coverage. No exception has been
accepted on the user's behalf. Dependency/epic checkboxes are not in these totals.

| Story | Verified criteria | Evidence | Remaining criteria |
|---|---:|---|---|
| [E1.1](stories/E1.1.md) | 6/11 | config, OpenAPI, deployment and command tests; Login.gov criteria link provider-specific evidence | Open criteria: 1, 2, 3, 4, 11 |
| [E1.2](stories/E1.2.md) | 10/10 | config, OpenAPI, deployment and command tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E1.3](stories/E1.3.md) | 9/9 | config, OpenAPI, deployment and command tests; [hosted CI passed](https://github.com/tauliang/cax/actions/runs/41563425648) | All repo criteria verified |
| [E2.1](stories/E2.1.md) | 8/10 | logingov/idme/trust/gateway/portal/transient unit and API tests; Login.gov criteria link provider-specific evidence | Open criteria: 2, 4 |
| [E2.2](stories/E2.2.md) | 9/10 | logingov/idme/trust/gateway/portal/transient unit and API tests; Login.gov criteria link provider-specific evidence | Open criteria: 2 |
| [E2.3](stories/E2.3.md) | 10/10 | logingov/idme/trust/gateway/portal/transient unit and API tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E2.4](stories/E2.4.md) | 9/9 | logingov/idme/trust/gateway/portal/transient unit and API tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E3.1](stories/E3.1.md) | 7/7 | deployment, portal consent tests and frontend bundle tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E3.2](stories/E3.2.md) | 7/8 | deployment, portal consent tests and frontend bundle tests; Login.gov criteria link provider-specific evidence | Open criteria: 7 |
| [E3.3](stories/E3.3.md) | 8/8 | deployment, portal consent tests and frontend bundle tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E3.4](stories/E3.4.md) | 8/8 | deployment, portal consent tests and frontend bundle tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E4.1](stories/E4.1.md) | 8/8 | agency and agencyhttp PostgreSQL/mTLS tests; democtl integration; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E4.2](stories/E4.2.md) | 8/8 | agency and agencyhttp PostgreSQL/mTLS tests; democtl integration; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E4.3](stories/E4.3.md) | 8/8 | agency and agencyhttp PostgreSQL/mTLS tests; democtl integration; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E4.4](stories/E4.4.md) | 8/8 | agency and agencyhttp PostgreSQL/mTLS tests; democtl integration; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E5.1](stories/E5.1.md) | 8/8 | portal routing/request/race/cache/rate tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E5.2](stories/E5.2.md) | 8/8 | portal routing/request/race/cache/rate tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E5.3](stories/E5.3.md) | 9/9 | portal routing/request/race/cache/rate tests; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E6.1](stories/E6.1.md) | 8/8 | React tests, desktop/mobile fixture and actual fullstack browser suites; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E6.2](stories/E6.2.md) | 9/9 | React tests, desktop/mobile fixture and actual fullstack browser suites; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E6.3](stories/E6.3.md) | 8/8 | React tests, desktop/mobile fixture and actual fullstack browser suites; Login.gov criteria link provider-specific evidence | None locally; inherited dependency/release gates still apply |
| [E6.4](stories/E6.4.md) | 7/8 | React tests, desktop/mobile fixture and actual fullstack browser suites; Login.gov criteria link provider-specific evidence | Open criteria: 3 |
| [E7.1](stories/E7.1.md) | 8/9 | [Provider fixture and internal trust rotation](evidence/enrichment/E7.1-internal-trust-rotation.md), security/privacy verification | Open criterion: 9 (live client certificate rotation) |
| [E7.2](stories/E7.2.md) | 7/8 | independent review and security/privacy verification; Login.gov criteria link provider-specific evidence | Open criteria: 2 |
| [E7.3](stories/E7.3.md) | 7/10 | independent review and security/privacy verification; Login.gov criteria link provider-specific evidence | Open criteria: 2, 6, 10 |
| [E8.1](stories/E8.1.md) | 5/9 | actual Docker build/Compose smoke/browser runs, workload reports and runbooks; Login.gov criteria link provider-specific evidence | Open criteria: 2, 6, 7, 9 |
| [E8.2](stories/E8.2.md) | 9/10 | Docker build/Compose smoke/browser runs, runbooks and [Login.gov profile fixture workload](evidence/enrichment/E13.3/pr60-workload-92e1d95.json) | Open criterion: 6 (scheduled staging shutdown) |
| [E8.3](stories/E8.3.md) | 5/9 | actual Docker build/Compose smoke/browser runs, workload reports and runbooks; Login.gov criteria link provider-specific evidence | Open criteria: 4, 5, 7, 9 |

See [Login.gov acceptance/evidence](logingov-acceptance.md),
[configuration and test instructions](logingov-sandbox.md),
[verification](verification.md), [security/privacy](security-and-privacy.md),
[deployment](deployment.md), and the [GitHub roadmap](https://github.com/tauliang/cax/issues/1).
The [earlier PR audit](pr38-audit.md) records the historical 180/201 snapshot;
this ledger supersedes that criterion count after the Login.gov scope update.
