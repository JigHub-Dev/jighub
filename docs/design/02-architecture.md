# 02. Architecture

The processes, who talks to whom, the boundary with jig, and a map of the Go packages. Why jighub exists:
[01 overview](01-overview.md). Tables: [04 data model](04-data-model.md). The engine inside: [05 engine](05-engine.md).

## Processes

| Process | Code | What it does |
|---|---|---|
| `jighub` | `cmd/jighub`, `internal/` | One Go binary: web pages, REST API, MCP server, background jobs and the watcher of the engine |
| `jighub pintar` | `internal/pintor` | Child processes of the above that render untrusted text, with no database, network or secrets |
| `jighub git-runner` | `internal/gitsandbox` | Optional service, run by systemd as another user, that runs git |
| Engine: `jigd` or `jighubd` | jig, or `motor/` | Stores projects, applies `land`, keeps history, coordinates runners |
| PostgreSQL | `migrations/` | All of jighub's own data and the job queue (River) |
| Runners | jig (`jig runner`) | The user's machines, which run tests and tasks |

The background jobs and the watcher run inside the `jighub` process (`serve` in `cmd/jighub`). With several processes on
one database, advisory locks (`internal/candado`) pick who does the work that must not run twice.

**Files.** Release attachments, built archives, packages, run files and the installation key (when not given in the
environment) live on the disk under `JIGHUB_DATA_DIR`. `docker-compose.yml` also starts an S3 store, but jighub does not
keep user files there yet; it is reserved.

## Who talks to whom

```mermaid
flowchart LR
  B[Browser] -->|HTTPS, session cookie| P[TLS proxy]
  C[jh, API and MCP clients] -->|HTTPS, token| P
  J[jig CLI and runners] -->|HTTPS| P
  P -->|everything else| W[jighub]
  P -->|listed /v1 operations| E[engine: jigd or jighubd]
  W -->|jig protocol: socket or HTTPS| E
  W --> DB[(PostgreSQL)]
  W --> D[data directory]
  W -.->|child process| R[pintar]
```

- The proxy publishes jighub and a fixed list of engine routes under one name. See `deploy/Caddyfile.ejemplo`.
- `jig` signs in against jighub, which is the OAuth issuer, and then talks to the engine directly with a short token that
  jighub signed. A `jig land` therefore does **not** pass through jighub's Go code. What jighub wants to forbid there it
  must express in the token or in the engine.
- jighub learns about those changes by watching the engine's event journal (`internal/live`), reads again only what each
  notice names and indexes the trunk (`internal/index`). See [06 flows](06-flows.md), "Live updates".
- Writes made in the web or the API (editor, uploads, proposals, reverts) go from jighub to the engine through
  `internal/jigd`.

## The boundary with jig

jig does not know that jighub exists. Nothing of jighub goes into jig or into a person's `jigd`.

jighub uses jig in two ways:

1. **Protocol.** The Go code is a client: `internal/jigd` sends one JSON request and reads one reply, over a Unix socket
   (`JIGHUB_JIGD_SOCKET`) or over HTTPS with tokens (`JIGHUB_JIGD_URL`). It does not link any jig code.
   `internal/jigdops` lists the operations jighub may ask a server for.
2. **Library.** `motor/` is a Rust program, `jighubd`, that opens jig's library for hosting only and adds its own network
   layer in `motor/jighubd/src/net`. It depends on jig by release tag (`motor/Cargo.toml`).

A jighub project points to one project in the engine (`projects.jigd_project`).

## Which engine runs: `jigd` or `jighubd`

The Go code has no switch for it. It talks to whatever listens at the configured socket or URL, and reads what that server
can do from the capabilities it announces in `ping`.

The choice is made when the engine image is built (`deploy/construir-jigd.sh`):

- **Default, `JIGHUB_MOTOR=jigd`.** The image carries jig's `jigd`, built from jig's source. The container writes its
  engine configuration with `host_only = true` unless told otherwise, so it runs no project commands.
