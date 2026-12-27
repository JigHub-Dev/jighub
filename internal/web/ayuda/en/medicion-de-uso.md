---
titulo: Usage metering for billing
resumen: How much each organization used in a month, with CSV or JSON export. It charges nothing.
grupo: Empezar
orden: 24
---

## What is measured

For each organization, per calendar month in UTC:

- **Plan**: the one it had in the last snapshot of the month.
- **Members, agents and projects**: the maximum of the daily snapshots. Members are people; invitations not yet accepted do not count.
- **Storage**: the maximum and the average of the daily snapshots, with the same figures as `jighub admin uso`.
- **Task runs**: counted one by one. Deleting a run does not take it off.
- **Days measured**: how many snapshots there are that month. If the server was off for a whole day, that day is missing.

jighub takes one snapshot a day of each organization. It sends nothing to any payment provider and creates no invoices: the file is for whoever does the billing.

## How to get it

On the server: `jighub admin medicion --mes 2027-01` shows it; with `--csv` or `--json` you get the file.

From the terminal: `jh instalacion medicion --mes 2027-01`, or `jh instalacion medicion --mes 2027-01 --csv si > enero.csv`.

In the API: `GET /api/v1/instance/metering?month=2027-01`, with `format=csv` for the file. It requires the account of whoever administers the installation, with a token that is not limited to projects or organizations. Every query is recorded in the audit log.

For agents: the MCP tool `instance_metering` (`month`, YYYY-MM).

Without a month it shows the current one, which may still change.

## Before deleting an organization

Its metering is deleted with it. If you have to bill it for the month, export the file first.
