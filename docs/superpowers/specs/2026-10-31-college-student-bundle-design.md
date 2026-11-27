# College student demo bundle

## Intent

Add a College Student Demo bundle beside the existing retirement bundle. FAFSA Application Demo and IRS Tax Records Demo support the same explicit consent, status, request, cancellation, approval, launch, and disconnection flows as the existing simulated services. All services remain clearly labeled simulations using synthetic records.

## Approach

Extend the existing Go agency simulator with two independently configured instances, one per new service. Each gets its own database role/database, TLS and assertion keys, subject derivation key, and operator controls. Reuse the existing React cards, API contracts, Login.gov gateway, and authorization workflow. Preserve existing two-service configurations while provisioning four services and two bundles for fresh demos.

Informational cards were considered; the user chose the full interactive demo. Reusing retirement/health grants under new labels would couple unrelated services, so the new services use independent simulator state.

## User experience

The public demo page shows four service cards and two optional bundles. College Student Demo recommends FAFSA Application Demo and IRS Tax Records Demo. Each bundle has independent editable selections, activation, and deactivation. No selections are inferred from Login.gov identity or preselected. Activating a bundle selects recommendations for separate status consent; it never grants agency access. Deactivating a bundle preserves independent connections and connections still owned by another active bundle.

## Scope and verification

Extend bounded catalog/consent/dashboard contracts and signed configuration validation, provision and launch the extra native/Compose simulator instances, update operator tooling and documentation, and test bundle isolation plus the new services' full backend/browser journey. Keep the current styling. Existing Login.gov configuration remains usable; new services require new signed local deployment metadata and simulator credentials. No actual FAFSA or IRS calls, tax information, eligibility decisions, or real agency integration are added.
