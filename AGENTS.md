# AGENTS.md

Entry point for coding agents (and new people) working on jighub.

## What jighub is

jighub hosts [jig](https://github.com/jighub-dev/jig) projects, as GitHub hosts git repositories: code and history,
authorship per line, review, issues, accounts, API, webhooks. The same code serves a self-hosted installation and a
multi-organization one. Apache-2.0. The public instance is https://jighub.dev.

jighub is in development: it may change without keeping compatibility and has had no external security audit.

The interface, help, most comments and many identifiers are in **Spanish**; the design documents are in English, with a
[glossary](docs/design/03-concepts.md) of the Spanish words.

## Map of the tree

| Path | What it holds |
|---|---|
| `cmd/jighub` | The server: web, API, MCP, background jobs, `admin` subcommands |
| `cmd/terminal` | `jh`, the terminal client over the REST API |
| `cmd/sdkgen` | Generator of the SDKs in `sdk/` |
| `internal/` | All Go packages; map in [architecture](docs/design/02-architecture.md) |
| `motor/` | `jighubd`, jighub's own engine server (Rust, uses jig's library). Not the default yet: `jigd` is |
| `migrations/` | PostgreSQL schema (goose), embedded in the binary |
| `web/` | Front-end sources: CSS, JS, Preact islands, JS tests (`web/test/`) |
| `sdk/` | Go, TypeScript and Python clients, generated but versioned |
| `deploy/` | Install, update, backup and restore; engine image; Helm and Coolify |
| `scripts/` | Code generation (`scripts/generar.sh`), test battery (`scripts/jig/`), dev helpers |
| `docs/` | API, webhooks, guides (Spanish) and these design documents |
| `third_party/` | Vendored and patched dependency |

## Build and test

Needs Go 1.27, Node 24 or later, PostgreSQL 17 on `127.0.0.1:5432` for tests and local runs, and network the first time.

```sh
make db                       # role jighub and the databases jighub_dev and jighub_test
export GOFLAGS=-trimpath      # before any go build, vet or test: every work folder reuses the same compiled packages
bash scripts/generar.sh       # before build or test: templ, sqlc and front-end output, none of it versioned
go build -p 3 ./...
make dev                      # serves http://localhost:8080; needs a jigd on ~/.jig/jigd.sock
```

Tests:

```sh
# one package
JIGHUB_TEST_DATABASE_URL='postgres://jighub:jighub_dev@127.0.0.1:5432/jighub_test?sslmode=disable' \
  go test -p 3 -count=1 ./internal/authz/

make test                     # full battery (scripts/jig/bateria.sh); slow, starts its own PostgreSQL
make e2e                      # end to end with a real jigd (internal/e2e)
node --test web/test/         # front-end JS tests

cd motor                      # the Rust engine
JIGHUBD_JIG_N=<tag> cargo build -j 3 --release --locked
cargo fetch --locked   # the tests read the dependencies of every platform offline
cargo test -j 3 --locked -- --test-threads=3
```

- `<tag>` is the jig tag pinned in `motor/Cargo.toml` (Rust: `motor/rust-toolchain.toml`). For newer jig: `motor/con-jig.sh`.
- Without `JIGHUB_TEST_DATABASE_URL`, tests that need a database are **skipped**, not failed.
- Tests that need a real engine are skipped without a binary: `JIGHUB_E2E_JIGD`, or the jigd in your ~/.jig/bin folder.

## How a change enters

jighub is developed with jig, not with git pull requests. **Nothing is compiled or tested for you**: verification here is
manual, so `land` only joins your change and nothing is built, tested or reverted unless someone asks. Build and test what
you touched. **What enters is public at once**, task names and messages included: no secrets, personal data or server
details. Security flaws never go in issues, proposals or lands; follow `SECURITY.md`.

### Without write access (most people): send a proposal

1. A person creates an account at https://jighub.dev (web only). Reading needs none.
2. `curl -fsSL https://jighub.dev/install.sh | sh` (jig, in `~/.jig/bin`) and
   `curl -fsSL https://jighub.dev/jh/install.sh | sh` (jh, in `~/.local/bin`). Add both to `PATH`.
3. Get the code (no login where the installation allows cloning without an account). Edit only inside the folder `start` makes, not where you ran `clone`. If that folder has an
   `AGENTS.jig.md`, read it too: `jig start` writes jig's instructions for the folder there, and it does not enter the trunk.
   ```sh
   export JIG_AGENT=<name>
   jig clone https://jighub.dev/jighub-dev/jighub
   cd "$(jig --server https://jighub.dev --project jighub-dev.jighub-2 start "task" | head -1)"
   ```
   If `clone` says you may not read the project, this installation does not allow cloning without a role: derive it
   instead (below).
