# 5. The engine: `jighubd`

Written against jighub `@5540`, with the jig library pinned at tag `317`.

`jighubd` is the process that stores the projects of a jighub server and applies every change to their trunks. It is a
Rust program in `motor/` ("engine" in Spanish). The rest of jighub is Go and talks to it only through jig's protocol.

This chapter covers what the engine is, how it uses the jig library, how a network request is authorized, and what
bounds its memory. How a trunk works and what is on disk belong to jig: see its design document, in the
[jig repository](https://jighub.dev/jighub-dev/Jig).

## What it is, and what it is not

A person's machine runs `jigd`, which hosts projects, creates working folders and runs project commands. A server needs
only the first part. `jighubd` is that part, plus a network layer for many people.

| | `jigd` (jig) | `jighubd` (jighub) |
|---|---|---|
| Stores projects, applies `land` | yes | yes |
| Working folders | yes | never |
| Runs commands of a project | yes, by configuration | never |
| Network, tokens, quotas | yes | yes, its own copy |
| Reads of public projects without permission on them | on unless turned off | off unless turned on |
| Local dashboard (`--dash`) | yes | no |

Tests and other project commands run on runners, which are separate programs, normally on other machines. The engine hands out the jobs and records
the results.

`jighubd` does not know about jighub's accounts, organizations, proposals or billing. It knows projects, trunks, tokens
and scopes. Everything else lives in the Go server and PostgreSQL ([chapter 4](04-data-model.md)).

`jighubd` takes the place of `jigd`: same home folder, same Unix socket, same `jigd.toml`, same arguments except
`--dash`. Switching between them means switching the binary. `jighubd --version` prints `jig @N`, the version of the jig
library inside it.

The container image built by `deploy/construir-jigd.sh` carries `jigd` by default. `JIGHUB_MOTOR=jighubd` builds it with
`jighubd` instead, and refuses while `motor/` needs jig code that is not released.

## Layout

| Path | What it holds |
|---|---|
| `motor/Cargo.toml`, `motor/Cargo.lock` | the pinned jig tag and exact dependency versions |
| `motor/jighubd/src/main.rs` | arguments, socket, orderly shutdown |
| `motor/jighubd/src/lib.rs` | opens the engine for hosting; the list of what is used from the library |
| `motor/jighubd/src/net/` | the network layer |
| `motor/jighubd/src/enganche.rs` | where a code search engine plugs in |
| `motor/jighubd/src/buscador.rs`, `buscador/` | the code search engine: indexes and limits |
| `motor/jighubd/tests/` | tests against a running server |
| `motor/red-de-jig.tsv` | where each file of `net/` came from and what was changed |
| `motor/comprobar.sh` | checks the pin and the copied network layer, without compiling |
| `motor/con-jig.sh` | builds against a jig source folder instead of the pinned tag |

## How it uses the jig library

`jighubd` links the same crates as `jigd`: `jig-server` (the engine), `jig-net` (listeners, token validation, runner
routes), `jig-types` and `jig-fs`. They come from one published tag of jig, and all four must carry the same tag.

`abrir` in `motor/jighubd/src/lib.rs` reads `jigd.toml` and calls `Server::open_hosting`. That function forces the
host-only policy whatever the configuration says. Two more things keep it that way:

- The library has a feature named `person` that adds working folders and command execution. `jighubd` never enables it.
  `motor/comprobar.sh` and `motor/jighubd/tests/dependencias.rs` fail if someone does.
- `motor/jighubd/tests/solo_alojar.rs` starts a server whose configuration and project both ask to run commands, and
  checks that nothing ran and no folder appeared. It also checks that the code of `jighubd` starts no process.

The library itself still starts two system programs: `git`, to exchange history with Git, and `df`, for the health report.

It also still links `jig-runner`, `jig-resolver`, `jig-scan`, `jig-agentkit` and `jig-dash`. Making them optional in jig
is not implemented.

### The copied network layer

The files in `motor/jighubd/src/net/` started as a copy of jig's own network layer. Each one says at the top where it
came from and what changed. The two layers have different needs: a person's machine is reached by a few known clients, a
hosting server by many people who must not see each other's work.

The cost of a copy is drift. `motor/red-de-jig.tsv` records the checksum of every original file, and
`motor/comprobar.sh` fails when jig has changed, added or removed one and nobody has said what to do about it.

To change something in the engine, first decide which side it belongs to:

- How trunks, storage or the protocol work: change jig, then move the tag here.
- Who may do what over the network, quotas, what an answer shows: change `motor/jighubd/src/net/`.

## Two ways in

**The Unix socket.** For programs on the same machine. It has no tokens and no scopes: whoever can open the socket is
trusted. The Go server uses it when `JIGHUB_JIGD_SOCKET` is set.

**The network.** Off unless `jigd.toml` has a `[net]` table. The same JSON messages travel over HTTP/2 or HTTP/1.1:

| Route | Use |
|---|---|
| `POST /v1/<op>` | one operation, the same body as on the socket |
| `GET /v1/events` | the event diary of a project as server-sent events |
| `GET /v1/events?all=1` | one stream for every project the token may read |
| `GET /v1/tip` | a cheap conditional read of where a trunk stands |
| `GET /v1/auth-info` | where to log in; needs no token |

The Go server uses the network when `JIGHUB_JIGD_URL` is set. The client is `internal/jigd`; it signs its own tokens
through `internal/jigdauth`.

`trunk_blobs`, which carries the file contents of a clone, is answered compressed with zstd when the request says
`Accept-Encoding: zstd`. Everyone else gets the same bytes uncompressed, and no other operation is compressed. Size
limits and quotas count the uncompressed size (`motor/jighubd/src/net/reply.rs`). A clone of about ten thousand files
went from 86.8 MB to 35.9 MB. It costs the server more processor time, and on a fast local network it is not quicker.

The stream for all projects reads when an append announces news, not on a clock, and opens only the diary that the news
names. When it starts, or after falling behind the news, it looks at every diary the token may read and opens those with
something past its cursor (`motor/jighubd/src/net/all_events.rs`).

A bad network configuration stops the server from starting. Outside loopback it refuses to listen without TLS, unless it
is told that a trusted proxy terminates TLS (`behind_proxy`, `trusted_proxies`).

## Permissions over the network

The engine does not decide who is a member of what. An issuer listed in `[auth.issuers.<name>]` decides, and writes it
in a short-lived signed token. The engine checks the token and enforces what it says.

### The token

By default the engine accepts:

- a JWT access token of type `at+jwt`, signed with Ed25519, that lives at most 5 minutes;
- bound to a key of the client: each request carries a DPoP proof (RFC 9449), and a proof is accepted once.

The issuer's public keys come from a JWKS over HTTPS or from a file. A token can be cut before it expires with the
operation `token_revoke`.

Besides who the caller is, a token may narrow what they do: `paths` limits which files a change may touch,
`max_changes_per_hour` and `max_files_per_change` limit how much goes in.

### Scopes

A scope grants a class of operations on one project or on all of them. The grammar is documented in
`motor/jighubd/src/net/scope.rs`:

```
project:<name>:<what>          one project
project:<name>:land:<trunk>    write only that trunk
all:<what>                     every project, and operations of the whole server
```

`<what>` is a class, the name of one operation, or `*`. The classes:

| Class | Grants |
|---|---|
| `read` | history, files, diffs, search, events |
| `note` | adding observations to a change already in the trunk |
| `approve` | deciding approvals |
| `land` | entering changes |
| `trunk` | markers, and creating, closing and grafting trunks |
| `create` | making projects: empty, imported or copied |
| `run` | taking verification jobs as a runner, and nothing else |
| `jobs` | asking runners to run a task of the project |
| `runners` | revoking the runners of a project |
| `tokens` | revoking the tokens of an identity |
| `redact` | reserved; no operation uses it yet |
| `admin` | everything, including repairs and server settings |

An unknown scope grants nothing and is not an error. Every operation must have a class: a unit test in `scope.rs` fails
if jig adds one without it, so a new operation is closed until someone classifies it.

A scope may name one operation instead of a class. jighub uses that for `verify_now`, asking for a verification: those
who maintain a project and may land in it get it without `admin`. Reading the result takes `read`.

Some operations are never served over the network, whatever the scope, because they write to a path of the server's disk
or hand out a local credential. The list is `local_only` in the same file.

By default only an identity whose token names a person decides approvals (`[auth] approvers = "human"`).

### The path of a request

`api` in `motor/jighubd/src/net/http.rs` does this for each `POST`, in this order:

1. Validate the token and spend its DPoP proof.
2. Take a place among the requests in progress: per person, per address and per organization.
3. Read the body, up to 4 MiB.
4. `policy::prepare`: check the scope and rewrite the arguments. The identity in `agent`, `human`, `model` or `by` is
   replaced by what the token says, so a client cannot act as someone else.
5. Refuse what a hosting server never does: commands of a project, and anything that needs a working folder.
6. For reads, take a reading place and charge the person's budget.
7. Check that the token is still good, because the body may have taken longer than the token.
8. Ask the engine. For a write, the token is checked again at the point where the change is applied.
9. `policy::finish`: remove from the answer what the caller may not see.
10. Write the access record.

The access record is `access.log` in the engine's home folder: who, what and the result, never a token or a proof. A
client with bad credentials is told only that it is not authenticated; the reason goes to the log.

Refusals are worded in Spanish or English. One made before the body is read follows the `Accept-Language` header, and is
in English without it; after that the `lang` field of the request decides, and without it they are in Spanish. The
language does not change the status, the code or the details, so a client decides by those. The Go server asks for
Spanish.

### Projects a caller cannot see

A project the caller may not know about gets the same answer as one that does not exist.
`motor/jighubd/tests/privacidad.rs` compares both answers across the operations and streams.

Within a project that can be read, some of the answer is only for who may write on it (`redact_event` in
`motor/jighubd/src/net/policy.rs`): who accessed the project and who uploads to it. The diary marks that `projects`
returns cover only the projects the token may read.

### Public projects

An administrator marks a project as public in the engine, and `[net] public_reads = true` lets people without a token,
or without a scope on it, read it. Without that key they cannot, and the server says so when it starts.

What they may ask is a closed list, `anonymous_cost` in `scope.rs`: reads of the trunk, each with a cost. It is a list
of operations and not the class `read`, so adding an operation to `read` does not open it to everyone. Search, events
and approvals are not on the list. `policy::finish_anonymous` removes review notes, approvals, server paths and e-mail
addresses from the history.

The paths a project declares under `[export] private` are left out as well, unless `public_reads_include_private` says
otherwise.

Making a project private takes effect on the next request.

### Code search

The jig library does not answer `code_search` nor `tree_files` (`motor/jighubd/src/arbol.rs`: every file of an `@N`
in pages, under the rules of `tree`). A type that implements `Buscador` (`motor/jighubd/src/enganche.rs`) answers
`code_search`; without one the operation does not exist. The `jighubd` program in `motor/` always starts with one.

- The one that ships is `Indices` (`motor/jighubd/src/buscador.rs`, over the crates in `motor/buscador/`). It keeps one
  index per project in `<home>/code-index/`. It is the only search of code jighub has: jighub keeps no index of its own.
- It always answers, within the same caps of reading, time and memory, with `next` to go on. Without a usable index
  (none yet, damaged, too big) it reads the files, and more than 200 changes behind it counts as without one: the
  answer says `indexed: false`. Another trunk borrows the index of the main one, which answers by content. Without an
  index of the trunk's own history, the last change of each file (`tx`) is `null`.
- It is a read like `cat`: same class, same check, one project per request, and never without a token. The search engine
  is only called for a trunk the caller may read, so it holds no permission of its own.
- The engine is told when the tip of a trunk moves. It is asked to look at every trunk when the server starts, when a
  project is deleted and when notices were lost.

## Limits

Every limit is a number in `jigd.toml` with a default, read by `motor/jighubd/src/net/config.rs`. A refused request gets
status 429 with a reason and when to retry.

| Limit | Default | Key |
|---|---|---|
| Open connections | 256 | `[net] max_connections` |
| Requests in progress | 128 | `[net] max_in_flight` |
| Open event streams | 64 | `[net] max_sse_streams` |
| Requests, streams per person | a quarter of the total | `[net.limits] per_identity_requests`, `per_identity_streams` |
| Requests, streams per organization | half of the shared places | `per_org_requests`, `per_org_streams` |
| Cost units of heavy reads per person | 6000 per minute | `read_units_per_min` |
| Project copies at once | 4, and 1 per person | `copies`, `copies_per_identity` |
| Projects per person | 20, adding up to 200 GiB | `projects_per_identity`, `projects_quota_gb` |
| Jobs waiting for a runner | 5000, and 500 per project | `jobs_waiting_total`, `jobs_waiting_per_project` |
| Anonymous cost units per address | 1000 per minute | `[public] rate_per_min` |
| Anonymous answer | 4 MiB | `[public] max_response_bytes` |

Three rules explain the shape of the table:

- **Reads leave room for writes.** Reads may take at most three quarters of the shared places.
- **A cost, not a count.** Reading a file and computing the whole diff of a range are both one request. They are charged
  by what they take from the server (`read_cost`, `anonymous_cost`), and by the size of the answer.
- **A service gets its own places.** The jighub web server speaks for many people with one identity.
  `[[net.limits.identity]]` gives it places nobody else can take, and that it cannot exceed.

A slow client does not hold an answer forever: its connection closes when it takes less than 16 KiB in 60 seconds
(`send_min_kb`, `send_window_s`).

## Memory

The goal is that memory follows what is being asked now, not the number or size of the projects hosted. Four mechanisms,
all but the last in the jig library:

- **Shared caches with a ceiling in bytes.** Parsed file trees and search indexes are kept in least-recently-used caches
  shared by all projects. `[memory] manifest_cache_mb` defaults to 8 and `index_cache_mb` to 384. Between searches, at
  most 128 MiB of indexes are kept. The three most recent trees stay even if they are larger than the ceiling, because
  parsing a very large one on each request costs more than the request.
- **One search index built at a time** on the whole server.
- **Release when idle.** After 45 seconds without requests or work in progress the engine drops what it can read again
  from disk and returns the free pages to the system. The first request after that is slower.
- **Bounded tables in the network layer.** What it remembers per person or per address (budgets, followed streams, DPoP
  proofs) has a maximum number of entries.

On Linux with glibc, `main` also limits the allocator to two arenas before starting any thread. Otherwise each thread
keeps part of the memory it freed.

### Measured

Measured with jig `303`, in a Linux virtual machine with 4 CPUs and 3 GB. These measurements have not been repeated with
jig `317`.

| Situation | Resident memory | Peak |
|---|---|---|
| After entering 50,000 files in 5 changes | 141 MiB | 221 MiB |
| After a restart with that project | 42 MiB | |
| At rest after rounds of 1,000 simultaneous requests | 43 to 49 MiB | 117 MiB |

When you add something that stays in memory, give it a ceiling that does not depend on the size of a repository or the
number of projects, and a way to release it when idle.

## Starting and stopping

- One engine owns a home folder. A second one on the same folder does not start.
- `SIGTERM` stops accepting work and lets what is in progress finish, up to 30 seconds by default
  (`[server] shutdown_grace_s`). Open event streams are told to come back.
- If its socket disappears, the engine finishes what it is serving and exits with an error, so that the service manager
  starts one that can be reached.

## Working on it

From `motor/`, with the Rust version of `motor/rust-toolchain.toml`:

```sh
JIGHUBD_JIG_N=317 cargo build -j 3 --release --locked
cargo fetch --locked   # the tests read the dependencies of every platform offline
cargo test -j 3 --locked -- --test-threads=3
./comprobar.sh
```

`JIGHUBD_JIG_N` is the number that `jighubd --version` prints. It must match the pinned tag. Those two `cargo` commands
build against the tag; while `red-de-jig.tsv` has an `# exportacion` line, build as below.

### Between jig releases

`motor/Cargo.toml` names the last public tag of jig, and moves only when a newer tag exists. A change here that needs jig
code not yet released is built against one fixed `@N` of jig's trunk
([jighub-dev/jig](https://jighub.dev/jighub-dev/jig)), never against "the latest".

1. Put jig's source at that `@N` in a folder outside this project.
2. `JIGHUBD_JIG_N=<N> ./con-jig.sh <folder> test -j 3 -- --test-threads=3`. It adds a `[patch]` only for that command and
   puts `Cargo.lock` back afterwards.
3. In `red-de-jig.tsv`, add the line `# exportacion: @<N>`. `JIG_EXPORT=<folder> ./comprobar.sh` then compares the
   network layer with that folder instead of the tag.
4. Say in the `land` note from which `@N` of jig it is needed.

While that line is there, the pinned tag alone does not build the trunk. It is removed when the tag moves to a release that
has what is needed; `comprobar.sh` refuses it once the tag reaches that `@N`.

| Task | Start at |
|---|---|
| A new operation was added to jig | `class_of` in `motor/jighubd/src/net/scope.rs` |
| An answer shows too much or too little | `finish` and `finish_anonymous` in `motor/jighubd/src/net/policy.rs` |
| A new limit | `motor/jighubd/src/net/config.rs`, applied in `http.rs` or `limit.rs` |
| The stream for all projects | `motor/jighubd/src/net/all_events.rs` |
| Moving to a new jig tag | `motor/Cargo.toml`, `motor/Cargo.lock`, `motor/red-de-jig.tsv` |

Related chapters: [architecture](02-architecture.md), [flows](06-flows.md), [security](09-security.md),
[operations](10-operations.md).
