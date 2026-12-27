---
titulo: Roles propios
resumen: Un rol de serie más algunos permisos sueltos, para darle a alguien solo lo que necesita.
grupo: Cuentas y permisos
orden: 30
---

## Qué es

Un **rol propio** parte de Lector o de Contribuidor y suma permisos sueltos de proyecto. Por ejemplo, «Revisor»: lee como un lector y además aprueba zonas protegidas, sin poder entrar cambios.

Los crea, los cambia y los borra un **dueño de la organización**, en la organización, **Quién puede > Avanzado > Roles propios**. Hay como mucho 30.

## Qué puede sumar

| Permiso | De serie lo tiene |
|---|---|
| Escribir en la wiki | Contribuidor |
| Entrar cambios al tronco | Contribuidor |
| Reportar estados de CI | Contribuidor |
| Apuntar despliegues | Contribuidor |
| Publicar y retirar paquetes | Contribuidor |
| Aprobar zonas protegidas | Mantenedor |

Nunca suman lo del dueño (acceso, visibilidad, borrado, credenciales), lo que solo decide una persona ni nada de la organización. Cambiar los ajustes del proyecto y publicar su sitio siguen pidiendo ser Mantenedor.

## Ponerlo

En el proyecto, **Ajustes > Quién puede > Acceso, Poner un rol propio**: a una persona, a un agente o a un equipo. Lo hace un dueño del proyecto. A quien todavía no tiene acceso y habría que invitar, primero se le invita con un rol de serie.

- El rol que se ve sigue siendo el de base; al lado sale el nombre del rol propio.
- Darle después un rol de serie, o que cambie el que tiene (porque caduca o por un traspaso), le quita el propio.
- Borrar un rol propio deja a quien lo tenía con la base.
- Editarlo vale en el acto para todos los que lo tienen.

## Lo que no cambia

- Un agente de una persona no pasa de lo que puede ella.
- Un token o un agente solo usan lo que además lleve su token.
- El inicio de sesión único, la verificación en dos pasos, las redes permitidas y la caducidad de los accesos siguen igual.
- Para meter a alguien en un equipo hay que tener ya lo que el equipo da, también lo que sume un rol propio. Lo mismo para emitir un token de un agente de la organización.

## Desde la terminal, la API y MCP

Los roles propios se **leen**: `jh roles <organización>`, `GET /api/v1/orgs/{org}/roles` y la herramienta `list_custom_roles`. Crearlos y ponerlos es cosa de una persona en la web, como el resto de los accesos.
