# Contributing to jighub

Bug reports and ideas are welcome in the [issues](https://github.com/jighub-dev/jighub/issues). Security flaws are not:
report them privately as [SECURITY.md](SECURITY.md) says.

The interface, help, most comments and many identifiers are in Spanish. The design documents are in English and have a
[glossary](docs/design/03-concepts.md).

## Pull requests on GitHub are not merged

jighub is developed with [jig](https://github.com/jighub-dev/jig), not git. The source is the trunk of the project on
[jighub.dev](https://jighub.dev/jighub-dev/jighub), and this repository is an export of it, one commit per release. The
next export replaces the whole tree, so a change merged here would be lost. Send a [proposal](#propose-a-change)
instead. The trunk is usually ahead of this repository.

## Build

You need Go 1.27, Node 24 or later, `make`, and network access the first time. Run these from the repository root.

```sh
export GOFLAGS=-trimpath
bash scripts/generar.sh        # templ, sqlc and front-end output, none of it versioned
go build -p 3 ./...
go vet -p 3 ./...
```

The Rust engine in `motor/` has its own steps in [motor/README.md](motor/README.md).

## Test

The database tests need PostgreSQL 17 (server and `psql`) on `127.0.0.1:5432`. `make db` runs `psql` and has to get in
as a superuser; set `PGUSER` and `PGPASSWORD` if your server asks for them.

```sh
make db
export JIGHUB_TEST_DATABASE_URL='postgres://jighub:jighub_dev@127.0.0.1:5432/jighub_test?sslmode=disable'
go test -p 3 -count=1 ./internal/authz/     # the packages you touched
node --test web/test/*.test.mjs             # if you touched web/
```

**Without `JIGHUB_TEST_DATABASE_URL`, database tests are skipped and the package still says `ok`.** Tests against a
real `jigd` are skipped too unless you have one (see [testing](docs/design/11-testing.md)).

`make dev` serves `http://localhost:8080`. The first account is created at `/registro` with the code printed in the
console. Without a `jigd` running, the sign-up page and the help load, `/salud` answers 503 and jighub has nowhere to
read project code from.

## Propose a change

<!-- Tried on a separate jighub installation, from macOS: account, browser proposal (file and patch, new version),
folder proposal with jh, review and merge. The jig and jh installers, clone and start were run on Linux without an
account. Not run on jighub.dev itself: creating an account, logging in and sending a proposal. -->

Nothing is compiled or tested for you, so run the above first. Everything in a proposal is public.

1. Create an account at [jighub.dev](https://jighub.dev).
2. Pick one:
   - **Small change, in the browser:** [new proposal](https://jighub.dev/jighub-dev/jighub/propuestas/nueva) takes up
     to three whole files (you give each path and paste its full new content; nothing is loaded for you) or a pasted
     patch.
   - **From a folder:** install `jig` and `jh` (jighub's client, commands in Spanish), get a working folder, edit only
     there and open the proposal. The commands are in [AGENTS.md](AGENTS.md#without-write-access-most-people-send-a-proposal).
     `jh` can also be built from this repository: run `bash scripts/generar.sh` (see [Build](#build)) and then
     `go build -o jh ./cmd/terminal`.
3. A member reviews it. If they ask for changes, upload a new version of the same proposal. When merged, the site shows you as
   the author; `jig log` shows you as the declared author and the member as the one who landed it.

Say what changes, why, and how you tested it. A new account can have three proposals open at a time in a project.
