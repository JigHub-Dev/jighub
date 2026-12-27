---
titulo: The installation's organizations
resumen: See who runs each one, find those left without an owner and how much space they take.
grupo: Cuentas y permisos
orden: 25
---

## Where it is

In Administration, the **Organizations** tab. Only whoever administers the installation sees it.

## No active owner

Check **No active owner** to see the organizations that nobody runs: their owners were deactivated, or they have none. A deactivated account does not count as an owner. To fix it, open the organization (with the administration role you count as an owner) and name another person.

## Storage

Each organization's page says how much it takes up and what its cap is. On a base plan with no cap set by hand, what belongs to the organization counts against the space of whoever created it; the page links to their storage page, where it can be raised.

## From a program

`jh instalacion organizaciones --sin-dueno`, the MCP tool `instance_organizations` or `GET /api/v1/instance/organizations?ownerless=true`. They are read-only and require the account of whoever administers the installation, with a token that is not restricted.
