# CAX trust and API contracts

`api/public.yaml` is the citizen API source. Go types are generated with the pinned `go tool oapi-codegen`; TypeScript types are generated with the pinned `npm --prefix web run generate`. Every object rejects unknown fields, and the Go boundary validator limits JSON payloads to 64 KiB. Schema errors do not echo data.

Service states describe a relationship: active, pending, action_required, suspended, expired, unconnected, unavailable. Authorization effects describe an operation: allow, deny, assurance_required, action_required, indeterminate. An outage yields unavailable/indeterminate. It is never relabeled as an eligibility denial.

Internal transport types are in `internal/federation`. Portal code receives ciphertext in an envelope, a session-scoped opaque context handle, and a minimal assurance summary. Identity claims, raw provider tokens, subjects, account mappings, grant records, and reviewer evidence never enter public schemas.

The internal gateway assertion service consumes an authenticated caller, context handle, agency/service/action/purpose, request nonce, and signed scoped consent manifest. The gateway supplies the subject and verified assurance itself. The signed identity payload is encrypted to the agency and bound to the internal caller's certificate.

Agency operations are status, authorize, create/read/cancel request, launch intent, launch completion, and local logout. Each operation requires the appropriate action-bound assertion. Responses are signed and bound to CAX, service, nonce, issuance, and expiration; their data must satisfy the public display schema. An opaque reference cannot confer access.

Request idempotency is scoped to agency subject, service, operation, and key. Repeating the same payload returns the existing request; conflicting reuse fails. Approval/cancellation uses a transaction/row lock so one transition commits and the loser receives the actual state.

Login and launch completion codes are random, single use, and bound to the relevant browser transaction. Login has a 5-minute transaction deadline. Launch codes have a 30-second maximum lifetime. Identity assertions and access tokens remain on server channels.

Session limits are 15 minutes idle and 60 minutes absolute. Assertions live for at most 60 seconds and no longer than supporting context. Status cache lives for at most 120 seconds and no longer than agency validity, session, or consent. Withdrawal changes the session generation, so late responses cannot repopulate state.

Configuration is signed, versioned, expiry-bounded, and allowlisted. Provider-specific assurance claims remain unknown until the real sandbox profile supplies approved evidence. Test fixtures cannot become staging configuration.
