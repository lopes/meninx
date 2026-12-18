# Contributing to Meninx

Thank you for your interest in contributing to `meninx`. Please review the product specification in [docs/rfc-001-meninx.md](docs/rfc-001-meninx.md) and engineering guardrails in [AGENTS.md](AGENTS.md) before proposing changes.

## Architectural Invariants

All contributions must preserve these core design contracts (mechanically enforced by `arch_test.go` and `hygiene_test.go`):

1. **Generic and reusable:** Never hardcode vault-specific names, collections, themes, or personal paths in Go code or embedded assets.
2. **Minimalist dependency budget:** Go standard library plus only `goldmark`, `goldmark-highlighting/v2` (+ `chroma/v2`), `yaml.v3`, `fsnotify`, and `doublestar/v4`. Open an issue before introducing any new module.
3. **Closed declarative rule catalog:** No plugin systems, scripting engines, webhooks, or custom rule DSLs.
4. **Strictly non-mutating on existing files:** Read/query/serve commands open files read-only; `new` uses `O_CREATE|O_EXCL` exclusively.
5. **100% offline & ephemeral `serve`:** Zero runtime external requests, loopback `127.0.0.1` default, `GET`/`HEAD` + SSE only, strict CSP, and `filepath.EvalSymlinks` confinement.

## Development Workflow

Requires Go 1.25+:

```bash
git config core.hooksPath .githooks   # enable offline pre-commit gate
make check                            # runs go vet ./... and go test -race -count=1 ./...
make build                            # builds CGO_ENABLED=0 static binary to bin/meninx
```

The tracked `.githooks/pre-commit` hook runs `gofmt -l .`, `go mod tidy -diff`, `go vet ./...`, and `go test -race -count=1 ./...` before every commit.

- Practice TDD (`Red -> Green -> Refactor`) and cover security boundaries, hostile inputs, and `--json` error envelopes with tests.
- Keep all test fixtures and documentation **100% synthetic** using reserved documentation ranges (RFC 5737 `192.0.2.0/24`, RFC 2606 `example.com`) and dummy slugs—never include private vault data or workstation paths.
- Format Go files with `gofmt` and keep `go.mod` / `go.sum` tidy (`go mod tidy`).

## Commit Conventions

- Follow [Scoped Commits](https://scopedcommits.com/): `<scope>: <imperative description>` (lowercase scope, no trailing period, e.g., `rules: validate calendar dates in entries`).
- All commits must be cryptographically signed (`git commit -S` or `commit.gpgsign=true`).
