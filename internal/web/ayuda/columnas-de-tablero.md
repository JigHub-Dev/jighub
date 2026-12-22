---
titulo: Columnas de un tablero
resumen: Añadir un issue o un borrador desde una columna y avisar cuando una columna se llena.
grupo: Conceptos de jig en la web
orden: 17
---

En la vista **Tablero** de un tablero (`/{org}/tableros`), cada columna es una opción de un campo de selección o una iteración.

## Añadir desde una columna

Al pie de cada columna, **Añadir aquí**: escribe el título y elige **Borrador** o **Issue en** un proyecto. Nace ya con el valor de esa columna.

- Lo ve quien puede cambiar el tablero. Para abrir un issue hace falta además poder abrirlo en ese proyecto, con los mismos límites y avisos que al abrirlo desde el proyecto.
- Si el proyecto exige una plantilla, el issue se abre desde el proyecto.
- Si estás filtrando, lo nuevo puede no coincidir con el filtro y no verse.

## Límite por columna

En **Ajustes** del tablero, dentro del campo, **Límite de elementos por columna** (de 1 a 999). Cuando una columna lo pasa, su cabecera lo dice: «Pasa el límite: 6 de 5». Es un aviso: se puede seguir añadiendo y moviendo.

La cifra cuenta los ítems de la columna que puedes leer, también los que el filtro no enseña, así que dos personas con permisos distintos pueden ver avisos distintos.
