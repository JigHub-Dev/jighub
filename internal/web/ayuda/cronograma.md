---
titulo: Cronograma de un tablero
resumen: Los ítems de un tablero en el tiempo, con los hitos y lo que espera a qué.
grupo: Conceptos de jig en la web
orden: 15
---

Un tablero reúne issues de varios proyectos de la organización en `/{org}/tableros`. Su vista **Cronograma** los pone en el tiempo. Se crea con «Nueva vista», tipo «Cronograma».

## Qué enseña

- **Línea de tiempo**: una columna por semana, con las iteraciones como barras, los hitos como puntos y una fila por ítem.
- **Hitos**: los hitos con fecha de los issues del tablero, con cuántos de sus ítems están cerrados.
- **Iteraciones**: el avance de cada una.
- **Ítems por fecha** y **Sin fecha**: lo mismo en texto. Es lo que conviene usar en el teléfono y con lector de pantalla.

La fecha de un ítem (su fin) es, en este orden: el campo de fecha elegido en «Fecha de cada ítem»; el último día de su iteración; la fecha del hito de su issue.

## Inicio y fin propios

Con campos de fecha en el tablero (se crean en Ajustes, por ejemplo «Inicio» y «Objetivo»), elige en «Inicio de cada ítem» cuál marca el comienzo y en «Fecha de cada ítem» cuál el fin, y pulsa «Guardar en la vista». La barra de cada ítem va entonces del inicio al fin. Un ítem sin inicio se ve como siempre. Uno con solo inicio se coloca ese día y no vence. Si el inicio es posterior al fin, la lista lo dice y la barra no se dibuja.

## Dependencias y atrasos

«Espera a #3» sale de las dependencias del issue (`bloqueado por`, dentro de su proyecto) mientras el otro siga abierto. En la línea de tiempo se ve además como una flecha que va del que bloquea al que espera; en la lista, y bajo el nombre de cada fila, lo mismo está escrito. «Vencido» es un ítem abierto con la fecha ya pasada.

Las fechas no cuadran cuando lo que se espera «acaba después» que el ítem que lo espera, o cuando ese ítem tiene inicio propio y «empieza antes de que acabe». La página lo avisa, lo marca en el ítem y dibuja la flecha discontinua: mueve una de las fechas.

Una flecha solo se dibuja si las dos filas están en la línea: si el filtro, los topes o el rango de semanas dejan una fuera, la dependencia queda solo en la lista. Las dependencias no se crean arrastrando: se ponen en la página del issue.

## Cambiar fechas

Quien puede cambiar el tablero abre «Cambiar fechas» en un ítem y elige iteración, inicio o fin. No hace falta arrastrar. La fecha de un hito se cambia en los hitos de su proyecto, y las dependencias en la página del issue.

## Ordenar la tabla

En una vista de tabla con «Orden manual» (sin «Descendente» ni agrupar por asignado), quien puede cambiar el tablero mueve las filas: arrastrando el asa, con las flechas arriba y abajo cuando el asa tiene el foco (o Alt y flechas en la fila), o con «Subir» y «Bajar» del menú de la fila. El orden es el mismo para todas las vistas del tablero.

## Quién ve qué

El cronograma solo usa los issues de proyectos que puedes leer: de los demás no sale fila, ni hito, ni dependencia, ni se cuentan.

## Topes

100 ítems con fecha y 100 sin ella de entrada («Mostrar más» llega a todos), 104 semanas y 60 hitos. Se dibujan como mucho 40 flechas (primero las que no cuadran) y 5 dependencias por ítem. Cuando se corta, la página lo dice; al cortar se quitan primero los cerrados que ya pasaron. No se exporta.
