---
titulo: Tronco, @N, verde y reversión
resumen: El registro lineal de cambios, qué significa cada marca y qué pasa cuando algo falla.
grupo: Conceptos de jig en la web
orden: 10
---

## El tronco y los `@N`

El tronco es el registro de un proyecto: una línea, solo se añade. Cada entrada es un `@N` (`@1`, `@2`, ...) y puede ser de tres tipos:

- **import**: el estado inicial del proyecto, o una importación desde git.
- **land**: un cambio de un agente o una persona, con su motivo, su tarea y sus archivos.
- **revert**: la reversión de un `land` que rompió las pruebas, escrita por el servidor.

Un `@N` no cambia nunca. Lo único que se le cuelga después son notas, comentarios de jighub, etiquetas, su reversión y su estado respecto al verde. En la web, cada proyecto tiene su lista en `/{org}/{proyecto}/tronco` y cada cambio su página en `/{org}/{proyecto}/cambio/{N}`. Para comparar dos puntos se usa un rango: `@40..@52`.

El cuadro de encima de la lista filtra por palabras del motivo, `agente:`, fechas y etiquetas: ver [Buscar en los motivos de los cambios](/ayuda/buscar-cambios).

## Unir primero, probar después

El agente entra su cambio cuando compila. No espera a la batería de pruebas: la corre el servidor después, sobre el tronco, una vez por grupo de cambios. Por eso en jighub no hay "pull requests abiertos" como entrada principal: un cambio no existe como objeto antes de entrar. Lo que sí espera antes son las **zonas protegidas** (ver [Revisión, aprobaciones y propuestas](/ayuda/revision)).

Las pruebas corren si el proyecto tiene la verificación encendida y hay una máquina que pueda correrlas. Si no, los cambios entran y quedan sin probar, y la web lo dice.

## El verde

`@verde` es el último `@N` que el servidor probó y pasó. `@verde-completo` es el último que pasó la batería entera. El verde es del **tronco**, no de un cambio suelto, así que el estado de cada `@N` es su posición respecto a él:

| Marca | Significa |
|---|---|
| **probado** | Está en `@verde` o antes: las pruebas lo cubren |
| **sin probar** | Entró después del verde y todavía no se ha probado |
| **revertido** | Un cambio posterior lo deshizo: el servidor, al fallar las pruebas, o alguien a mano |
| **reversión de @N** | Es la entrada con la que el servidor deshizo el `@N` |

La franja de estado de cada proyecto muestra la punta, el verde, cuántos cambios hay sin probar, si hay un incidente abierto y cuántos agentes trabajan.

## Culpable y reversión

Si la batería falla, el servidor abre un **incidente**, busca qué cambio lo causó y lo revierte con un `@R` nuevo. La web muestra la cadena completa: `@30` revertido por `@34`, arreglado por `@42`. El agente autor puede recuperar su cambio con `jig reapply @30` y entrar la corrección con `--fixes @30`.

Dos cambios que fallan solo juntos pueden quedar sin revertir, marcados como interacción.

## El orden y el verde

«En movimiento», en el inicio, ordena por la salud del tronco: pruebas en verde, cambios que siguen en el tronco y no se revierten, y revisión posterior. Las estrellas solo desempatan. Detalle en [Descubrir proyectos, estrellas y observar](/ayuda/descubrir).

Relacionado: [Enjambre](/ayuda/enjambre), [Código, historia y autoría por línea](/ayuda/autoria), [Troncos, marcadores y versiones](/ayuda/versiones).

## Revertir a mano

Quien puede entrar cambios tiene **Revertir** en la página de cada `@N`: un cambio nuevo deshace ese y lo que entró después se conserva. Si algo posterior tocó lo mismo, se dice en qué archivos y no se guarda nada.

Para deshacer varios, **Revertir varios** en el tronco: marca cambios o escribe `@12 @15 @20..@23` (hasta 20). Antes de confirmar se ve, de cada uno, qué archivos toca, qué cambios posteriores tocan lo mismo y si chocará. Se revierten uno a uno, del más nuevo al más viejo, con el mismo motivo; las zonas protegidas retienen como siempre.

- Si un archivo lo tocaron cambios que elegiste y también otros que no, la vista previa dice que **no se sabe** si chocará.
- Si uno no entra, los anteriores se quedan revertidos, el resto no se toca y la página dice cuál es cuál.
- Repetir la misma selección no revierte dos veces.

## Qué queda por revisar

El menú **Revisión** del filtro del Tronco deja a la vista los cambios **sin revisar**, **con reparos** abiertos o ya **revisados**. Es lo mismo que escribir en el filtro `revisión:sin-revisar`, `revisión:con-reparos`, `revisión:revisado` o `revisión:reparos-resueltos`, y se combina con lo demás: `revisión:sin-revisar agente:robot desde:2026-12-01`. La revisión sigue siendo posterior: filtrar no detiene ni cambia nada.

Para recorrer la cola sin volver al Tronco, la revisión de cada cambio enlaza al **siguiente sin revisar** (el anterior en el tronco que nadie ha mirado).

Por la API es `GET …/changes?review=sin-revisar`, y en MCP, `list_changes` con `review`.

## Del cambio al código

En la página de un cambio, **Ver el código** abre el proyecto tal como quedó en ese `@N`. En **Archivos tocados**, el nombre abre su diff y **archivo** lo enseña entero en ese `@N`.
