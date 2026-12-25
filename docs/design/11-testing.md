# 11. Testing

What the tests cover, how to run them and what a change is expected to bring.

Related: [architecture](02-architecture.md), [engine](05-engine.md), [web](07-web.md), [operations](10-operations.md).

## Set up

You need Go 1.27, Node 24 or later, `psql`, a local PostgreSQL 17 on `127.0.0.1:5432` with your user as
administrator, and network access the first time.

```sh
make db      # roles jighub and jighub_test_app, databases jighub_dev and jighub_test
make test    # generates code, then go test -p 3 -count=1 ./...
```

Generated code (templ, sqlc, CSS and JavaScript) is not committed. `make gen` (`scripts/generar.sh`) produces it,
and `make test`, `make check` and `make e2e` need it.

| Command | What it does |
|---|---|
| `make check` | `go build` and `go vet` |
| `make test` | All Go tests of the main module |
| `make e2e` | The end-to-end journey only, verbose |

The project's targets do not use `-race`. Keep `-p 3` if you run `go test` yourself on a machine with other work.

One package, or one test:

```sh
JIGHUB_TEST_DATABASE_URL='postgres://…/jighub_test?sslmode=disable' go test -count=1 -run TestName ./internal/authz/
```

The default URL is `TEST_DB` in the `Makefile`.

## A green run may have skipped tests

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
| `internal/dbtest` | `Pool(t)`: a database per test, copied from a migrated template. Needs `CREATEDB`. |
| `internal/jigdtest` | A throwaway `jigd` with a temporary home, plus a runner |
| `internal/codesearch/fakejigd` | A toy jigd over a Unix socket, when a real one is not needed |
| `internal/sso/ssotest` | A fake OIDC provider |

`internal/dbtest` can also give a pool with row-level security installed, as in cloud mode.

## What is tested

- Packages under `internal` and `cmd` have tests next to the code, many of them against PostgreSQL.
- Tests against a real jigd are mostly in files whose names end in `_real_test`.
- `internal/e2e` (`TestJourney`) registers an owner with a virtual passkey, signs in again, recovers the account,
  opens a project, closes an issue when a change lands, reopens it on a revert and reads the metrics.
- The backup and restore scripts are tested from Go in `deploy/backup`.
- Parsers of hostile input have fuzz targets (`go test -fuzz`).
- An extra randomized search test runs only with the `ataque` build tag (`internal/codesearch`).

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
| Something in the API that the SDKs expose | `TestGeneratedIsUpToDate`, `TestSpecCoversDocumentedRoutes` | `cmd/sdkgen` |

## Parts with their own tests

`make test` does not run these.

| Part | Command |
|---|---|
| Browser-side JavaScript logic | `node --test web/test/*.test.mjs` |
| Go SDK | `cd sdk/go && go test ./...` |
| Python SDK | `cd sdk/python && python3 -m unittest discover -s tests` |
| TypeScript SDK | `cd sdk/typescript && npm test` (types: `npm run check`) |
| Engine `jighubd` | `cd motor && cargo test -j 3 --locked -- --test-threads=3` |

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
