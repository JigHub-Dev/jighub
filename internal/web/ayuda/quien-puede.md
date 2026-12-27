---
titulo: Quién puede qué
resumen: El informe de dónde le viene a cada persona y agente cada permiso, para verlo y descargarlo.
grupo: Cuentas y permisos
orden: 22
---

## Qué enseña

Una fila por cuenta y sitio (la organización o un proyecto), con el **rol de hoy** y **de dónde le viene**:

- Pertenencia a la organización, y si la gestiona el directorio (SCIM).
- Rol dado en el proyecto, quién lo dio y, si es temporal, hasta cuándo y a qué rol vuelve.
- Equipo. Si el rol lo tiene un equipo padre, se dice por qué subequipo llega.
- Rol propio de la organización, con lo que suma al rol de base.
- Si entró con un enlace de invitación, el día.
- Administración de la instalación.
- Los cargos (seguridad, facturación), con lo que suman al rol.
- En un agente, el rol máximo que la organización deja a sus agentes: el rol de hoy sale ya recortado.
- En un agente, quién responde por él, y si eso le recorta el rol.

El rol de hoy es el mismo que usa jighub para dejar pasar. Si una cuenta tiene un rol dado y hoy no entra (por ejemplo, está desactivada o le falta el segundo paso que pide la organización), la fila lo dice.

## Quién lo ve

| Informe | Quién | Dónde |
|---|---|---|
| Toda la organización, filtrable por proyecto o por cuenta | Sus dueños y quien tenga el cargo de seguridad | Organización > Quién puede > **Quién puede qué** |
| Un proyecto | Quien es dueño del proyecto | Ajustes > Quién puede > Avanzado > **Quién puede qué** |
| Lo tuyo, o lo de un agente tuyo | Tú | Ajustes > Máquinas y claves > Avanzado > **Mis accesos** |

En **Mis accesos** solo sale lo que puedes abrir desde esa sesión; el resto se cuenta sin nombrarlo.

## Lo que todavía no da acceso y las credenciales

Aparte salen los enlaces de invitación sin gastar y las invitaciones sin contestar, y las credenciales que la organización administra: tokens y sesiones de sus agentes, políticas de CI, aplicaciones instaladas, runners y tokens de SCIM, con su último uso si lo hay anotado.

Si la organización exige aprobar los accesos, los tokens, sesiones y políticas de CI que todavía esperan salen marcados «Espera aprobación»: existen, pero no entran en la organización hasta que una dueña los apruebe.

Una credencial no suma permisos: puede como mucho lo que puede su titular. **Los tokens personales de la gente no salen** en el informe de la organización: son suyos.

En un proyecto público, además de las cuentas del informe lo lee cualquiera; no se enumera a nadie por eso.

## Descargar

Botones **Descargar CSV** y **Descargar JSON**. En el CSV hay una línea por cada origen de cada permiso. Descargar el informe de una organización o de un proyecto queda en la auditoría de la organización.

## Desde la terminal, la API y un agente

- `jh accesos organizacion acme`, con `--proyecto`, `--cuenta` o `--csv`.
- `jh accesos proyecto acme/tienda`.
- `jh accesos mios`, con `--agente` para uno tuyo.
- API: `GET /api/v1/orgs/{org}/access-report`, `GET /api/v1/projects/{org}/{project}/access-report` y `GET /api/v1/user/access-report`.
- MCP: `access_report`.

Un token o un agente solo ve el informe de una organización o de un proyecto si la persona le marcó ese permiso (`org.access.read`, `project.access.read`) y puede verlo ella.
