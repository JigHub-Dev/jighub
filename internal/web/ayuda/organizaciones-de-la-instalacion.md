---
titulo: Organizaciones de la instalación
resumen: Ver quién dirige cada una, dar con las que se quedaron sin dueño y cuánto ocupan.
grupo: Cuentas y permisos
orden: 25
---

## Dónde está

En Administración, pestaña «Organizaciones». Solo la ve quien administra la instalación.

## Sin dueño activo

Marca «Sin dueño activo» para ver las organizaciones que no dirige nadie: sus dueños se desactivaron o no los tienen. Una cuenta desactivada no cuenta como dueña. Para arreglarlo, abre la organización (con el rol de administración cuentas como dueño) y nombra a otra persona.

## Espacio

La ficha de cada organización dice cuánto ocupa y cuál es su tope. En un plan base sin tope puesto a mano, lo de la organización cuenta en el espacio de quien la creó; la ficha lleva a su página de espacio, donde se sube.

## Por programa

`jh instalacion organizaciones --sin-dueno`, la herramienta MCP `instance_organizations` o `GET /api/v1/instance/organizations?ownerless=true`. Son de solo lectura y piden la cuenta de quien administra la instalación, con un token sin recortar.
