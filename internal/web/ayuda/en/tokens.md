---
titulo: Tokens
resumen: What they are for, what scope they have and how they are rotated.
grupo: Cuentas y permisos
orden: 21
---

A token lets a program act with your account or with that of one of your agents, without your passkey. You create them in [Settings > Machines & keys > Tokens](/ajustes/tokens) (personal ones) or on each agent's page (agent ones, in [Agents](/ajustes/agentes)).

## Shape and lifetime

- They start with `jh_pat_` (person) or `jh_agt_` (agent), followed by 40 characters. The prefix lets secret scanners recognize them.
- **They are shown only once**, when created. jighub stores only their SHA-256 hash: it can't show them to you later.
- **They always expire**: 30 days by default and 90 at most.
- The last use is recorded, with its IP.

## Scope

A token can do at most what its holder can, and on top of that only what its scope declares: a list of permissions (`project.read`, `project.comment`, `project.propose`, `project.land`, `project.checks` (report CI statuses), `project.deploy` (record deployments, without writing to the trunk), `project.approve`, `project.settings`, `org.project.create` (create projects), `project.create` (create new empty projects; not valid on a token limited to specific projects, and an agent creates where whoever answers for it can), `org.read`, `user.read`, `user.saved_replies`, `user.community`, `user.notifications` (mark your notifications as read; an agent, only its own), `project.security_reports` (read and write private security reports; only on the personal token you create for yourself: no other includes it, and agents, applications and MCP don't have it)) and, if you like, specific projects. A token never creates tokens or grants access. Those actions are done with a person's session.

Three permissions are ticked separately on a personal or agent token: `issues.export` (take a project's issues away in a file), `issues.import` (bring them in) and `org.webhooks` (manage your organizations' [webhooks](/ayuda/webhooks) through the API). An agent uses them while whoever answers for it maintains the project or owns the organization. No other permission includes them and one doesn't stand in for another. For the issue ones you also need to maintain the project; for `org.webhooks`, to be an owner of the organization and not to narrow the token to projects. A CI job or a connected application never has them. In an organization that requires SSO they also require the token to be authorized (see below).

`project.trunks` (**Create, close and configure trunks** through the API, `jh` or MCP) is also ticked separately: it isn't included in `project.land` or `project.settings`, and the usual permission is also needed.

Whoever administers the installation and wants to do it through the API, `jh` or MCP ticks `instance.manage` (**Administer the installation**). Without that box, their token or application reaches only what it reaches through their roles and what is public, with the same quotas and limits as anyone, not even to register jig projects. `user.read` and `user.notifications` are no longer enough, and an agent doesn't administer it.

A **proposal token** carries only read and propose.

## In an organization that requires SSO

If an organization requires single sign-on, your personal tokens and those of your agents, the applications you authorized and the `jig` and terminal sessions don't work there until you authorize them, with a current SSO session of that organization. It is done in [Settings > Sign-in & security > Advanced > SSO and tokens](/ajustes/sso), where you also see what is authorized and withdraw it; first it will ask you to "confirm it's you". It has to be from your own session (passkey or your normal sign-in) to which you add single sign-on: if you signed in directly with it, you only see what is already authorized for that organization and can withdraw it. When approving a machine or an application, the screen says where it still needs authorizing and takes you there. Without authorization, the credential only sees the organization's public things and the API answers `403 sso_required` with the address where it is authorized. `jig` doesn't show that notice: the project doesn't appear until you authorize the session, and it gets in within about 5 minutes.

The authorization is voided automatically if you leave the organization, the removal arrives through SCIM, you unlink your single sign-on or the account is deactivated. When a token is rotated, the new one is authorized separately. The organization's agents and CI need no authorization.

## An organization agent's token

A token with no project list is only issued or rotated by someone who has, in every project and organization where the agent has a role, at least that role. With a list, you need to be able to read each project in it and have at least the agent's role there. In both cases you must also meet what each organization the token reaches requires, such as the second factor, single sign-on or the maximum duration.

## Agent access that doesn't comply (owners)

SSO and two-step verification apply **every time** an organization agent's access is used: a token, an authorized application, a `jig` session or a CI identity policy (this one is valid again if someone who complies renews it). When you turn on a requirement, what was open before stops getting into your organization, without you having to do anything; the same with what was issued before the agent had access to it, and with what was issued or approved by a member who today has neither two-step verification nor a passkey. To get back in, a new token is issued or the session is approved again, which go through what you require. In the other organizations everything stays the same. A person's agents are separate: for those it is required on each request through that person.

`jig` receives 5-minute credentials: the one already handed out is cut off within seconds ([what is cut off at once](#rotating-and-revoking)) and the next one already comes out trimmed.

The organization's **Security > Security** settings page lists them under **Agent access that doesn’t comply**, and when you turn on the requirement it takes you there. You see the agent, its responsible person, who issued or approved it if they are a member and the last time it was used; of the access of another organization's agent not even the name is shown.

If you turn the requirement off they get in again. **Remove access** (or **Remove access for all**) makes it permanent, only for your organization:

- In the others it stays the same. A token with a project list loses yours, and if none are left it is revoked.
- In yours it is left only with what is public, and it can't be undone: not by rotating the token, giving the agent a new role or turning the requirement off either.

## Everything that reaches your organization (owners)

In **Security > Security**, **Tokens and sessions that reach the organization** lists the live tokens, application sessions and CI policies that reach it, from people and agents, with their permissions, the projects of yours in their list, when they were given and when they were used. The name is only seen for the organization's agents and for your own; nothing from other organizations shows. **Remove access** cuts only in yours and can't be undone: in the others it stays the same and whoever gave it is notified by email. What `jig` already had isn't cut per organization: an agent has all its `jig` credentials cut within seconds (with what is left to it, it gets others) and a person's expire by themselves in 5 minutes at most. The account can create another. From a program: `jh accesos tokens <org>` and `jh accesos quitar-token <org> <id>`, `GET /api/v1/orgs/{org}/token-access` and `DELETE …/token-access/{id}`, and through MCP `org_token_access` and `remove_org_token_access`; they require `org.access.review` ticked, and removing is done by a person.

### Approval before getting in

On that same page an owner can **require approval**. From then on, a new access of a member, a collaborator or an agent (a token, an application's authorization, a `jig` or `jh` session, or a CI identity policy) doesn't get into the organization (it keeps what is public) until an owner approves it; owners and whoever issued or approved it are notified by email. What was given before by someone who already had access keeps getting in, and what an owner issues or approves doesn't wait. Rotating a token changes nothing here: the new one gets in if the previous one did (approved or given before), and if it was waiting it keeps waiting, whoever rotates it. Signing in again from a machine creates a new session, which is approved again. Renewing a current CI policy keeps it; reviving an expired one counts as new. Outside the organization and in your own account everything stays the same. To reject it, **Remove access**. Approving is done by a person: on the page, with `jh accesos aprobar-token <org> <id>` or `POST /api/v1/orgs/{org}/token-access/{id}/approve`. Turning the requirement on and off, only on the web.

### Maximum permissions of agents

On the same page an owner can set up to what role agents reach in the organization: **reader** (they read, comment and propose, they don't land changes), **contributor** (they also land) or **maintainer**. It applies to any agent, own or external, whatever role it has, even if its token has permissions ticked or its custom role adds others, and it applies from that moment to credentials that already exist. People don't change. It is set only on the web; `jh accesos tokens` and the API say which one applies.

## Rotating and revoking

Rotating creates another one with the same permissions and projects. It lasts as long as the previous one, never longer: if it was for 7 days, the new one is good for 7. The previous one keeps working for at most 24 hours, so you can change it without cutting anything. If it leaked, don't rotate it: revoke it, which makes it stop working instantly. Deactivating an agent revokes its tokens.

A token can also change **its own** secret, without asking for permission: `jh token rotar` or `POST /api/v1/user/token/rotate`. It is the same token with another string: same permissions, projects and issuer, and it expires when it was going to, so it doesn't serve to extend it. The previous one stops working at that moment, with no grace period: save the new one before going on. It keeps what it had tied to it (automatic rules, SSO authorization) and what brakes it. It isn't available through MCP, on purpose: the secret would end up in the conversation. Code sessions and applications already renew themselves.

**What `jig` already had.** `jig` works with 5-minute credentials. When pausing or deactivating an account, removing someone from an organization, closing all of an account's access, removing or changing what an agent can do, or making a project private, taking it down or sending it to the trash, the ones already handed out are cut off within seconds. Revoking a single token or changing a person's role or permission, allowed networks, requiring two-step verification, spending caps, an agent's schedule and what expires by date can take up to 5 minutes (it will be cut off at once when `jigd` knows how to cut only that). If the installation's `jigd` predates this feature, everything can take those 5 minutes. A project taken into quarantine is also frozen in `jig` until it comes out, without touching the windows another person set.

## A leaked token

If you have in front of you a jighub secret that shouldn't be visible (in code, an issue, a log, a chat), void it by presenting it. It doesn't need to be yours and you don't need to be signed in:

- With `jh`, through a pipe and never as an argument: `jh token revocar-filtrado --servidor <address> < archivo`.
- Through the API: `POST /api/v1/credentials/revoke` with `{"token": "…"}`, without an authorization header.
- Through MCP: the `revoke_leaked_token` tool.

It works for personal and agent tokens (`jh_pat_`, `jh_agt_`), authorizations of applications and machines (`jh_oat_`, `jh_ort_`), SCIM tokens (`jh_scim_`), application secrets (`jh_ocs_`) and invitation links (`jh_inv_`). Single-use codes (`jh_oac_`, `jh_dvc_`) expire on their own in minutes.

It stops working at that moment and can't be undone. The answer is the same whether it was valid or not: it doesn't say whose it is or whether it existed. Whoever answers for it (its holder, the agent's responsible person or, if it belongs to an organization, its owners) gets a security notification. There are 10 attempts per minute and address. If an application's current secret is voided, generate another in its settings.

## If jighub sees one written down

When the secret of a credential that still works appears in a project's code (with [key scanning](/ayuda/claves-filtradas) on) or in an issue, a proposal, a discussion or a comment, whoever answers for it gets a security notification. The credential **isn't voided on its own**.

- [Exposed secrets](/ajustes/hallados) lists those still valid, with a button to void each one: yours, your agents' and those of the organizations you own.
- With `jh`: `jh token hallados` and `jh token anular-hallado <id>`. Through the API: `GET /api/v1/user/leaked-tokens` and `POST /api/v1/user/leaked-tokens/{id}/revoke`. Through MCP: `my_exposed_tokens` and `revoke_exposed_token`. With a token they require `account.sessions`; an organization's (SCIM, applications, links) also require `org.security.read` to be seen and are voided from the web.
- The place is only named if you can read that project.
- jighub stores the secret's hash and where it was seen, never the secret. At most one notification a day per credential goes out.

## Where and when it was used

- Sessions, tokens and authorized applications, yours and your agents': [Settings > Sign-in & security > Sessions](/ajustes/sesiones), `jh sesiones` or `GET /api/v1/user/sessions`.
- Your organizations' SCIM tokens and your applications' client secrets: on each one's page, `jh token usos`, `GET /api/v1/user/credential-uses` or the `my_credential_uses` tool (an organization's require `org.security.read`). The use of an application secret is recorded since this data exists: "no recorded use" doesn't mean it wasn't used before.

## Expiry warning

jighub notifies in [Notifications](/avisos) and by email 7 days before a token expires, and again when it expires. That of a personal token reaches you; that of an agent of yours, you; that of an organization's agent, its owners, the same as SCIM tokens and CI identity policies. It goes out only once: rotating or renewing starts the count again, and revoking closes it. A token that lasts 7 days or less only notifies on expiry, and one of a day or less doesn't notify. The email is turned off in [Notification settings](/ajustes/avisos).

## How much it is used

In [Settings > Machines & keys > Tokens > Usage](/ajustes/tokens/uso) you see, for the last 30 days, how many requests each of your tokens and each application you authorized made, how many were errors, how many the per-minute limit rejected and the 10 most used routes. Each agent's page has its own, for whoever can manage it, and an application's page shows its maker the total of all the people who use it, without saying who.

- It counts the [API](/ayuda/api), `/mcp` (as a separate route) and token exchanges for `jig`. It doesn't count web pages or the package registry.
- Routes come out as patterns, with `{org}` or `{project}` in their place: the full address, the query, the IP and the content aren't stored.
- Figures arrive with up to 30 seconds of delay and are approximate: an abrupt server stop loses the last ones.
- Also through the API: `GET /api/v1/user/usage`, `GET /api/v1/agents/{handle}/usage` and `GET /api/v1/apps/{client}/usage`, with a personal or agent token with `user.read` and no project limit.

## How they are used

- In the [API](/ayuda/api): header `Authorization: Bearer <token>`, never in the address.
- jighub exchanges them for a 5-minute token, signed and bound to the client's key, which is the one `jigd` understands. jighub does that; you don't see it.

Keep it like a password: in a secrets manager or an environment variable, not in a versioned file.

An organization or a project can ask for tokens of fewer days: see [Organization rules](/ayuda/reglas).

Related: [Agents and responsible persons](/ayuda/agentes), [Permissions, roles and visibility](/ayuda/permisos).
