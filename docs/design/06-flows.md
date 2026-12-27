# 06. Flows

Seven paths through the system: what happens, which functions do it, how it fails.

Related: [04-data-model](04-data-model.md), [07-web](07-web.md), [08-interfaces](08-interfaces.md), [09-security](09-security.md), [05-engine](05-engine.md).

## The chain every request crosses

`serve` in `cmd/jighub/main.go` builds the server. `Server.Handler` in `internal/web/server.go` wraps the router in this order, in groups:

1. Request id, client address, logging, user sites, compression, security headers, panic recovery. The language of
   the answer is noted here from the browser; the one chosen in the account wins once the user is known
   (`internal/idioma`).
2. Guards: database available, load limits.
3. `withSession` and `guard`: who is calling.
4. `scope`: which organization the request may see (see [04-data-model](04-data-model.md)).
5. `withActor` puts the `authz.Actor` in the context. `sameOrigin` rejects cross-site writes.
6. Disk and upload gates, then `dispatch`, which picks the global or project router.

The list is longer than this; the code is the reference.

## Signing in

### In the browser, with a passkey

1. `GET /entrar` (`loginForm`). On a new installation (`auth.SetupOpen`) it redirects to `/registro`, where the first owner is created (`setupBegin`, `setupFinish`).
2. `POST /entrar/inicio` (`loginBegin`): `auth.BeginLogin` returns a WebAuthn challenge and sets a short-lived ceremony cookie.
3. `POST /entrar/fin` (`loginFinish`): `auth.FinishLogin` checks the answer. The attempt is audited.
4. `startSession` sets the session cookie `jighub_sesion` (HttpOnly, SameSite=Lax; the token is stored hashed; lifetime `sessionTTL`).

Failures: 429 when rate limited, 401 for a bad passkey (`auth.ErrPasskey`), 409 if setup is already closed (`auth.ErrSetupClosed`). Passkeys need a domain name: with an IP address as base URL they are not available (`auth.ErrSinPasskeys`), and the server refuses to start with no way to sign in (`auth.ErrSinFormaDeEntrar`).

### Other ways in

| Way | Routes | Main code |
|---|---|---|
| GitHub or Google | `/entrar/{provider}` | `socialStart`, `socialCallback` in `internal/web/handlers_cuentas.go` |
| OIDC or SAML single sign-on | `/sso/...` | `internal/web/sso.go`, `internal/web/sso_saml.go`, `internal/auth/sso.go` |
| Recovery link from the administrator (`jighub admin enlace`) | `/recuperar` | `recover`, `recoverLink` |
| Sign-up, invitations, recovery by mail | see `internal/web/puerta.go` | `internal/auth/puerta.go` |

With two-step verification on, the social, SSO and recovery paths stop at `/entrar/verificar` (`auth.BeginSecondFactor`, `auth.FinishSecondFactor`). Too many wrong codes give `twofactor.LockedError` (429). A session created by SSO is only valid for requests of that organization (`auth.UserFor`).

SSO errors are explicit values in `internal/auth/sso.go`, for example `ErrSSOEmailUnverif`, `ErrSSODomain`, `ErrSSONotProvisioned`, `ErrSSODeactivated` and `ErrSSOEmailTaken`. A replayed SAML response is `auth.ErrSAMLReplay`.

### From a terminal or a runner (device flow)

1. The program asks `POST /oauth/device_authorization` with a DPoP proof (`HandleDeviceAuthorization` in `internal/oauthsrv/dispositivo.go`).
2. The person opens `/dispositivo`, enters the code, confirms their identity again and approves (`internal/web/dispositivo.go`).
3. The program receives its tokens from `POST /oauth/token` (`internal/tokens/exchange.go`).

`jig login`, `jig runner login` and `jh` use it.

### From jighub to the engine

jighub signs a short token for each call that needs an identity (`Issuer.Token` in `internal/jigdauth/jigdauth.go`): either the person or agent, after `authz.Can`, or the service identity `jighub`, which never lands or approves. The public keys are at `/.well-known/jwks.json`.

## Opening a project

The wrapper is `Server.project` in `internal/web/server.go`. Every project screen goes through it.

1. Find the organization (404 if none), then the current user.
2. Apply the organization's strong-authentication requirement (`strongAuthWall`).
3. Find the project. A database error is 503. A moved project redirects.
4. `canView` asks `authz.ProjectRead`. A refusal is the same 404 as a missing project.
5. Redirect to the canonical spelling of the address.
6. Refuse sections that are turned off or locked, and writes to an archived project (403).
7. Add the page decorations (badges, notices, freeze state) and call the handler.

The handler reads code and history from the engine through `s.jd`, with a cache (`memo` in `internal/web/cache.go`), and renders templ.

Engine errors go through `jigdFail`:

