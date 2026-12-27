---
titulo: First steps of a new installation
resumen: What's worth configuring when installing jighub and what happens if it's missing.
grupo: Empezar
orden: 20
---

## Where it is

In Administration, "Getting started" tab. Only whoever administers the installation sees it. Each item is checked off by itself, from the installation's configuration and data. It queries no outside services.

## The items

| Item | Where it's fixed |
| --- | --- |
| Public address with TLS | `JIGHUB_BASE_URL` with `https://`, and `JIGHUB_DEV` off |
| Passkey or second factor on your account | Settings > Sign-in & security > Security |
| Outgoing mail | `JIGHUB_SMTP_ADDR` and `JIGHUB_SMTP_FROM` |
| Backups | `JIGHUB_BACKUP_STATUS_DIR`, the folder where the backup leaves the time of the last one that finished well. The state is seen in Administration, Backups |
| Connection to jigd | `JIGHUB_JIGD_SOCKET` or `JIGHUB_JIGD_URL` |
| First project | Create project |
| Invite someone else | The organization's members |

After changing a variable you have to restart jighub.

In the cloud the TLS address, the first project and the invitations don't appear.

To merge someone else's proposal, jig has to let jighub record who wrote it (`act_as`). With `JIGHUB_JIGD_URL` (compose, Helm, Coolify) it already goes in every token and there is nothing to configure. With `JIGHUB_JIGD_SOCKET` you have to add the system user that runs jighub to jigd's `jigd.toml` and restart jigd:

```toml
[delegates]
allow = ["usuario-de-jighub"]
```

## What is really deleted

By default (`JIGHUB_PURGA=contar`) nothing is permanently removed: what would be removed is counted. If something that had been removed comes back on startup after restoring a backup, it isn't deleted: it is set aside (the account can't get in, the image isn't served, a project with removed texts stays closed) and the administrators are warned, who decide under "Restored deletions". With `JIGHUB_PURGA=borrar`, comments deleted by whoever wrote them are removed after 30 days.

## Hiding the notice

While something is missing, the Administration panel says so. The notice can be hidden in this browser; the tab stays there and from it you can show it again.

The same list comes out with `jh instalacion pasos`, with the MCP tool `instance_setup` or at `GET /api/v1/instance/setup`.

## Backups, unfinished writes and notifications

All this is for whoever administers their own installation.

- **Backups**: in [Administration, Backups](/admin/respaldos) you see the last complete backup, how much it takes, whether it was verified and the last good test restore. Where the installation allows it, **Request one now** orders one without waiting for its time. The same with `jh instalacion respaldos [pedir]`, the MCP tools `instance_backups` and `request_instance_backup` or `GET` and `POST /api/v1/instance/backups`.
- **Unfinished projects**: [Administration, Imports](/admin/importaciones) lists what the creation of a project from a template that didn't finish left in `jig`, and which still counts against the quota of whoever requested it. **Remove record** deletes nothing in `jig`. The same with `jh instalacion importaciones [olvidar <id>]`, `instance_import_leftovers` and `forget_import_leftover` or `/api/v1/instance/import-leftovers`.
- **Email when something fails**: with email configured, jighub writes to the administrators if the backup fails or is late, if the disk reaches 80% or if there are discarded background jobs. On a server with `JIGHUB_ALERT_EMAIL` the server's watchdog warns instead.
- **New version notice**: off by default. It's turned on with `JIGHUB_UPDATE_CHECK_URL`; jighub asks at most once a day, without sending installation data, and says so on the Administration front page.