4. Sign in and propose what changed in the folder. A person approves the code at `/dispositivo`: **To propose changes**
   («Para proponer cambios») ticks what is needed, then they tick the project and approve (nothing is preselected on a new
   account). An agent uses instead its own token, created on the web by the person responsible for it, with «Proponer
   cambios», «Comentar» and «Ver el perfil propio»: `jh entrar https://jighub.dev --con-token < token-file`.
   ```sh
   jh entrar https://jighub.dev
   jh propuesta abrir jighub-dev/jighub --titulo "What changes" --texto "Why, how you tested it" --carpeta .
   ```
5. A member reviews it; `jh propuesta falta` and `jh propuesta comentarios` show what they ask. Fix it and upload the whole
   change again: `jh propuesta version jighub-dev/jighub <number> --de <version> --carpeta .`. When they merge it, it enters
   under your name.

Without jig, for a few files: `jh proyecto descargar jighub-dev/jighub` (it prints the `@N`), edit, and from the unpacked
folder `jh propuesta abrir jighub-dev/jighub --titulo "…" --base @N --poner path,path`.

On the web: «Nueva propuesta» (`/jighub-dev/jighub/propuestas/nueva`) edits up to three files or takes a patch
(`jig sync`, then `jig diff --all`). If the project says it only receives its history from elsewhere, proposals are off:
open an issue.

To keep your own history, or when you cannot clone the original, derive it (needs a space where you can create projects):
**Derivar** on the web or `jh proyecto derivar` (for that, press **To propose from a fork**, «Para proponer desde un
derivado», when approving `jh entrar`), then `jig login`, `jig clone` of **your copy** (its **Primeros pasos**
page has the commands), `jig start`, `jig land`. Propose with **Proponer a** on the web or `jh proponer` inside the folder.
If changes are requested, land the fix in your copy and use **Subir una versión**. A `jig login` session never includes a
public project where you have no role, even if you select it.

### With write access

Run `jig login https://jighub.dev`, then step 3; `jig land "why"` puts your change on the trunk, `jig release` frees the folder.

To try an open proposal before merging it, `jh propuesta descargar jighub-dev/jighub <number>` writes the whole tree as the
proposal leaves it into a new folder. It runs nothing, and that code has not entered: read it before running it.

## Rules that are not broken

Boundaries:

- jig does not know jighub exists. Nothing of jighub goes into jig or into a person's `jigd`. A change jig needs is made in
  jig, following jig's own process.
- Go code reaches the engine only through `internal/jigd`. It asks only for the operations listed in `internal/jigdops`.
- The server never runs a project's code. `jighubd` hosts only; tests and tasks run on runners.
- In `motor/`, jig comes by release tag (no path or `patch` dependency) and the `person` feature stays off
  (`motor/comprobar.sh`).

Safety doors (use them; do not open a second one):

- Permissions: `internal/authz` (`Can`). No package compares roles on its own.
- Requests to addresses a person typed (webhooks, SSO): `internal/netguard`.
- Running git: `internal/gitsandbox`.
- Decoding uploaded images: `internal/imaging`.
- Parsing or rendering content written by anyone: bounded in size and depth; heavy rendering goes to `internal/pintor`.
- Recognizing secrets: `internal/secretos`.
- The audit table is append-only (`internal/audit`).

Changes that must move together (tests enforce them):

- A new API route: its entry in `internal/api/openapi.go`, a line in `docs/API.md` (Spanish), SDKs (`scripts/generar.sh`).
- A new setting: `.env.example` and the packaging files (`internal/config`, parity test). Any new `JIGHUB_…` name that code,
  a script, compose or a test reads also goes in `internal/config/conocidas.go`, or startup warns that nothing reads it.
- A new migration: it must also work for the previous version of jighub, or justify why not in a comment above the
  statement (`internal/migcheck`).
- Generated files (templ and sqlc output, built CSS and JS) are never committed (`.gitignore`). Edit the sources.
- A file that moves or goes: fix the paths cited here and in `docs/design/` (`internal/sdd` fails otherwise).

Some code comments cite design notes that are not in this repository. Trust the code.

## What to read for each task

Index: [docs/design/README.md](docs/design/README.md). Load only the chapter you need.

| Task | Read |
|---|---|
| First contact: goals and limits | [01 overview](docs/design/01-overview.md) |
| Where code lives, what talks to what | [02 architecture](docs/design/02-architecture.md) |
| A term, a role, a Spanish identifier | [03 concepts](docs/design/03-concepts.md) |
| Tables, queries, migrations | [04 data model](docs/design/04-data-model.md) |
| `motor/`, the engine, the jig protocol | [05 engine](docs/design/05-engine.md) |
| What happens end to end (land, proposal, approval) | [06 flows](docs/design/06-flows.md) |
| Pages, templ, htmx, islands | [07 web](docs/design/07-web.md) |
| API, MCP, `jh`, webhooks, SDKs | [08 interfaces](docs/design/08-interfaces.md) |
| Authentication, tokens, permissions, untrusted input | [09 security](docs/design/09-security.md) |
| Install, configure, back up, update | [10 operations](docs/design/10-operations.md) |
| Writing and running tests | [11 testing](docs/design/11-testing.md) |
| Why something was chosen | [12 decisions](docs/design/12-decisions.md) |
