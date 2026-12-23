---
titulo: Cuentas inactivas
resumen: Ver quién lleva tiempo sin entrar y desactivar esas cuentas, en bloque o solas, sin borrar nada.
grupo: Cuentas y permisos
orden: 24
---

## Qué cuenta como actividad

Lo último visto de la persona o de sus agentes: una sesión, un token, una passkey, una aplicación autorizada (jig, MCP), una entrada con un proveedor o una máquina de pruebas suya que sigue conectada. Quien se dio de alta hace poco cuenta desde su alta, y quien se reactivó, desde que se reactivó.

## Qué pasa al desactivar

Lo mismo que al desactivar una cuenta en Administración: se cortan sus sesiones, tokens, aplicaciones y máquinas, y los de sus agentes. No se borra nada y sigue siendo de sus organizaciones. Se reactiva en Administración, pestaña «Cuentas»; al volver tiene que entrar de nuevo y crear otra vez sus tokens.

## Cuáles se quedan

En bloque y solas nunca se desactivan las cuentas que administran la instalación ni las que son la única dueña activa de una organización.

## Cómo se hace

Solo quien administra la instalación. El mínimo son 30 días.

- En el servidor: `jighub admin inactivas --dias 180` enseña quiénes son; `jighub admin inactivas automatico 180` lo enciende y `jighub admin inactivas automatico apagado` lo apaga.
- Desde la terminal: `jh instalacion inactivas --dias 180`, `jh instalacion inactivas desactivar --dias 180` y `jh instalacion inactivas automatico 180`.
- Para agentes: las herramientas MCP `instance_inactive_accounts`, `disable_inactive_accounts` y `set_inactive_accounts_policy`; en la API, `GET /api/v1/instance/inactive-accounts`, `POST …/disable` y `PUT …/policy`.

La desactivación automática pasa una vez por hora, está apagada de partida y cada pasada queda en la auditoría.

## Desactivar una sola cuenta

Para cortar una cuenta concreta (alguien que se va, un acceso robado), sin mirar su actividad:

- En la web: **Administración**, pestaña «Cuentas».
- En el servidor, también si no puedes entrar en la web: `jighub admin cuentas desactivar <usuario>` y `jighub admin cuentas reactivar <usuario>`. En la auditoría queda como el sistema. Una máquina de pruebas conectada en ese momento no recibe el aviso inmediato que sí manda la web.
- Desde la terminal: `jh instalacion cuentas desactivar <usuario>` y `jh instalacion cuentas reactivar <usuario>`.
- Para agentes: la herramienta MCP `set_account_disabled`; en la API, `POST /api/v1/instance/accounts/{handle}/disable` y `…/enable`.

Una cuenta suspendida no se reactiva así: se levanta la suspensión en Moderación.
