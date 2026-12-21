# Maintenance review handoff

Phase: M0 maintenance and documentation. Baseline: `cca1f56` plus the
pre-existing dirty working tree, including the systemOne work. This review
did not establish new protocol compatibility or performance claims.

## Changes

- Updated the Go toolchain and both Docker builders from 1.27.4 to 1.27.5;
  updated current toolchain guidance while retaining historical measurements.
- Moved the docs from VitePress 1.6.4 to pinned 2.0.0-alpha.21 to address
  advisories in its Vite development-server dependency.
- Clarified the README's compatibility scope, environment loading, and canary
  limitations; aligned homepage claims with available evidence.

No gateway API or configuration behavior was intentionally changed. Runtime
dependencies and idle services were not added. VitePress is a prerelease and
affects the documentation build, not the gateway runtime. Nice Code 0.4.1 and
YAML v4.0.0 were current when checked.

## Dependency refresh

- Advanced pinned Go tools to goimports v0.54.0, govulncheck v1.11.0, and
  golangci-lint v2.16.0. Staticcheck v0.8.2 and gosec v2.30.0 remain current.
- Refreshed `docs/package-lock.json` to current versions permitted by the
  declared ranges. VitePress remains at the latest published `next` version,
  2.0.0-alpha.21; its stable 1.6.4 line is older.
- Updated both distroless runtime images from Debian 12 to Debian 13. The Go
  builder remains on Go 1.27.5, and Nice Code remains at its current 0.4.1.

## Dependency refresh verification

- `make tools` passed and installed the pinned versions above.
- With isolated caches, `make lint` and `make security` passed; govulncheck
  reported no vulnerabilities and gosec reported zero issues.
- `go mod verify`, `npm ci --prefix docs`, `npm audit --prefix docs`, and
  `npm run build --prefix docs` passed. npm audit reported zero vulnerabilities.
- Both `docker build` commands passed for the gateway and fake-provider images
  using the Debian 13 runtime base.
- The docs build continues to emit its existing large-chunk warning.

## Verification

- `GOCACHE=/private/tmp/go-feather-codex-cache make check` passed, including
  formatting, tests, vet, staticcheck, golangci-lint, gosec, govulncheck,
  module verification, and configuration checks.
- `GOCACHE=/private/tmp/go-feather-codex-cache make race` passed.
- `make nice-code-all` scanned 27 files with zero findings; the skill registry
  had no Go-specific skill.
- `npm ci --prefix docs`, `npm audit --prefix docs`, and
  `npm run build --prefix docs` passed; npm audit reported zero vulnerabilities.
  The build emitted a large-chunk warning. A local browser preview rendered the
  homepage and docs API page.
- `docker build --tag go-feather-route:codex-maintenance .` and
  `docker build --file benchmarks/fake-provider/Dockerfile --tag go-feather-route-fake-provider:codex-maintenance .`
  passed on the local Docker host. Multi-architecture builds and published
  artifacts were not tested. An initial fake-provider build used the wrong
  context; the root-context command above passed.
- `git diff --check` passed. No performance benchmarks or live provider tests
  were run; no latency or memory improvement is claimed.

The original sandbox blocked loopback tests and registry access; the checks
above ran with approved access. One check overlapped `npm ci` and failed while
node_modules was changing; the subsequent complete check passed.

## In-process API and decision continuation

The public root Go package now provides direct methods for chat, streaming,
embeddings, native System One, and explicitly selected JSON Schema decisions.
The Go application owns any inbound listener and TLS. Provider HTTPS remains
the application or gateway's outgoing network responsibility. The HTTP handler
and direct methods share the existing router, limits, timeouts, usage reports,
and error redaction.

`POST /v1/decisions` requires `mode: structured`, a provider configured with
the `structured` capability, and validates returned JSON against the request
schema. It does not silently fall back to native System One. The API docs,
OpenAPI contract, provider guide, README, and site navigation were updated.
Mermaid diagrams and their renderer dependency were removed because their
fixed dark palette was inconsistent in the light theme; the request flows now
use text that renders consistently in both themes. The JavaScript prototype is
still unpublished and is not part of public docs or this API contract.

Current validation: `make check`, `make race`, and `npm run build --prefix docs`
passed. The docs build no longer emits the previous large-chunk warning after
the renderer removal. `npm audit` and `go mod tidy -diff` could not complete in
the first sandbox attempt because registry access was unavailable; both were
later rerun with network access. npm audit found zero vulnerabilities,
`go mod tidy` was applied, and govulncheck reported no vulnerabilities after
upgrading x/text to v0.41.0. The embedded-vs-local-HTTP microbenchmark is
recorded in `docs/benchmarks.md`; it is limited to one small request on one host
and is not a production performance claim. M0 compatibility inventory and
broader workload evidence remain open.

Nice Code v0.4.1 reported one advisory, `AP-ASYNC-001`, at the private
`sdk/javascript/index.js:46`. This is the response await before calling
`response.json()`; parsing depends on the response and the operations cannot
run in parallel. No SDK source change was made.

## Follow-up and rollback

Review the VitePress prerelease and its rendered pages again when a stable
release with patched Vite is available. The M0 contract and benchmark work described in
`docs/master-plan.md` remains open. No release, deployment, commit, or push was
performed. To roll back, selectively reverse this handoff's dependency,
toolchain, theme, and documentation edits without discarding the pre-existing
working tree; reverting VitePress reintroduces the documented npm advisories.
