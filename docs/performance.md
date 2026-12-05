# Performance

The performance target is predictable low memory rather than maximum request
throughput. The gateway bounds request bodies and concurrent work and streams
responses without retaining the full generation.

Always benchmark the exact provider, concurrency, request size, and container
limit used in deployment.

An exploratory Go 1.27.4 microbenchmark found lower allocations for a small
stream after reducing the per-stream read buffer. It did not establish a
latency or production-memory improvement; large events, slow readers, and
concurrent deployment workloads still need measurement. The [measurement
handoff](agent-work/active/2026-12-04-go-yaml-streaming.md) records the method
and results.

For local stream and goroutine investigations, enable the separate diagnostics
listener with `GOFEATHERROUTE_PPROF_ADDR=127.0.0.1:6060`. Capture profiles
outside the repository and compare repeated runs with `benchstat`; do not treat
one profile or one workload as a general performance claim. Check the
`goroutineleak` profile after cancellation and idle-stream workloads.

The [benchmark harness](./benchmarks.md) also records CPU, memory, network I/O,
block I/O, process count, swap, and OOM/restart state for Go Feather Route and
the pinned LiteLLM comparison image.
