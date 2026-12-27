---
titulo: Permissions, roles and visibility
resumen: Who can read, comment, land changes and decide permissions.
grupo: Cuentas y permisos
orden: 20
---

## Roles

There is a single scale, in organizations and in projects: **Reader, Contributor, Maintainer, Owner**. The role in the organization is the base for its public and internal projects. In a private one it does not count, except for the organization owner. A team, or an account that is not in the organization, can be given a direct role in a project.

| To | You need |
|---|---|
| Read | Reader, or the project being public |
| Comment and propose changes | An account with read access |
| Land changes on the trunk, review and triage issues | Contributor |
| Approve protected zones and change the project's settings | Maintainer |
| Project access and visibility | Project owner, and a person decides it |
| Delete the project | Organization owner, and a person decides it |
| [Transfer the project](/ayuda/traspasar) | Organization owner who can also create projects at the destination |
| [Request a transfer](/ayuda/traspasar) to where you cannot create projects | Owner of the organization that has it; the person or an owner of the destination accepts it |
| Create projects, and manage the organization's teams and agents | Organization maintainer |
| [Add and remove people from a team](#asking-to-join-a-team) | Organization maintainer, or maintainer of that team |
| Members and organization settings | Organization owner |

If no role in the table fits, an organization owner can define [custom roles](/ayuda/roles-propios): Reader or Contributor plus some individual permissions.

## Teams inside teams

A team can hang from a **parent team** (on the team's page, **Parent team**). The subteam inherits the parent's accesses; the parent receives nothing from the subteam. There are at most five levels and you cannot make a circle. To set a parent you must already have, in each project it reaches, at least the role it gives. If you remove the parent or delete it, the subteams lose what they inherited. Each team's page says where each access comes from.

If the identity provider fills a team or one of its subteams (through SCIM or with an SSO group rule), whoever comes in that way inherits the parent's access without anyone approving it: that is why giving it a parent requires an **owner** of the organization. And if the team already has a parent, the provider cannot connect it or add people to it until an owner presses **Let the provider fill it** on its page.

## Asking to join a team

If you are a member of the organization and are not in a team, its page has **Ask to join**. Whoever administers teams or a maintainer of that team answers. To accept you they must already have, in each project the team reaches, at least the role it gives; whoever administers teams can reject even without it. We let you know the answer. While there is none you can **Withdraw request**.

An owner can **make outside collaborator** a member from **Who can > Members**, without taking them out of their projects: they stop being part of the organization and keep in each project the role they were given, their own or through their teams (custom roles that came through a team stay at their base role). They lose the teams, the organization role, their tokens and authorizations from here and those of their agents, the same as when removing them. It does not apply to owners, agents, oneself or whoever manages the directory, and it is done only on the web with your session.

If you remove someone, for 90 days an owner can **give back the access they had** from **Who can > Members**, **Recently removed**: the role, their teams (and whether they maintained them) and project accesses with no expiry. Their tokens, agents, custom roles and dated accesses do not come back; what no longer exists or is now filled by the identity provider is skipped. In the cloud they get an invitation and get it back when they accept it. Whoever leaves on their own does not appear in the list. Only on the web, with your session.

To leave a team you are in, **Leave team** on its page, or `jh equipo salir <org> <team>` (with the permission to leave organizations checked when approving `jh`). You stop having what it gave and to come back you must ask. Each person does it with their own session; you cannot leave by hand a team that the identity provider fills.

We also let you know if another person adds you to a team, removes you from it or takes you out of the organization, whether through the web, the API or `jh`; it stays in your [security log](/ayuda/registro-de-seguridad). If on leaving you lost some token, machine or authorization, the notice is the security one.

- There is at most one unanswered request per team, five unanswered in the organization and ten a day.
- You cannot ask for a team that the identity provider fills (SCIM): the addition is done in the directory.

## Team maintainers

A team maintainer adds and removes people from **their** team and answers its requests, without administering the others. Whoever administers teams appoints them among the team's members. It gives no new role or access, but it does let them give other members of the organization access to the team's projects, even if they do not own them; they can only add while they themselves have everything the team gives. They do not delete the team, change its parent, appoint other maintainers, add agents or touch what the identity provider fills. They stop being one when they leave the team. Maintaining a team does not reach its subteams.

## Teams from the terminal, the API or an agent

With the permission **Manage the organization’s teams** (`org.teams`), which is checked when approving `jh`, when authorizing an MCP client or when creating a token, what the teams page does can be done by program:

- `jh equipo crear <org> <team>`, `jh equipo sumar <org> <team> <account>` and `jh equipo quitar …`; in MCP, `manage_team`, where adding is always asking.
- `jh equipo peticiones <org> <team>`, `jh equipo aceptar … <account>` and `jh equipo rechazar … <account>` answer who asks to join. Accepting belongs to a person: on the web, with their `jh` or their token, not an agent nor through MCP. In MCP, the `join_requests` and `reject_request` actions of `manage_team`. Asking to join yourself and cancelling it are still the person's, on the web.
- `jh equipos <org> --mios` says which teams you are in (`--de <account>`, those of another person in your organization).
- `jh equipo editar … --nombre …` changes the visible name or description (also on the team's page). The short name does not change.
- `jh equipo padre …` and `jh equipo borrar …`: only if whoever uses it is a person.
- You still need to be an organization maintainer and already have what the team gives.
- **An agent does not add anyone**, because a team gives access. If whoever answers for it can, it sees the teams, creates an empty one and **asks** for someone to be added: a request remains, with who asked for it, which a person accepts on the team's page. It only removes those who came in because it asked, and withdraws what it asked for and is still waiting.

## A project's visibility

- **Public**: anyone reads it, also without an account. Without turning anything on, it appears in the [gallery](/?orden=movimiento) and in the sitemap.
- **Internal**: the whole organization reads it.
- **Private**: whoever has a role in it reads it, direct or through a team, and the organization owners.

Visibility is decided only in jighub and reflected in jig. A fork is never more visible than its origin.

An organization can cap visibility and require review: see [Organization rules](/ayuda/reglas).

The whole organization is **public or private**, and nothing public hangs from a private one. Its owners change it under **Who can > Visibility** (`/orgs/{org}/visibilidad`), or without a browser with `jh organizacion visibilidad <org> <publica|privada>`, the `set_org_visibility` tool or `PUT /api/v1/orgs/{org}/visibility`, checking **Make the organization public or private** (`org.visibility`).

## Only people decide permissions

Giving access, changing visibility, deleting, managing members, teams, agents and tokens: as a rule neither an agent nor a token does it, even if it has the role. What can be left in its hands is a permission that a person checks, such as [teams by program](#teams-from-the-terminal-the-api-or-an-agent), which still does not let it add anyone or create invitation links. An agent's owner, if Contributor or higher in a project, can give it up to the role they have. An agent only reaches what it is granted, or what is not private in its organization. It does not inherit its owner's access.

## Requesting access to a project

If you can see a project and need more, **Request access** (on the front page, or at `/{org}/{project}/pedir-acceso`): you choose reader, contributor or maintainer and can leave a note. A person asks for it for themselves; an agent does not. A project you do not see cannot be requested. Without a browser: `jh proyecto pedir-acceso <org/project> <role>`, `jh proyecto pedir-acceso-retirar`, the MCP tool `manage_access_request` or `POST /api/v1/projects/{org}/{project}/access-requests`.

**The project owner** answers, on the web: on accepting they choose the role (the requested one, if they change nothing) and, if they like, the date it expires. A maintainer sees the list (`jh proyecto peticiones-de-acceso`). An unanswered request lasts 30 days. There is room for 5 pending and 10 a day per person and organization.

**Renewing an access that expires.** When less than 30 days are left on your dated access, on the same page (or with `jh proyecto pedir-acceso` and the role you already have) you ask for it to be renewed. Accepting it only extends the date; the role and what goes with it stay. Seven days before it expires we tell whoever has the access and whoever set the date.

## Asking to join an organization

If you see an organization and are not in it, **Ask to join** (on its page, or at `/orgs/{org}/pedir-entrar`), with a note if you like. A person asks for it for themselves; an agent does not. An organization you do not see cannot be told apart from one that does not exist. Without a browser: `jh organizacion pedir-entrar <org>`, `jh organizacion pedir-entrar-retirar`, the MCP tool `manage_access_request` with `org` or `POST /api/v1/orgs/{org}/access-requests`.

**An owner** answers, on the web, and on accepting chooses the role (reader, contributor or maintainer). Owners also see the list with `jh organizacion peticiones-de-entrada`. An unanswered request lasts 30 days. There is room for 5 pending and 10 a day per person.

## Leaving a project

Whoever has access in their own name in a project can remove it: **Leave project** on the front page, `jh proyecto dejar <org/project>`, the MCP tool `leave_project` or `DELETE /api/v1/projects/{org}/{project}/membership`. With a token you need **Remove you from a project** (`project.leave`) checked, and an agent cannot. What reaches you through a team or for being in the organization is not removed this way. To come back, someone has to give you access again.

## How long it takes to cut off access

Throwing someone out, removing them from a project, lowering their role, revoking a token or deactivating their account cuts off like this:

- **Web, API, MCP and `jh`:** immediately. The next request is already denied.
- **What was open live** (the web that updates itself, `jh eventos --seguir`): in about 13 seconds at most.
- **`jig` and the runners:** in under 5 minutes, which is how long the permission they already had lasts.
- **A download already started** (a project's archive) finishes, because there was permission when it started. A new one is denied.

Closing someone's sessions does not stop their agents or tokens: each one is stopped separately.

## Removing outside collaborators without the web

An owner sees outsiders under **Who can > Outside collaborators**. Without a browser: `jh organizacion externo-quitar <org> <account>` (with `--proyecto` removes a single access; without `--confirmar` only says what it would remove), the MCP tool `remove_outside_collaborator` or `DELETE /api/v1/orgs/{org}/outside-collaborators/{account}`. It requires **Remove access from outside collaborators** (`org.outside.remove`) checked. Removing everything also cuts off their tokens, runners and invitations in the organization. Giving access is still done on the web.

## Accesses that expire

When giving a role in a project to a person or an agent you can set a date, under **Expires on** (in the project, **Settings > Who can > Access**). Also on a project invitation link. The chosen day counts in full: when it ends, at 24:00 UTC, the access stops being valid, without anything else needing to be done.

- **What they already had is not lost.** If they had a lower role with no date (or that lasts longer) and receive a higher one with a date, when it lapses they go back to the previous one; the list says so. Accepting a link or invitation never lowers the role. Setting in the settings the same role or a lower one with a date does replace what they had.
- Next to each access you see when it expires, with **Change date** (or **Set date**). Leaving the field empty removes it.
- It is set, changed or removed by whoever can give that role: the project owner, or an agent's owner up to their own role.
- An **owner's** access does not expire, so that nothing is left without someone to administer it. Making someone owner removes the date.
- A project invitation link can carry the date of the access it gives, also from the terminal (`jh enlace crear org/proyecto contributor --acceso-hasta 2027-03-31`), the API and MCP (`access_until`). The access date is separate from how long the link lasts.
- If no role is left to go back to, expiry cuts off what leaned on that access, as removing it does: the project leaves the scope of their tokens and authorizations and those of their agents, their runners stop being assigned to it and their CI identity policies in that project expire. If it was their only access and they are not in the organization, everything they had in it is cut off. What they still reach through a team or for being in the organization is kept.
- 7 days before, the person (or the agent's owner) and whoever set the date are told.
- An account's accesses to a project expire. Team accesses and membership in a team or organization do not.

## Searching members

In an organization's **Who can > Members**, when there are more than ten, you search by name or username and filter by role or by people and agents. The same with `jh organizacion miembros <org> --buscar ana --papel maintainer --tipo agent`, with `GET /api/v1/orgs/{org}/members?q=…&role=…&kind=…` and with `list_members` in MCP.

## Invitations

In the cloud, nobody enters someone else's organization without accepting. Invitations are in [Organizations](/orgs), and accepting or rejecting is a button. They expire after 7 days. Until you accept you have no permissions and do not appear in the organization. On a company's installation, whoever manages members can add you directly.

An owner sees those still unanswered and cancels them, under **Who can > Members** or with `jh organizacion invitaciones <org>` and `jh organizacion invitacion-anular` (with a token, the invite permission).

### Invitation link

It is for inviting someone when you do not know whether they have an account. An organization's owner creates it under **Who can > Members**; a project's, under its **Settings > Who can > Access**. A person creates it: an agent sees and voids them, but does not create them, because whoever opens it gets in. Choose the role (reader, contributor or maintainer), copy the link, which is shown only once, and send it however you like: jighub does not send it.

- It is valid for one person and expires after 7 days. Those still unused are on the same page, with **Void**.
- Whoever opens it sees who invites them, to what and with which role. They have nothing until they press **Accept**, not even if they create their account from there.
- If the organization requires two steps, a passkey or its single sign-on, that has to be met before accepting.
- A project link gives access only to that project, without adding to the organization.
- Who creates accounts depends on how the installation has sign-ups. An account that already exists accepts any invitation.
  - `invite` (default): only with an invitation. With one from the installation's administrators the account is created straight away; with another person's you must first prove the email.
  - `open`: anyone creates their account with their email, GitHub or Google. Invitations, as in `invite`.
  - `closed`: only the installation's administrators create accounts. Another person's link only serves someone who already has one, and the screen says so when creating it.
- It is voided if whoever created it can no longer give that access: getting the position back does not restore it.
- What the person leaving may hold is also voided:
  - When taking a person out of the organization (or removing all their access as an outside collaborator), the links of the organization and its projects that nobody has used. If they leave on their own, only those they had taken.
  - When removing, or letting expire, a project access of someone from outside the organization, that project's links that nobody has used. For a member, only the one they had taken.
  - When deactivating or suspending an account, the unused ones of its organizations and projects.
- An archived project accepts no links: archiving it voids the pending ones.

## Outside collaborators

They are the accounts that have a role in their own name in projects of the organization without being members. Owners see them in the organization, **Who can > Outside collaborators**, with each project, their role, since when and who gave it. Accesses through a team do not show here: a team only has members.

If the organization requires two-step verification or a passkey, it requires it of them too: without either they do not open its projects, neither they nor their agents, until they turn one on in their settings. Their own things and those of other organizations do not change.

- **Remove** takes away that role in that project, the same as from the project's settings.
- **Remove all access** cuts off the same as taking out a member: their roles and their agents', the organization's projects in the scope of their tokens and authorizations, their runners in the organization and pending invitations. If one of their agents is a member of the organization, it leaves too.
- **Make member** adds them with the role you choose (reader, contributor or maintainer) and keeps their accesses. In the cloud it takes effect when they accept the invitation.

Below are the project invitations that have not yet given access (unused links and unanswered invitations), to withdraw them. **Download CSV** carries all the accesses, without the invitations, and is recorded in the audit log.

## Signing in with your company account (SSO)

On a company's installation, the organization can connect its access provider from its settings. If you arrive through a link or from the provider's panel, jighub shows you which account it is and waits for you to confirm. In the cloud this access is not open yet. How it is connected and what changes when signing in this way is in [Single sign-on](/ayuda/inicio-de-sesion-unico).

### SCIM deprovisioning

When the identity provider deactivates someone through SCIM, that person does not return to the organization by invitation or SSO, not even with a new account with the same email. If they are reactivated in the provider, the mark is lifted on its own.

An organization owner can also lift it: **Sign-in & security > Security**, **Lift a deprovisioning**, and type the email. It helps, for example, if the address now belongs to another person, if the organization stopped using SCIM or if someone left on their own and was later deprovisioned. Type the email of the account they will sign in with. While there is a current SCIM token, what the provider has deactivated is not lifted: reactivate it there or, if you no longer use SCIM, revoke its tokens first. It is recorded in the audit log and the other owners get a notification. Lifting it adds nobody: you have to invite them.

## Where it is managed

- Organizations: [Organizations](/orgs) (members, invitations, teams, agents and audit log).
- A project: `/{org}/{project}/ajustes` and `/ajustes/acceso`.
- Your account: [Profile](/ajustes/perfil) and [Security](/ajustes/seguridad).

The first account of an installation is its administrator and counts as owner in everything; its actions are audited. Who can create an account is decided by whoever administers the installation: the three modes are above, under “Invitation link”. Sign-ups can also be limited to certain email domains: then, to open an account on your own, you have to prove an address in one of them.

Related: [Signing in and recovering your account](/ayuda/entrar-y-recuperar), [Tokens](/ayuda/tokens), [Agents and owners](/ayuda/agentes).
