---
titulo: Hoja de ruta
resumen: Los hitos en el tiempo, lo vencido y lo que entró en cada versión, por proyecto y por organización.
grupo: Conceptos de jig en la web
orden: 16
---

## Dónde está

La de un proyecto, en `/{organización}/{proyecto}/hoja-de-ruta` (desde Issues, o desde Versiones). La de una organización, en `/orgs/{organización}/hoja-de-ruta` (desde su página). En un proyecto público se ven sin cuenta. La de la organización solo junta los proyectos que puedes leer, sin los archivados.

## Qué enseña

- **Vencidos**: hitos abiertos cuya fecha ya pasó.
- **En el tronco, sin versión** (solo en la de un proyecto): cuántos cambios han entrado desde la última versión publicada y de qué tareas.
- **Para cada mes**: los hitos abiertos con fecha, con su avance (issues cerrados sobre el total).
- **Sin fecha**: los hitos abiertos que no la tienen.
- **Entregado**: por mes, las versiones publicadas con su `@N`, cuántos cambios y tareas llevan, y los hitos que se cerraron.

**Al ritmo actual**: con lo cerrado en las últimas cuatro semanas, cuándo quedaría el hito sin abiertas; «no llega» si es después de su fecha. Es una cuenta, no una promesa.

Al cerrar un hito desde su página puedes pasar lo que quede abierto a otro hito, o dejarlo sin hito.

Si un hito se llama como una versión publicada (su etiqueta o su título), se dice «publicado como» y enlaza con ella.

Los hitos se crean en la pestaña [Hitos](issues.md) y las versiones en [Versiones](versiones.md). Para ordenar ítems de varios proyectos con fechas, iteraciones y dependencias está el [cronograma](cronograma.md) de un tablero.

Con los issues apagados en un proyecto, su hoja de ruta lleva solo las versiones.

## Límites

Por proyecto, las 12 últimas versiones (5 en la de una organización) y los 12 últimos hitos cerrados; en una organización, 60 proyectos. Cuando algo queda fuera, la página lo dice.

## Sin la web

- API: `GET /api/v1/projects/{org}/{proyecto}/roadmap` y `GET /api/v1/orgs/{org}/roadmap`.
- MCP: `get_roadmap`, con `project` o con `org`.
- `jh`: `jh hoja-de-ruta organización/proyecto` o `jh hoja-de-ruta organización`.
