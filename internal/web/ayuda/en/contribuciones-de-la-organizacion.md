---
titulo: Your organization's contributions
resumen: How much each member and each agent did in a period, by project and with a CSV download.
grupo: Cuentas y permisos
orden: 25
---

## Where it is

In the organization, **Sign-in & security > Audit log**, the **Contributions** link (`/orgs/{org}/contribuciones`). You choose the period (7, 30 or 90 days, or two dates) and, if needed, a project.

The organization's owners and whoever handles security see it, the same as the [audit log](/ayuda/seguridad-de-organizacion).

## What is counted

For each member and each agent, in the organization's projects that you can read:

- **Changes** on the main trunk that are still on it. Reverted ones are listed separately and do not add up.
- **Proposals** opened and merged.
- **Reviews** of changes and proposals.
- **Issues** opened and those closed by hand. One closed by a change already counts as a change.
- **Comments**. Those hidden by moderation and deleted ones do not count.
- **Runs** of tasks and checks they recorded.
- **Tokens** the account said it spent. Recording them is voluntary, so a zero does not mean it spent nothing.

A change counts for an account when jighub knows whose it is (see [authorship](/ayuda/autoria)).

Accounts are listed in alphabetical order, people first. It is not a ranking, and the figures by themselves do not measure what anyone's work is worth.

## What does not show

- Nothing from outside the organization: neither what a member does in others, nor what is theirs in their own projects.
- Nobody who is not part of it: outside collaborators, people passing by to open an issue and those who already left.
- A member's agents that have done nothing in the organization.

## From the terminal, the API and an agent

- `jh organizacion contribuciones acme --dias 30`, with `--desde`, `--hasta` and `--proyecto`.
- `jh organizacion contribuciones acme --csv > contribuciones.csv`: one row per account and project.
- API: `GET /api/v1/orgs/{org}/contributions` (`days`, `since`, `until`, `project`, `format=csv`).
- MCP: `org_contributions`.

A token or an agent needs the **`org.audit.read`** permission checked and must not be limited to a list of projects. Private projects also require being able to read them (`project.read`).
