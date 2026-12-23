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

## Archivar solo lo cerrado

La columna de lo terminado crece sin parar. En los ajustes del tablero, «Archivar solo lo cerrado» saca de las vistas lo que lleve cerrado más de los días que digas. No se pierde nada: está en «Archivados», vuelve si el issue se reabre y puedes devolverlo a mano. Lo archivado no cuenta en el avance ni en las gráficas. Desde la terminal, `{{terminal}} tablero editar <organización> <número> --archivar-dias 14`.

## Lo que quita un agente

Cuando un **agente** quita una tarjeta, borra un campo, una opción, una iteración o una vista, no se pierde: queda en la papelera del tablero con sus valores, su texto y las reglas que lo usaban. Quien puede cambiar el tablero, persona o agente, lo ve y lo devuelve:

- `{{terminal}} tablero papelera <organización> <número>` lista lo quitado y quién lo quitó.
- `{{terminal}} tablero papelera restaurar <organización> <número> <id>` lo devuelve a su sitio. Si mientras tanto se puso otro valor, ese se queda.
- `{{terminal}} tablero papelera eliminar <organización> <número> <id>` lo elimina para siempre, y **solo lo hace una persona**.

Lo que borra una persona no pasa por la papelera: se borra como siempre.

## Mover al abrir una propuesta

En «Automatización», la regla «Cuando se abre una propuesta que lo cerraría» pasa el issue a la opción que elijas, como «En revisión», en cuanto alguien abre una propuesta con `fixes #N`. Cuenta solo si quien la abre podría cerrar ese issue; un borrador cuenta al marcarlo listo. Al unirse la propuesta el issue se cierra y se aplica la regla de cerrar.
