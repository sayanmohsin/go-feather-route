# Contributing

Go Feather Route is a small, standard-library-first Go project. Keep the
runtime dependency graph and memory behavior intentional.

Use the Go 1.27.5 toolchain declared in `go.mod` for local development and
Docker builds.
Use Node.js 26 LTS for documentation and Nice Code, matching CI. Install and
build the documentation with `npm ci --prefix docs` and
`npm run build --prefix docs`.
The documentation uses a pinned VitePress 2 prerelease to pick up fixes for
Vite development-server advisories. Check the docs build and Mermaid diagrams
before changing that pin, and move to a stable release when suitable.

Before opening a pull request:

```bash
make fmt-check
make check
make nice-code
go test -race ./...
```

Code must use contexts for network work, return wrapped errors, avoid logging
secrets or prompts, and preserve streaming without buffering complete upstream
responses. Configuration is parsed only in `internal/config`.
