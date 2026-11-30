# Citizen Access Exchange (CAX)

[![Verify](https://github.com/tauliang/cax/actions/workflows/verify.yml/badge.svg?branch=main)](https://github.com/tauliang/cax/actions/workflows/verify.yml)

CAX is an open-source proof of concept for discovering government services and
managing access across agencies. A citizen can explore services, sign in, choose
which agencies may share a service status, and follow an access request through
to approval and launch. Each agency controls its own accounts, policies, and
access decisions.

The included agencies and their records are simulated. The local demo uses test
identities, and a separately configured integration supports basic sign-in with
the real Login.gov sandbox.

[Watch the 86-second feature demo](demo/CAX-feature-demo.mp4).

## What you can try

- Browse four simulated services covering retirement, health coverage, FAFSA
  applications, and IRS tax records.
- Choose and edit recommendations for retirement, college, veterans,
  parents/caregivers, or a job transition.
- Review each service's status permission, connect it, and disconnect it later.
- Submit, inspect, or cancel an access request, and respond when an agency asks
  for more information.
- Use a separate agency reviewer workspace to approve or deny requests and
  manage grants, expiry, and access reviews.
- Open an approved service after a fresh agency authorization check.
- Use the citizen portal on desktop or mobile, hide private details, and sign out.

## How it works

The citizen portal keeps service choices and status summaries for the current
session. An identity gateway handles sign-in and creates agency-specific,
encrypted assertions. Agencies evaluate authorization with Open Policy Agent
(OPA) and persist their requests, grants, and audit records in PostgreSQL.

Go runs the portal backend, gateway, and agency simulators. Both the citizen and
reviewer interfaces use React, TypeScript, and Vite. The gateway includes
Login.gov and ID.me adapters alongside local test providers. Internal service
calls use mutual TLS and signed API messages.

| Directory | Contents |
| --- | --- |
| `cmd/` | Go entry points for the portal, gateway, agencies, and tools |
| `web/` | Citizen-facing React application |
| `agency-web/` | Agency reviewer React application |
| `internal/` | Identity, federation, authorization, and data access |
| `api/` | OpenAPI contracts and schema sources |
| `deploy/` | Container images and Compose definitions |
| `scripts/` | Local setup, verification, and operator tools |
| `tests/` and `examples/` | Integration tests, adapter conformance kit, and reference adapter |
| `docs/` and `demo/` | Technical guides and the recorded walkthrough |

## Run locally

The examples use a POSIX shell on macOS or Linux. Install Git, Go 1.26.11 or
later, Node.js 24 or later with npm, Python 3, and curl. Choose either Docker
Compose or a local PostgreSQL installation for the services.

Clone the repository and install both frontends' dependencies.

```sh
git clone https://github.com/tauliang/cax.git
cd cax
npm --prefix web ci
npm --prefix agency-web ci
```

### Docker Compose

Start Docker with the Compose plugin installed, then run from the repository root.

```sh
CAX_PROVIDER=logingov bash scripts/compose-local.sh up
```

The first start builds the images and generates local keys and database
credentials in the ignored `var-compose/` directory. The stack includes the
portal, identity gateway, four agency simulators, a local identity provider,
and PostgreSQL.

Open [CAX at http://cax.localhost:18080](http://cax.localhost:18080). The sign-in
button leads to a local Login.gov fixture where you can choose Person A or
Person B. The fixture supplies both test identities for the local walkthrough.

Check or stop this demo with the following commands.

```sh
bash scripts/compose-local.sh status
bash scripts/compose-local.sh smoke
bash scripts/compose-local.sh down
```

`down` preserves the demo's database and private files for the next start. Custom
ports, separate projects, operator commands, and the explicit reset command are
covered in the container guide. [Local container guide](docs/local-containers.md)

### Native development

Install PostgreSQL with `initdb`, `postgres`, `pg_ctl`, `pg_isready`, and `psql`
on your `PATH`. Run from the repository root after installing the frontend
dependencies above.

```sh
CAX_PROVIDER=logingov \
CAX_LOCAL_DIR="$PWD/var-native" \
CAX_LOCAL_BASE_PORT=18080 \
CAX_PG_PORT=55432 \
bash scripts/dev.sh
```

Open [CAX at http://cax.localhost:18080](http://cax.localhost:18080). The launcher
builds both interfaces and the Go services, provisions a private local database,
and runs in the foreground. Press Ctrl-C to stop it.

Run one demo per port range. Choose a fresh state directory when changing the
provider or starting a new demo. Generated local configuration expires within
24 hours, and restarting services starts a new sign-in session.

## Walk through a request

1. Open CAX and explore the public catalog before signing in.
2. Sign in using the local fixture's **Person A** button.
3. In **College Student Demo**, select FAFSA and IRS, then choose
   **Use selected recommendations**.
4. Read **Review status permission** and choose **Allow selected status checks**.
5. In My Services, request access to **FAFSA Application Demo** and confirm the
   request. Its progress appears on the service card.
6. Open the [FAFSA agency reviewer](http://review-agency-c.localhost:18102) and
   sign in using the generated local reviewer credentials described below.
   Find the pending request and choose **Approve**.
7. Return to CAX, choose **Refresh statuses**, then **Open FAFSA Application Demo**
   and **Confirm launch** to enter the protected simulated service.
8. Return to CAX to try **Hide private details**, disconnect a service, or sign out.

The FAFSA reviewer's generated credentials are in
`var-compose/keys/agency-c/reviewer.json` for Docker or
`var-native/keys/agency-c/reviewer.json` for native development. Read that file
privately. The other agencies have their own reviewer files and separate
listeners at ports 18100, 18101, and 18103 for retirement, health, and IRS.

Status permission, an access request, and a service launch each have their own
confirmation. Agencies recheck current grants and policy when a service is
opened. Agency accounts and decisions stay with the agency when a CAX
connection ends.

## Use the real Login.gov sandbox

The Login.gov adapter uses OpenID Connect with `private_key_jwt` client
authentication. Basic sign-in uses the `openid` scope and
`urn:acr.login.gov:auth-only` assurance request.

To connect your registered sandbox application, populate the configuration
sample with your client ID, exact callback URI, sandbox issuer, private-key
path, and matching public certificate. The setup tool signs those settings into
a fresh deployment configuration. Complete sign-in and MFA in the browser.
[Configuration sample](config/logingov-sandbox.env.example) ·
[Sandbox setup guide](docs/logingov-sandbox.md#fill-in-the-configuration-sample)

The local fixture and the real sandbox are separate startup configurations.
The included agency services continue to use synthetic records in either case.

## Development checks

Install the frontend dependencies and PostgreSQL tools listed above. The Go
conformance wrapper starts and cleans up its own isolated test database.

```sh
make generate
python3 scripts/conformance.py --test-all
python3 scripts/check-coverage.py coverage/go.out
npm --prefix web run test:coverage
npm --prefix agency-web run test:coverage
make build audit
npm --prefix agency-web audit --audit-level=low
```

Backend coverage must reach 85% of all Go statements. Each frontend requires
at least 85% for statements, branches, functions, and lines. The audit checks
modules, static analysis, vulnerabilities, and accidental secrets.

Install Chromium and run the citizen interface's browser tests.

```sh
npm --prefix web exec -- playwright install chromium
npm --prefix web run test:e2e
```

With the browser and PostgreSQL tools available, run the isolated end-to-end
journeys against freshly provisioned services.

```sh
python3 scripts/journeys.py
```

GitHub Actions runs the verification workflow for pull requests. Its complete
commands, including reviewer and recovery checks, are in the workflow file.
[Verification workflow](.github/workflows/verify.yml)

## Contributing

Bug reports, documentation improvements, tests, and agency adapter contributions
are welcome. Open an issue with steps to reproduce a problem, the expected
behavior, and your tool versions. You can also open an issue to discuss a larger
change or a new agency adapter. [Issues](https://github.com/tauliang/cax/issues)

1. Fork the repository and create a branch from `main` for your change.
2. Keep the change focused. Include tests for new behavior or bug fixes and
   update the relevant usage instructions.
3. If an API contract changes, edit the schema in `api/` and run `make generate`
   to update the generated types.
4. Run the checks relevant to your change and include the results in your PR.
5. Open a pull request against `main` describing the change and how to verify it.
   Merging requires at least one approving review.

Keep credentials, private keys, generated `var-*` state, and real identity data
out of commits, issues, and test artifacts. For agency integration work, the
conformance kit includes an executable reference adapter and contract checks.
[Agency adapter guide](docs/adapter-conformance.md)

## Technical guides

- [Trust and API contracts](docs/contracts.md)
- [Security and privacy](docs/security-and-privacy.md)
- [Provider capabilities](docs/provider-capabilities.md)
- [Synthetic assurance scenarios](docs/synthetic-assurance.md)
- [Lifecycle event delivery](docs/event-delivery.md)

## License

CAX is licensed under the Apache License 2.0. [License](LICENSE)
