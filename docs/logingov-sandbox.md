# Login.gov sandbox: private-key JWT basic sign-in

CAX supports Login.gov sandbox as an alternative configured upstream provider.
The Go gateway performs OIDC Authorization Code with `private_key_jwt`. The
browser never signs a JWT or handles provider tokens. ID.me remains supported
with its existing adapter, configuration and fixture behavior.

This increment supports **basic sign-in only** (`openid` and
`urn:acr.login.gov:auth-only`). It does not request identity proofing or personal
profile attributes. Successful sign-in does not create an agency grant or prove
IAL2/AAL2/FAL. Agencies still enforce current access policy.

## Repeatable local mock

Install the prerequisites in the main README. From the repository root:

```sh
npm --prefix web ci
CAX_PROVIDER=logingov \
CAX_LOCAL_DIR="$PWD/var-logingov" \
CAX_LOCAL_BASE_PORT=18080 \
CAX_PG_PORT=55433 \
bash scripts/dev.sh
```

Open http://cax.localhost:18080. The sign-in button names Login.gov sandbox;
the next page explicitly says **Local Login.gov fixture — not real Login.gov**.
Choose Person A or Person B. No Login.gov or ID.me call occurs in this mode.

The mock exposes real local HTTP discovery/JWKS/authorization/token endpoints.
It validates an RS256 client assertion using only the client's public key,
requires the expected issuer/subject/audience and a unique unexpired JTI, and
consumes authorization codes once. Two synthetic people support ownership tests.
The gateway has the client private key; the mock receives only the public key.
Synthetic sign-ins supply no verified IAL/AAL/FAL or authentication freshness.

For the equivalent isolated Compose demo:

```sh
CAX_PROVIDER=logingov \
CAX_COMPOSE_DIR="$PWD/var-compose-logingov" \
CAX_COMPOSE_PROJECT=cax-logingov \
CAX_COMPOSE_BASE_PORT=18080 \
bash scripts/compose-local.sh up
```

Use the same dedicated `CAX_COMPOSE_DIR`, project and base-port settings for
`operator`, `down`, or `destroy`. A prepared directory retains its signed
provider choice; use a fresh directory to change provider. Do not reuse agency
databases from an ID.me demo for Login.gov acceptance.

## Fill in the configuration sample

The versioned template is [config/logingov-sandbox.env.example](../config/logingov-sandbox.env.example).
Copy it into an ignored directory and populate the client ID and paths to the
matching private key/public certificate. Confirm the registered callback too.
Run these commands from the repository root:

```sh
mkdir -p var-logingov-settings
chmod 700 var-logingov-settings
# First use only; keep an existing populated file.
(umask 077; cp -n config/logingov-sandbox.env.example var-logingov-settings/sandbox.env)
```

Edit `var-logingov-settings/sandbox.env`, then generate the signed configuration:

```sh
set -a
source var-logingov-settings/sandbox.env
set +a
go build -o bin/devsetup ./cmd/devsetup
bin/devsetup --local-fixture --provider "$CAX_PROVIDER" \
  --base-port "$CAX_LOCAL_BASE_PORT" \
  --keys-dir "$CAX_LOCAL_DIR/keys" \
  --manifest-file "$CAX_LOCAL_DIR/config.jws" \
  --login-gov-issuer "$LOGIN_GOV_ISSUER" \
  --login-gov-client-id "$LOGIN_GOV_CLIENT_ID" \
  --login-gov-redirect-uri "$LOGIN_GOV_REDIRECT_URI" \
  --login-gov-private-key-file "$LOGIN_GOV_PRIVATE_KEY_FILE" \
  --login-gov-certificate-file "$LOGIN_GOV_CERTIFICATE_FILE" \
  --login-gov-scope "$LOGIN_GOV_SCOPE" \
  --login-gov-acr-values "$LOGIN_GOV_ACR_VALUES"
bash scripts/dev.sh
```

