# College Student Bundle Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Add a fully interactive college-student demo bundle to the CAX page.

**Architecture:** Add FAFSA (`fafsa`, `agency-c`) and IRS tax records (`irs-tax`, `agency-d`) as independently configured instances of the existing agency simulator. Expand the bounded catalog and support independent bundle ownership in React.

**Tech Stack:** Go, PostgreSQL/pgx, OpenAPI, React/TypeScript, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-10-31-college-student-bundle-design.md` (approved).

## Global Constraints

- Clearly labeled simulations using synthetic records; no actual FAFSA or IRS calls.
- Preserve existing two-service configurations and Login.gov parameters.
- No preselection, inferred persona, implicit consent, or cross-bundle disconnection.
- Continue on the user-requested `feat/mvp` PR branch; execute inline after the user's “Approve and implement.”

## Review Focus

- Old two-service signed configurations still load.
- Unknown/duplicate routing, services and bundle references remain rejected.
- Editing/deactivating one bundle preserves another bundle and manual connections.
- New services have distinct credentials and isolated persisted grants.
- Both new service workflows are exercised against actual local backends, not only browser fixtures.

### Task 1: Provision four independent demo services

**Files:** `api/public.yaml`, generated contracts, `internal/deployment/{setup,deployment}.go`, `internal/transport/pki.go`, `internal/{gateway,portal}/*.go`, `cmd/{mock-agency,democtl}/main.go`, `scripts/{dev.sh,dev-db.py,compose-local.sh}`, `deploy/compose*.yaml`.

**Interfaces:** Preserve `SetupLocalWithOptions(...) (Manifest, error)`; add a bounded `transport.AgencySuffix(string) string` helper for the four known agency roles. New default manifests contain four services and two bundles; old manifests continue working. Public API supports up to four service IDs/statuses and two bundles.

- [x] Add failing tests for new default provisioning, key/role isolation, bounded catalog validation, and four-service API payloads.
- [x] Run targeted Go/API tests and observe the missing-feature failures.
- [x] Extend configuration, simulator runtime/operator, TLS roles, gateway introspection, and native/Compose launchers.
- [x] Run targeted tests and verify legacy manifests plus new manifests pass.

### Task 2: Independent persona bundles in the page

**Files:** `web/src/App.tsx`, `web/src/App.test.tsx`, `web/src/styles.css` if needed.

**Interfaces:** Store recommendations and active selections by bundle ID; service connection ownership distinguishes manual and bundle selections. Reuse existing consent and transaction API calls. Scope bundle controls with accessible article labels.

- [x] Add failing component tests for two bundles, independent selections, edited selections, shared services, manual consent preservation, logout clearing, and masking.
- [x] Run new tests and observe failures from shared bundle state.
- [x] Implement scoped bundle state/ownership and dynamic catalog counts/copy.
- [x] Run all frontend tests, coverage, and build.

### Task 3: Full demo evidence and delivery

**Files:** `web/e2e/{fullstack,fixture}.spec.ts`, `README.md`, `docs/college-student-demo.md`, current architecture notes.

**Interfaces:** Extend existing real-stack Playwright helpers to `agency-c`/`agency-d`, `fafsa`/`irs-tax`. Run using an isolated local Login.gov-profile fixture stack and PostgreSQL.

- [x] Write and run a failing real-stack college journey against the old catalog.
- [x] Verify public bundles and explicit consent; request/cancel and approval/launch/revocation for the new services, independent ownership, and logout.
- [x] Run race/coverage gates, frontend/browser accessibility checks, Compose configuration checks, and review the diff.
- [x] Update documentation, record evidence, commit/push to PR #38, and show the updated local demo page.
