---
titulo: Hitos de una organización
resumen: El mismo hito en varios proyectos, visto y manejado como uno.
grupo: Conceptos de jig en la web
orden: 17
---

## Dónde está

En `/orgs/{organización}/hitos`, también desde la hoja de ruta de la organización. Cada persona ve los hitos de los proyectos que puede leer; en los públicos, sin cuenta.

## Qué enseña

Los hitos de los proyectos que se llaman igual (sin distinguir mayúsculas) salen como uno: el avance sumado y, debajo, el de cada proyecto. Está abierto mientras lo esté en alguno. Si no todos tienen la misma fecha, lo dice.

## Crear y cerrar en varios a la vez

Si puedes tocar los hitos de un proyecto (poder entrar cambios en él), puedes:

- crear el mismo hito en los proyectos que marques;
- cerrarlo, reabrirlo o ponerle la fecha en todos los que lo tienen.

Lo que falla en un proyecto (no tienes permiso, ya había uno con ese título) se dice y no para a los demás. Cerrar deja las issues en su hito; para pasarlas a otro, hazlo desde el hito de cada proyecto.

Cada hito sigue siendo de su proyecto: aquí no hay nada que borrar.

## Sin la web

- API: `GET` y `POST /api/v1/orgs/{org}/milestones`.
- MCP: `list_org_milestones` y `save_org_milestone`.
- `jh`: `jh hito-org lista organización`, `jh hito-org crear organización "v1" --proyectos web,api`, y `editar`, `cerrar`, `reabrir`.