The template contains placeholders, not usable credentials. Sourcing it does
not create certificates or register callbacks. Replace the client-ID placeholder
before setup and ensure the key/certificate files exist. Setup checks their
match and validity, then writes the public settings into signed configuration.
It refuses to overwrite existing generated state; changing those settings later
requires a fresh state directory or a separately approved signed-config update.
Keep the populated file and keys out of version control; `var-*` directories
are ignored. The existing native launcher uses the generated environment and
skips the local identity-provider mock for the real sandbox issuer.

## Configurable required parameters

`bin/devsetup --local-fixture --provider logingov` accepts:

| Parameter | CLI option | Configuration rule |
|---|---|---|
| Client ID | `--login-gov-client-id` | Exact registered client ID; required for real sandbox; local mock defaults to `fixture-client` |
| Issuer | `--login-gov-issuer` | Real sandbox must be `https://idp.int.identitysandbox.gov/`; omitted selects the explicitly local mock |
| Redirect URI | `--login-gov-redirect-uri` | Exact registered gateway callback, matching the generated gateway origin and `/auth/logingov/callback` |
| Private RSA key | `--login-gov-private-key-file` | Required for real sandbox; protected regular PEM file, mode 0600, no symlink, RSA 2048–8192 bits, PKCS#1 or PKCS#8 |
| Public client certificate | `--login-gov-certificate-file` | Required for real sandbox; matching unexpired PEM certificate, embedded in signed public configuration |
| Scope | `--login-gov-scope` | Configurable, currently restricted to `openid` for the approved basic-sign-in increment |
| ACR | `--login-gov-acr-values` | Configurable, currently restricted to `urn:acr.login.gov:auth-only` |
| Local port range | `--base-port` | Changes portal/gateway/agency/mock listener ports consistently |

The client ID, issuer, callback and private-key path options also take defaults
from `LOGIN_GOV_CLIENT_ID`, `LOGIN_GOV_ISSUER`, `LOGIN_GOV_REDIRECT_URI` and
`LOGIN_GOV_PRIVATE_KEY_FILE` respectively. The certificate-file option defaults
from `LOGIN_GOV_CERTIFICATE_FILE`. Flags take precedence. Never set
private-key **contents** in an environment variable or paste them into chat.

Public protocol settings are signed into manifest v2 `upstream`; changing an
environment variable after setup cannot silently replace those pins. The
runtime reads only `LOGIN_GOV_PRIVATE_KEY_FILE` for private client material. It
checks that key against the signed public certificate and rejects expired,
not-yet-valid or mismatched certificates before provider discovery. Actual
Partner Portal registration remains a live acceptance check.
Scope and ACR changes require regenerated signed configuration and must pass
the current basic-sign-in policy. Production Login.gov is deliberately rejected.
Legacy manifest v1 and ID.me environments remain supported.

## Connect the actual sandbox

1. In your existing Login.gov Partner Portal application select OIDC Private Key
   JWT. Record its client ID and register the exact callback URI. Upload the
   public **certificate** matching your separately held RSA private key. The
   local mock's generated public-key PEM is test material, not a registered
   production certificate. Confirm `openid`/auth-only are enabled.
2. Keep the matching private key in a gateway-only protected file. If you need a
   new development certificate, generate it outside version control, upload only
   its public certificate, and retain the private key securely. Do not reuse
   CAX internal signing, agency encryption, TLS, or subject-derivation keys.
3. Build setup and create a **fresh** local configuration. For the standard
   native port range the callback is
   `http://gateway.localhost:18081/auth/logingov/callback`; it must be accepted
   and registered in your sandbox application before the live round trip.

