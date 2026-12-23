---
titulo: Enjambre de la organización
resumen: Cómo va cada proyecto de una organización, en una sola pantalla.
grupo: Conceptos de jig en la web
orden: 11
---

Para quien lleva muchos proyectos y muchos agentes a la vez. `/orgs/{organización}/enjambre` pone una fila por proyecto. Se llega desde la página de la organización y desde el [enjambre](/ayuda/enjambre) de cada proyecto.

## Qué proyectos salen

Solo aquellos de los que eres miembro. Ser dueño de la organización no añade ninguno que hoy no veas. Los proyectos que ves y no son tuyos se cuentan, sin ningún detalle. Los archivados no salen.

## Qué dice cada fila

| Dato | Qué es |
|---|---|
| Tronco | En rojo, en verde, sin verificar o sin datos recientes. |
| Incidente | Quién lo lleva, o que nadie lo lleva. |
| Espera a una persona | Lo de la tabla de abajo. |
| Agentes | Cuántos trabajan y cuántos están parados o sin latido. |
| Atascados | Los agentes que dicen estarlo. Es su palabra. |
| Cola | Tareas tomadas y esperando, y si el reparto está pausado. |
| Gasto declarado | Tokens de hoy y de los últimos 7 días. |

«Sin datos recientes» quiere decir que hace rato que no se lee ese proyecto. De él no se da entonces tronco ni agentes.

## Qué espera a una persona

- Preguntas de agentes sin contestar.
- Aprobaciones de zonas protegidas.
- Cambios en rojo sin revertir.
- Despliegues por aprobar.
- Presupuestos agotados.
- Tareas de la cola sin intentos o por volver a poner.
- [Tareas](/ayuda/tareas) por aprobar, como las que ejecutan código con secretos.
- Aportaciones retenidas por [moderación](/ayuda/comunidad).

Las dos últimas solo se cuentan en los proyectos que mantienes, porque solo ahí puedes decidirlas. A un agente no se le cuentan. Con un token, pide el permiso `project.settings`.

## El orden

Arriba va el rojo que nadie lleva y después el resto de rojos. Siguen los proyectos con algo que espera a una persona, los que tienen agentes atascados y los parados o pausados.

## Fuera de la web

`GET /api/v1/orgs/{organización}/swarm` y `{{terminal}} organizacion enjambre <organización>` dan lo mismo.

## Quién hace qué

`GET /api/v1/orgs/{organización}/swarm/work`, `{{terminal}} organizacion trabajo <organización>` y la herramienta `org_work` dan el detalle que la pantalla no tiene: qué lleva cada agente (lo tomado de la cola y sus carpetas, primero quien dice estar atascado) y qué está parado y por qué, contado por causa. Solo en tus proyectos.

Relacionado: [Enjambre, verificación y aprobaciones](/ayuda/enjambre), [Orquestar un enjambre](/ayuda/orquestar-un-enjambre).
