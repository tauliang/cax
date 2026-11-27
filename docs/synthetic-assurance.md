# Local synthetic stronger-assurance scenarios

This profile demonstrates agency policy, not real identity proofing. It has a separate CSP (`synthetic`), signed profile (`synthetic-validated-v1`), issuer namespace and callback. Ordinary local ID.me/Login.gov fixtures and the registered real Login.gov auth-only profile retain their existing defaults.

Use a fresh, private state directory and unused ports. Never reuse the actual Login.gov deployment or another story's mutated databases.

```sh
CAX_LOCAL_DIR="$PWD/var-synthetic-example" \
CAX_LOCAL_BASE_PORT=35080 CAX_PG_PORT=65432 \
CAX_PROVIDER=synthetic CAX_SYNTHETIC_PROFILE=synthetic-validated-v1 \
bash scripts/dev.sh
```

Setup generates private random fixture, operator and reviewer credentials. Do not copy the environment files or private logs into evidence. In a separate terminal, provision only the named local fixture account using the agency's authenticated operator interface:

```sh
set -a
source var-synthetic-example/local.env
set +a
bin/democtl --agency agency-a enroll --person person-a --state active
bin/democtl --agency agency-b enroll --person person-a --state active
```

Open the generated portal URL. Its sign-in label is “Local stronger assurance simulation.” Choose Person A and “Unknown evidence,” then explicitly allow retirement and health status checks. Health uses its basic policy. Retirement's launch requires synthetic AAL2 and authentication age under 60 seconds; request/status permissions remain separate. Confirming a retirement launch offers verification. Continue, choose “Successful step-up” for the same person, and return. The agency checks the original action again; the return does not launch anything. Open retirement and confirm again. The agency resource page shows the verified synthetic provenance/mapping and the allowed decision.

Repeat in a new browser session with sufficient, insufficient or stale evidence; cancellation and provider failure are also explicit selector choices. The stale preset changes only the fixture's signed authentication time by two minutes, not host time, token expiry or the gateway's verification time. Person B is a separate synthetic account for mismatch tests; it cannot replace Person A in a continuation. No real-provider account linking is performed.

A denied/pending/revoked/suspended/expired agency decision remains authoritative even with sufficient evidence. After a privileged revocation during step-up, the return stays blocked. Keep mutation groups on fresh databases: the final native suite revokes retirement and deliberately does not reset or revive it. A subsequent run requires another fresh state directory.

For native browser evidence, source the owned `local.env`, then from `web/` run:

```sh
CAX_TEST_PROVIDER=synthetic PLAYWRIGHT_CHANNEL=chrome \
npx playwright test --config playwright.synthetic.config.ts
```

The configuration disables traces, screenshots and video. It uses actual CAX/gateway/agency binaries, mTLS, PostgreSQL and OIDC; it does not intercept or stub application responses. Keep unit/API/continuation abuse matrices as separate supporting evidence. The earlier seven-case run and final nine-case run have separate logs in the [evidence record](evidence/enrichment/E11.3.md).

For an owned Compose configuration, choose a new ignored `var-*` directory and unique project, set `CAX_PROVIDER=synthetic` and `CAX_SYNTHETIC_PROFILE=synthetic-validated-v1`, and use `scripts/compose-local.sh setup`, then `config` or `up`. Fixture and gateway share the CAX network namespace, so the same pinned loopback issuer works without an external routing exception. The launcher selects `/synthetic/healthz` only from its generated fixture profile. T09 verifies resolved Compose configuration; its executed end-to-end proof is native.

`--provider synthetic` requires `--synthetic-profile synthetic-validated-v1`; the signed manifest uses v5 and negotiates bounded continuation. Gateway startup additionally requires exact `CAX_SYNTHETIC_PROFILE` and `CAX_ALLOW_FIXTURE=true`. All real/staging profile combinations reject these controls. The fixture binary requires explicit local mode and opt-in. No synthetic scenario route is added to real adapters. Do not enable stronger ACR, `max_age`, `prompt=login` or proofing against the registered real Login.gov application.

Ctrl-C stops the native stack and its owned PostgreSQL cluster. Private state remains available for inspection; delete only the directory you created after review. Do not restart, migrate or overwrite an existing deployment. Actual Login.gov proof is still [pending](evidence/enrichment/E11.3-live-status.md).

The three private state directories used for the recorded T09 runs were removed after controller review and stopped-service verification. The versioned reports retain the original proof scope and configuration hashes; reproducing them requires new private state as described above.
