# jighub design documents

How jighub is built today, for people and agents who want to change it. Written against **`@5439`** of jighub (engine
chapter: jig `315`). The code is the truth: where a chapter and the code disagree, fix the chapter.

Start at [AGENTS.md](../../AGENTS.md). Then read 01 to 03 in order, and after that only the chapter your task needs.

| Chapter | What it covers |
|---|---|
| [01 overview](01-overview.md) | What jighub is for, what it does, what it does not do |
| [02 architecture](02-architecture.md) | The processes, what talks to what, and a map of the Go packages |
| [03 concepts](03-concepts.md) | jig and jighub terms, roles, and a Spanish to English glossary |
| [04 data model](04-data-model.md) | PostgreSQL tables, queries, migrations, files on disk |
| [05 engine](05-engine.md) | `jighubd`, the server's own engine, and the jig protocol it serves |
| [06 flows](06-flows.md) | Sign in, land, proposal, approval and upload, step by step |
| [07 web](07-web.md) | Server-rendered pages, htmx, Preact islands, styles |
| [08 interfaces](08-interfaces.md) | REST API, MCP, `jh`, webhooks, SDKs |
| [09 security](09-security.md) | Authentication, tokens, permissions, untrusted input |
| [10 operations](10-operations.md) | Install, configure, back up, update |
| [11 testing](11-testing.md) | Test kinds, how to run them, what makes a good one |
| [12 decisions](12-decisions.md) | What was chosen and why |

Where to change something:

| I want to change | Start in |
|---|---|
| Who may do what | `internal/authz` and [09](09-security.md) |
| A page | `internal/web` and [07](07-web.md) |
| A text a person reads on the web | `internal/textos`, in both languages ([07](07-web.md)) |
| An API route or a `jh` command | `internal/api`, `internal/terminal` and [08](08-interfaces.md) |
| A table or a query | `migrations/`, `internal/store` and [04](04-data-model.md) |
| How a clash is detected on `land` | jig's library, not jighub: change it in jig, then move the tag in `motor/Cargo.toml` ([05](05-engine.md)) |
| How a clash is detected in a proposal | `plan` in `internal/proposals/merge.go` ([06](06-flows.md)) |
| How proposals work | `internal/proposals` and [06](06-flows.md) |

`internal/sdd` holds the test that fails when these documents cite a path that no longer exists.
