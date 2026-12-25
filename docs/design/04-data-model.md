# 04. Data model

Where each piece of data lives, how one organization is kept apart from another, and how the schema changes.

Related: [02-architecture](02-architecture.md) (processes), [05-engine](05-engine.md) (the engine), [09-security](09-security.md) (authorization and secrets), [10-operations](10-operations.md) (upgrades and backups).

## Two stores, one owner per fact

| Data | Owner |
|---|---|
| Trunks, the changes `@N`, file contents, diffs, per-line authorship, verification runs, protected zones and their approvals | The engine (`jigd`, or `jighubd`) |
| People, organizations, teams, roles, sessions, tokens | PostgreSQL |
| Proposals, issues, conversations, wiki, boards, notifications, webhooks, audit log, quotas and billing records | PostgreSQL |
| Indexes and caches derived from engine data | PostgreSQL, rebuilt from the engine |
| Background job queue (River) | PostgreSQL, same database |
| Release files, package files, run outputs, the instance key if it is not given by configuration | The data folder on disk (`JIGHUB_DATA_DIR`) |

jig terms (trunk, `@N`, land, protected zone) are defined in [jig's design documents](https://jighub.dev/jighub-dev/Jig).

The server reaches the engine only through `internal/jigd`. It speaks a JSON line protocol over a Unix socket or over HTTPS. `internal/jigd/client.go` keeps allow-lists of operations (`readOnlyOps`, `writeOps`). Besides reading, the client lands and grafts.

### The link between a project and jig

A row in `projects` is the jighub project. It names the jig project it shows (`JigdProject` in `internal/store`). Permissions, issues and proposals hang from the jighub row; code and history hang from the jig name.

A project uploaded with `jig push` is linked to its origin and is receive-only: nobody lands in it from jighub (`ReceiveOnly` in `internal/jigd/solo_recibe.go`). See [06-flows](06-flows.md).

### Derived data

These tables copy or compute what the engine already knows, so that pages do not ask it for everything. Examples:

- `trunk_index`: one row per `@N`, filled by `index.Refresh` in `internal/index`.
- `code_file` and `symbol_def`: code search and symbols.
- `blame_cache` and `change_authorship`: authorship.
- `land_diary_cursor`: how far the engine's diary of each project has been read.

A proposal is the opposite case. The change of someone who cannot land is jighub data (`proposals`, `proposal_revisions`, `proposal_changes`), even when it also has a short trunk in jig.

## Access to PostgreSQL

- Driver: pgx v5. Queries: SQL files in `internal/store/queries/`, turned into Go by sqlc (`sqlc.yaml`). The generated code is not versioned; see [07-web](07-web.md), "Generation".
- Pool: `db.Connect` for a single organization, `db.ConnectCloud` for several (`internal/db/db.go`). Size: `JIGHUB_DB_MAX_CONNS`, or `pool_max_conns` in the URL, which wins.
- Transactions travel in the request context (`internal/db/tx.go`): `WithTx`, `TxFrom`, `Begin` (a savepoint if there is already a transaction) and `Joined`, a pool wrapper that joins the context's transaction.
- Jobs that must commit with their data are inserted in the same transaction (outbox style, for example `WebhookQueue.Enqueue` in `internal/jobs/webhooks.go`).

## Isolation between organizations

An installation runs in one of two modes (`JIGHUB_MODE`): `single` (one company) or `cloud` (several organizations on the same database).

There are two layers. They are not alternatives.

1. **Authorization in the application.** Every permission goes through `Authorizer.Can` in `internal/authz`. A project that the caller cannot read answers 404, the same as one that does not exist.
2. **PostgreSQL row level security (RLS), in `cloud` mode.** A net under the first layer, for application mistakes such as a query with no organization filter.

### How RLS gets its context

Package `internal/rls`.

1. A request context carries a `Scope`: one organization (`WithOrg`), several (`WithOrgs`), maintenance (`Maintenance`, which needs a written reason), or nothing.
2. `rls.Install` hooks the pool. Every time a connection is handed out, it writes the scope into the session: `jighub.rls`, `jighub.org_id`, `jighub.org_ids`, `jighub.bypass`. If that fails, the connection is destroyed.
3. The policies call the SQL function `jighub_rls_ok(org_id)`.

Consequences:

- No scope means no rows, not all rows.
- A scope cannot leak from one request to the next: every acquisition rewrites the values.
- Maintenance is always explicit in the code. It does not remove the duty to check permissions with `authz`.
- In `single` mode the hook is not installed, so the policies let every row through.

### Where the scope is decided

| Entry | Where |
|---|---|
| Web request | `Server.scope` and `scopeOf` in `internal/web/rls.go`. The organization in the path pins the scope. Routes that cross organizations are listed with their reason in `rlsMaint`; others in `rlsPinned` or `rlsNone` |
| API request | `API.Scope` in `internal/api/scope.go` |
| Background job | `jobScopes` in `internal/jobs/alcance.go`: each job kind derives its organization from its data, or states why it crosses organizations |
| Server start and background loops | `cmd/jighub/main.go`, under `rls.Maintenance` |
| Widening inside a transaction | `db.Seeing` in `internal/db/tx.go` |

A route or a job kind that is not classified sees nothing. Tests require the classification: `TestRlsRutasReservadas` in `internal/web/rls_scope_test.go` and `TestCadaTrabajoDeclaraSuAlcance` in `internal/jobs/alcance_test.go`.

### Every table is classified

`internal/rls/inventory.go` lists every table:

- `Scoped`: belongs to an organization. It has `org_id`, RLS enabled and forced, and a policy.
- `Global`: belongs to the installation or to a person (for example `users`, `sessions`, `organizations`, `api_tokens`, `plans`). No `org_id`, no RLS.

Tables of goose and River are infrastructure and are not listed.

At start, in `cloud` mode, `cmd/jighub/main.go` checks:

- `rls.VerifyRole`, before migrating: the database role must not be a superuser nor have `BYPASSRLS`.
- `db.VerifyCloud`: the role again, that RLS is really active (`rls.VerifyActive`), and the schema (`rls.VerifySchema`). An unclassified table, or a `Scoped` table without its protection, is an error.

### The SQL side

`jighub_rls_aplicar(table, column, parent, mode)` protects a table. It is defined in `migrations/20261231000000_rls_todas.sql`.

| Mode | `org_id` | A row with no organization is visible |
|---|---|---|
| `estricta` | required | (cannot exist) |
| `anulable` | optional | only to maintenance |
| `compartida` | optional | to everyone |

With a parent column, a trigger copies `org_id` from the parent row. `migrations/20261231887200_org_al_cambiar_de_padre.sql` recomputes it when the parent column changes. `audit_events` has separate policies for reading and inserting.

## Secrets at rest

Secrets that the server must read back (for example webhook secrets) are sealed with the instance master key (`internal/secretbox`). The key comes from configuration, or from a file in the data folder. Keep it with your backups: see [10-operations](10-operations.md).

## Migrations

Schema migrations are SQL files in `migrations/`, embedded in the binary by `migrations/embed.go` and run with goose.

Do not confuse them with `internal/migrate`: that package imports projects from other platforms.

### What happens at start

`db.Migrate` (`internal/db/migrar.go`):

1. Takes an advisory lock, so only one process migrates.
2. Reads what is pending (`MigracionesPendientes`), including versions in the database that this binary does not know.
3. If a pending migration breaks the previous version, or River needs a newer schema than the last reviewed one, and another process is still serving, it returns `ErrRequiereCorte` and changes nothing.
4. Applies the goose migrations (out-of-order allowed, short `lock_timeout` with retries), then River's, then the queue triggers (`internal/db/timbre.go`).
5. Runs the data steps (`Paso`) that need the application, for example its key (`cmd/jighub/pasos.go`).

A serving process holds a shared lock (`db.EnMarcha`) so that a later version does not migrate incompatibly underneath it.

Commands: `jighub admin migraciones-pendientes` and `jighub admin migrar`.

### Expand, then contract

During an upgrade, the previous version keeps serving on the already migrated database. `internal/migcheck` reads each migration as text and reports statements that could break that, such as a rename, a dropped column or table, a type change, `SET NOT NULL` or a new constraint.

Each finding needs a written justification above the statement:

```sql
-- jighub:compatible: <why the previous version still works>
-- jighub:corte: <why it needs the previous version stopped>
```

An unjustified finding in a new migration makes a test fail.

### How to add one

1. Create a file in `migrations/`. The name starts with a numeric timestamp:

   ```
   YYYYMMDDHHMMSS_short_name.sql
   ```

2. Write `-- +goose Up`. `Down` is optional. Use `-- +goose NO TRANSACTION` for statements that cannot run in one, such as concurrent indexes.
3. New table with data of an organization: add it to `rls.Scoped` and protect it in the same migration:

   ```sql
   SELECT jighub_rls_aplicar('my_table', 'project_id', 'projects', 'estricta');
   ```

   New table of the installation or of a person: add it to `rls.Global`.
4. Put the queries in `internal/store/queries/` and run `bash scripts/generar.sh`.
5. If a new web route, API route or job reads the table, classify its scope (see above).

For local work, `make db` creates the development and test databases.
