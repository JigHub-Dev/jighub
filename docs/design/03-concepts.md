# 03. Concepts

The vocabulary of jighub and a Spanish-to-English glossary for the identifiers in the tree. jig's own terms get one line
here; their design is in the [jig project](https://jighub.dev/jighub-dev/Jig) (folder docs/design). Permissions in detail:
[09 security](09-security.md). Step by step: [06 flows](06-flows.md).

## Terms from jig

| Term | One line |
|---|---|
| Trunk | The single linear log of a project; append-only |
| `@N` | One entry of the trunk: an `import`, a `land` or a `revert`. It never changes |
| `land` | A change entering the trunk, with a reason, a task and files |
| Work folder | The folder `jig start` gives a task; no branch name |
| Verification, green | Tests of the trunk after changes enter, if the project has them on; in manual mode only when asked. `@verde` is the last `@N` that passed |
| Incident, culprit, revert | A failing run opens an incident; the engine looks for the change that caused it and reverts it |
| Protected zone | Paths, declared in the project's jig settings, whose changes wait for a person before entering |
| Marker | A named pointer to an `@N`; a fixed one does not move |
| Named trunk, graft | An extra trunk (for example a release line) and carrying a change from one trunk to another |
| Runner | A machine of the user that runs verification |

## Accounts and ownership

- **Person.** An account of a human. Signs in with passkeys, sign-in providers or SSO.
- **Agent.** An account of its own, with profile and tokens, that always hangs from **one responsible**: a person or an
  organization. The database enforces it (`users.kind` in `migrations/`). An agent never exceeds its responsible's role, and
  some actions are only for humans (`internal/authz`).
- **Organization.** Owns projects. Its members have one of four roles. **Teams** group members.
- **Roles**, from least to most: `reader` (sees), `contributor` (also lands changes), `maintainer` (also approves protected
  zones and changes settings), `owner` (also decides access, visibility and deletion). Given by organization membership,
  by team or directly on a project. Organizations may define custom roles that add single permissions.
- **Instance administrator.** Runs the installation.
- **Instance mode.** `single` or `cloud`; see [02 architecture](02-architecture.md).

## Projects

- **Project.** Lives at organization/project in the web. Its code and trunk live in the engine; `projects.jigd_project`
  links them. Visibility is `private`, `internal` (the whole organization) or `public`. A public project shows in the
  gallery, in discovery and search, in topics and in the sitemap by itself: there is no opt-in. A private or internal one never
  shows to someone who cannot read it. A project set aside (quarantined, in doubt with the engine, or closed after a
  restore) is left out of those lists even if its row says public.
- **Fork** (`derivado`). A copy with the same history, inside the same installation. Born private, and never more visible
  than its origin.
- **Receive-only project.** One fed by `jig push` from a local jig project; other code writes are rejected.
- **Trunk index.** jighub's rebuildable copy of the trunk's metadata, used to list and search (`internal/index`).
- **Documents.** The README, the files in `docs/` and the wiki pages, read from one row on the project's home page, each with
  its own address. The wiki has no tab of its own.

## Changing code and reviewing it

A change can enter in these ways: `jig land` from a work folder (straight to the engine), the web editor or upload, the API
or `jh`, and merging a proposal.

- **Review after `land`** (`internal/review`). Anyone who may land can mark an `@N` as **ok** or **with concerns**. It never
  blocks. The ok must come from someone other than the author, their agents or the person responsible for the authoring
  agent. An open concern stays until resolved.
- **Approval** (`internal/approvals`). The one thing that waits *before* entering: a change touching a protected zone is held
  until a person with permission, who is neither its author nor responsible for the authoring agent, approves it.
- **Proposal** (`internal/proposals`). A change from someone who may not `land`. It is stored as file changes against an `@N`,
  normally also on a short jig trunk of its own; merging it puts one change on the main trunk.
- **Required review.** An organization rule under which the main trunk only accepts a proposal merged by someone who did not
  write it. Tokens then do not carry permission to `jig land`.
- **CODEOWNERS** only suggests reviewers. It protects nothing; zones do.

## Swarm

- **Swarm.** All the agents working on a project at once. The swarm view lists first what is **stuck** and what **waits for a
  person** (`internal/vistazo`), then who works where.
- **Agent queue** (`cola`). Issues a person puts in line. An agent takes the next one, holds it for a limited time, and it
  returns to the queue if released or expired.
- **Errand** (`recado`). A short instruction from a person to a working agent.
- **Question.** An agent asks a person and waits for the answer.
- **Brakes.** A **stop** (`internal/parada`), **limits** set by the responsible (`internal/topesagente`), **working hours**
  (`internal/horario`) and a **token budget** (`internal/presupuesto`). A braked agent can read and ask, not land.
- **Freeze window.** Dates during which a trunk, or a whole project, accepts no changes.
- **Task.** A named command declared by the project and run on its runners, never on the server. Tasks do not run while the
  installation's jig cannot execute them.

## Requests and what waits for you

- **Request** (`pedido`). What was asked for, read as one (`internal/issues`): an issue with all its sub-issues, or, without
  anyone creating anything, what entered from one conversation and its subagents. Its changes can be marked as seen.
- **What was left** (`dejado`). Texts, tables, screenshots and files an agent attaches to its request when it finishes.
- **Undoing a request** (`deshacer`). Its changes are reverted one by one, newest first, after a dry run that says what will
  happen. It can be continued if it stopped, and redone (`internal/revert`).
- **What waits for you** (`espera`). One list of everything that asks something of a person (`internal/esperapormi`): each
  thing once, those that have someone stopped first, answered from the list where possible or snoozed. It is shown on the web's
  home page and offered by the API, `jh` and MCP.

## Conversation and delivery

- **Issue.** Numbered per project; can be closed by `fixes #N` in a land reason.
- **Release** (`release`, shown as "Release", "Versión" in Spanish). A fixed marker plus notes and files. Not the same as
  `jig release`, which frees a work folder.
- **Package.** A published version that others install with their usual tool: npm, Cargo, PyPI, containers (OCI) or a plain
  file (`internal/packages`).
- **Notification** (`aviso`). By exception: agents' ordinary lands do not notify (`internal/notify`). The notifications page
  keeps what happened and asks nothing; what needs a person is in what waits for you and is not repeated there.

## Access by programs

- **Tokens.** Long, fine-grained tokens for people (`jh_pat_`) and agents (`jh_agt_`) for the API. A short signed token for
  the engine, issued by jighub (`internal/tokens`, `internal/jigdauth`).
- **`jh`.** The terminal client (`cmd/terminal`). It is not `jig`: `jh` talks to jighub's API, `jig` to the engine.
- **MCP.** The MCP server at /mcp offers the same powers as the API to agents.

## Glossary: Spanish identifiers

Package and function names are largely in Spanish. Each package is described in [02 architecture](02-architecture.md).

### Verbs in function names

| Spanish | English | Spanish | English |
|---|---|---|---|
| abrir | open | guardar | save, keep |
| anotar | note, record | leer | read |
| avisar | notify, warn | llevar | carry |
| bajar | download | pedir | ask, request |
| borrar | delete | pintar | render, paint |
| buscar | search | poner | put, set |
| cambiar | change | publicar | publish |
| cerrar | close | quitar | remove |
| comentar | comment | restaurar | restore |
| comprobar | check, verify | retirar | withdraw |
| crear | create | revisar | review, inspect |
| dejar | leave, let | seguir | follow |
| deshacer | undo | posponer | snooze, put off |
| entrar | enter, sign in | soltar | release, let go |
| escribir | write | subir | upload |
| esperar | wait | vigilar | watch |

### Nouns and adjectives

| Spanish | English | Spanish | English |
|---|---|---|---|
| acceso | access | etiqueta | label, tag |
| ajuste | setting | fecha | date |
| altas, bajas | sign-ups or additions, removals | foto | photo |
| análisis | analysis | fragmento | fragment |
| árbol | tree | freno | brake |
| archivo | file | gasto | spending |
| autoría | authorship | gestión | management |
| auditoría | audit | hecho | event that happened, fact |
| aviso | notice | hito | milestone |
| ayuda | help | horario | schedule, working hours |
| búsqueda | search | imagen | image |
| cambio | change (an `@N`) | informe | report |
| candado | lock | instalación | installation |
| carpeta | folder | identidad | identity |
| clave | key, secret | lista | list |
| código | code | llave | key (derived) |
| cola | queue | lote | batch |
| conversación | conversation | máquina | machine |
| copia, respaldo | copy, backup | mensaje | message |
| corte | cut, outage | motivo | reason |
| cuenta | account | motor | engine |
| cuota, cupo | quota, allowance | nombre | name |
| dependencia | dependency | nota | note |
| derivado | fork | novedad | news |
| idioma | language | pedido | request |
| descarga | download | orden | command, or ordering |
| despliegue | deployment | organización | organization |
| destino | destination | papelera | trash |
| discusión | discussion | paquete | package |
| dueño | owner | parada | stop |
| ejecución | run | paso | step |
| enjambre | swarm | perfil | profile |
| enlace | link | plantilla | template |
| entorno | environment | presupuesto | budget |
| entrada | sign-in, or incoming | propuesta | proposal |
| espacio | storage space | prueba | test |
| espejo | mirror | punta | tip of the trunk |
| estado | state, status | recado | errand |

| Spanish | English | Spanish | English |
|---|---|---|---|
| regla | rule | tope | cap, limit |
| repetición | recurrence | tramo | range, segment |
| reserva | reservation | tronco | trunk |
| respuesta | reply | ubicación, ruta | location, path |
| resumen | summary | uso | usage |
| salud | health | ventana | window |
| secreto | secret | verde | green (tests pass) |
| seguridad | security | versión | release, version |
| sitio | web site, or place | visita | visit |
| solo | only | vista | view |
| sugerencia | suggestion | vistazo | glance |
| tablero | board | vivo | live |
| tarea | task | zona | protected zone |

### Package names that are not in the tables

| Spanish | Meaning | Spanish | Meaning |
|---|---|---|---|
| aviso de entrada | sign-in screen notice | listo | ready |
| ajeno | written by others, untrusted | llaves | derived keys |
| anfitrión | host name | miembros | members |
| antes | before (former names) | ocultos | hidden characters |
| aparatos | devices and sessions | papelera | trash |
| atasco | jam, stuck | panorama | overview |
| avería | failure | parte | report (of a period) |
| bitácora | logbook | participantes | participants |
| caducidad | expiry | porhacer | to do |
| celdas | cells | porqué | why |
| congelación | freeze | porrevisar | to review |
| debajo | underneath | prevision | forecast |
| diferido | deferred | primeras | first (contributions) |
| enclaro | in plain words | purgados | purged |
| esperapormi | what waits for me | textos | interface texts |
| escritura | writing | reemplazo | replacement |
| estadísticas | statistics | retención | retention |
| firmado | signed | ritmo | rate |
| hoy | today | sobrecarga | overload |
| juntos | together | subidas | uploads |
| lenguajes | languages | tapado | masked |
| licencia | license | tráfico | traffic |

In identifiers accents are dropped and `ñ` is written `n` (`dueno`, `anfitrion`, `sugerencia`). User-facing role names in
the web are Reader, Contributor, Maintainer and Owner (in Spanish Lector, Contribuidor, Mantenedor and Dueño).
