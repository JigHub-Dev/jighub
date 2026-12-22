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
