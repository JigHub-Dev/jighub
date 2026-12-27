---
titulo: Watching over your organization's security
resumen: Audit log and compliance summary, from the web, the terminal, the API or an agent.
grupo: Cuentas y permisos
orden: 23
---

## Who handles it without being an owner

An owner can give a member a **duty** in the organization, **Who can > Advanced > Duties** (`/orgs/{org}/cargos`), confirming it's them:

- **Security**: reads the compliance summary, the audit log and [who can do what](/ayuda/quien-puede). Changes nothing.
- **Billing**: sees and changes the plan.

A duty gives no members, access or projects, and goes away on leaving the organization. Only people have them; their agents read the same if the person checks the permission on their token. Who has a duty is seen with `jh organizacion cargos <org>`, the MCP tool `org_duties` or `GET /api/v1/orgs/{org}/duties`; giving and removing it is only from the web.

## The audit log

Each change of members, roles, tokens, applications and rules is recorded: who, what, on what, from which address and with what result. It can't be edited or deleted.

The organization's owners and whoever handles security read it. On the web it's in the organization, **Sign-in & security > Audit log**, with search, filters and download as CSV or JSON Lines. To send it to your security system as it happens, see [continuous delivery](/ayuda/auditoria-continua). To see how much each member and each agent did in a period, see [contributions](/ayuda/contribuciones-de-la-organizacion).

## From the terminal, the API and an agent

- `jh auditoria ver acme`, with `--buscar`, `--accion`, `--actor`, `--resultado`, `--tipo`, `--id`, `--desde` and `--hasta`.
- `jh auditoria exportar acme > auditoria.jsonl` (or with `--csv`).
- API: `GET /api/v1/orgs/{org}/audit-log` and `GET /api/v1/orgs/{org}/audit-log/export`.
- MCP: `audit_log`.

A token or an agent needs the **`org.audit.read`** permission, which the person checks on purpose. An agent uses it while whoever answers for it is an owner of the organization. A token limited to projects doesn't work: the audit log is of the whole organization.

Reading the log changes nothing. Creating delivery destinations and changing security rules are for a person, on the web.

## Compliance summary

In the organization, **Sign-in & security > Security**, **Security summary**:

- **People without two-step sign-in**: members and outside collaborators without a passkey or two-step verification. For those you added without an invitation it isn't known.
- **Access that writes to everything**: unexpired tokens and unrevoked applications, without a list of projects and with permissions that change things. Each person's are counted, without names: they're theirs. Those of the organization's agents and the applications installed in it appear with names. `jig` and terminal sessions are in [Who can do what](/ayuda/quien-puede).
- **Agents without an active responsible**: without a responsible, with the responsible deactivated or with a responsible who is no longer in the organization.

From the terminal, `jh seguridad resumen acme`; over the API, `GET /api/v1/orgs/{org}/security-summary`; over MCP, `security_summary`. A token or an agent needs **`org.security.read`** checked.

The summary changes nothing: requiring two steps, removing access or changing a responsible is done by a person.

## Members only from your domains

In the organization, **Sign-in & security > Security**, owners can limit who joins as a member to accounts with a proven email from one of its verified domains (the ones verified for [single sign-on](/ayuda/inicio-de-sesion-unico)). It applies to invitations, links, the directory, single sign-on and manual additions.

- A proven email is the one the person confirmed in Settings, that of their GitHub or Google account, that of that organization's single sign-on or the one its directory set.
- Whoever is already a member stays. In **Sign-in & security > Security** and in the summary you see who has no email from those domains.
- For an agent, whoever answers for it is checked. Outside collaborators aren't members and aren't affected. The installation's administrators can add anyone.
- The last verified domain can't be removed while the rule is on.

`jh organizacion reglas acme` and `jh seguridad resumen acme` show it; turning it on or off is done by a person on the web.

## Maximum session length

In the organization, **Sign-in & security > Security**, a person who is an owner can set how many hours (from 2 to 720) a web session is good for opening the organization's things. It's counted from the last time the person proved who they are: on signing in, on "Confirm it’s you" or on entering through that organization's single sign-on. Off by default.

- Once the period has passed, opening something of the organization asks you to confirm who you are. The session stays open and the rest of jighub doesn't change.
- It affects members and outside collaborators. To set the limit, your own session has to meet it.
- **Tokens, authorized applications, `jig` and terminal sessions and agents don't change**: they aren't a web session. Their life is limited with the maximum token expiry, in **Changes > Rules**.
- What you left pending from the web (merge when it passes, publish a scheduled release) is only carried out if, when the time comes, that session is still open and within the limit.
- If the owner ends up with an expired session, they confirm who they are like anyone.

## Email notifications only to your domains

In the organization, **Sign-in & security > Security**, a person who is an owner can have the organization's email notifications go only to addresses of its verified domains. Off by default.

- Each person's notification address (or their account's) is checked on sending. What doesn't go out by email stays on the web.
- For members and outside collaborators everything of the organization is held back; for others, only what's about its projects that aren't public.
- In the summary email only the organization's part disappears; the rest arrives. The weekly summary of the accounts you follow isn't sent if it names a held-back project.
- Each account's security notices, sanctions and blocks, access changes and invitations keep arriving.
- Turning it on requires a verified domain and that your own notification email be from one. With the rule on, the last domain can't be removed.

`jh organizacion reglas acme`, the MCP tool `org_rules` and `GET /api/v1/orgs/{org}/rules` show both; changing them is done by a person on the web, confirming it's them.

## Notices of sensitive changes

Owners get a security notice (it can't be turned off) when another person, an agent or the server:

- makes someone an owner, proposes it or removes their ownership;
- stops requiring two steps or single sign-on, or changes the single sign-on connection;
- removes the session length limit or the rule of email to your domains;
- changes the allowed networks, the organization's rules or the third-party application policy;
- creates a SCIM token or installs an application.

[Webhooks](/ayuda/webhooks) and [audit delivery](/ayuda/auditoria-continua) notify too. Whoever makes the change doesn't receive their own notice.
