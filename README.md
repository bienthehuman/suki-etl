# Agos

Agos (Filipino for "flow") streams [Suki](https://github.com/bienthehuman/suki)'s stock movements into a live warehouse dashboard. It reads Suki's append-only stock ledger without changing Suki, keeps its own PostgreSQL reporting store, and is built with [Laravel for Go](https://laravel.com/go).

**Status:** scaffold only. The pipeline and dashboard are not built yet. See the [spec](docs/SPEC.md) and [progress](docs/PROGRESS.md).

## Requirements

- Go 1.27 or later
- Node.js 22.18 or later in the 22.x line, or 24.11 or later in the 24.x line
- PostgreSQL 16

## Setup

```shell
cp .env.example .env        # then set DATABASE_URL to match your PostgreSQL login
createdb agos
npm ci
go run . key:generate
go run . migrate
npm run build
go run .                    # http://localhost:8000
```

`npm run dev` runs the server, queue worker and Vite together, with reloading.

## Checks

CI runs these on every pull request:

```shell
gofmt -l .                  # prints nothing when formatted
go vet ./...
go mod tidy -diff
go test -race ./...         # needs PostgreSQL
npm run check
npm run types:check
npm run build
```

Tests create and use their own databases, named `agos_test_1` and up, beside the one in `DATABASE_URL`.

## Versions

Laravel for Go is in beta, so its version is pinned in `go.mod` (currently v0.5.0). Agent and contributor rules are in [AGENTS.md](AGENTS.md).
