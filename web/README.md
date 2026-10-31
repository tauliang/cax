# CAX frontend

Static React/TypeScript SPA consuming the generated `src/api/generated.ts` contract from `../api/public.yaml`. Run the backend separately on `127.0.0.1:8080`; Vite proxies `/api`, `/auth`, and `/launch` during development.

```sh
npm ci
npm run dev
npm run generate
npm run typecheck
npm test
npm run test:coverage
npm run build
npx playwright install chromium
npm run test:e2e
```

If a compatible Chrome installation is already available, use `PLAYWRIGHT_CHANNEL=chrome npm run test:e2e`. The browser runner starts its own loopback Vite server on port 4173.

The production server must serve SPA HTML with `Cache-Control: no-store`, route the browser to the app after login, and enforce the API security headers. Sensitive state is held only in React memory. There are no browser persistence stores, analytics, external fonts, identity/profile claims, or background status polling. Reload, sign-in, logout, session expiry, and restored back/forward snapshots require fresh selections. Browser memory clearing does not substitute for backend session/consent invalidation.

Selection, bundle activation, status consent, access-request confirmation, and protected-launch confirmation are separate actions. Applying bundle edits withdraws removed bundle connections. Bundle deactivation withdraws connections established through that bundle, retaining independently consented connections. Logout clears private browser state immediately and offers explicit retry if server invalidation cannot be confirmed. A failed withdrawal hides its cached state immediately and offers explicit retry. Service generations prevent late status/request/launch responses from repopulating a withdrawn connection, including after reconnecting the same service.

Request creation uses a random in-memory idempotency key that is retained across an unknown result and explicit retry. HTTP operations have a 15-second browser deadline. No transaction is silently retried. Existing agency requests can be rediscovered through the dashboard `request_ref` after explicit connection. Dashboard decisions inform the UI; the agency must still authorize every protected operation. A failed fresh launch invalidates the prior active display.

The launch response must resolve to the current origin and a path beginning `/launch/`; the backend owns downstream destination allowlisting and browser-bound agency handoff. The app never constructs an external launch destination. Request identifiers are encoded as individual URL path segments.

## Verification boundaries

Vitest exercises real components and presentation logic with HTTP-boundary response fixtures, including every state/effect presentation branch, explicit selection and consent, scope/CSRF headers, same-key retries and duplicate clicks, request inspection/cancellation, unavailable/missing status, withdrawal/reconnect races, masking, bundle deactivation isolation, stale launch denial, logout, and expiry. Coverage thresholds are 85% for statements, branches, functions, and lines; generated declarations are excluded.

`e2e/fixture.spec.ts` exercises the real SPA using Playwright HTTP interception. Its login redirect, agency decisions, resource page, and responses are controlled fixtures. These tests do not verify ID.me, gateway cryptography, actual agency sessions, authorization, or production HTTP headers. They exercise keyboard activation, native modal focus, consent, request/check/cancel, approval via fixture update and manual refresh, launch, shared-browser transient-state clearing, empty storage, session expiry, and horizontal overflow at desktop/mobile widths. Axe checks the public catalog, connected dashboard, confirmation, and expired-session views for serious/critical WCAG violations. Screenshots are generated in `test-results` for visual inspection.

Remaining acceptance work: a human screen-reader walkthrough (record browser/reader versions and announcement/focus findings), touch-device review, and real sandbox plus full backend/gateway/agency acceptance. Automated keyboard and axe results are not a screen-reader certification or a claim of complete WCAG 2.2 AA conformance.
