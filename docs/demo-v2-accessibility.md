# Accessibility evidence and remaining work

T07 adds reviewer session-expiry recovery, sign-in error associations, visible focus and responsive controls. On a persisted history restoration, the citizen and reviewer interfaces clear rendered private data and revalidate the current session and selections. The agency response page clears its main content before a persisted snapshot and reloads for the agency's existing authorization checks. No-store remains in place; it is not assumed to make a page ineligible for BFCache. The lifecycle script is served from the agency origin under the existing content security policy.

On 2026-10-31, installed Chrome exercised a fresh synthetic Login.gov fixture and agency database: citizen request, reviewer information request, agency response, reviewer answer and approval, and grant listing. Axe found no serious or critical issues in the scanned response, reviewer and grant views at the tested sizes. The test also dispatched persisted lifecycle events to verify the agency script runs, navigated back after the response, and checked the reviewer layout at 390 CSS pixels with 200% zoom. A separate HTTP-fixture suite exercised citizen keyboard and axe checks at desktop and mobile sizes. Synthetic event dispatch and actual navigation do not establish that Chrome admitted each document to BFCache.

These are partial checks. Wall-clock expiry was not waited out in a browser. The original combined axe and independent human screen-reader criterion remains open. Real Login.gov MFA, redirect/return/cancel accessibility, and a second authorized account need a human-operated record; the fixture is not evidence of those gates. Record browser and assistive-technology versions, sanitized CAX findings, and third-party observations separately. ID.me live work remains on hold.

Production builds are generated into each frontend's `dist` directory. The shared deployment asset packaging gap is tracked separately as T14; these local build results do not establish deployed asset availability.

## State-to-copy matrix

The same public bundle copy applies to `retirement-demo`, `college-student-demo`, `veteran-demo`, `parent-caregiver-demo` and `job-transition-demo`. Their recommendations are editable, do not assert demographic status or eligibility, and do not connect a service without a separate status permission. The catalog's bundle-to-service mapping is in [demo catalog](demo-v2-catalog.md).

| State or outcome | Citizen copy and next step | Reviewer or agency response |
| --- | --- | --- |
| Recommended | Public recommendation; edit choices and review permission. | No request exists merely from a recommendation. |
| Unconnected | Not connected at agency; request access when offered, or use agency support. | Queue shows a request only after submission. |
| Active | Ready to use; open only when the current agency decision offers launch. | Approved request; grant list shows state, dates and available review decisions. |
| Pending | In progress; check or cancel the request when available. | Pending queue row offers authorized decisions. |
| Information required | Action required / Request information required; respond at the agency or cancel. | Information required; reviewer can inspect the structured prompt and answer. The agency page presents a required yes/no response. |
| Denied | Request denied; consult agency support or request again if offered. | Denied queue row is terminal. |
| Suspended | Suspended; contact agency support or follow the displayed agency action. | Grant row exposes only decisions offered by agency policy. |
| Expired | Expired; a new approved request may be needed, or contact agency support. | Grant row shows expiry and current permitted actions. |
| Unavailable / indeterminate | Service unavailable; retry a status check or contact agency support. | Loading/decision failures announce a retry; no access is inferred. |
| Insufficient assurance | Additional verification required; use the available verification or support route. | No approval is inferred from sign-in alone. |

Every rendered connected card names its agency, last check time and support link; the agency's decision and allowed actions remain separate. [Rendered status cases](../web/src/App.test.tsx), [status precedence cases](../web/src/display.test.ts), [reviewer interactions](../agency-web/src/App.test.tsx) and the [native journey](../web/e2e/fullstack.spec.ts) exercise these mappings. Reviewer and citizen views have different source data; the table does not imply that every citizen status is a reviewer request state.

The native history test also checks citizen withdrawal, reviewer logout, and agency response denial after withdrawal and logout in separate tabs. Server tests cover reviewer idle/absolute expiry and agency response expiry with injected test clocks; component tests exercise expired-session recovery and late-response guards. Those checks do not claim that wall-clock expiry was waited out in Chrome.

The native keyboard journey tabs through reviewer sign-in, request-more-information, approval and denial. It verifies the agency response required radio validation and uses Tab and Space to select an answer, then Tab and Enter to submit. The same run scans reviewer and agency response views, including mobile, and verifies reviewer and grant decision announcements. Reviewer sign-in failures are associated with both credential fields.

