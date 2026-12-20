# Maintenance review handoff

Phase: M0 maintenance and documentation. Baseline: `cca1f56` plus the
pre-existing dirty working tree, including the systemOne work. This review
did not establish new protocol compatibility or performance claims.

## Changes

- Updated the Go toolchain and both Docker builders from 1.27.4 to 1.27.5;
  updated current toolchain guidance while retaining historical measurements.
- Moved the docs from VitePress 1.6.4 to pinned 2.0.0-alpha.21 to address
  advisories in its Vite development-server dependency. Initialize the Mermaid
  renderer after the Vue layout mounts so diagrams survive page hydration.
- Clarified the README's compatibility scope, environment loading, and canary
  limitations; aligned homepage claims with available evidence.

No gateway API or configuration behavior was intentionally changed. Runtime
dependencies and idle services were not added. VitePress is a prerelease and
affects the documentation build, not the gateway runtime. Mermaid remains at
12.4.1 because renderer 1.2.3 declares support for versions 11 and 12 only.
Nice Code 0.4.1 and YAML v4.0.0 were current when checked.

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
  homepage and its request-flow Mermaid diagram.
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

## Follow-up and rollback

Review the VitePress prerelease and its rendered pages again when a stable
release with patched Vite is available. Update Mermaid only when the renderer
supports the new major version. The M0 contract and benchmark work described in
`docs/master-plan.md` remains open. No release, deployment, commit, or push was
performed. To roll back, selectively reverse this handoff's dependency,
toolchain, theme, and documentation edits without discarding the pre-existing
working tree; reverting VitePress reintroduces the documented npm advisories.
