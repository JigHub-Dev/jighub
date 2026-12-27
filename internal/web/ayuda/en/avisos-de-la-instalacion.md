---
titulo: Installation checks and alerts
resumen: What jighub watches in its own installation, where you see it and how the alert arrives when something fails.
grupo: Empezar
orden: 22
---

For whoever administers the installation. jighub checks itself every minute and alerts only when something stays wrong.

## What it checks

| What | When it alerts |
|---|---|
| Database and jigd | 5 minutes without answering |
| Job queue | 5 minutes stopped, with jobs waiting more than 30, or with a periodic agent pass (stuck agents, expired questions, recurring issues, email, runner tasks, CI) not finished past its deadline, 30 to 60 minutes |
| Discarded jobs | one used up its attempts in the last 24 hours |
| Vulnerability database (OSV) | some ecosystem couldn't be updated for 2 hours; in Administration it shows from the first failure, with its reason |
| Code index | some change couldn't be indexed in the last 24 hours; the rest stays up to date |
| Backup | the last complete one is more than 26 hours old, or the last attempt, the test restore or the off-machine copy failed |
| Space for backups | the backup says it is running out |
| Disk | 80 % full |
| Memory | less than 5 % free for 10 minutes (Linux only) |
| Certificate (jighub's, jigd's and the sites') | it has less than 14 days left, expired or isn't for that name |
| Outgoing email | 3 or more sends in a row failed over 10 minutes |

Each check says **Good**, **Bad** or **No data**. "No data" means it can't be known from the inside (for example, the
certificate when the server can't reach its own address): it never alerts.

## Choosing what alerts and who gets it

By default everything alerts, by email to the administrators (up to three accounts) and through the webhook. Each check is
changed separately: you can take away its email or webhook, choose who in the administration gets its email (up to ten) or
mute it for a while (90 days at most). A muted check goes out on no channel; when the mute ends, if it is still wrong, it
alerts again. The server watchdog (`JIGHUB_ALERT_EMAIL`, installation without Docker) also keeps quiet by email about what
you mute or leave without email here; it always writes to its single address, so it ignores who was chosen, and it always
reports that jighub isn't answering.

- On the web: **Administration**, "Choose what alerts and who gets it".
- In the terminal: `jh instalacion alertas`, and `jh instalacion alertas poner disco --para ana,beto --silenciar 24`.
  `jh instalacion alertas quitar disco` goes back to the default.
- On the server: `jighub admin alertas`, with the same options.
- For agents: `instance_alerts` and `set_instance_alert`; in the API, `GET /api/v1/instance/alerts` and `PUT` or `DELETE
  /api/v1/instance/alerts/{key}`.

Keys: `base`, `jigd`, `cola`, `trabajos`, `vulnerabilidades`, `indice`, `respaldo_atrasado`, `respaldo_fallido`, `respaldo_sitio`, `disco`,
`memoria`, `certificado`, `certificado_jigd`, `certificado_sitios` and `correo`. To see or change them you need to administer the installation and,
with a token, `instance.manage`. Every change is recorded in the audit log.

## Where you see it

In **Administration**, under "Checks". Also with `jh instalacion salud`, with the MCP tool `instance_health` and with
`GET /api/v1/instance/health`. You need to be the person who administers the installation, with an unrestricted token.

## How the alert arrives

- **Email** to the administrators, if the installation has outgoing email.
- **Webhook**, if `JIGHUB_ALERT_WEBHOOK_URL` is set: a `POST` with `text`, `title` and `key`. A Slack or Mattermost channel
  works. It is what remains when email fails. Test it on the server with `jighub admin comprobar --webhook`.

A problem alerts once and, while it stays the same, once a week. When it is fixed, another alert says it is fine again
(except for outgoing email, discarded jobs and unindexed changes). If it is fixed and comes back, it alerts again after a day
(an hour for jigd and the queue). Alerts carry no personal data and no project names.

jighub can't tell you that it is down itself. Watch `/salud` from another machine, or set `JIGHUB_HEARTBEAT_URL` to the
address of a heartbeat monitor (healthchecks.io and the like): jighub requests it every minute and, if the requests stop
arriving, the monitor alerts you.
