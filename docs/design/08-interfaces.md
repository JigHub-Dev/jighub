# 08. Interfaces

How programs and agents use jighub. There is one set of rules: the REST API. The MCP server and the `jh` terminal program are clients of it.

```mermaid
flowchart LR
    JH[jh] --> API["REST API /api/v1"]
    SDK[SDKs and your code] --> API
    MCP["MCP /mcp"] --> API
    API --> CORE[services and authz]
    WEB[Web] --> CORE
    CORE --> HOOKS[Webhooks out]
```

Reference documents (Spanish): [API.md](../API.md), [WEBHOOKS.md](../WEBHOOKS.md), [GUIA-AGENTE-JH.md](../GUIA-AGENTE-JH.md). This chapter says how they are built; it does not repeat the routes.

Not covered here: `jig` itself, which talks to the engine ([05-engine](05-engine.md) and [jig](https://github.com/jighub-dev/jig)).

## REST API

Code: `internal/api`. The running installation serves its guide at `/api/` and its OpenAPI specification at `GET /api/v1/openapi.json`.

The rules that matter most (the full table is in [API.md](../API.md), "Convenciones"):

- `Authorization: Bearer jh_pat_…` for a person, `jh_agt_…` for an agent. Never in the URL. Cookies are not used.
- No header means an anonymous caller, who reads public projects only. A bad token is 401, never downgraded to anonymous.
- Every decision goes through `authz`. A token can do what its owner can, cut down to what the token declares.
- What you cannot read answers 404, like what does not exist.
- Lists are `{"data": [...], "next_cursor": ...}`. Errors are `{"error": {"code", "message", "request_id"}}`.
- The web speaks English and Spanish. What the API, the MCP server and `jh` write for people is in Spanish.
- `POST` with a token accepts `Idempotency-Key`. Reads carry an `ETag`. There are rate limits.
- An archived project is read-only.

Writes made through the API refresh the open web pages (`Server.liveAPI`).

### Agents

Every route that writes is classified by what an agent may do with it (`AgentClasses` in `internal/api/clases_de_agente.go`): free, reversible, tighten only, or person only. The idea: an agent can do everything except what needs a real person, such as identity, gaining power, money, permanent deletion, approving in someone's name, voting and moderating. `TestCadaEscrituraTieneClaseDeAgente` fails for an unclassified route.

### What waits for you, and requests

`GET /api/v1/user/waiting` is one list of everything that asks something of the token's holder: questions, held
changes, reviews, deployments, tasks to approve and more (`internal/esperapormi`). Each thing appears once, first what
has someone stopped, and says how it is answered. The list writes nothing: the route that answers decides permission.
A person can put an entry off for later. What is listed there is not repeated among the notifications. The same list is
behind the web home page, `waiting_for_me` and `snooze_waiting` in MCP, and `jh espera-por-mi`.

A request is the work behind an issue with its sub-issues, or behind one conversation ([06-flows](06-flows.md)). Under
a project, `…/requests/{number}` and `…/auto-requests` read it, mark it seen (a person only) and hold the files agents
leave as its result: a text, a table, a screenshot or a file, at most 5 MB each, 20 files and 25 MB per request, with
the same name making a new version. In a public project anyone can read them. `…/undos` undoes a whole request. MCP has
tools for all of it, and `jh` the `pedido` commands.

### Adding a route

1. Register it with `a.handle("METHOD /api/v1/…", handler)`, not on the mux directly.
2. Add its entry to the `docs` table (see `internal/api/openapi.go`). The specification is built by reflection over the Go types of requests and responses.
3. Decide permission with `authz`, and classify its organization scope (`internal/api/scope.go`, see [04-data-model](04-data-model.md)).
4. If it writes, add it to `AgentClasses`.
5. Name it in [API.md](../API.md).
6. Regenerate the SDKs: `bash scripts/generar.sh`.

Tests hold these together: `TestCadaRutaTieneSuEntradaEnElOpenAPI`, `TestOpenAPIIsConsistent`, `TestDocsAPINombraLasRutasQueHay`.

### SDKs

`cmd/sdkgen` generates three clients from the same specification: `sdk/go` (a separate Go module), `sdk/typescript` and `sdk/python`. The TypeScript and Python packages are not published to a registry.

## MCP server

Code: `internal/mcpsrv`, mounted at `/mcp` (`internal/web/mcp.go`).

- HTTP without sessions, one JSON-RPC message per request. A batch is rejected.
- A tool has no permission logic of its own. It calls `/api/v1` inside the process as the authenticated caller, so permissions, limits and audit are the API's.
- There are no server-side sessions, so each request builds its server. A tool call registers only the tool it names
  (`add` and `addContent` in `internal/mcpsrv/tools.go`).
- There is no tool to approve a protected zone. The API routes that approve or reject one are person only. Publishing is a tool (`set_project_visibility`); the route's agent class decides who may call it.
- The URL can narrow what is offered: `/mcp?toolsets=codigo,issues` and `?readonly=1`. The sets are in `internal/mcpsrv/conjuntos.go`. This is not a permission: what an agent can do is what its token says.

There are tools with no one-to-one route, such as `wait_for`, and there are prompts and resources. See [API.md](../API.md), "Servidor MCP".

To add a tool: add it in `internal/mcpsrv`, calling the API route, and place it in a set.

## `jh`, the terminal program

Code: `cmd/terminal` (entry) and `internal/terminal`. Its name is provisional and defined once, in `internal/terminalid`.

- It uses `/api/v1`, like any other client.
- Sign in with the device flow (`jh entrar <url>`), or give a token on standard input (`--con-token`). See [06-flows](06-flows.md).
- Every command has help (`jh ayuda <command>`), and most accept `--json`.
- `jh api <route>` calls any route; `--paginar` follows the cursor.
- `jh subir` uploads a project; `jh esperar` waits for something to happen.
- `jh espera-por-mi` shows what waits for you; `jh pedido` reads, marks and undoes requests.
- The `jig` commands that `jh` runs for you are asked to answer in Spanish (`JIG_LANG`).

Exit codes, for scripts (`internal/terminal/terminal.go`):

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | other failure |
| 2 | wrong usage |
| 3 | no valid session |
| 4 | not permitted |
| 5 | does not exist |
| 6 | conflict |
| 7 | rejected |
| 8 | server unavailable or failed |
| 9 | gave up waiting |

An installation can serve `jh` itself, when `JIGHUB_JH=true` and the packages are present: `/jh/install.sh`, `/jh/version.json` and `/descargas/jh/` (`internal/web/jh.go`; packages are built by `scripts/release/jh.sh`).

## Package registries

The package tools speak their own protocols, not the REST API: npm (`/registry/npm/`), plain files
(`/registry/generic/`), Cargo (`/registry/cargo/`), pip and twine (`/registry/pypi/`) and container images (`/v2/`,
where docker looks). Code: `internal/packages` and, in `internal/web`, `paquetes_registro.go` and the `registro_*.go`
files.

- They take a token, never the web cookie. Each tool sends it its own way: `Bearer`, the bare header (Cargo) or the
  password of Basic authentication (pip, twine, docker). A CI job uses its short-lived token.
- Without a token only public packages are served. A package you may not see answers like one that does not exist.

## Webhooks

Code: `internal/webhooks` (service, signing, formats), `internal/jobs/webhooks.go` (delivery jobs), `internal/web/webhooks_pages.go` (screens), `internal/api/webhooks.go`.

- A webhook belongs to a project or to an organization.
- Formats: `json`, or a ready message for Slack, Discord, Teams or Telegram. The ready messages are in English: a
  channel has no person whose language to follow.
- Delivery is queued and retried. It is at least once: deduplicate by `Jighub-Event-Id`.
- Verify `Jighub-Signature`, an HMAC-SHA256 over the timestamp and the body. `webhooks.Verify` and the SDKs do it.
- Destinations must be `https` and public. `internal/netguard` refuses private addresses at connect time, unless the installation allows them (`JIGHUB_WEBHOOKS_ALLOW_PRIVATE`).
- A webhook that keeps failing is paused.

Events, filters, limits and retry times are in [WEBHOOKS.md](../WEBHOOKS.md).

To add an event: define its type in `internal/webhooks/events.go`, emit it where the fact happens, and document it in [WEBHOOKS.md](../WEBHOOKS.md).

A receiver behind a firewall can poll instead: the same event types are available with a cursor ([API.md](../API.md), "Recoger eventos desde tu máquina").