```sh
go build -o bin/devsetup ./cmd/devsetup
umask 077
bin/devsetup --local-fixture --provider logingov \
  --base-port 18080 \
  --keys-dir "$PWD/var-logingov-real/keys" \
  --manifest-file "$PWD/var-logingov-real/config.jws" \
  --login-gov-issuer https://idp.int.identitysandbox.gov/ \
  --login-gov-client-id "$LOGIN_GOV_CLIENT_ID" \
  --login-gov-redirect-uri http://gateway.localhost:18081/auth/logingov/callback \
  --login-gov-private-key-file "$LOGIN_GOV_PRIVATE_KEY_FILE" \
  --login-gov-certificate-file "$LOGIN_GOV_CERTIFICATE_FILE" \
  --login-gov-scope openid \
  --login-gov-acr-values urn:acr.login.gov:auth-only

CAX_LOCAL_DIR="$PWD/var-logingov-real" CAX_PG_PORT=55433 bash scripts/dev.sh
```

`--local-fixture` authorizes provisioning the **local CAX and synthetic agencies**;
the explicit sandbox issuer makes upstream authentication real and writes
`CAX_ALLOW_FIXTURE=false`. The native launcher then skips the local IdP process.
Do not use the Compose local-fixture launcher for real-provider mode. A hosted
HTTPS staging deployment requires independently provisioned public certificates,
registered origins and a signed staging manifest; local provisioning is not
staging acceptance.

4. Open the portal and complete Login.gov authentication and MFA yourself.
   Verify return to My Services with no preselected services, then explicitly
   connect services. Inspect safe outcomes, cancellation, logout and repeat
   login. Use a second authorized account for real ownership isolation.
5. The local operator `--person` shortcut is rejected for real Login.gov. If a
   sandbox walkthrough needs an enrolled agency record, supply its verified
   agency-specific subject through the existing protected agency operator path;
   do not copy a global provider UUID into CAX or match accounts by email.
6. Record date/build, configured client/callback/certificate fingerprint and
   sanitized pass/fail outcomes. Do not retain raw authorization URLs, tokens,
   assertions, subjects, screenshots of real identity details or MFA artifacts.

## JWT and identity boundaries

Every code exchange gets a new RS256 client assertion with `iss=sub=client_id`,
`aud` pinned to the discovered token endpoint, a random 256-bit JTI, and a
60-second expiry. Token exchange uses the JWT-bearer client-assertion type and
never sends an ID.me shared secret.

ID-token validation pins issuer, RS256/JWKS, audience and applicable authorized
party, nonce, issuance/expiry/not-before times and supplied code/access-token
hashes. HTTP responses are limited to 64 KiB with a 5-second client timeout and
no redirects. Token-provided key URLs cannot override discovery. Keys may roll
over through the pinned JWKS endpoint. Unneeded claims and tokens are discarded.
No UserInfo request is made; absent authentication freshness stays unknown.

Login.gov and ID.me use different provider namespaces when deriving agency
subjects. There is no automatic account linking or grant migration, even if two
provider accounts share an email. Each agency pins the deployment's selected
provider as well as the assertion's issuer, action, subject and caller binding.
The inactive provider callback is not registered. Logout invalidates CAX/gateway
and local agency contexts; it does not claim global Login.gov sign-out.

## Rotation, failure and rollback

The gateway checks the certificate in the signed manifest against its private
key. Prepare the replacement manifest and matching key as a pair. For an
existing local sandbox profile with its original offline signing authority:

```sh
umask 077
rotation_dir=$(mktemp -d)
bin/devsetup --prepare-login-gov-rotation \
  --keys-dir "$profile_root/keys" --manifest-file "$profile_root/config.jws" \
  --rotation-manifest-file "$rotation_dir/config.jws" \
  --login-gov-certificate-file "$replacement_public_cert" \
  --login-gov-private-key-file "$replacement_private_key"
```

The command verifies the original signed profile and the new certificate/key
pair, then writes a new manifest that differs only in the client certificate.
It preserves the original expiry, routing, agency identity keys and databases.
It does not modify the running profile or contact Login.gov. Staging uses its
separately authorized signer.

