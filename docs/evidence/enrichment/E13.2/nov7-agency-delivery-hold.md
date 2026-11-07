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

A fresh, successful token redemption during the hold was not observed. The
criterion remains open for that combined case. No provider-side fault was
injected and no other agency was stopped.
