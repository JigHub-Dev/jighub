---
titulo: Who can do what
resumen: The report of where each person's and agent's permission comes from, to view and download.
grupo: Cuentas y permisos
orden: 22
---

## What it shows

One row per account and place (the organization or a project), with **today's role** and **where it comes from**:

- Organization membership, and whether the directory (SCIM) manages it.
- A role given in the project, who gave it and, if temporary, until when and which role it goes back to.
- Team. If a parent team holds the role, it says through which subteam it arrives.
- The organization's custom role, with what it adds to the base role.
- If they came in with an invitation link, the day.
- Installation administration.
- Duties (security, billing), with what they add to the role.
- For an agent, the highest role the organization allows its agents: today's role already comes capped.
- For an agent, who answers for it, and whether that caps its role.

Today's role is the same one jighub uses to let requests through. If an account has a role granted and today it can't get in (for example, it is deactivated or lacks the second step the organization asks for), the row says so.

## Who sees it

| Report | Who | Where |
|---|---|---|
| The whole organization, filterable by project or account | Its owners and whoever holds the security duty | Organization > Who can > **Who can do what** |
| One project | Whoever owns the project | Settings > Who can > Advanced > **Who can do what** |
| Yours, or an agent of yours | You | Settings > Machines & keys > Advanced > **My access** |

**My access** shows only what you can open from that session; the rest is counted without naming it.

## What doesn't give access yet, and credentials

Listed separately are unused invitation links and unanswered invitations, and the credentials the organization administers: tokens and sessions of its agents, CI policies, installed applications, runners and SCIM tokens, with their last use if recorded.

If the organization requires approving access, the tokens, sessions and CI policies still waiting are marked "Waiting for approval": they exist, but can't get into the organization until an owner approves them.

A credential adds no permissions: it can do at most what its holder can. **People's personal tokens don't appear** in the organization's report: they are theirs.

In a public project, besides the accounts in the report anyone can read it; nobody is listed for that.

## Downloading

**Download CSV** and **Download JSON** buttons. The CSV has one line for each source of each permission. Downloading the report of an organization or a project is recorded in the organization's audit log.

## From the terminal, the API and an agent

- `jh accesos organizacion acme`, with `--proyecto`, `--cuenta` or `--csv`.
- `jh accesos proyecto acme/tienda`.
- `jh accesos mios`, with `--agente` for one of yours.
- API: `GET /api/v1/orgs/{org}/access-report`, `GET /api/v1/projects/{org}/{project}/access-report` and `GET /api/v1/user/access-report`.
- MCP: `access_report`.

A token or an agent only sees the report of an organization or project if the person selected that permission for it (`org.access.read`, `project.access.read`) and can see it themselves.
