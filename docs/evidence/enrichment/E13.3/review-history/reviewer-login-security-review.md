# Reviewer sign-in security correction — narrow review

Reviewed the sibling tree delta from `5420cb82b1e8f86b1b53f4ddc3fc294637da05f8` to `76af7aff3dceac404326f65df111974248a56fb8`, the security correction report and full 172,547-byte review package. These are sibling amended local children of `ab4a2f0`, not an ancestry claim. Scope is the reviewer cookie/identity finding and direct consequences of this correction. No suites, browsers, provider, private state, checkout, index or branch were changed or rerun.

## Disposition

**NOT ADDRESSED fully.** The reported same-page overlapping credential POSTs are now serialized through response parsing with a synchronous ref and disabled button (`agency-web/src/App.tsx:20`, `:53`), and persisted history restoration avoids installing an old identity while login remains in flight (`:39`). The real-HTTP browser test exercises actual `Set-Cookie` timing, matching reviewer label, queue and decision CSRF in one page; the recorded red and green runs substantiate this particular correction. A host cookie is shared across pages, however, and the in-memory guard does not coordinate those pages. The same identity/cookie mismatch remains across tabs as described below.

## Direct residual finding

### Important — shared reviewer cookie can still diverge from another tab's displayed identity

`agency-web/src/App.tsx:20` holds `loginBusy`, `hasSession` and epoch per React instance, while `internal/agencyhttp/reviewer.go:369` sets a single host-wide `reviewer_session` cookie. Open two sign-in tabs before either completes authentication, then sign in as reviewer A in one and B in the other. Each tab sends one locally serialized POST. When both succeed, the last `Set-Cookie` replaces the shared cookie for both tabs; the other tab remains labeled with its earlier reviewer. A subsequent queue or detail GET (`agency-web/src/App.tsx:30`, `:79`) uses the new cookie, and the server accepts GETs solely by that cookie (`internal/agencyhttp/reviewer.go:78`, `:101`). It can therefore show the second reviewer's queue under the first reviewer's displayed identity. Grant-list reads have the same property (`agency-web/src/Grants.tsx:10`). Decisions are separately CSRF-bound and may fail, but that does not protect the read/display integrity or shared-device privacy.

The added browser tests use one page, so they do not exercise the shared-cookie case (`web/e2e/reviewer-login-race.spec.ts:7`). Protect the actual session binding across tabs, including sequential identity changes and out-of-order login completion. For example, bind every private read to a per-session value that the agency validates against the cookie, fail closed and clear/reconcile stale UI on mismatch; cross-tab coordination alone must handle missed notifications and in-flight requests. Add an actual HTTP/cookie-jar regression with two pages in one browser context and distinct reviewer identities; test both response orders, a subsequent queue/detail/grant read and mutation, plus sign-out or expiry. Establish that no tab displays another identity's private results or acts with a stale binding.

No other direct Critical or Important issue found in this narrowly scoped pass.

## Evidence and limitations

The retained local proof reports three current cookie-jar browser tests passed and a separate two-test native reviewer journey, plus 44 reviewer unit tests with all four frontend coverage metrics above 85%. The test fixture serves the production-built UI and supplies actual HTTP `Set-Cookie` headers, but simulates the agency API and tests only one page at a time. The earlier 601-second synthetic measurement remains explicitly scoped to f2; current Go builds embed different VCS information, with six normalized `-trimpath -buildvcs=false` binaries reported identical. Citizen assets match. No claim that the modified reviewer UI was included in the earlier measured workload is made. The first scan's four reported public go.sum checksum matches and subsequent normalized-display scan are disclosed, with byte-exact compressed logs retained. The earlier checkout preflight failure and later separate cleanup checks remain qualified rather than represented as a successful preflight.

## Declined to judge

- The four original whole-branch findings and prior color warning: addressed in the previous scoped review; not reopened here.
- Actual Login.gov full human journey, two-account and certificate rotation; manual assistive technology, independent handoff, hosted CI, private deployment and standard registry-backed build: not exercised and remain open.
- Live ID.me, new providers and live agency integration: held or outside scope.
- Continuous RSS peak and energy/carbon: not established by the retained sampled workload.
- Cross-session automatic decision retry: deliberately excluded by Ruling 15; private retry state clears at logout, expiry or reload.

## Verdict

**SPEC: Changes required.** Same-page serialization works, but shared-cookie reviewer identity integrity remains unprotected across tabs.

**QUALITY: Changes required.** Add and verify a server-enforced or equivalently robust session binding for private reads and a real-cookie two-page regression.

**Ready for branch delivery: No, pending disposition and correction of the Important residual.** Release acceptance remains separately gated by the external checks listed above.
