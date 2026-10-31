# ID.me sandbox capability record

Real partner access is pending. This record separates the candidate integration profile from behavior observed with this application's credentials. Accountable role: the project's ID.me integration owner; partner registration and authorized test accounts must be supplied before live acceptance.

| Capability | Documentation | Observed with this application |
| --- | --- | --- |
| OIDC authorization code and PKCE S256 | Supported | Pending partner credentials |
| Sandbox issuer | `https://api.idmelabs.com/oidc` | Pending discovery and round trip |
| Registered redirect | Required | Pending application registration |
| Client authentication and approved policy scope | Partner/application specific | Pending partner configuration |
| Stable subject across repeat logins | Must be checked | Pending authorized test accounts |
| Nonce and reauthentication behavior | Confirm with configured profile | Pending real-provider checks |
| Assurance and authentication freshness evidence | Scope/profile specific | Unknown until observed and approved |
| Encrypted payload/certificate requirements | Confirm with partner | Pending partner confirmation |
| Token lifetimes, errors, cancellation, key rollover | Validate protocol responses | Pending real-provider evidence |

Supply `IDME_CLIENT_ID`, `IDME_CLIENT_SECRET`, and `IDME_SCOPE` through the environment or secret manager. The gateway issuer and callback origins come exclusively from signed deployment metadata; an `IDME_ISSUER` environment override cannot change that pin. Never put secret values in issues or source. Production issuers and local fixtures are rejected in staging. A successful local fixture test is not evidence of ID.me readiness.

The fixture exposes two synthetic people (`person-a` and `person-b`) solely for ownership tests. They are not partner-approved ID.me accounts. The implementation currently validates the ID token and discards upstream tokens; it does not fetch UserInfo, request offline access, or retain refresh tokens. If the approved profile requires UserInfo, encrypted upstream payloads, a different supported client-authentication method, or additional freshness controls, that adapter work and its tests remain gated on the confirmed profile. Assurance mapping version is `unknown`: missing IAL/AAL/FAL remain zero/unknown, and an auth_time is used only when actually verified in a valid token.

Sources: [OIDC integration](https://docs.id.me/guides/open-id-connect/integration), [partner configuration](https://docs.id.me/guides/open-id-connect/configuration), [PKCE](https://docs.id.me/guides/oidc/pkce).
