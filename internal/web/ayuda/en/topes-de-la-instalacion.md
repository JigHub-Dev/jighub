---
titulo: Installation caps
resumen: Maximum visibility, private mode and maximum token expiry for the whole installation.
grupo: Empezar
orden: 22
---

Whoever administers the installation can set caps that govern all organizations. None can get around them with their
rules or their settings.

- **Maximum visibility** (`internal` or `private`): nothing is more visible than that. On setting it, projects
  that were more visible are closed; removing the cap afterwards doesn't reopen them. People's and
  organizations' pages ask for a session.
- **Private mode**: without a session or token nothing is seen: not the web, the API, the feeds, the sites or the packages (a
  site is opened by signing in to jighub, which gives a pass to its address; HTTPS is needed); and in jig no project stays public. Signing in, registering with an invitation and health checks go on. The organization's
  pages still say it is public, but nobody sees them without an account. On removing it, what was public becomes public again.
- **Maximum token expiry** (1 to 90 days): like an organization's day cap. A new token can't last longer;
  those already issued with a date are valid until they expire, and permissions that renew themselves (`jig login`, applications) are cut off
  when that many days have passed since it was set.

## How they are changed

Over the terminal, MCP and the API they **can only be tightened**. Loosening or removing a cap is done on the server.

- On the server: `jighub admin topes` shows them; `jighub admin topes visibilidad internal --cerrar`,
  `jighub admin topes privado si` (or `no`) and `jighub admin topes dias-token 30` (`0` removes the cap).
- From the terminal: `jh instalacion topes` and
  `jh instalacion topes poner --visibilidad internal --cerrar --privado --dias-token 30`.
- For agents: the MCP tools `instance_caps` and `set_instance_caps`; in the API, `GET` and `PUT
  /api/v1/instance/caps`.

Over the terminal, MCP and the API only the person who administers the installation can, with a token not limited to projects or
organizations, with `instance.manage`. Each change is recorded in the audit log.