| Error | Answer |
|---|---|
| `jigd.ErrUnavailable` | 503, the page retries by itself on reads |
| not found (`jigd.IsNotFound`) | 404 |
| a write with no answer (`jigd.MaybeDone`) | 503 "we do not know whether it happened" |
| no memory for heavy work (`tope.MemoryError`) | its own status, with a retry hint |
| anything else | 502 |

## A proposal, up to the trunk

A proposal is the change of someone who cannot land. It is stored as file changes against a `@N`, and also lives in a short jig trunk of its own, named `propuesta` plus its number. Code: `internal/proposals`; its package comment explains the model.

```mermaid
sequenceDiagram
    participant A as Author
    participant H as jighub
    participant J as Engine
    participant M as Maintainer
    A->>H: Create (files against @N)
    H->>J: short trunk, one change per version
    A->>H: AddRevision or Rebase
    M->>H: SubmitVerdict, Merge
    H->>J: graft --squash into principal
    J-->>H: @N, or held for zone approval
```

### Creating

`Service.Create` in `internal/proposals/proposals.go`:

1. Does the project take proposals, is the author limited, is there memory for the input.
2. Validate title and description; check permission again and the quota of open proposals.
3. `Prepare` turns the input into changes against a base `@N`.
4. A first contribution may be held until someone lets it in (`internal/proposals/retenidas.go`).
5. Save the proposal and its first version in one transaction. A repeated submission returns the existing one.
6. Notify, ask code owners, and create the short trunk (`internal/proposals/troncos.go`).

Entry points: web `POST /{org}/{proj}/propuestas`, API `POST /api/v1/projects/{org}/{project}/proposals`, MCP and `jh`. User errors are `*proposals.Error`.

### Merging

`Service.MergeSeen` in `internal/proposals/merge.go`. The caller says which version and title they saw.

1. The proposal must be open, at that version, not a draft, with no pending approval, and after its dependencies.
2. Take a lock on the proposal and the version. Re-check `authz.ProjectLand`, the archive state and the title.
3. Freeze, unresolved threads, required review and analysis results.
4. Plan the files against the current tip (`plan`). Clashes return `ErrNeedsUpdate` with the files; the author runs `Rebase`.
5. `mergeByGraft` grafts the short trunk into `principal` as one `@N` with delegated authorship, after checking the trunk holds exactly the reviewed version. With no usable short trunk, `mergeDirect` lands the files on `principal`.
6. A protected zone may hold the merge: the result is `Pending`, and `Reconcile` finishes it when the approval is decided.

`Checks` and `ToMerge` compute the same conditions to show them before anyone presses merge. "Merge when it passes" is `RequestAutoMerge` and the `merge_when_passes` job.

Other errors: `ErrNotFound`, `ErrVersionChanged`, `ErrTitleChanged`.

## Undoing a whole request

A request is what one piece of work left on the trunk: an issue with its sub-issues (`internal/issues/pedido.go`), or
an automatic one, the recent changes of one conversation, an agent and the ones under it, which nobody has to create
(`pedido_auto.go`). Its page (`/{org}/{proj}/pedido/{n}` or `pedido-auto/{n}`) shows the changes, what agents left on
it, and lets a person mark it as seen.

Undoing it is `internal/revert/pedido.go`. The API, `jh pedido deshacer` and the MCP tool `undo_request` take an issue
or a jig task; the web takes either kind of page.

1. Gather the changes. For an issue, those that say they fix it or one of its sub-issues, or whose jig task names one;
   for a task, the changes of that task; for an automatic request, those of the conversation. Changes in other projects
   are listed and left alone.
2. Rehearse (`Survey`), which writes nothing: the changes, the files, later changes by others to the same files, what
   would clash, and a `seen` value that stands for this preview.
3. Confirm with a reason and that `seen`. It asks the permission and brakes of reverting one change. There is one
   revert per change, newest first, each with its own audit entry.
4. It is done only when everything is undone and nothing new of the request has entered. Otherwise it stays open,
   stopped or waiting for an approval, and can be continued. It does not continue past a change that was not shown
   (`preview_changed`).

One undo runs per project at a time (`undo_running`). The one running it holds a lease, so if the process dies another
can carry on. An undo can be redone, which reverts its reverts.

## Uploading a project

History goes from the user's machine to the engine with `jig push`. It does not pass through the jighub process.

### With `jh subir`

`internal/terminal/subir_jig.go`:

1. Look at the folder: a jig folder, no version control (it will run `jig init`), or git (a different path, `internal/terminal/subir_repo.go`).
2. `GET /api/v1/user/upload` (`uploadInfo` in `internal/api/subida.go`): jig address, personal space, limits. An empty address means this installation does not receive uploads over the network.
3. Check that `jig` is installed and signed in.
4. Create the empty project: `POST /api/v1/orgs/{org}/projects/empty`.
5. Run `jig push <url> <project> --dry-run`, which prints a report with an id. Nothing is uploaded.
6. Run it again with `--confirm <id>`.

By hand, the same commands are shown on the empty project's page (`PushSteps` in `internal/onboarding/subir.go`).

