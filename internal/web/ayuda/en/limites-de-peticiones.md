---
titulo: The installation's request limits
resumen: How many requests per minute the web, the API and MCP accept, and how to change it without restarting.
grupo: Cuentas y permisos
orden: 24
---

## What limits there are

All are per minute. Past one, the response is 429 with the `Retry-After` header, which says how many seconds to wait.

| Key | What it counts | With nothing changed |
| --- | --- | --- |
| `web` | Everything dynamic (web, API, MCP and packages): without identifying yourself, by address; with a session, by account | 600 |
| `token` | Each of a person's tokens and each of their agents (API and MCP) | 600 |
| `account` | A person's ceiling, adding up all their tokens and agents (API and MCP) | 6000 |
| `anonymous` | The API without a token, by address | 60 |
| `org_agents` | The agents of each organization, all together; each one, at most half | What `JIGHUB_ORG_AGENTS_PER_MINUTE` says |
| `org` | An organization's API, adding up its members' tokens | In the cloud, `JIGHUB_API_ORG_PER_MINUTE`; otherwise, no cap |
| `mcp` | A cap of its own for `/mcp`, besides the token's quota | No cap |

A team or a swarm of agents behind a single address doesn't share a quota: once the session or token is verified it counts by account. By address count those who don't identify themselves, sign-in, sign-up, codes and any credential that isn't valid. The 429 says whether the limit was the address's or the account's, and `jh` waits and retries by itself.

With many agents: each one has its `token` quota and all together don't exceed `account`; creating more tokens doesn't raise that ceiling. As a reference, an agent that queries, waits and notifies at a heavy pace asks for about 18 per minute; `jig`'s `start`, `sync` and `land` don't go through jighub.

jighub doesn't serve git over HTTP: pulling and pushing code goes through jig, which has its own limits.

## Changing them

Only whoever administers the installation. The change applies without restarting, in about 10 seconds.

- On the server: `jighub admin limites` shows the table; `jighub admin limites poner web 1200` changes one and `jighub admin limites quitar web` returns it to the configuration.
- From the terminal: `jh instalacion limites`, `jh instalacion limites poner token 1200` and `jh instalacion limites quitar token`.
- For agents: the MCP tools `instance_limits` and `set_instance_limit`; in the API, `GET /api/v1/instance/limits` and `PUT` or `DELETE /api/v1/instance/limits/{key}`.

The minimums (60 for `web`, 30 for `token`) prevent leaving the installation with no way to get in. In `org_agents`, `org` and `mcp`, 0 means no cap.
