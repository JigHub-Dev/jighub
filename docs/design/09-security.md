# 09. Security

Who can act, with which credential, and what each layer checks. To report a vulnerability, follow [SECURITY.md](../../SECURITY.md).

Related: [architecture](02-architecture.md), [data model](04-data-model.md), [interfaces](08-interfaces.md), [decisions](12-decisions.md).

## Principles

- jighub decides permissions. jigd receives a short signed token and checks that its scope covers the operation.
- One function answers "may this actor do this": `authz.Can`, explained by `authz.Decide` (`internal/authz`).
- If a permission cannot be computed, the answer is no.
- An agent never has more rights than the person responsible for it.
- Decisions about access are made by people, or by an agent whose token carries that exact permission, marked by a person.

```mermaid
flowchart LR
  B[Browser] -->|session cookie| J[jighub]
  S[API, MCP, CLI, CI] -->|token| J
  J --> A[authz.Can]
  J -->|signed 5 min token| D[jigd]
  M[jig on a machine] -->|signed 5 min token + DPoP| D
  D -->|public keys| J
```

## Identity

| Actor | How it proves who it is |
|---|---|
| Person | Passkey (WebAuthn, user verification required). There are no passwords. |
| Person, alternatives | GitHub or Google sign-in (`internal/social`), organization SSO over OIDC or SAML (`internal/sso`), one-time codes and links by email |
| Agent | A token issued to it. Each agent has a responsible person or organization. |
| Machine running `jig` | Device authorization: a person approves it at `/dispositivo`; its tokens are bound to the machine's key (`internal/oauthsrv`) |
| CI job | The OIDC token of its platform, exchanged under a trust policy that names one agent (`internal/citrust`, `internal/tokens`) |
| Third-party app, MCP client | OAuth 2.1 authorization code with PKCE (`internal/oauthsrv`) |
| Directory service | SCIM 2.0 with its own token (`internal/scim`) |
| Package tool (npm, Cargo, pip, twine, docker) | A personal or agent token, or a CI job's short-lived one |

- A second factor (TOTP, `internal/twofactor`) is available for sign-ins that do not use a passkey.
- Some sensitive actions, such as changing how you sign in or creating a credential, ask you to confirm who you
  are again (`internal/web/confirmar.go`).
- The session cookie is `HttpOnly` and `SameSite=Lax`, and `Secure` over HTTPS.
- Sign-in and sign-up responses do not reveal whether an account exists. Attempts are rate limited.
- `JIGHUB_SIGNUP` sets registration to `invite` (default), `open` or `closed`. The first account owns the instance.
- If the owner is locked out, `jighub admin enlace` prints a one-time link on the server.

## Permissions

Roles, from least to most: reader, contributor, maintainer, owner. A project role is the highest of a direct grant,
a team grant and the organization role. The organization role applies to public and internal projects; on private
projects only organization owners get it.

| Visibility | Who reads |
|---|---|
| `public` | Anyone. Commenting and proposing need an account. |
| `internal` | Members of the organization |
| `private` | People with a role on the project, and organization owners |

- A whole project is public or private. There are no hidden paths inside a public project.
- An organization is public or private (private by default). A private one has no public projects.
- To someone who may not see it, a private thing answers like a thing that does not exist.
- The installation can cap the maximum visibility, or run in private mode where nothing is visible without signing in
  (`internal/politica`). The API can only tighten these caps; loosening them uses `jighub admin topes`.
- Some actions are for people only. A few of them (visibility, renaming, archiving, invite links and others, listed in
  `TokenMarked`) an agent may take if a person marked that permission on its token and the person responsible for it may
  do it now (`internal/authz/marcados.go`).

### Order of the decision

`authz.Decide` denies at the first step that fails:

1. The account is disabled, or the project is closed.
2. A session born from an organization's SSO is used outside that organization.
3. The organization restricts networks and the request comes from outside (it then counts as anonymous).
4. The credential does not fit: wrong kind, or its token scope does not include the action.
5. The agent has no responsible person who can answer for it.
6. An organization policy is not met: strong authentication, SSO, session age, maximum token lifetime.
7. The role is below the minimum for the action, or the action is for people only.
8. The organization's member privileges forbid it (for example, who may create projects).

A token never adds rights. It can only do what its holder can do, limited by its scope.

## Held changes

jig can hold a change that touches a protected zone. One rule decides who approves or rejects it
(`internal/approvals`): a signed-in person with approval permission who is neither the author nor responsible for
the agent that wrote it. The decision is written to the audit log. An organization or a project can also require
review; then exchanged tokens carry no `land` scope for that project.

"Another person approves it" has one exception (`internal/approvals/excepcion.go`): a person whose only part in a
proposal is having suggested or edited a suggestion may approve it, and the zone that holds its merge, when no
other person could. It takes a web session (never a token or an agent), is recorded and is shown next to the
change. It does not reach the author, whoever is responsible for the authoring agent, or anyone who uploaded a
version. jig still refuses an approval by whoever pressed merge. Someone who already holds an approval that counts
cannot give another, so they are not "another person who could"; but if someone else's approval counts and none is
missing (or none is required), the exception stays closed. What the history and the audit log name is what
counted at merge time: an approval dropped by a new version or withdrawn is not listed.

## Tokens

