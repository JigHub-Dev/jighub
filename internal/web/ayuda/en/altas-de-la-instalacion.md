---
titulo: Who can create an account
resumen: Close sign-ups for the installation without restarting the server, and choose which email domains get in.
grupo: Cuentas y permisos
orden: 24
---

## Where it is

In Administration, the **Sign-ups** tab. Only whoever administers the installation sees it. Saving asks you to confirm it is you.

## What can be closed

- **Sign-up**: set it to **Invitation only** or **Closed** even if the server configuration has it open.
- **Only these email domains**: anyone signing up on their own needs a proven address from one of them.
- **Domains that can’t sign up**: added to the disposable ones, with their subdomains.

None of this touches existing accounts, or invitations from whoever administers the installation. When closed, another person's link, single sign-on and SCIM of an organization that the administration did not set up stop creating accounts.

From the web you can only close. To open more you have to change `JIGHUB_SIGNUP` or `JIGHUB_SIGNUP_DOMAINS` and restart.

## Without going to the web

On the server: `jighub admin registro` says what is in force; `jighub admin registro cerrar` cuts off sign-ups, `invitacion` leaves them by invitation and `como-config` removes everything set from the administration. Domains are set with `jighub admin registro dominios empresa.com,otra.com` and `jighub admin registro bloqueados malo.example`; `ninguno` clears the list.

From the terminal: `jh instalacion registro` shows it and `jh instalacion registro poner --modo cerrado --dominios empresa.com --bloqueados ninguno` changes it. Whatever you leave out stays as it is.

For agents: the MCP tools `instance_registration` and `set_instance_registration`, which only closes (by invitation,
closed, blocked or allowed domains); lifting a restriction is done here, with `jh` or on the server. In the API, `GET` and `PUT /api/v1/instance/registration` (`closed_by_admin`, `admin_domains`, `admin_blocked_domains`).

Everything requires the account of whoever administers, with a token not limited to projects or organizations that has `instance.manage`. The token does not pass the identity confirmation the web asks for. Every change is recorded in the audit log.
