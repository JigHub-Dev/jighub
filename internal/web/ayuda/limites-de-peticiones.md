---
titulo: Límites de peticiones de la instalación
resumen: Cuántas peticiones por minuto se admiten en la web, la API y MCP, y cómo cambiarlo sin reiniciar.
grupo: Cuentas y permisos
orden: 24
---

## Qué límites hay

Todos son por minuto. Pasado uno, la respuesta es 429 con la cabecera `Retry-After`, que dice cuántos segundos esperar.

| Clave | Qué cuenta | Sin cambiar nada |
| --- | --- | --- |
| `web` | Todo lo dinámico desde una misma dirección: web, API, MCP y paquetes | 600 |
| `token` | Una persona, sumando sus tokens y los de sus agentes (API y MCP) | 600 |
| `anonymous` | La API sin token, por dirección | 60 |
| `org_agents` | Los agentes de cada organización, entre todos; cada uno, como mucho la mitad | Lo de `JIGHUB_ORG_AGENTS_PER_MINUTE` |
| `org` | La API de una organización, sumando los tokens de sus miembros | En la nube, `JIGHUB_API_ORG_PER_MINUTE`; si no, sin tope |
| `mcp` | Un tope propio de `/mcp`, además del cupo del token | Sin tope |

jighub no sirve git por HTTP: traer y enviar código va por jig, que tiene sus propios límites.

## Cambiarlos

Solo quien administra la instalación. El cambio rige sin reiniciar, en unos 10 segundos.

- En el servidor: `jighub admin limites` enseña la tabla; `jighub admin limites poner web 1200` cambia uno y `jighub admin limites quitar web` lo devuelve a la configuración.
- Desde la terminal: `jh instalacion limites`, `jh instalacion limites poner token 1200` y `jh instalacion limites quitar token`.
- Para agentes: las herramientas MCP `instance_limits` y `set_instance_limit`; en la API, `GET /api/v1/instance/limits` y `PUT` o `DELETE /api/v1/instance/limits/{key}`.

Los mínimos (60 para `web`, 30 para `token`) impiden dejar la instalación sin poder entrar. En `org_agents`, `org` y `mcp`, 0 es sin tope.