| Token | Prefix or format | Lifetime | Used for |
|---|---|---|---|
| Personal or agent token | `jh_pat_`, `jh_agt_` | 30 days by default, 90 at most | API, MCP, CLI, exchange |
| OAuth access and refresh | `jh_oat_`, `jh_ort_` | 1 hour and 30 days | Third-party apps. A refresh token works once; reuse revokes the family. |
| SCIM | `jh_scim_` | 90 days at most | Provisioning |
| Token toward jigd | JWT (RFC 9068), Ed25519 | 5 minutes | Operations on jigd |

- Long tokens are stored only as SHA-256 hashes and shown once. The fixed prefixes let secret scanners find them.
- A long token is exchanged for a jigd token at `/oauth/token` (RFC 8693). The scope is the intersection of the
  holder's rights, the token's scope and the project visibility (`internal/tokens/exchange.go`).
- jigd tokens use DPoP (RFC 9449): the client proves possession of a key on each use. Used proofs are stored in
  PostgreSQL, so a replay is rejected by any replica.
- Signing keys rotate every 30 days. A new key is published before it signs, and a retired one stays published
  while its tokens live (`internal/tokens/keys.go`). Public keys are at `/.well-known/jwks.json`.
- When someone loses access, jighub also tells jigd to cut tokens already signed (`internal/cortejigd`).
- Brakes checked before issuing: agent schedules, caps and freezes (`internal/tokens/puerta.go`). A brake that
  cannot be checked brakes.

### What jighub itself may do in jigd

`internal/jigdauth` gives jighub two kinds of identity toward jigd:

- A person or agent, for one project, only when the request is that account's and `authz.Can` allows the operation.
- A service identity, `jighub`, to read and manage projects. It does not land, approve or declare authorship.

`internal/jigd/alcances.go` is one table: for each operation, the scope it needs and who may sign it. jighub does
not send an operation that is missing from the table. Project visibility is mirrored into jigd
(`internal/jigd/acceso.go`); it is decided only in jighub.

## What each layer checks

| Layer | Where | Checks |
|---|---|---|
| TLS proxy | `deploy/Caddyfile.ejemplo` | Only the listed jigd paths are reachable from outside. The Helm Ingress and `docs/DESPLIEGUE.md` carry the same list. |
| HTTP chain | `internal/web/server.go` (`Handler`) | Host, rate and body limits, security headers, origin of writes, session |
| API | `internal/api` | Token only, never cookies. Anonymous callers read public things only. |
| MCP | `internal/mcpsrv` | Each tool calls the REST API, so the same checks apply |
| Package registries | `internal/web/paquetes_registro.go` | Token only, never cookies. Without one, public packages only. |
| Authorization | `internal/authz` | The decision above |
| Database | `internal/rls` | In cloud mode, PostgreSQL row-level security limits each query to the request's organization |
| jigd | scopes and `land` rules | Signature, scope, DPoP, approval by a human |

Row-level security is a second net under `authz`: a query that forgets its organization returns no rows.
Cloud mode refuses to start with a database role that could skip it, or without the other settings it requires
(`internal/config/cloud.go`).

## Browser protections

- A Content Security Policy with a per-request nonce, `nosniff`, `X-Frame-Options: DENY`, and HSTS over HTTPS.
- Writes must come from the same origin, in addition to `SameSite=Lax`.
- User files are served as data, with a sandbox policy.
- Mermaid diagrams and profile designs are drawn inside sandboxed frames.
- Project sites use their own domain (`JIGHUB_SITES_DOMAIN`), apart from the application's cookies.
- External images go through a proxy with signed, expiring addresses (`internal/imgproxy`).

## Content written by others

- Markdown, HTML, notebooks, highlighting and some image formats are rendered by `jighub pintar`, a separate process
  with no database, network or secrets (`internal/pintor`).
- A file an agent leaves on a request is shown inline only if its content is a real image; anything else downloads.
  It is served with a sandbox policy, is not cached, and permission is checked on every read.
- Outbound requests to addresses a person typed (webhooks, SSO, migrations) go through `internal/netguard`, which
  checks the address it really connects to.
- git, used only for the optional mirror to an external repository, runs through one package
  (`internal/gitsandbox`). In cloud mode it is a separate confined service.
- jighub runs no project code. Tests run on runners ([flows](06-flows.md)).

## Secrets

- Secrets that jighub must read back (for example webhook keys) are encrypted with AES-256-GCM
  (`internal/secretbox`) under a master key: `JIGHUB_SECRET_KEY`, or `secret.key` in the data folder.
- `jighub admin rotar-secreto` moves everything to a new master key.
- The server does not start with a key that opens nothing of what the database holds, and the first account of an
  installation needs a setup code derived from the key and shown in the server log (`internal/arranque`).
- Outgoing webhooks are signed with HMAC-SHA256 over a timestamp and the body.
- Secret checking is off by default and each project turns it on. With it off jighub does not scan what enters,
  and without a `[scan]` section in `jig.toml` it neither blocks nor asks to confirm files or keys when writing or
  proposing (`internal/claves`, `internal/reglaclaves`). Turning it on reports findings; holding back what carries a
  key is a second setting. A `jig.toml` that cannot be read blocks key files and asks to confirm content.
- The history is always scanned before a project is shown to more people, whatever the setting.
- Keys recognised in text that leaves jighub are masked (`internal/secretos`, `internal/tapado`).

## Audit

`audit_events` is append-only: database triggers reject updates and deletes. Permission changes are written in the
same transaction as the change (`internal/audit`). Organizations can export events continuously
(`internal/auditstream`).
