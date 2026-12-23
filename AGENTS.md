# Agos

Agos streams Suki's `stock_movements` ledger (MySQL 8.4) into its own PostgreSQL reporting store and shows it on a live dashboard. It is one Laravel for Go codebase run as two processes: a pipeline and a web app.

## Project Rules

These rules override anything below them.

**Workflow**

- Read `docs/SPEC.md` for the full spec and `docs/PROGRESS.md` for what is done. Update the status in `docs/PROGRESS.md` in every pull request.
- One pull request per row of the delivery plan, stacked on the one before it. Stop when two are open.
- Never push to `main`, and never weaken, skip or delete a test to make it pass.
- Every pull request lists its manual test steps and anything it could not verify.
- Stop and ask if a task needs a change to Suki.

**Framework**

- Laravel for Go is pinned in `go.mod`. Do not upgrade it as part of other work.
- Follow the docs bundled with the installed version. If something isn't documented there, say so in the pull request instead of guessing.
- Keep pipeline code in plain Go packages that don't import `go.laravel.com` or any package that does. Console commands and handlers are the only glue between the two.
- Migrations only go forward. Rebuild the local database when switching between stacked branches.

**Data**

- Suki is read only. Connect with a login that has `SELECT` on `stock_movements`, `products` and `warehouses`, and nothing else.
- Never count a movement twice. Insert with `ON CONFLICT DO NOTHING` and update totals only from the rows really inserted, in the same transaction. The framework can retry a write after a lost connection, so never write totals outside a transaction.
- Move the checkpoint only when every lower batch is saved.
- Never drop an invalid row silently. Store it in `rejected_movements`.
- Store times in UTC and show them in Asia/Manila.
- The load generator must refuse to run against Suki's own database.

## Laravel for Go Application

This is a full-stack Laravel for Go application with an Inertia + React + TypeScript + Tailwind frontend.

### Project Layout

- `bootstrap/app.go` — Application options (`bootstrap.Options()`), routes, middleware, database drivers, migrations, seeders, commands, schedule, listeners, jobs, and services.
- `routes/` — Route definitions (`web.go`, `api.go`, `channels.go`).
- `handlers/` — Request handler packages organized by resource.
- `models/` — Database models (and `CurrentUser`).
- `services/` — Application services built in `services.New` and accessed via `services.From(ctx)`.
- `commands/` — Console commands and scheduled tasks.
- `jobs/` — Queued jobs.
- `events/` & `listeners/` — Application events and listeners.
- `database/` — Migrations, seeders, and factories.
- `resources/js/pages/` — Inertia React page components.
- `tests/feature/` — Feature and direct component tests using `tests.New(t)`.

### Commands

- Run tests: `go test -race ./...` (filter by name, e.g. `go test ./tests/feature -run Posts`)
- Run app commands: `laravel <command>` (e.g. `laravel route:list`, `laravel list`, `laravel migrate`), or `go run . <command>` if the `laravel` CLI is not installed
- Vet Go: `go vet ./...`
- Format Go: `gofmt -w .`
- Typecheck frontend: `npm run types:check`
- Lint/format frontend: `npm run check` / `npm run check:fix`
- Build frontend assets: `npm run build` (or `npm run build:ssr` for SSR)

### Conventions

- Check the installed framework docs first. Never guess Laravel for Go APIs from Laravel PHP or other Go frameworks—use the `writing-laravel-go-apps` skill to locate and read the exact Markdown docs for the installed `go.laravel.com` version.
- Check sibling files before adding new code and match the application's existing patterns. Be disciplined about creating new folders—organize cleanly by domain, keep a model's authorization policy alongside the model (or in `policies/` if the project uses one), and group small sets of events or listeners together rather than splitting every type into its own file.
- Keep handlers lean and resource-oriented, using standard CRUD actions (`Index`, `Show`, `Create`, `Store`, `Edit`, `Update`, `Destroy`). When an operation doesn't fit those verbs, create a focused sub-resource handler package rather than adding custom verb functions to an existing resource.
- Write expressive, direct, idiomatic Go. Favor clear domain names, short cohesive functions, and shallow structure over layers of indirection (no speculative repositories or abstract wrappers). Use comments sparingly—only for a non-obvious *why*, never to narrate what the code does.
- Keep tests straightforward and focused on app behavior. Write HTTP feature tests (`client.Get`, `client.Post`, etc.) with subsystem fakes (`queuetest.New`, `mailtest.New`, etc.), and test jobs, listeners, and scheduled logic directly in their own test files. Verify changes with real tests rather than throwaway scripts, and do not test framework behavior itself.

### Skills

Load the relevant skill under `.agents/skills/` when working on these areas:

- `writing-laravel-go-apps` — Locating version-matched framework docs, application structure, resource handlers, action functions, and Go style.
- `database-and-models` — Models, queries, relationships, forward-only migrations, schema builder, and factories.
- `validation-and-input` — Typed request bodies (`r.Validate`), query structs (`r.Query`), `validation.For` rules, and custom rules.
- `auth-and-authorization` — Session/request authentication, `models.CurrentUser`, `auth.Ability` policies, and permission checks.
- `queues-and-workflows` — Queued jobs, durable workflows, events, listeners, and scheduled tasks.
- `ai-sdk` — AI agents, tools, structured output, streaming chat, conversations, embeddings, media generation, classification, and AI fakes.
- `testing-laravel-go-apps` — Writing feature tests, database/factory/seeder setup, faking subsystems, and testing jobs and scheduled code directly.
- `inertia-frontend` — Building Inertia v3 + React + TypeScript pages, forms, shared props, and Vite Plus assets.
- `upgrading-laravel-go` — Upgrading `go.laravel.com` to the latest release and applying applicable changes from the bundled `docs/upgrade.md`.
