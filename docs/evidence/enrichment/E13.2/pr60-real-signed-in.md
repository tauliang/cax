# PR #60 registered Login.gov sandbox: signed-in verification

November 7, 2026. One authorized account holder signed in to the registered
Login.gov sandbox in the browser. The operator did not enter credentials or
MFA codes, provision accounts, or change provider configuration. The signed v5
native profile was Login.gov auth-only with four local simulated agencies.
The CAX binary reports revision `92e1d95d97459384988963302f3fc2acd4d2725a`
with the local build's modified-tree flag. This is a live sandbox observation
of that running stack, not an exact clean build of the final PR head.

- **Human sign-in and return.** The account holder reported sign-in complete.
  The browser showed authenticated My Services with no existing connections.
  The [separate signed-out run](pr60-real-prelogin.md) records the exact
  authorization parameters, cancellation and callback rejection. The
  [unattended fixture run](../E13.3/standard-build/pr60-92e1d95.md) is separate
  from this human-assisted run. No fixture sign-in or MFA bypass was used.
- **Owning reviewer and protected launch.** After separate status consent,
  the applicant submitted a simulated retirement request. It became pending
  in Agency A's queue. The three other reviewer queues excluded the request,
  and each returned 404 for its detail. The local Agency A reviewer approved
  it. The next CAX status check showed Launch, and confirmation opened the
  protected agency resource. Suspension denied reload of the open resource;
  resumption allowed a fresh launch. Revocation then denied reload, and the
  next CAX interaction showed the revoked reason and no Launch action.
- **Denial and information.** A separate simulated health request was denied;
  CAX showed the agency denial and its simulation notice. On a separate FAFSA
  demo request, the reviewer asked for the fixed synthetic eligibility
  confirmation. CAX showed the information-required notice after **Check
  request**. The prompt appeared on the agency origin and warned against
  submitting confidential information. The applicant cancelled without
  submitting a response. The agency queue confirmed cancellation.
- **Bundle consent.** For each bundle, the applicant selected two
  recommendations, removed one, and separately granted status consent to the
  remaining one. Between tests the previous bundle was deactivated. The
  applicant saw only the selected service. The table counts persisted
  agency status decisions in the selection and consent windows, using
  read-only aggregate queries. No rows containing identity or request
  references were exported.
- **Local sign-out.** After reconnecting the retirement demo, local
  sign-out cleared the private dashboard tile and returned the browser to
  the Login.gov sign-in option.
- **Same-account sign-in.** The account holder signed in again. My Services
  started with no connections. After fresh status consent, the retirement
  tile reported `grant_revoked`, required a new approved request and offered
  no Launch action. The previous protected resource returned an authorization
  denial. A read-only agency query matched the new denial to the retained
  agency account and its earlier allowed launch. The account still had one
  retirement request, the original approved request, and a revoked grant.
  The query returned only booleans and counts.

| Bundle | Selected agency | Before consent (all agencies) | After consent (A / B / C / D) |
| --- | --- | ---: | --- |
| Retirement | A | 0 | 1 / 0 / 0 / 0 |
| College Student | C | 0 | 0 / 0 / 1 / 0 |
| Veteran | D | 0 | 0 / 0 / 0 / 1 |
| Parent/Caregiver | B | 0 | 0 / 1 / 0 / 0 |
| Job Transition | A | 0 | 1 / 0 / 0 / 0 |

This establishes E9.1.LG01, E9.2.LG01–LG02, E9.3.LG03, E10.2.LG01, E12.2.LG01,
E13.1.LG03, E13.2.AC09 and E13.2.LG02. The [adapter conformance
report](../E13.1.md) covers the synthetic agency wire protocol. The approval
and revocation observation covers the next CAX interaction. E9.3.LG01 and
E13.3.LG01 remain partial. Scheduled expiry, second-account isolation,
stronger policy cases, fault injection and deployment checks remain open.

No credentials, provider subjects, tokens, authorization URLs, private
identifiers, screenshots, or raw account data are included.
