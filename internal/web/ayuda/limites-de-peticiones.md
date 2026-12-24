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
| `web` | Todo lo dinámico (web, API, MCP y paquetes): sin identificarse, por dirección; con sesión, por cuenta | 600 |
| `token` | Cada token de una persona y cada agente suyo (API y MCP) | 600 |
| `account` | El techo de una persona, sumando todos sus tokens y agentes (API y MCP) | 6000 |
| `anonymous` | La API sin token, por dirección | 60 |
| `org_agents` | Los agentes de cada organización, entre todos; cada uno, como mucho la mitad | Lo de `JIGHUB_ORG_AGENTS_PER_MINUTE` |
| `org` | La API de una organización, sumando los tokens de sus miembros | En la nube, `JIGHUB_API_ORG_PER_MINUTE`; si no, sin tope |
| `mcp` | Un tope propio de `/mcp`, además del cupo del token | Sin tope |

Un equipo o un enjambre de agentes detrás de una sola dirección no comparte cupo: con la sesión o el token ya verificados se cuenta por cuenta. Por dirección cuentan quien no se identifica, la entrada, el registro, los códigos y toda credencial que no vale. El 429 dice si el límite fue el de la dirección o el de la cuenta, y `jh` espera y repite solo.

Con muchos agentes: cada uno tiene su cupo de `token` y todos juntos no pasan de `account`; crear más tokens no sube ese techo. Como referencia, un agente que consulta, espera y avisa a ritmo fuerte pide unas 18 por minuto; `start`, `sync` y `land` de `jig` no pasan por jighub.

jighub no sirve git por HTTP: traer y enviar código va por jig, que tiene sus propios límites.

## Cambiarlos

Solo quien administra la instalación. El cambio rige sin reiniciar, en unos 10 segundos.

- En el servidor: `jighub admin limites` enseña la tabla; `jighub admin limites poner web 1200` cambia uno y `jighub admin limites quitar web` lo devuelve a la configuración.
- Desde la terminal: `jh instalacion limites`, `jh instalacion limites poner token 1200` y `jh instalacion limites quitar token`.
- Para agentes: las herramientas MCP `instance_limits` y `set_instance_limit`; en la API, `GET /api/v1/instance/limits` y `PUT` o `DELETE /api/v1/instance/limits/{key}`.

Los mínimos (60 para `web`, 30 para `token`) impiden dejar la instalación sin poder entrar. En `org_agents`, `org` y `mcp`, 0 es sin tope.