Review follow-up: grant-list responses are checked against component lifetime and request order before handling expiry, and the parent also checks its reviewer-session generation. Reviewer decision announcements change on each successive decision. Citizen history restoration binds retained local retry and withdrawal state to the current validated session token: same-session recovery retains those protections, while a replacement session receives its own revision and state. Focused component tests cover late responses, a lower revision in a replacement session, and both same-session protections.

PR #60 reviewer expiry follow-up: the API reports the remaining reviewer session lifetime on accepted activity, capped by 15 minutes idle and 60 minutes since sign-in. The browser measures from request start, clears private data and retry controls at expiry, and announces that the reviewer can sign in again. It checks again on focus or visibility changes and sends no keepalive requests. A late response cannot extend a replacement session.

The reviewer API race tests passed. The reviewer UI passed 54 tests (94.28% statements, 88.32% branches, 98.21% functions and 100% lines), including clock-controlled idle expiry, return to a suspended tab and replacement-session cases. The production reviewer build and five Chrome reviewer and cross-tab fixture tests passed. Independent screen-reader and actual Login.gov checks remain separate.

### Independent walkthrough

For the PR #60 follow-up, four citizen desktop/mobile fixture cases passed,
including keyboard navigation and axe scans. The native Chrome information
response journey also passed, including its citizen, agency response and
reviewer checks. These runs cover the automated portion only.

Have a reviewer who did not implement the change use their screen reader to
walk through public discovery, real Login.gov sign-in and cancellation,
consent, a request and reviewer decision, launch, expiry, history return and
logout. Repeat the account-change case when a second authorized account is
available. Record the candidate SHA, browser and assistive technology versions,
what received focus, what was announced, and any unresolved finding. Mark
whether a finding was on a CAX, agency or Login.gov surface. Retain no sign-in
screenshots, credentials or account identifiers.

Have a separate engineer start from a clean checkout and use only the
[setup and scenario runbook](demo-v2-scenarios.md),
[Login.gov sandbox instructions](logingov-sandbox.md), and
[deployment and rollback guide](deployment.md). Record any undocumented step,
the readiness and walkthrough outcomes, and what was tested during recovery
and rollback. Fix the instructions and repeat the affected step. Independent
screen-reader and engineer acceptance remain open until those records exist.

### November 8 automated accessibility results

Twelve desktop and mobile fixture browser cases passed, including four new
Login.gov cancellation and callback recovery cases. The alert received focus,
Tab reached the retry link, and Enter continued to the My Services heading.
The tests found zero serious or critical axe violations on the scanned CAX
screens. The native Login.gov fixture also passed the keyboard and axe checks
for the citizen information response and reviewer decision flow. Five reviewer
and multitab checks passed separately.

The registered Login.gov sign-in page and the independent screen-reader
assessment are separate from these automated observations.

### Registered Login.gov screen-reader record

Use the existing signed auth-only sandbox configuration and one authorized
account. The account holder performs MFA. The independent reviewer records
candidate SHA, browser and screen-reader versions, date, and each observed
result below. The agency reviewer works in the separate simulated agency UI.

| Surface and action | Record |
| --- | --- |
| CAX discovery and sign-in link | Link name, Tab order, activation, and destination. |
| Hosted Login.gov sign-in, MFA and cancellation | Focus, instructions, errors and next action. Attribute hosted observations to Login.gov. |
| CAX return and cancelled or failed callback | Focus on My Services or the recovery alert. Verify the next keyboard action is usable. |
| CAX consent and request | Consent purpose and duration, focus in and after confirmation, and pending announcement. |
| Agency reviewer decision and citizen launch | Keyboard access to the decision, decision announcement, and focus at the protected resource. |
| Idle expiry, history, and local sign-out | Expiry announcement and recovery, absence of private tile announcements on Back and Forward, and sign-out confirmation. |

For each row, record passed, failed, or unobserved and a short description of
any issue. Retain outcomes and descriptions without account identifiers or
authentication captures. The [prior live focus result](evidence/enrichment/E10.3-logingov-recovery.md)
is the browser baseline. Independent human completion and sign-off are open.
