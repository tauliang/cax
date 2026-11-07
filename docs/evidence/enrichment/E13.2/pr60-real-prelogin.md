# PR #60 registered Login.gov sandbox: signed-out verification

November 7, 2026; `92e1d95d97459384988963302f3fc2acd4d2725a`; native
macOS/Chrome; signed v5 `logingov-real` profile with four synthetic agencies.
The existing registered client and matching certificate were used for the
private-key JWT setup. The profile uses the sandbox issuer, the registered
loopback callback, `openid`, and the auth-only ACR. No provider configuration
or accounts were changed.

- **E10.1.LG01 passed.** Signed metadata inspection identified Login.gov as
  the active real sandbox provider. The anonymous catalog returned exactly
  five bundles and four synthetic services. Public bundle browsing and
  editing a recommendation worked with all non-CAX browser requests blocked;
  no such requests were attempted.
- **E10.1.LG03 passed for the public catalog and bundle metadata.** The
  anonymous response contained only the provider label, service descriptions
  and bundle metadata. A recursive field and payload scan found no credential,
  identity, private-key or JWT material. An anonymous private-services request
  was denied. ID.me configuration and live testing were untouched.
- Four opt-in real-sandbox Chrome cases passed: public access stays anonymous;
  exact authorization parameters and independent state/nonce; forged callback
  and inactive-provider callback rejection; provider sign-in page,
  cancellation, and replay rejection. The tests neither signed in nor entered
  credentials.
- All six local application readiness endpoints passed. The local fixture
  listener was absent; the operator allowed governance planning and refused
  fixture consent, clock, stronger-assurance and partial-agency plans.

Human MFA, returned claim presence, authenticated consent and request
workflows, agency fault behavior during a live session, repeat-login
continuity, and second-account isolation were not established by this run.
No screenshots, credentials, authorization URLs, tokens, or subjects were
retained in the evidence.
