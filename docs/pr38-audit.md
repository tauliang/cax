# PR #38 follow-up acceptance audit

Historical snapshot before the Login.gov criterion expansion. The current
[acceptance ledger](acceptance.md) supersedes the 180/201 counts and story wording
below; it records the expanded synchronized story/GitHub checklists.

Audit date: October 31, 2026. Starting branch commit: `aff992a72042f04dd57fe5869e4b9d5187036ff7`.

All 28 versioned story acceptance lists were compared with the GitHub issue bodies; their criterion text matches. The audit retains **180/201 locally verified criteria** and **21 open criteria**. Dependency checkboxes and epic exit gates are separate from these counts. A fully checked story still inherits its upstream release gates.

## Changes from this audit

The provider adapter accepted oversized discovery, token, and JWKS responses. Three HTTP regression cases reproduced this before the fix. The adapter now reads at most 64 KiB plus one detection byte and rejects larger bodies before OIDC/OAuth decoding, including chunked responses without a trustworthy Content-Length. A boundary test verifies that exactly 64 KiB remains readable. Provider errors stay sanitized by the existing adapter boundary.

This closes a response-boundary implementation gap supporting E1.2, E2.2, and E7.1; it does not claim new real-provider or deployed acceptance. The existing synthetic provider already supplies local discovery, authorization, token exchange, signed keys, two people, PKCE, cancellation, expiry, and replay tests. No real ID.me request is needed for these repeatable checks.

## Every story

Criterion numbers below refer only to the Acceptance criteria section of each linked story. Source directories contain their corresponding `_test.go` files unless a test file is named explicitly.

