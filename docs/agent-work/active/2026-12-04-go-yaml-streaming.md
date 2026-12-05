# Go, YAML, and streaming allocation update

- Phase: maintenance and M3 exploratory measurement; M0 contract reconciliation remains the next unmet gate.
- Source: `2f0749ebcce056eaa62b097772bc126273601196`, with pre-existing uncommitted SystemOne changes present throughout.
- Updated the Go 1.27.4 toolchain/build images, pinned analyzers, YAML v4 with v3 compatibility defaults, and benchmark worker startup. YAML is still the sole application dependency; no new idle service is introduced.
- Reduced the streaming read buffer from 32 KiB to 4 KiB. Streaming bytes, marker handling, cancellation, and timeout contracts remain unchanged; larger events may require more reads and flushes.
- Earlier Go 1.27.1 work introduced the opt-in loopback-only diagnostics listener and goroutine leak profile; current operational instructions are in [health](../../health.md).

## Evidence

On macOS arm64, Apple M1 Max, Go 1.27.4, five one-second repetitions of the small local `BenchmarkStreamingProxy` fixture produced median 54.39 KiB/op before and 24.75 KiB/op after (benchstat: -54.49%, p=0.008). The comparison used identical working-tree source except for the buffer size. The initial allocation profile identified the stream path as the largest allocation source. Raw runs and profiles are in `/private/tmp/feather-{control,candidate,before,after}.txt` and `/private/tmp/feather-{cpu,mem}.out` while that temporary directory persists.

Reproduce each variant with `go test ./internal/router -run '^$' -bench 'Benchmark(NonStreamingProxy|EmbeddingProxy|StreamingProxy)$' -benchmem -benchtime=1s -count=5`, then compare with `benchstat`. The host produced large timing swings in both modified and unchanged controls; latency and throughput effects are inconclusive. The fixture does not characterize large-event throughput, slow readers, production memory, or a full workload. Measure these before making performance claims or selecting a deployment envelope.

## Validation and rollback

Passed full tests and race tests, format checks, vet, staticcheck, golangci-lint, gosec, govulncheck, module verification, configuration and environment-example checks, and Nice Code changed-file review. Tests cover YAML acceptance and rejection, configuration precedence, and forwarding an event larger than the buffer with a split marker. The first new YAML test incorrectly passed a nil environment and was fixed before the successful run. Sandbox cache restrictions required temporary Go caches and loopback-enabled test execution.

To isolate a regression, restore the stream buffer to 32 KiB and rerun the same benchmarks and lifecycle tests; roll back the YAML module and imports together if configuration incompatibility appears. Preserve unrelated working-tree changes. No deployment or application experiment was performed.

## Documentation audit follow-up

The documentation audit removed the superseded Go 1.27.1 diagnostics handoff after preserving its context above. It corrected retry and fallback behavior, best-effort usage delivery and cost estimates, environment variables, embedding normalization limits, and historical performance labeling. Cloud deployment and accounting status remain subject to separate verification; M0 contract reconciliation remains open. The VitePress build, configuration and environment-example checks, Nice Code changed-file review, and `git diff --check` passed. The site build reported its existing large-chunk warning.

## Package update follow-up

Nice Code is now 0.4.1, with CI invoking the Makefile pin to prevent drift. Documentation uses Mermaid 12.4.1 with `vitepress-mermaid-renderer` 1.2.3; Node 26 LTS is used in CI. Go 1.27.4, YAML v4.0.0, VitePress 1.6.4, and the pinned Go tools were already the latest stable releases at this audit. Workflow action majors were refreshed; benchmark image digests were retained.

`npm ci`, the Node 26 documentation build, Markdown lint, actionlint, Nice Code changed/full scans and SARIF parsing, Go race tests, formatting, lint, configuration checks, security checks, module verification, and `git diff --check` passed. Browser checks covered the flow and sequence diagrams and theme toggle; GitHub-hosted CI and publication were not run. `npm audit` still reports three development-dependency findings (one high, two moderate) through VitePress's Vite 5/esbuild chain, with no supported fix offered; `npm audit --omit=dev` reports none. The documentation build still reports a large-chunk warning. Follow up when a stable VitePress release supports fixed dependencies; do not expose its development server publicly. Roll back the docs package, lockfile, and renderer configuration together if diagram regressions appear.
