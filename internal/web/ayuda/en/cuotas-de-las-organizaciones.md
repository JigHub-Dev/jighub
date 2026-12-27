---
titulo: Organization quotas
resumen: How much each organization can use in the cloud, and how to set an exception over what its plan gives.
grupo: Empezar
orden: 23
---

In the cloud each organization has a plan and each plan a limit per resource. In a single-company installation there are no
plans: none of this limits anything.

## What is limited

| Resource | What counts |
|---|---|
| `members` | People in the organization and pending invitations |
| `projects` | Projects, also those being created |
| `agents` | Agents that are members |
| `tokens_per_user` | Live tokens of a single account |
| `storage_mb` | MB of code, history, attachments and packages, added up per owner |
| `audit_days` | How many days of audit log can be consulted (nothing is deleted) |
| `runs_month` | Task runs created in the calendar month (UTC) |

What doesn't fit is rejected with a message that says which limit it is, how much is used and how to raise it; the API answers 402
`quota_exceeded`. Lowering a limit below what's used deletes nothing: it only stops what's new.

Runs count when created, whether a person, an agent or the task itself launches them, even if later canceled or deleted.
With no quota left, what's launched by hand is rejected and the automatic ones don't start; there is quota again on the 1st of the month (UTC).

## Exceptions per organization

Whoever administers the installation can set for an organization a limit different from its plan's, or none. The exception
wins over the plan, stays even if the plan changes and is recorded in the organization's audit log.

- On the web: in the organization, **Plan & deletion > Plan and billing**, "Manual limits".
- On the server: `jighub admin cuotas` lists the exceptions; `jighub admin cuotas <org>` shows the sheet;
  `jighub admin cuotas <org> fijar projects 40 --nota "piloto"`, `… quitar projects` and `… plan equipo`.
- From the terminal: `jh instalacion cuotas <org>`, `jh instalacion cuotas poner <org> runs_month ilimitado`,
  `jh instalacion cuotas quitar <org> runs_month` and `jh instalacion cuotas plan <org> equipo`.
- In the API: `GET /api/v1/instance/organizations/{org}/quotas`, `PUT` and `DELETE …/quotas/{resource}` and
  `PUT /api/v1/instance/organizations/{org}/plan`.
- For agents: the MCP tools `instance_quotas`, `set_instance_quota` (`limit`, `unlimited` or `remove`) and
  `set_instance_org_plan`.

Over the terminal and the API only the person who administers the installation can do it, with a token not limited to projects or
organizations, with `instance.manage`.

The organization sees its plan, its usage and its limits under **Plan & deletion > Plan and billing** and in `GET /api/v1/orgs/{org}`.
