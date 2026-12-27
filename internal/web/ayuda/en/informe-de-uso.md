---
titulo: Installation usage report
resumen: Active and inactive people, and projects and storage of each organization, with CSV and JSON export.
grupo: Cuentas y permisos
orden: 24
---

## What it says

- People: how many there are, how many are active, how many have had no activity for 90 days (or the number you give), how many are deactivated and how many have never signed in.
- Agent accounts.
- Per organization: members, projects, archived projects and storage (code, releases, packages and the rest).

A person's activity is the last thing seen from them or their agents: a session, a token, a passkey, an authorized application (jig, MCP) or a sign-in with a provider. Someone who signed up fewer than that many days ago doesn't count as inactive.

The report carries no email addresses or people's names, only account names. Storage is what jighub can attribute to projects; images and photos paid for by each person are not split by organization.

## How to get it

Only whoever administers the installation.

- On the server: `jighub admin uso`, `jighub admin uso --dias 180 --json` or `jighub admin uso --csv organizaciones > orgs.csv`.
- From the terminal: `jh instalacion uso` and `jh instalacion uso --csv cuentas > cuentas.csv`; with `--json` you get the whole report.
- For agents: the MCP tool `instance_usage`; in the API, `GET /api/v1/instance/usage` (with `format=csv&section=organizations|accounts` for CSV).

Getting it through the API is recorded in the audit log.