- **`JIGHUB_MOTOR=jighubd`.** The image carries `jighubd`, built from `motor/` against the jig tag it pins, and no `jigd`.
  It is always host only.

`deploy/jigd/entrypoint.sh` starts the one the image has. It records which engine last served the data; changing engine
requires the same jig `@N`, and going back from `jighubd` to `jigd` requires an explicit confirmation. Helm has a `motor`
value that must match the image. `jighubd` takes the same home, socket, configuration and arguments as `jigd`, except
`--dash`. More in [05 engine](05-engine.md) and [10 operations](10-operations.md).

## Modes

`JIGHUB_MODE` is `single` (one company, the default for an installed copy) or `cloud` (many organizations: row level
security in PostgreSQL through `internal/rls`, plans, quotas and stricter start-up checks).

## Languages

The web, and the e-mail and notifications sent to a person, speak English and Spanish. The order of choice is what the
person set in their account, then in this browser (a cookie), then the browser's `Accept-Language`, and English if
nothing says. Each text is a Go value with both versions (`internal/textos`), so one that lacks a language does not
compile. What people write is not translated. The REST API, the MCP server and `jh` answer in Spanish, and jighub asks
the engine for Spanish.

## Package map

All packages under `internal/`. Names are mostly Spanish; see the glossary in [03 concepts](03-concepts.md).
Most packages state their purpose in their Go package comment.

### Web, API and transport
- `internal/web`: HTTP server: routes, sessions, templ and htmx pages (`internal/web/vistas`)
- `internal/api`: REST API under /api/v1, token only, and its OpenAPI description
- `internal/mcpsrv`: MCP server at /mcp; every tool calls the API
- `internal/terminal`: The `jh` terminal program
- `internal/terminalid`: The name of the terminal program, shared by server and client
- `internal/anfitrion`: Rejects requests arriving under a host name that is not the installation's
- `internal/mantenimiento`: Read-only mode of the installation
- `internal/idempotencia`: `Idempotency-Key` of the API
- `internal/averia`: What a 5xx answers: request id, whether it was applied, whether to retry
- `internal/campoerr`: Says which field of a request is wrong and what is allowed
- `internal/textoentrada`: Rejects null characters and invalid UTF-8 at the door
- `internal/ritmo`: Request rate limits an administrator changes without restart
- `internal/apiusage`: Counts requests per token and per authorized application

### Engine: talking to jig
- `internal/jigd`: Client of jig's protocol; the only door to the engine
- `internal/jigdauth`: Signs the short tokens sent to the engine over the network
- `internal/jigdops`: List of protocol operations a server attends for jighub
- `internal/jigdtest`: Starts a throwaway `jigd` for tests
- `internal/scope`: Builds the scopes the engine understands
- `internal/cortejigd`: Revokes in the engine what was already signed for someone who lost access
- `internal/cambiomotor`: Swaps the engine project behind a jighub project, keeping its address
- `internal/reglaclaves`: Which file names and keys a project blocks, as the engine reports it
- `internal/filtro`: Words for what jig refuses or warns about on entry

### Database, jobs and process plumbing
- `internal/db`: PostgreSQL connection and migrations (goose and River)
- `internal/dbtest`: An isolated database per test
- `internal/store`: sqlc queries and generated data access
- `internal/migcheck`: Checks that a migration also works for the previous version
- `internal/rls`: Row level security per organization in cloud mode
- `internal/candado`: PostgreSQL advisory locks shared by several processes
- `internal/jobs`: Background jobs on River
- `internal/timbre`: Wakes whoever waits for a change in the database, so nothing polls every second
- `internal/backoff`: Exponential backoff with jitter
- `internal/config`: Configuration from environment variables
- `internal/obs`: JSON logs and Prometheus metrics
- `internal/tope`: Shares heavy work between the whole installation and each person
- `internal/sobrecarga`: Brake on expensive code queries
- `internal/recuerdo`: Asks the session and permission queries once per request
- `internal/live`: Watches the engine, turns changes into events and updates open pages
- `internal/index`: Rebuildable index of the trunk
- `internal/purgados`: List of what was deleted forever, so a backup does not bring it back