| Story / issue | Verified / total | Source and repeatable test evidence | Open criterion numbers |
|---|---:|---|---|
| [E1.1](stories/E1.1.md) / [#10](https://github.com/tauliang/cax/issues/10) | 3/7 | internal/config, internal/deployment, api, cmd | 1, 2, 3, 4 |
| [E1.2](stories/E1.2.md) / [#11](https://github.com/tauliang/cax/issues/11) | 8/8 | internal/config, internal/deployment, api, cmd | None locally; inherited gates apply |
| [E1.3](stories/E1.3.md) / [#12](https://github.com/tauliang/cax/issues/12) | 6/7 | internal/config, internal/deployment, api, cmd | 4 |
| [E2.1](stories/E2.1.md) / [#13](https://github.com/tauliang/cax/issues/13) | 5/7 | internal/idme, internal/fixtureidp, internal/gateway, internal/trust, internal/transient | 2, 4 |
| [E2.2](stories/E2.2.md) / [#14](https://github.com/tauliang/cax/issues/14) | 6/7 | internal/idme, internal/fixtureidp, internal/gateway, internal/trust, internal/transient | 2 |
| [E2.3](stories/E2.3.md) / [#15](https://github.com/tauliang/cax/issues/15) | 8/8 | internal/idme, internal/fixtureidp, internal/gateway, internal/trust, internal/transient | None locally; inherited gates apply |
| [E2.4](stories/E2.4.md) / [#16](https://github.com/tauliang/cax/issues/16) | 8/8 | internal/idme, internal/fixtureidp, internal/gateway, internal/trust, internal/transient | None locally; inherited gates apply |
| [E3.1](stories/E3.1.md) / [#17](https://github.com/tauliang/cax/issues/17) | 6/6 | internal/deployment, internal/portal, web/src/App.test.tsx | None locally; inherited gates apply |
| [E3.2](stories/E3.2.md) / [#18](https://github.com/tauliang/cax/issues/18) | 6/7 | internal/deployment, internal/portal, web/src/App.test.tsx | 7 |
| [E3.3](stories/E3.3.md) / [#19](https://github.com/tauliang/cax/issues/19) | 7/7 | internal/deployment, internal/portal, web/src/App.test.tsx | None locally; inherited gates apply |
| [E3.4](stories/E3.4.md) / [#20](https://github.com/tauliang/cax/issues/20) | 7/7 | internal/deployment, internal/portal, web/src/App.test.tsx | None locally; inherited gates apply |
| [E4.1](stories/E4.1.md) / [#21](https://github.com/tauliang/cax/issues/21) | 7/7 | internal/agency, internal/agencyhttp, cmd/democtl | None locally; inherited gates apply |
| [E4.2](stories/E4.2.md) / [#22](https://github.com/tauliang/cax/issues/22) | 7/7 | internal/agency, internal/agencyhttp, cmd/democtl | None locally; inherited gates apply |
| [E4.3](stories/E4.3.md) / [#23](https://github.com/tauliang/cax/issues/23) | 7/7 | internal/agency, internal/agencyhttp, cmd/democtl | None locally; inherited gates apply |
| [E4.4](stories/E4.4.md) / [#24](https://github.com/tauliang/cax/issues/24) | 7/7 | internal/agency, internal/agencyhttp, cmd/democtl | None locally; inherited gates apply |
| [E5.1](stories/E5.1.md) / [#25](https://github.com/tauliang/cax/issues/25) | 7/7 | internal/portal (routing, operations, boundaries, rate tests) | None locally; inherited gates apply |
| [E5.2](stories/E5.2.md) / [#26](https://github.com/tauliang/cax/issues/26) | 7/7 | internal/portal (routing, operations, boundaries, rate tests) | None locally; inherited gates apply |
| [E5.3](stories/E5.3.md) / [#27](https://github.com/tauliang/cax/issues/27) | 8/8 | internal/portal (routing, operations, boundaries, rate tests) | None locally; inherited gates apply |
| [E6.1](stories/E6.1.md) / [#28](https://github.com/tauliang/cax/issues/28) | 7/7 | web/src, web/e2e/fixture.spec.ts, web/e2e/fullstack.spec.ts | None locally; inherited gates apply |
| [E6.2](stories/E6.2.md) / [#29](https://github.com/tauliang/cax/issues/29) | 8/8 | web/src, web/e2e/fixture.spec.ts, web/e2e/fullstack.spec.ts | None locally; inherited gates apply |
| [E6.3](stories/E6.3.md) / [#30](https://github.com/tauliang/cax/issues/30) | 7/7 | web/src, web/e2e/fixture.spec.ts, web/e2e/fullstack.spec.ts | None locally; inherited gates apply |
| [E6.4](stories/E6.4.md) / [#31](https://github.com/tauliang/cax/issues/31) | 6/7 | web/src, web/e2e/fixture.spec.ts, web/e2e/fullstack.spec.ts | 3 |
| [E7.1](stories/E7.1.md) / [#32](https://github.com/tauliang/cax/issues/32) | 6/7 | internal/idme, internal/trust, internal/gateway, internal/agencyhttp, internal/portal; docs/security-and-privacy.md | 4 |
| [E7.2](stories/E7.2.md) / [#33](https://github.com/tauliang/cax/issues/33) | 6/7 | internal/idme, internal/trust, internal/gateway, internal/agencyhttp, internal/portal; docs/security-and-privacy.md | 2 |
| [E7.3](stories/E7.3.md) / [#34](https://github.com/tauliang/cax/issues/34) | 5/7 | internal/idme, internal/trust, internal/gateway, internal/agencyhttp, internal/portal; docs/security-and-privacy.md | 2, 6 |
| [E8.1](stories/E8.1.md) / [#35](https://github.com/tauliang/cax/issues/35) | 4/7 | internal/deployment, tests/performance; docs/deployment.md, docs/footprint-baseline.md, docs/local-containers.md | 2, 6, 7 |
| [E8.2](stories/E8.2.md) / [#36](https://github.com/tauliang/cax/issues/36) | 7/8 | internal/deployment, tests/performance; docs/deployment.md, docs/footprint-baseline.md, docs/local-containers.md | 6 |
| [E8.3](stories/E8.3.md) / [#37](https://github.com/tauliang/cax/issues/37) | 4/7 | internal/deployment, tests/performance; docs/deployment.md, docs/footprint-baseline.md, docs/local-containers.md | 4, 5, 7 |

## External actions still required

| Stories | Required input or action | Responsible role |
|---|---|---|
| E1.1, E2.1, E2.2, E7.3 | Supply approved ID.me sandbox application/profile, scope, callback, credentials through secret injection, and authorized accounts; perform and sanitize the live walkthrough. Determine whether UserInfo or other profile-specific adapter changes are required. | ID.me integration owner |
| E3.2, E6.4 | Conduct and record a human screen-reader walkthrough, including consent and asynchronous errors/expiry. Automated axe/keyboard tests are supporting evidence. | Accessibility reviewer |
| E7.1, E7.2, E8.1, E8.2 | Provide participant-limited staging and inspect deployed ingress/telemetry, exercise key/certificate rotation, deploy/rollback, and scheduled shutdown. | Deployment/security owner |
| E8.3 | A different human engineer follows the runbooks and records the handoff; attach the remaining release evidence or explicitly accept an exception. | Independent receiving engineer / release owner |
| E1.3 | Restore GitHub Actions payment/spending eligibility, then run hosted verification. | Repository billing owner |

The latest pre-audit hosted run [41226419090](https://github.com/tauliang/cax/actions/runs/41226419090) was rejected before job startup. Its annotation says recent account payments failed or the spending limit needs to increase. No billing settings were changed. Local tests cannot satisfy that hosted gate.

## Fresh verification

See [verification](verification.md) for commands, results, scope, and prior container/performance evidence. This audit uses a newly cloned checkout and fresh native databases; previous container and 10-minute workload reports are not presented as rerun by this audit.

No unavailable acceptance item has been checked off, no story has been closed, and no exception has been accepted on the user’s behalf.
