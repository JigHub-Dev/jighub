---
titulo: Cambiar varios elementos de un tablero
resumen: Marcar varios elementos y cambiar un campo, el estado, etiquetas, hito o responsable; y mover solo al asignar.
grupo: Conceptos de jig en la web
orden: 17
---

En la vista de **Tabla** y en la de **Tablero** de un tablero (`/{org}/tableros`), cada elemento tiene una casilla si puedes cambiar el tablero.

## Marcar y cambiar

1. Marca los elementos, o usa **Marcar todos los que se ven**. Con el teclado: Tab hasta la casilla y Espacio, o la tecla `x` sobre la fila o la tarjeta.
2. En la barra de abajo elige qué cambiar: un campo del tablero, cerrar o reabrir, la columna del issue, una etiqueta, el hito o a quién se asigna.
3. **Aplicar**. Un aviso dice cuántos cambiaron, cuántos ya estaban así y cuáles no se pudieron cambiar, con el motivo.

Se cambian como mucho 200 a la vez.

## Qué permisos hacen falta

- Un campo del tablero: poder cambiar el tablero. Vale también para los borradores.
- Lo que toca el issue (estado, columna, etiquetas, hito, responsable): además, poder gestionar los issues de su proyecto, y que no esté archivado. Un borrador no es un issue.
- Las etiquetas y los hitos son de cada proyecto: se buscan por su nombre, y en el proyecto que no los tenga no se aplica.

Los elementos de proyectos que no puedes leer no se cambian ni aparecen en el resumen.

## Mover solo al asignar

En **Ajustes** del tablero, **Automatización**, la regla **Cuando se asigna un issue abierto** pasa un campo de selección a la opción que elijas, por ejemplo a «En curso». Solo cambia el tablero, nunca el issue.

Para mover al ponerle una etiqueta, la regla es del proyecto: **Ajustes, Automatizaciones**.

Una regla ya no dispara otra: lo que asigna o mueve una [automatización](/ayuda/automatizaciones) del proyecto no aplica las reglas del tablero («al añadir», «al asignar»). Si las encadenabas, dejarás de ver el segundo paso.

## Añadir muchos issues de una vez

En **Añadir ítems**, elige un proyecto, escribe una búsqueda como la de su lista de issues (`is:open etiqueta:bug`; para todos, `is:open`) y pulsa **Añadir los que coinciden**. Entran hasta 200 por vez, con la regla «al añadir» del tablero; lo que ya estaba no se duplica y lo archivado sigue archivado. Si quedan, repítelo.

Las automatizaciones solo miran lo que pasa desde que se crean: con esto se llena un tablero nuevo con lo que ya había. Desde la terminal, `{{terminal}} tablero item buscar equipo 1 web "is:open"`; por MCP, `add_board_item` con `project` y `query`; por la API, `POST /api/v1/orgs/{org}/boards/{n}/items/matching`.
