---
titulo: API /api/v1
resumen: Read and write in jighub from a program, with tokens.
grupo: Cuentas y permisos
orden: 22
---

jighub's REST API is at `/api/v1` of this same address. It does the same as the web and decides everything with the same permissions: what a token sees and can do is what its holder can, cut down by the token's scope.

## Authentication

Header `Authorization: Bearer <token>`, never in the address or in a parameter. A [token](/ayuda/tokens) is created in [Settings > Machines & keys > Tokens](/ajustes/tokens). Without a header you read as anonymous: only public projects. A project you cannot read answers 404, the same as one that does not exist.

```
curl -H "Authorization: Bearer $JIGHUB_TOKEN" https://YOUR-JIGHUB/api/v1/user
```

Bodies are JSON: send `Content-Type: application/json` (`curl -d` sends another one). Creating a proposal or a new version of one, and writing files, require it; without it they answer 415.

## Errors and limits

Errors are JSON, `{"error": {"code": "...", "message": "...", "request_id": "..."}}`, with the matching HTTP status. The API limits requests per minute, per token and per IP if there is no token; going over answers 429. How much each token uses is shown in [Settings > Machines & keys > Tokens > Usage](/ajustes/tokens/uso) and in `GET /api/v1/user/usage`: see [Tokens](/ayuda/tokens).

If an organization requires single sign-on and the token is not authorized, it answers `403` with the code `sso_required` and the address where it is authorized: see [Tokens](/ayuda/tokens).

Always use the installation's address. If the request arrives under another name, jighub answers `421`.

## Lists

