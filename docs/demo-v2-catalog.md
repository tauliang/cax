# Demo v2 catalog and deployment

Fresh local provisioning emits a signed v4 manifest with four independent simulated agencies and five editable recommendation bundles:

| Bundle ID | Services |
| --- | --- |
| retirement-demo | retirement, health |
| college-student-demo | fafsa, irs-tax |
| veteran-demo | health, irs-tax |
| parent-caregiver-demo | health, irs-tax |
| job-transition-demo | health, irs-tax, retirement |

Each service uses synthetic records and offers status, request, cancellation and launch through its existing agency simulator. These are not connections to SSA, CMS, IRS, VA or FAFSA. Selection establishes no identity status, eligibility, reviewer role, access grant, or household delegation. Actions concern the user's own agency account; each agency controls its prerequisites.

The four fresh demo policies have no minimum proven IAL, AAL, or FAL. Their signed `auth_only_sufficient` display hints describe compatibility with that basic policy, not proof of any returned assurance, identity, freshness, or access decision. Every action is subject to the agency's current decision. Unknown or stronger requirements must be declared honestly; future policy enforcement is separate from these hints.

## Signed metadata and state

The v4 manifest signs public routing, expiry, reviewer origins, baseline federation capability `v1`, service purpose, capabilities, assurance hints and per-action display metadata. Prerequisites are action names within the same service; duplicate, unknown and cyclic references are rejected. Hints are informational and do not enforce authentication. Existing signed v1, v2 and v3 configurations continue to load with their original catalog and remain independent of the new metadata. They are not rewritten or silently expanded.

To use the five-bundle catalog, provision a **new** local or Compose state directory using the normal launcher instructions in the README, choosing free ports and a separate database. Setup refuses existing key and metadata paths; never copy a new derivation key over an existing gateway key or replace an agency database. Preserve and back up the prior directory and database. Existing deployments can continue with their signed catalog. There is no in-place data migration in this story, and provisioning a fresh instance does not migrate its existing accounts or grants. Real Login.gov setup requires the separate registered sandbox configuration and human-operated MFA; the local provider fixture is not evidence of that integration.

For an already populated, explicitly owned synthetic v3 Compose project, the opt-in `scripts/check-legacy-compose-preservation.py` verifies preservation across a full stop and restart with current images. Set `CAX_COMPOSE_DIR`, `CAX_COMPOSE_BASE_PORT` and `CAX_COMPOSE_PROJECT` to its existing private state, port and project. The project must be stopped, have an owned persistent volume and a local fixture issuer; the check requires existing synthetic request, reviewer and audit records. It rebuilds images and starts and stops that project, preserves its volume and state, and prints only counts and digests. Do not use real-provider or real-record deployments.
