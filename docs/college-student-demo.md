# College Student Demo

The public catalog includes four simulated services and two editable bundles:

| Bundle | Service | Simulator | Public port offset |
| --- | --- | --- | --- |
| Retirement demo recommendations | Retirement Services Demo | agency-a | +2 |
| Retirement demo recommendations | Health Coverage Demo | agency-b | +3 |
| College Student Demo | FAFSA Application Demo | agency-c | +4 |
| College Student Demo | IRS Tax Records Demo | agency-d | +5 |

FAFSA and IRS names describe the demonstration scenario. All agencies use synthetic records. The demo submits no FAFSA applications, retrieves no IRS records, and makes no eligibility decisions. Login.gov supplies basic sign-in only.

Each service supports explicit status consent, request access, request cancellation/inspection, operator approval, protected launch, grant revocation, and disconnection. The new simulators have independent databases/roles, TLS/application keys, subject derivation keys, and operator credentials.

## Try the college journey locally

Use a fresh state directory to provision all four simulators. This example uses the **local Login.gov-profile fixture**, not the real Login.gov sandbox:

```sh
CAX_PROVIDER=logingov CAX_LOCAL_DIR="$PWD/var-college-demo" \
  CAX_LOCAL_BASE_PORT=38080 CAX_PG_PORT=55435 bash scripts/dev.sh
```

In another terminal, load only this deployment's environment:

```sh
set -a
source var-college-demo/local.env
set +a
bin/democtl --agency agency-c enroll --person person-a --state unconnected
bin/democtl --agency agency-d enroll --person person-a --state unconnected
```

1. Open `http://cax.localhost:38080` and sign in as synthetic Person A.
2. Find **College Student Demo**, select one or both recommendations, and choose **Use selected recommendations**. No agency query occurs yet.
3. Review status permission and choose **Allow selected status checks**.
4. Confirm an access request for either student service. You can inspect or cancel it in CAX.
5. As operator, obtain the opaque request ID and current version from the agency reviewer queue, then approve it with a stable retry key:

   ```sh
   bin/democtl --agency agency-c review --request-id REQUEST_ID --decision approve --expected-version VERSION --idempotency-key STABLE_RETRY_KEY --operator demo-reviewer
   ```

6. Refresh statuses and confirm **Open FAFSA Application Demo**. The agency checks its persisted grant before displaying the simulated resource.
7. Run `bin/democtl --agency agency-c inspect --person person-a` and read `grant.version`. Revoke with `bin/democtl --agency agency-c grant --person person-a --state revoked --expected-version GRANT_VERSION --idempotency-key STABLE_GRANT_RETRY_KEY --operator demo-reviewer`. Keep that version/key for an exact retry; use a new key for a different decision. Refreshing removes launch availability; the agency also enforces revocation on protected actions.
8. Repeat using `agency-d` for IRS Tax Records Demo.

The retirement and college bundles have separate selections and activation controls. Deactivating one withdraws only its own connections; manual connections and services still used by another active bundle remain connected. Agency records and requests remain owned by their agencies. Nothing is preselected, inferred from identity, or saved in browser storage. Applied choices and valid consent restore from ephemeral server-session state on reload without renewal; sign-out, expiry and restart clear them. See the [consent recovery runbook](evidence/enrichment/E10.2.md).

## Existing deployments and Compose

Existing signed two-service manifests remain supported. They keep their original catalog until a new state directory is provisioned; setup never overwrites existing keys or signed metadata. Real Login.gov deployments use the same registered client ID, certificate, private-key path, issuer, and callback configuration documented in `logingov-sandbox.md`; `--person` helpers are restricted to synthetic fixture identities.

Fresh `scripts/compose-local.sh` setups enable the college profile and add the two public ports through `deploy/compose.college.yaml`. Legacy Compose states keep only their original services and ports. The staging template exposes optional `college` services; operators must supply their isolated credentials/databases and include them in signed metadata before enabling that profile.

## Verification

The real local-stack Playwright college journey uses actual Go services, mTLS, signed/encrypted assertions, PostgreSQL, and the local Login.gov-profile fixture. It covers four-service consent/status composition, both new services' cancellation/approval/launch/revocation, bundle disconnection isolation, and logout. Separate desktop/mobile HTTP-fixture tests check bundle controls, keyboard activation, accessibility, and overflow. These tests do not claim live FAFSA/IRS integration or a new human-operated Login.gov MFA acceptance run.

Verification on October 31, 2026: all Go race tests passed (88.32% statement coverage), 46 frontend tests passed (93.43% statements, 91.10% branches, 95.83% functions, 98.71% lines), three native full-stack browser tests passed, and six desktop/mobile HTTP-fixture browser tests passed. Container images built and four-service Compose readiness/database-isolation checks passed. Legacy Compose configuration retained its original five published ports.