### Creating the project

`onboarding.Service.Create` in `internal/onboarding/service.go` serves the web form and the API:

1. Permission, visibility rules, name availability, secret scan of the texts, quota.
2. Reserve name and slot in PostgreSQL first (`internal/reservas`).
3. Create it in the engine.
4. Register it in PostgreSQL. If that fails, the reservation is released; a project already written in the engine is registered by repeating the request.

### What jighub sees afterwards

- The live watcher indexes the new `@N` and announces one `history.uploaded` event when the upload stops growing (`internal/live/historia.go`).
- While an upload is running, the project can use the owner's free space (`internal/espacio/en_marcha.go`). The engine
  announces when one starts and ends, and jighub asks about that project; it also follows a running one every minute and
  looks at all of them every 30 minutes. With an engine that does not announce them, it asks every 10 seconds.
- The project is now receive-only (`internal/jigd/solo_recibe.go`). It can be unlinked in its settings (`unlinkPost`).

Errors from `jig push` are explained by `errorDePush` in `internal/terminal/subir_jig.go`: the destination has its own history, is linked elsewhere, is ahead, is frozen, has no quota, or the current version contains something that cannot leave.

The web does not offer a history upload for a project that requires review, because uploaded history enters without it (`internal/web/subir_repo.go`).

Uploading single files or folders from the browser is another flow (`internal/web/code_subir.go`): with `project.land` it is one land, without it a proposal. Bringing issues, releases and closed pull requests from other platforms is `internal/migrate`.

## Live updates

1. `Watcher` (`internal/live/watcher.go`) follows the engine's event diary: one stream over the network, or long polling over the socket. When the diary is not available it polls the projects someone is watching. Only the leader process publishes events.
   - A notice does not say how the project ended up, only which part changed. Each event type asks for its own reads
     (`readsOf` in `internal/live/lecturas.go`); an unknown type asks for all of them. What could not be read is still owed
     and is tried again.
   - At start, after a gap in the stream and at the periodic review (30 minutes over the network), it asks the engine once how far every diary
     reaches and reads whole only the projects that moved (`internal/live/marcas.go`). What was read is kept in
     PostgreSQL, so a restart does not read everything again. A project is still read whole once a day, and again after
     jighub is upgraded. An engine that does not give these marks is read as a whole, one project at a time.
2. `Bus` (`internal/live/bus.go`) fans signals out in memory. A slow reader loses signals rather than blocking.
   A change that only concerns the agents' folders has its own signal (`live.FoldersOnly`). The stream of a signed-in
   user, behind the home page and the notifications (`internal/web/eventos_usuario.go`), drops it, so those pages are
   not fetched again for something they do not show.
3. `GET /{org}/{proj}/eventos` (`eventsSSE` in `internal/web/eventos.go`) is a Server-Sent Events stream. A signal carries only its type and `@N`; the page then fetches the fragment. Durable events have an id and are replayed after a reconnect (`Last-Event-ID`). Permission is checked again while the stream is open.
4. The browser island `web/src/islands/vivo-sse.js` turns signals into htmx refreshes; see [07-web](07-web.md).

Failures: 503 if the watcher is not connected; a limit on open streams; without a stream the page falls back to slow polling.

## Background jobs

The queue is River, in the same PostgreSQL database, with a small connection pool of its own (`db.ForQueue`).

- **Declaring.** `jobs.New` in `internal/jobs/jobs.go` registers workers and periodic jobs. Each kind has an argument type with a `Kind()` name, and a queue with its own concurrency limit.
- **Running.** `jobs.NewSupervisor` (`internal/jobs/supervisor.go`) starts the queue when the database answers and restarts it if it stalls.
- **Scope.** Middleware gives each job the organization it may see (`internal/jobs/alcance.go`). An unclassified kind sees nothing.
- **Failing.** River retries. Exhausted jobs are kept as discarded: `jighub admin colas` lists them and `jighub admin colas reintentar` retries (`internal/jobs/colas.go`).
- **Periodic jobs** have bounded attempts and do not pile up (`internal/jobs/periodico.go`). Orphans are swept (`internal/jobs/huerfanos.go`).
- **Idle.** Nothing asks the database every second. Triggers send a NOTIFY when there is work, and `internal/timbre` listens on the connection that already holds the fixed advisory locks. It wakes the queue when a job falls due, and the senders of revocations and pending closes. While it is not listening, everyone goes back to asking. Every minute or ten there is a full pass as a safety net.
- **Skipping empty passes.** When frequent periodic jobs fall due, one query for all of them tells which would find something (`internal/jobs/compuerta.go`). The others are not queued that time.

Upgrade rule: during an upgrade the old version shares the queues. A new job kind goes into a queue the old version does not serve, or ships in two steps.

To add a job: argument type and worker in `internal/jobs`, registration in `New`, an entry in `jobScopes`. If it runs every minute or more often, add its condition in `compuerta.go`: it may say yes too often, never no by mistake.
