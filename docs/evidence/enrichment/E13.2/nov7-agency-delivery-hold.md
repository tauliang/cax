# E13.2.LG01: Registered profile and agency delivery hold

November 7, 2026; owned native local CAX on the gateway code in `034ef5d`;
registered Login.gov sandbox with four simulated agencies.

- A participant completed actual sign-in and MFA before the agency fault. The
  [claim presence record](../E11.1-logingov-claim-presence.md) confirms the
  gateway verified that callback using the registered auth-only profile.
- The real operator rejected explicit synthetic issuer/assurance, fixture
  identity, business-clock, and fixture service-outage actions. The agency
  delivery hold was the only fault applied.
- While simulated agency A held delivery, four Chrome cases passed against
  the actual Login.gov registration: public access, exact authorization
  profile, rejection of forged and inactive-provider callbacks, and Login.gov
  sign-in page with safe cancellation and replay rejection.
- The bounded hold restored automatically. The signed deployment manifest,
  local CA, gateway TLS certificate and process record were unchanged.

## Second run with a human sign-in during the hold

The headed Chrome test began with a fresh browser context and a simulated
Agency D delivery hold. The authorized participant signed in to the registered
Login.gov sandbox and completed MFA. The test reached My Services, observed
the Sign out button and verified an authenticated portal session. The operator
confirmed the delivery hold was active at that point, then restored it.
The signed manifest, local CA, gateway TLS certificate and process record
matched the baseline. The gateway used the same verified private-key JWT
profile. All fault controls in both runs targeted local agency delivery.
