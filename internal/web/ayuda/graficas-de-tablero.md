---
titulo: Gráficas de un tablero
resumen: Cómo está repartido el trabajo de un tablero y cuánto se ha hecho de cada iteración.
grupo: Conceptos de jig en la web
orden: 16
---

En un tablero (`/{org}/tableros`), el botón **Gráficas** enseña sus cifras. Si estabas filtrando, el filtro se conserva y puedes cambiarlo ahí.

## Qué enseña

- **Reparto**: cuántos ítems abiertos, cerrados y en total hay por campo del tablero, persona, tipo, proyecto, hito, o abiertos frente a cerrados con su motivo.
- **Avance por iteración**: hechos frente a total. Hecho es un issue cerrado, por el motivo que sea.
- **Día a día** de una iteración (la de hoy, o la que elijas): los hechos acumulados y la línea del total, con la misma cifra en una tabla.

Las cifras están escritas en las tablas; las barras las acompañan. Cerrado va relleno y abierto solo con contorno.

## Cómo leerlas

- El total del día a día es el de hoy: no se guarda cuándo entró cada ítem en la iteración.
- Si un issue se reabre, deja de contar como hecho, también en los días anteriores.
- Los issues cerrados que una automatización archivó cuentan en el avance si no hay filtro.
- Un ítem con varias personas cuenta en cada una. Las personas van por nombre, no por cantidad.
- Los borradores cuentan como abiertos.

## Al terminar una iteración

Lo que quedó abierto se pasa de una vez a otra iteración: en los ajustes del tablero, «Pasar lo abierto a la siguiente», junto a la iteración. Lo cerrado se queda donde se hizo, y solo se mueve lo que puedes ver. Lo puede quien cambia el tablero. Con `jh`: `jh tablero iteracion pasar <org> <n> <campo> <iteración> [--a ITERACIÓN]`; por la API, `POST …/fields/{campo}/iterations/{iteración}/rollover`.

## Columnas que cierran

En los ajustes del tablero, cada opción de un campo de selección puede marcarse con «Al llegar aquí, cerrar el issue». Al llevar una tarjeta a esa columna (arrastrando, en la celda, en bloque o por la API) el issue se cierra como resuelto, solo si quien la mueve podría cerrarlo; si no, la tarjeta se mueve y el issue sigue abierto. Lo que ponen las reglas y las automatizaciones no cierra nada. Por API, `closes_issue` al cambiar una opción; con `jh`, `jh tablero opcion editar … --cierra si`.

## Quién ve qué

Las gráficas solo usan los issues de proyectos que puedes leer: los demás no entran en ninguna cifra.

## Topes

30 grupos por reparto (el resto va en «Otros»), 24 iteraciones alrededor de la actual y un filtro de 500 caracteres. No se exportan. Por la API: `GET /api/v1/orgs/{org}/boards/{n}/charts`.
