---
titulo: Revisión de accesos
resumen: Lo que lleva tiempo sin usarse en la organización, y cómo retirarlo de una vez.
grupo: Cuentas y permisos
orden: 23
---

## Qué sale

Dos listas en una, para quien es dueño de la organización:

- **Cuentas** (personas y agentes) con acceso aquí que llevan los días que elijas (90 si no dices otra cosa, de 30 a 365) sin usarse.
- **Credenciales** de la organización: tokens y sesiones de sus agentes, políticas de CI, aplicaciones instaladas, runners y tokens de directorio.

Algo recién dado no entra, aunque no se haya usado todavía.

## Qué cuenta como uso

La fecha es la más reciente que jighub tiene anotada: una sesión, un equipo conocido, una passkey, una entrada con un proveedor, un token, una aplicación autorizada o una petición a la API, en cualquier parte de la instalación, y lo que la cuenta hizo en esta organización (auditoría y conversación).

Leer no queda anotado organización por organización: una persona que usa jighub a diario en otro sitio no aparece aquí aunque en esta organización no haya mirado nada. Si no hay ninguna fecha, se dice **Sin uso anotado**.

## Retirar

Marca lo que sobra, revisa la lista de confirmación y retira. Cada cosa va por su camino de siempre:

- Un miembro sale de la organización, con sus proyectos, lo de aquí en sus tokens y sus runners.
- Un colaborador externo pierde sus roles.
- Una credencial deja de valer.

Queda en la auditoría. Si una no se puede retirar, se dice por qué y las demás siguen.

Desde aquí no se toca a las dueñas, ni a ti, ni a quien gestiona el directorio (SCIM). Eso se cambia en **Quién puede > Miembros** o en el proveedor de identidad. Tampoco a quien tiene un cargo (seguridad o facturación): se le quita antes en **Quién puede > Avanzado > Cargos**. Si una cuenta tiene un rol propio, la fila lo dice antes de retirarla.

## Agentes

Un agente con el permiso `org.access.review` marcado, y cuyo responsable es dueño, puede ver la revisión y quitar cuentas sin uso. No puede dar acceso a nadie ni quitar algo que se haya usado dentro del plazo. Las credenciales las retira una persona.

## Recordatorio

Cada tres meses, si hay algo sin usar, los dueños reciben un aviso. Se apaga y se enciende al pie de la página de la revisión.
Apagarlo es de una persona: un agente puede encenderlo, pero no apagarlo (tampoco por `jh`, MCP o la API).

## Desde otros sitios

| Dónde | Cómo |
|---|---|
| Web | Organización > Quién puede > **Quién puede qué**, **Revisar lo que lleva tiempo sin usarse** |
| `jh` | `jh accesos revisar acme`, `jh accesos retirar acme --claves C1,C2 --confirmar`, `jh accesos recordatorio acme --apagar` |
| MCP | `access_review`, `retire_unused_access`, `set_access_review_reminder` |
| API | `GET` y `POST /api/v1/orgs/{org}/access-review`, `PUT …/access-review/reminder` |

## Con qué versión entra cada cuenta

Quien administra la instalación ve, en `jh instalacion cuentas` (MCP `instance_accounts`, API `GET /api/v1/instance/accounts`, campo `clients`), la última versión de `jh` y de `jig` con que entró cada cuenta, y el día. Sirve para saber a quién avisar antes de retirar algo viejo.

La versión la dice el propio programa. **sin versión** quiere decir que no la dijo: un `jh` antiguo, o `jig`, que todavía no la manda. De cada cuenta solo se guarda la última por programa, sin IP ni historial. Sale en tu descarga de datos y se borra con la cuenta.
