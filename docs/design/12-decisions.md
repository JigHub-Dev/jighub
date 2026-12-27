# 12. Decisions

The large choices behind jighub, and what each one costs. Terms such as land, trunk and `@N` are jig's: see
[concepts](03-concepts.md) and jig's [design documents](https://jighub.dev/jighub-dev/Jig).

## 1. Land first, review after

- Context: swarms of agents land many changes. A mandatory review before each one would stop them.
- Chosen: jig's model. A change joins the trunk, is tested, and is reverted if it breaks it, in projects that run
  verification. People review landed
  changes (`internal/review`). Protected zones, and an optional review requirement, hold what must not enter unread.
- Discarded: pull requests as the required path for every change.
- Cost: the trunk can hold code nobody has read yet, and history shows the reverts.

## 2. People without write access send proposals

- Context: a public project needs help from people who cannot land.
- Chosen: a proposal is stored as file changes against an `@N`, lives on a short jig trunk when it can, and is
  grafted into the main trunk by someone allowed to (`internal/proposals`). It is reviewed before it enters.
- Discarded: giving outsiders write access, or applying decision 1 to them.
- Cost: a second path into the trunk, with its own limits against abuse.

## 3. Code lives in jig, conversation lives in jighub

- Context: jig keeps history and each change's reason. It has no comments, labels, issues or accounts.
- Chosen: jighub stores those in its own database, keyed by project and `@N` (`internal/conv`). Its copy of the
  trunk log can be rebuilt from jigd (`internal/index`).
- Discarded: putting discussion into the version control system, or copying the code into jighub as the source.
- Cost: two stores to back up and keep consistent.

## 4. jighub reaches jig only through its protocol

- Context: jig is a tool a person runs alone. It should not carry a platform.
- Chosen: jig knows nothing about jighub. jighub is a client of the server protocol (`internal/jigd`).
- Discarded: teaching the server inside `jig` about accounts and organizations, or reading its files.
- Cost: what the protocol lacks has to be added to jig first.

## 5. A server engine of its own (in progress)

- Context: hosting needs people, tokens, quotas and network features that a person's `jigd` does not.
- Chosen: `jighubd` in `motor/`, built on jig's library, which only hosts: it creates no work folders and runs no
  project commands. It takes the place of `jigd` on the server. It is not the default yet.
- Discarded: growing `jigd` with server features.
- Cost: an adapted copy of jig's network layer to keep in step, and a pinned jig release.

## 6. One Go binary

- Context: people must be able to install it, and it has to build fast.
- Chosen: Go. Web, API, jobs and migrations are in one binary (`cmd/jighub`), with sqlc for queries and goose for
  migrations.
- Discarded: Rust, as in jig; and several services.
- Cost: two languages in the family, and jighub has its own client for jig's protocol.

## 7. Pages rendered on the server

- Context: most pages are read, linked and searched.
- Chosen: HTML from templ, htmx for updates, and Preact only for islands such as the diff and the board
  (`web/src/islands`).
- Discarded: an interface drawn on a canvas, which loses text selection, find in page, accessibility and links; and
  a single-page application.
- Cost: two ways of building interface, and generated code that must be built before compiling.

## 8. PostgreSQL for data, search and jobs

- Context: every extra service is something a self-hosted installation has to run.
- Chosen: PostgreSQL holds accounts, permissions, conversations, audit and the job queue (River). Code search uses
  it to preselect files; under row-level security it cannot use a trigram index for that, so the index exists only
  where the database role bypasses it. Uploaded files are kept on disk.
- Discarded: a separate queue or cache service.
- Cost: all load lands on one database. Object storage for user files is not implemented.

## 9. jighub is its own identity provider

- Context: an installation must work without any outside identity service.
- Chosen: passkeys and no passwords, built into jighub, with GitHub and Google sign-in, OIDC and SAML SSO, SCIM and
  OAuth 2.1 on top ([security](09-security.md)).
- Discarded: a separate identity server next to jighub, and a hosted identity service.
- Cost: jighub maintains all of those protocols itself. Passkeys tie an installation to its address.

## 10. Short signed tokens toward jigd

- Context: jigd must accept calls from many machines without asking jighub each time, and a copied token must be
  of little use.
- Chosen: long tokens are exchanged for a 5 minute Ed25519 JWT bound to the client's key with DPoP.
- Discarded: long-lived tokens presented to jigd. Post-quantum signatures were left for later: much larger, for a
  token that lives minutes.
- Cost: clients must sign proofs, and cutting access early needs a message to jigd (`internal/cortejigd`).

## 11. One permission function

- Context: web, API, MCP, CLI and jig must not disagree about who can do what.
- Chosen: `authz.Can`, with four roles stored in PostgreSQL.
- Discarded: checks spread across handlers, and a relationship-based authorization engine, which was left for the
  day sharing needs it.
- Cost: every new action has to be declared in `internal/authz`.

## 12. One code base for self-hosted and cloud

- Context: a company can run it, or use a hosted instance.
- Chosen: the same program, Apache-2.0. `JIGHUB_MODE=single` serves one company; `cloud` adds isolated
  organizations, enforced also by row-level security (`internal/rls`), plus plans and quotas.
- Discarded: a separate closed edition.
- Cost: every table and query has to respect the organization boundary, and two modes have to be tested.

## 13. Public or private as a whole

- Context: partly hidden projects make every view, search and clone a special case.
- Chosen: a project is public, internal or private as a whole; an organization is public or private. What you may
  not see answers as if it did not exist.
- Discarded: private paths inside a public project.
- Cost: mixed material has to be split into two projects.

## 14. One REST API

- Context: integrators and agents need a stable surface that cannot bypass permissions.
- Chosen: REST under `/api/v1`, with an OpenAPI description built from the code (`internal/api/openapi.go`). SDKs
  are generated from it, and MCP tools call it.
- Discarded: a second API in GraphQL.
- Cost: some screens of a client take two or three calls.

## 15. The server runs no project code

- Context: running strangers' code next to everyone's data is the hardest thing to contain.
- Chosen: tests and jobs run on runners that someone registers (`internal/tasks`). jigd is set to host only.
- Discarded: running commands on the server that holds the projects.
- Cost: without a runner there is no verification.

## 16. Code is not pulled in by the server

- Context: importing from any address makes the server fetch and process whatever it is pointed at.
- Chosen: you upload from your own machine (`jig git upload`). Issues and other data can be migrated through APIs.
  Pushing a mirror outwards is optional.
- Discarded: import by address and inbound mirrors, which existed and were removed
  (`internal/onboarding/retirar_importacion.go`).
- Cost: the first upload depends on your machine and on jigd being reachable over the network.

## 17. Text from others is rendered in another process

- Context: a crafted document can exhaust memory or time in a markdown or highlighting library.
- Chosen: `jighub pintar`, a child process with no database, network or secrets, with limits per render
  (`internal/pintor`). If it fails, the text is shown unformatted.
- Discarded: fixing each hostile input inside the server process.
- Cost: more memory and process management.

## 18. The web in English and Spanish

- Context: the web started in Spanish only.
- Chosen: English by default; the language saved in the account wins, then the browser's. Interface texts are Go
  values with both languages, and one that lacks a language does not compile (`internal/textos`, `internal/idioma`;
  see [web](07-web.md), "Language").
- Cost: every text is written twice. The conversion is not finished, and the API, MCP, `jh` and exported files are in
  Spanish.