### Identity, accounts and permissions
- `internal/authz`: The one permission check: `Can(actor, action, resource)`
- `internal/auth`: Passkeys and cookie sessions
- `internal/accounts`: Operations that change accounts, organizations, teams, agents and project access
- `internal/tokens`: Long tokens of people and agents, short engine tokens, token exchange, DPoP
- `internal/oauthsrv`: OAuth 2.1 server for third-party applications, `jig`, `jh` and MCP clients
- `internal/social`: Sign-in with GitHub and Google
- `internal/sso`: OIDC single sign-on per organization
- `internal/scim`: SCIM 2.0 provisioning
- `internal/totp`: Time-based one-time codes
- `internal/twofactor`: Two-step verification with recovery codes
- `internal/citrust`: Trust policies for CI identity
- `internal/secret`: Generates access secrets and stores only their hash
- `internal/secretbox`: Encrypts secrets kept in the database
- `internal/llaves`: Keys derived from the master key that outside things depend on
- `internal/rotarsecreto`: Re-encrypts everything under a new installation key
- `internal/arranque`: Start-up checks of database and key; setup code of the first account
- `internal/miembros`: The only way to change or remove an organization member
- `internal/aparatos`: Everything that can act as an account: sessions, apps and tokens
- `internal/caducidad`: Warns about credentials and accesses about to expire
- `internal/diferido`: Scope of what acts later on behalf of an account
- `internal/antes`: Resolves names that an account or project had before a rename
- `internal/reservas`: Holds a project's name and quota before asking the engine to create it
- `internal/autoria`: Which account each `@N` belongs to
- `internal/audit`: Append-only audit log
- `internal/auditstream`: Streams the audit log to a company's security system
- `internal/cuentas`: Access review of the installation

### Code and history
- `internal/blame`: Authorship per line
- `internal/codesearch`: Exact and regular expression search over the tree
- `internal/symbols`: Definitions and symbol search
- `internal/usos`: Who uses a symbol from other projects
- `internal/codeowners`: Reads CODEOWNERS
- `internal/duenos`: Checks CODEOWNERS against existing accounts and teams
- `internal/escritura`: Common path of everything that writes files on someone's behalf
- `internal/reemplazo`: Search and replace across a project
- `internal/comparar`: Compares two projects or a fork with its original
- `internal/celdas`: Compares CSV tables and notebooks by rows and cells
- `internal/udiff`: Makes and applies unified diffs
- `internal/hojacsv`: The rule for text cells in CSV exports
- `internal/difftext`: Numbers a unified diff so lines can be commented
- `internal/histlineas`: History of a range of lines
- `internal/histtexto`: Which `@N` added or removed a text
- `internal/historiaprueba`: History of one test
- `internal/juntos`: Files that usually change together
- `internal/contexto`: What to read before touching some files
- `internal/debajo`: What changed underneath someone working on an `@N`
- `internal/rutaglob`: Path patterns like jig's
- `internal/rutaperdida`: What happened to a path that is not in an `@N`
- `internal/porhacer`: TODO and FIXME list of an `@N`
- `internal/docsviejos`: Documentation that names files changed after it was written
- `internal/revisarconfig`: Problems in the configuration files jighub reads from a project
- `internal/revisarenlaces`: Broken relative links in the project's Markdown
- `internal/fichaproyecto`: Summary of a tree for someone arriving to work on it
- `internal/lenguajes`: Language statistics
- `internal/licencia`: Recognizes the license