1. Record a successful login with the old pair. Have the Partner Portal
   administrator register the replacement **public** certificate while keeping
   the old one registered. Keep both signed manifest/key pairs for rollback.
2. Stop the owned launcher. Install the candidate as `config.jws` and update
   `LOGIN_GOV_PRIVATE_KEY_FILE` in its private `local.env`. If the local scenario
   marker exists, archive it with the previous pair: it binds the old manifest
   hash. Start the same project with [the real launcher](demo-v2-scenarios.md#human-assisted-actual-logingov-profile)
   so it can issue a marker for the new manifest. Keep the same agency
   derivation keys and databases.
3. Sign in again with human MFA and check that the same agency request and
   grant are available. Test rollback with the old pair while both certificates
   remain registered, then restore and reverify the replacement pair.
4. The administrator can retire the old certificate after the replacement and
   rollback checks pass. Record rejection of a fresh old-key sign-in and
   success with the new key. Record only timestamps, sanitized outcomes and
   approved certificate fingerprints.

The mock suite tests provider signing-key rollover. The offline preparation
test verifies a matching replacement pair and rejects mismatches and reuse.
Neither exercise establishes Partner Portal overlap or retirement.

Discovery, token or signing failures leave no session and show a sanitized retry
path. Restore the prior matching key/certificate pair to roll back client
configuration. To return to ID.me, use its original signed manifest and matching
database/environment; never relabel Login.gov subjects or reuse its grants.

## Verification

```sh
make generate
make coverage build audit
PLAYWRIGHT_CHANNEL=chrome npm --prefix web run test:e2e

set -a
source var-logingov/local.env
source var-logingov/database.env
set +a
CAX_FULLSTACK=1 CAX_TEST_PROVIDER=logingov PLAYWRIGHT_CHANNEL=chrome \
  web/node_modules/.bin/playwright test --config web/playwright.fullstack.config.ts
```

Omit `PLAYWRIGHT_CHANNEL=chrome` when using Playwright's installed Chromium.
Full-stack tests require **fresh synthetic agency databases**. Normal frontend
browser runs intentionally skip the separately gated full-stack projects.
The hosted workflow includes both legacy and Login.gov-profile stack journeys;
it needs no real provider credentials. Hosted billing restrictions, live sandbox
login, real certificate rollover, human screen-reader testing and staging remain
separate acceptance gates. See [Login.gov acceptance](logingov-acceptance.md).

References: [getting started](https://developers.login.gov/oidc/getting-started/),
[authorization](https://developers.login.gov/oidc/authorization/),
[token exchange](https://developers.login.gov/oidc/token/),
[certificates](https://developers.login.gov/oidc/certificates/).

## Automated real-sandbox pre-login checks

After generating real-provider configuration and starting the stack, run from
repository root:

```sh
set -a
source var-logingov-settings/sandbox.env
set +a
CAX_LIVE_LOGINGOV=1 CAX_FULLSTACK_URL=http://cax.localhost:18080 \
  PLAYWRIGHT_CHANNEL=chrome npm --prefix web run test:e2e:logingov-sandbox
```

This opt-in suite checks anonymous catalog/private-API boundaries, the exact
configured authorization parameters, forged/inactive-provider callback rejection,
and the actual Login.gov sign-in page plus cancellation/replay. It never enters
credentials or automates MFA; browser traces, screenshots and video are disabled.
Normal CI/frontend E2E runs exclude this suite. A successful authenticated token
exchange is verified separately through a human-operated sandbox walkthrough.
The October 31 live walkthrough passed login/MFA return, explicit consent, both
agency status checks, a simulated request/cancellation and local logout.

Live discovery currently publishes the exact issuer
`https://idp.int.identitysandbox.gov/`, including its trailing slash. The sample
and issuer pin match that value. The public discovery snapshot in
`internal/logingov/testdata/sandbox-discovery.json` has a regression test; issuer
checks have not been weakened. Generate a fresh signed configuration when
correcting an earlier issuer value.