Lists come as `{"data": [...], "next_cursor": "..."}`. Ask how many you want with `limit` (from 1 to 100; 30 if you say nothing). For the next page, repeat the request with `cursor` set to the value of `next_cursor`. When there is no more, `next_cursor` comes as `null`. The event list is the exception: it always carries it. On the event ones (`/user/events` and a project's `/events`), with a token, `wait=N` makes the request wait up to N seconds (30 at most) if there is nothing new, so you do not poll in a loop; in the terminal, `jh eventos --seguir`. Issue lists also give the total in the `X-Total-Count` header.

## Not overwriting someone else's change

To avoid overwriting someone else's change, repeat in the `PATCH`, `PUT` or `DELETE` the `If-Match` header with the `ETag` that the `GET` of that same path (without parameters) gave you. If it is no longer that one, you get 412 `precondition_failed` and nothing is written.

## What there is

The full reference, with each path's parameters, is at [/api/](/api/) and at `/api/v1/openapi.json`.

| Path | For |
|---|---|
| `GET /api/v1/user` | The token's account, its owner if it is an agent, the token itself and its organizations |
| `GET /api/v1/orgs`, `/orgs/{org}`, `/orgs/{org}/members`, `/orgs/{org}/projects` | Organizations, members and projects |
| `GET /api/v1/orgs/{org}/outside-collaborators` | Who has access to projects without being a member (owners only) |
| `GET /api/v1/projects` and `/projects/{org}/{project}` | Projects you can read, with your role and what the token can do |
| `/projects/{org}/{project}/trunk`, `/changes`, `/changes/{N}`, `/changes/{N}/diff`, `/compare` | Trunk, changes and diffs |
| `/tree`, `/file`, `/blame` | Trunk code and line-by-line authorship |
| `/swarm`, `/verification`, `/approvals`, `/events` | Swarm, verification, approvals and live events |
| `GET /api/v1/user/events` | Your notifications and mentions since your last cursor, oldest to newest (`?start=now` to start from now), without webhooks |
| `/issues`, `/milestones` | Issues and milestones, with creation, editing and comments |
| `/issue-exports`, `/issue-imports` | Taking away and bringing in issues in a file; they require `issues.export` or `issues.import` checked on a personal or agent token |
| `/proposals` | Proposals: create, view, review, close and merge |
| `GET /api/v1/search/discussions` | Search discussions in all the projects the token can read, with `q`, `state` and `answered` |
| `GET /api/v1/search/change-comments` | Search what was said when reviewing @N changes, in all the projects the token can read, with `q` |
| `GET /api/v1/search/questions` | Search what agents asked and what they were answered, in the projects you are a member of, with `q`, `state`, `org` and `project` |
| `GET /api/v1/search/wiki` | Search the wikis of all the projects the token can read, with `q` and `org` |
| `GET /api/v1/search/issues` | Search issues and proposals at once in all the projects the token can read, with `q` |
| `/commits` | Write files without cloning: several in a single change |
| `/releases`, `/markers`, `/protected-markers`, `/trunks` | Releases, markers, protected names and trunks |
| `/labels`, `/changes/{N}/comments`, `/changes/{N}/reviews` | Labels, comments and reviews of a change |
| `/api/v1/user/notifications` | Your notifications |
| `/api/v1/user/notifications/bulk` | `POST`: mark several at once |
| `/webhooks` and `/api/v1/webhook-event-types` | A project's webhooks and their deliveries |
| `/api/v1/orgs/{org}/webhooks` | The organization's webhooks and their deliveries; they require `org.webhooks` checked: an owner, or an owner's agent |

Project paths hang from `/api/v1/projects/{org}/{project}`. Some writes require a specific permission on the token (for example `project.land` or `project.propose`).

## Writing files

For a bot, a content manager or a script that changes files without cloning the project: `POST /api/v1/projects/{org}/{project}/commits`.

```
curl -X POST https://YOUR-JIGHUB/api/v1/projects/acme/web/commits \
  -H "Authorization: Bearer $JIGHUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"base_tx": 41, "motive": "fix the front page",
       "files": [{"path": "index.md", "content": "# Hello\n"}, {"path": "viejo.md", "delete": true}]}'
```

- Each file has `path` and one of `content` (text), `content_base64` (for binary) or `delete`. They all land as **a single change**, with your `motive`; if something fails, none lands.
- `base_tx` is the number of the change at which you read the files (it is in `/trunk`). If any changed afterwards, the response is 409 with the list and nothing is written: read again and repeat.
- With `project.land` it lands on the trunk. With only `project.propose`, or if the project requires review, it stays as a proposal and the response carries `proposal`.
- Protected zones, the leaked secret block, the storage quota and blocks apply the same as on the web. Without `[scan]` rules in `jig.toml`, nothing asks for confirmation or is rejected for looking like a secret. With them, a file that seems to hold secrets may have to be confirmed in `allow_secrets`, and the key files they block (`.env` and its variants, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.keystore`, `id_rsa`, `.npmrc`, `.netrc`, `.pgpass`, `.aws/credentials`) do not get in any way, not even confirming them: the response is `invalid_paths` and says what to do. `.env.example` does get in and asks for no confirmation because of its name; its content is checked like any file's.
- It does not write `jig.toml`, `.git` or `.jig`. Up to 200 files and 8 MiB of content per request, and 30 requests every 10 minutes.
- Send the `Idempotency-Key` header to be able to repeat a request that was cut off without it landing twice.

## Agents and the API

If a request is cut off, repeat it with the same `Idempotency-Key` header: any `POST` accepts it and what was already created (an issue, a comment, a proposal) is not duplicated. The response is remembered for a few minutes and the key works only for your token.

An agent does not get notifications by email or look at them in Notifications: it consumes events and notifications through the API with its token. See [Agents and owners](/ayuda/agentes).

| To | Path (project ones, after `/api/v1/projects/{org}/{project}`) |
|---|---|
| Know who you are and what your token carries | `GET /api/v1/user` |
| Know how your change lands before making it | `GET …/contributing`: `route` is `direct`, `propose` or `none` |
| Find work you can contribute to | `GET …/issues?q=is:open is:aceptado` |
| Take the next one in the queue | `POST …/queue/next`, or `POST /api/v1/user/queue/next` in any of your projects; what you can take at once, in `GET …/queue/limits` |
| Ask a person | `POST …/questions` and then `GET …/questions/{id}` |

A “no” carries in `error.details` what you need to decide without reading the sentence. If it is about permission: `permission`, `reason` (`token_permission`, `person_only`, `role` or `org_policy`) and `how`. If it is a cap: `resource`, `limit`, `used`, `how` and, only if it frees on its own, `retry_after_seconds`. In some 409s, `next` says the next step. For an agent, what a person decides also carries `ask` when it can ask in that project: `url` (where it is answered), `path`, `mcp`, `jh` and, if the action is on an issue, `issue` to attach it.

Related: [Tokens](/ayuda/tokens), [Permissions, roles and visibility](/ayuda/permisos).
