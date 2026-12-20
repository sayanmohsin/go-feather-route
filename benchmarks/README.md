# Gateway benchmark harness

This harness compares Go Feather Route with the pinned LiteLLM image against a
deterministic fake OpenAI-compatible provider. It does not call a paid model.

Requirements: Docker, Docker Compose, Go 1.27.5, `curl`, and Bash.

Run one gateway:

```bash
./benchmarks/run.sh go
./benchmarks/run.sh litellm
```

Run the repeatable warm/cold matrix for one gateway. Results default to a
temporary directory outside the repository:

```bash
./benchmarks/run-matrix.sh go
./benchmarks/run-matrix.sh litellm
```

Control the workload:

```bash
BENCHMARK_REQUESTS=64 BENCHMARK_CONCURRENCY=8 ./benchmarks/run.sh go
BENCHMARK_REQUESTS=64 BENCHMARK_CONCURRENCY=8 BENCHMARK_STREAMING=true ./benchmarks/run.sh litellm
BENCHMARK_OPERATION=embeddings BENCHMARK_REQUESTS=64 BENCHMARK_CONCURRENCY=8 ./benchmarks/run.sh go
BENCHMARK_OPERATION=systemone BENCHMARK_REQUESTS=64 BENCHMARK_CONCURRENCY=8 ./benchmarks/run.sh go
```

Each run writes sanitized request results, raw Docker resource samples, a
workload/architecture metadata record, and container inspection data under
`benchmarks/results/` unless `BENCHMARK_OUTPUT_DIR` points elsewhere. The
matrix uses a unique result name for every workload so warm and cold runs can
be compared without overwriting artifacts. Set
`BENCHMARK_EXECUTION_MODE=native` or `BENCHMARK_EXECUTION_MODE=emulated` when
the runtime differs from the host.

Resource samples include Docker CPU percentage, memory usage/limit, network
I/O, block I/O, process count, host memory where available, and final OOM and
restart state. On Linux hosts the sampler also records cgroup peak/current
memory, CPU usage, CPU throttled time, and throttle count when the host exposes
the cgroup files. Docker Desktop may omit those host-level cgroup fields.

The runner supports `chat`, `embeddings`, and the deterministic `systemone`
operation. `systemone` sends a fixed Jev-shaped `choice`/`noul`/`score` request
to the fake provider and is available for Go Feather contract and overhead
measurements only; it never requires TypeSafe credentials. Streaming applies
to chat only. Each result records the gateway, operation, workload, and raw
resource samples so comparisons use the same request shape and concurrency.

The systemOne fixture is intentionally separate from the default chat/embedding
matrix. Run it explicitly when measuring typed validation, concurrency, and
usage reporting. A live Jev benchmark is a separate, manually approved gate
and is not part of CI or the default benchmark workflows.

The gateway's production instrumentation is enabled for every request. The
matrix therefore measures the real metrics-enabled path and does not report a
synthetic metrics-disabled result. Missing host, cgroup, or image measurements
are recorded as unavailable, never as zero.

For native allocation and CPU profiles, keep output outside the repository:

```bash
mkdir -p "${TMPDIR:-/tmp}/go-feather-route-profiles"
go test ./internal/router -run '^$' \
  -bench='Benchmark(NonStreamingProxy|StreamingProxy|EmbeddingProxy)$' \
  -benchtime=10s -benchmem \
  -cpuprofile="${TMPDIR:-/tmp}/go-feather-route-profiles/cpu.pprof" \
  -memprofile="${TMPDIR:-/tmp}/go-feather-route-profiles/memory.pprof"
```

## Optional DeepSeek smoke test

The real-provider test is manual only. Inject `DEEPSEEK_API_KEY` and
`DEEPSEEK_API_BASE` with Doppler, run five identical prompts through each
gateway, and cap each request at 64 output tokens. Never commit the resulting
JSON or credentials.