### Trunk, review and delivery
- `internal/trunks`: Named trunks, markers and grafts
- `internal/llevar`: Carries an `@N` to a release trunk
- `internal/revert`: Reverts an `@N`, or undoes a whole request one `@N` at a time
- `internal/review`: Review after a change entered
- `internal/approvals`: Who may approve or reject a change held by a protected zone
- `internal/proposals`: Changes from people who may not `land`, reviewed before entering
- `internal/porrevisar`: Ordered queue of what a person or agent has to review or answer
- `internal/esperapormi`: The one list of what waits for someone: each thing once, with how to answer it
- `internal/resumenrev`: Summary of a change for its reviewer
- `internal/antesdesubir`: What to look at before deploying a range of the trunk
- `internal/congelacion`: Freeze windows
- `internal/checks`: Statuses reported by external CI per `@N`
- `internal/analysis`: Received SARIF and coverage reports
- `internal/testresults`: Received JUnit results
- `internal/incidentes`: Markdown report of a verifier incident
- `internal/deployments`: Environments and deployments
- `internal/releases`: Releases: a fixed marker plus notes and files
- `internal/relwatch`: Notifies about new releases and moved markers
- `internal/pathwatch`: Notifies when a path changes
- `internal/searchwatch`: Saved code searches that notify
- `internal/packages`: Package registry: npm, generic files, Cargo, PyPI and containers (OCI)
- `internal/sites`: Database-free part of project web sites
- `internal/onboarding`: Create, archive, delete and push a project to git
- `internal/runners`: Registry of jig runners
- `internal/tasks`: Declared tasks that runners execute

### Swarm: agents at work
- `internal/vistazo`: One view of a project's swarm: stuck and waiting
- `internal/panorama`: One row per project of an organization
- `internal/parte`: What the swarm did while you were away
- `internal/hoy`: Figures of the daily or weekly summary e-mail, which is off until a person turns it on
- `internal/listo`: Is everything ready for the swarm to work tonight
- `internal/espera`: Common rules of waiting on a swarm event
- `internal/atasco`: Alerts when a swarm is stuck
- `internal/porque`: Why nobody takes a queued task
- `internal/plantexto`: Reads a task plan written as text
- `internal/parada`: Stopping a project or an agent
- `internal/horario`: Agent working hours
- `internal/presupuesto`: Token budget per project and agent
- `internal/prevision`: When the swarm will run out of work or budget
- `internal/topesagente`: Limits a responsible person puts on an agent
- `internal/bitacora`: What an agent has done
- `internal/papelera`: Keeps what an agent removes, so it can be restored
- `internal/estadisticas`: Project statistics
- `internal/declarado`: Words for what a pushed change declares about its origin
- `internal/firmado`: Words for who else signed a merged proposal

### Conversation and community
- `internal/conv`: Comments, threads, reactions, mentions, timeline
- `internal/issues`: Issues, and requests: an issue with its sub-issues, or what one conversation landed
- `internal/issueimport`: Import of issues from GitHub, GitLab, Gitea, Bitbucket and CSV
- `internal/issuefile`: File format to move issues between installations
- `internal/issueexport`: Builds that file
- `internal/issueload`: Loads that file into a project
- `internal/projectexport`: Background zip of everything in a project
- `internal/migrate`: Assisted migration of labels, milestones, issues, releases and closed pull requests
- `internal/automations`: Closed set of issue rules, and recurring issues
- `internal/labels`: Custom labels
- `internal/roadmap`: Roadmap of milestones and releases
- `internal/wiki`: Project wiki
- `internal/community`: Stars, watching, profiles, explore, moderation, forks, discussions
- `internal/sponsors`: Sponsorship pledges, no real payments
- `internal/participantes`: Who is in a conversation
- `internal/visitas`: What is new since you last saw a conversation
- `internal/fijados`: Pinned comment
- `internal/primeras`: Publishes approved first-time contributions
- `internal/resumen`: Conversation summary written by the reader's agent
- `internal/replies`: Saved replies
- `internal/recordatorios`: "Remind me of this conversation"
- `internal/enlaceslineas`: Open conversations that talk about a file's lines
- `internal/secreports`: Private security reports of a project

