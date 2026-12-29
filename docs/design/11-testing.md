# 11. Testing

What the tests cover, how to run them and what a change is expected to bring.

Related: [architecture](02-architecture.md), [engine](05-engine.md), [web](07-web.md), [operations](10-operations.md).

## Set up

You need Go 1.27, Node 24 or later, PostgreSQL 17 (its server programs and `psql`), Python 3, and network access the
first time. `make e2e`, `make dev` and `go test` by hand also need a local PostgreSQL on `127.0.0.1:5432` with your
user as administrator.

```sh
make db      # roles jighub and jighub_test_app, databases jighub_dev and jighub_test
make test    # the whole set: scripts/jig/bateria.sh
```

Generated code (templ, sqlc, CSS and JavaScript) is not committed. `make gen` (`scripts/generar.sh`) produces it;
`make check`, `make test` and `make e2e` run it first.

| Command | What it does |
|---|---|
| `make check` | `go build` and `go vet` |
| `make test` | All Go tests of the main module and of the Go SDK, and `go vet` |
| `make e2e` | The end-to-end journey only, verbose |

`make test` does not use your database: it starts a throwaway PostgreSQL of its own (`scripts/jig/pg.sh`), compiles
the test binaries once and runs them in parts, each with its own database. The run goes on if your terminal goes
away: `bash scripts/jig/bateria.sh --ver` shows it again and `--parar` stops it. Given package paths
(`bash scripts/jig/bateria.sh ./internal/authz`), it runs only those. For tests against a real jigd it looks for the
jig version in `scripts/jig/JIG_VERSION` or the folder in `JIGHUB_JIG_DIR`, and otherwise uses `~/.jig/bin`.

The project's targets do not use `-race`. If you run `go test` yourself, keep `-p 3` on a machine with other work.

One package, or one test:

```sh
JIGHUB_TEST_DATABASE_URL='postgres://…/jighub_test?sslmode=disable' go test -count=1 -run TestName ./internal/authz/
```

The default URL is `TEST_DB` in the `Makefile`.

## A green run may have skipped tests

`make test` turns red on a skipped test that `scripts/jig/saltadas.txt` does not list. A plain `go test` does not:

| Missing | Effect |
|---|---|
| `JIGHUB_TEST_DATABASE_URL` | Tests that use the database are skipped |
| `jigd` (`JIGHUB_E2E_JIGD` or `~/.jig/bin/jigd`) | Tests against a real jigd are skipped |
| `jig` next to it (or `JIGHUB_E2E_JIG`) | Tests that drive the CLI are skipped |
| `git` | Tests that need it are skipped |
| Role `jighub_test_app` | The row-level security tests fail, they are not skipped |

Run with `-v` and look for `SKIP` if your change touches any of these areas.

## Test tools

| Package | Gives |
|---|---|
| `internal/dbtest` | `Pool(t)`: a database per test, copied from a migrated template. Needs `CREATEDB`. On the disposable server of `scripts/jig/pg.sh` (fsync off, superuser reachable) the copy of a passed test that only changed data is emptied and handed to the next one; elsewhere it is dropped. |
| `internal/jigdtest` | A throwaway `jigd` with a temporary home, plus a runner |
| `internal/codesearch/fakejigd` | A toy jigd over a Unix socket, when a real one is not needed |
| `internal/sso/ssotest` | A fake OIDC provider |

`internal/dbtest` can also give a pool with row-level security installed, as in cloud mode.

A request that asks for no language gets English. A package whose tests compare Spanish text sets
`idioma.FijarPorOmision(idioma.ES)` in its `TestMain` (`idioma_main_test.go`); JavaScript tests that do so set `lang`
to `es` on their stand-in document.

## What is tested

- Packages under `internal` and `cmd` have tests next to the code, many of them against PostgreSQL.
- Tests against a real jigd are mostly in files whose names end in `_real_test`.
- `internal/e2e` (`TestJourney`) registers an owner with a virtual passkey, signs in again, recovers the account,
  opens a project, closes an issue when a change lands, reopens it on a revert and reads the metrics.
- The backup and restore scripts are tested from Go in `deploy/backup`.
- Parsers of hostile input have fuzz targets (`go test -fuzz`).
- Extra randomized and hostile-input tests run only with the `ataque` build tag.

### Tests that guard rules

These fail when new code forgets something. Read the failure: it says what to declare.

| If you add | Test | Where |
|---|---|---|
| A table | `TestInventarioCompleto`, `TestAislamientoPorOrganizacionEnTodasLasTablas` | `internal/rls` |
| A table that names a user | `TestBorrarLaCuentaClasificaCadaTabla` | `internal/web` |
| A migration | `TestMigracionesNuevas`: it must work with the previous version or say why not | `internal/migcheck` |
| An API route | `TestRutasDeLaAPIEstanClasificadas` | `internal/api` |
| A jigd operation | `TestAlcanceDeCadaOperacion` | `internal/jigd` |
| A change to memberships | `TestNadieTocaLasPertenenciasPorFuera`: go through `internal/miembros` | `internal/miembros` |
| Markdown or highlighting | `TestNadiePintaPorSuCuenta`: go through the render process | `internal/pintor` |
| Text a person reads on the web | `TestTodoEstaEnLosDosIdiomas`, `TestElJSLlevaLosDosIdiomas` | `internal/textos` |
| Something in the API that the SDKs expose | `TestGeneratedIsUpToDate`, `TestSpecCoversDocumentedRoutes` | `cmd/sdkgen` |

## Parts with their own tests

`make test` does not run these, except the Go SDK's.

| Part | Command |
|---|---|
| Browser-side JavaScript logic | `node --test web/test/*.test.mjs` |
| Go SDK | `cd sdk/go && go test ./...` |
| Python SDK | `cd sdk/python && python3 -m unittest discover -s tests` |
| TypeScript SDK | `cd sdk/typescript && npm test` (types: `npm run check`) |
| Engine `jighubd` | `cd motor && cargo fetch --locked && cargo test -j 3 --locked -- --test-threads=3` |

The engine builds against a pinned jig release: see [motor/README.md](../../motor/README.md). `motor/comprobar.sh`
checks that the pin and the copied network layer agree with it, without compiling.

## What is not tested

- No test drives a real browser. Pages are checked through HTTP responses, and JavaScript logic with small stand-ins
  for the browser's objects.
- The Helm chart has been validated but not installed on a cluster (`deploy/helm/jighub/README.md`).
- There has been no external security audit ([SECURITY.md](../../SECURITY.md)).
- Some checks are specific to an operating system and are skipped elsewhere.

## What a change from the community should bring

Someone outside a project sends a proposal; it is reviewed and then joined to the trunk ([flows](06-flows.md)).

- `make check` and `make test` pass, and you say what was skipped.
- A test that fails without your change. Permission changes need the refused case, not only the allowed one.
- Database changes come as a new migration in `migrations`, compatible with the version before it.
- Queries live in `internal/store/queries`; generated code is not edited.
- A security problem goes through [SECURITY.md](../../SECURITY.md), not through a public proposal or issue.
