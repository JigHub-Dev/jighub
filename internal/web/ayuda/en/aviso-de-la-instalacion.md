---
titulo: Installation notice
resumen: The short text that the administrator puts at the top of every page, with a start and an end.
grupo: Empezar
orden: 21
---

Whoever administers the installation can put a notice at the top of every page: a maintenance window, an outage, some news. Anyone sees it, even without signing in, even if the installation is private.

You can close it with the button on the right. It stays closed in that browser; if another one is published, or the same one again, it shows up again.

## If you administer the installation

In **Administration, Notice** you write the text, when it ends and, if you like, when it starts and which incident it is about. Times are UTC.

- There is at most one notice: publishing another replaces it.
- The text is plain, on one line and at most 300 characters.
- The incident only adds a link to the [status page](/ayuda/estado-del-servicio), and only while that page is published.
- Every change is recorded in the audit log.

- From the terminal: `jh instalacion aviso` shows it, `jh instalacion aviso --texto "Maintenance on Friday" --horas 48`
  publishes it (24 hours if you do not say how many; with `--desde` and `--hasta` you schedule it) and `jh instalacion aviso --quitar` withdraws it.
- For agents: the MCP tools `instance_announcement` and `set_instance_announcement`; in the API, `GET`, `PUT` and
  `DELETE /api/v1/instance/announcement`.

Publishing and removing from the terminal, MCP or the API is only for the person who administers the installation, with a token not limited
to projects or organizations and with `instance.manage`. Anyone who has signed in can read the notice that is showing.

With the installation in read-only mode it cannot be changed from the web, the terminal or the API. From the server, `jighub admin aviso poner --horas 2 "…"` publishes it from that moment (24 hours if you do not say how many) and `jighub admin aviso quitar` withdraws it.

## Maintenance (read-only)

To update or restore, the administrator can leave the whole installation in read-only mode. Everything can still be viewed and signing in
works, but nothing that writes is served: the web, the API, `jh`, MCP, SCIM and the package registries answer with
the notice you set, and jig gets no permission to land changes (tokens already issued stay valid for at most 5 more minutes).
Background jobs carry on.

- On the server: `jighub admin mantenimiento activar "Volvemos a las 9"`, `jighub admin mantenimiento quitar` and, with nothing else,
  how it is now.
- From the terminal: `jh instalacion mantenimiento`, `jh instalacion mantenimiento activar --aviso "Volvemos a las 9"` and
  `jh instalacion mantenimiento quitar`.
- For agents: the MCP tools `instance_maintenance` and `set_instance_maintenance`; in the API,
  `GET`, `PUT` and `DELETE /api/v1/instance/maintenance`.

From the terminal, MCP and the API only the person who administers the installation can do it, with a token not limited to projects or
organizations, with `instance.manage`.