### Organization settings, plans and security state
- `internal/secciones`: Which optional sections a project has on
- `internal/copiarajustes`: Copies settings between projects
- `internal/copiarorg`: Copies configuration between organizations
- `internal/politica`: Installation-wide caps above organization rules
- `internal/quota`: What each organization may use under its plan
- `internal/billing`: Plans; only a simulated provider
- `internal/espacio`: Storage cap per owner
- `internal/subidas`: Caps simultaneous uploads per account
- `internal/deps`: Dependencies, known advisories and SBOM
- `internal/estadoseg`: Security state of projects
- `internal/claves`: Detects keys and passwords in what enters and in history
- `internal/secretos`: The one definition of what counts as a written secret
- `internal/sdd`: Test only: the paths these design documents cite exist
- `internal/tapado`: Masks anything like a key in messages that leave jighub
- `internal/ocultos`: Invisible and direction-changing characters

### Notifications and integrations
- `internal/notify`: Events and notifications, by exception
- `internal/push`: Web Push to phones
- `internal/webhooks`: Signed outbound webhooks and chat formats
- `internal/avisoref`: Which `jh` command or MCP tool opens what a notification is about
- `internal/enlaceweb`: Understands web addresses of an installation
- `internal/hechos`: Records activity done outside the code
- `internal/netguard`: The only outbound door to user-written addresses

### Rendering untrusted content
- `internal/ajeno`: Recovery net for parsers of content written by anyone
- `internal/md`: Markdown to safe HTML
- `internal/marcado`: reStructuredText, AsciiDoc and Org to Markdown
- `internal/highlight`: Server-side syntax highlighting
- `internal/ansi`: Terminal logs to safe HTML
- `internal/mensaje`: Splits a change message and hides e-mail addresses
- `internal/notebook`: Jupyter notebooks, without executing
- `internal/openapi`: OpenAPI and Swagger descriptions
- `internal/tabular`: CSV and TSV
- `internal/geojson`: GeoJSON to SVG
- `internal/stl`: STL models to SVG
- `internal/junit`: JUnit XML
- `internal/yamlguard`: Checks YAML before decoding it
- `internal/nombres`: Rules for file names from outside, and for short names in any alphabet
- `internal/pintor`: Renders untrusted text in a separate process
- `internal/gitsandbox`: The only place that runs git
- `internal/imaging`: The only place that decodes uploaded images
- `internal/imgproxy`: Serves external images of READMEs and comments
- `internal/avatar`: Profile pictures
- `internal/diseno`: User-written profile designs, shown in an isolated frame

### Instance operation and presentation
- `internal/comprobar`: Checks an installation's settings and dependencies
- `internal/salud`: Health of the installation and alerts to its administrator
- `internal/integridad`: Checks that what the database says exists does exist
- `internal/retencion`: Retention periods of audit and webhook history
- `internal/informeuso`: Usage report
- `internal/estado`: Public status page
- `internal/aviso`: Installation-wide banner
- `internal/avisoentrada`: Notice on the sign-in screen
- `internal/novedad`: Tells the administrator a new version exists
- `internal/motivo`: Turns a stored failure into a reason safe to show
- `internal/trafico`: Visit counts without recording who
- `internal/gallery`: Data of the home page gallery
- `internal/card`: Social card images
- `internal/marca`: Logo and mascot
- `internal/idioma`: Which language each person is spoken to in, and how figures and dates are written
- `internal/textos`: Texts in English and Spanish
- `internal/enclaro`: Server codes in plain Spanish for people
- `internal/fecha`: Dates for people
- `internal/logview`: Tail, range or filter of a log
- `internal/e2e`: End-to-end test with real parts
