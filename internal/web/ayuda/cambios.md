---
titulo: Cambiar, proponer, unir y deshacer
resumen: Edita un archivo en la web, propón un cambio a otra persona, únelo y deshazlo.
grupo: Empezar
orden: 3
---

## Cambiar un archivo de tu proyecto

1. En **Código**, abre el archivo y pulsa **Editar**. Para uno nuevo, **Crear archivo**.
2. Escribe en **Motivo del cambio** por qué lo haces.
3. Pulsa **Guardar en el tronco**.

El cambio entra como el siguiente `@N`, a tu nombre.

Si mientras escribías alguien cambió lo mismo, no se pisa: la pantalla te lo dice y conserva lo que escribiste. Si se cierra la sesión o falla el envío, lo escrito se guarda en tu navegador; los archivos que ibas a subir hay que elegirlos otra vez.

[![Editor de un archivo con su vista previa](/ayuda/img/editar.jpg)](/ayuda/img/editar.jpg)

En la página de un archivo también tienes **Renombrar o mover** y **Eliminar**. Cada acción es un cambio más en el tronco.

## Proponer un cambio a otra persona

Si el proyecto no es tuyo, no escribes en su tronco: le propones el cambio.

1. En el proyecto, abre **Propuestas** y pulsa **Nueva propuesta**.
2. Ponle un título y di qué cambia.
3. Escribe hasta tres archivos enteros (de 1 MiB como mucho cada uno), o pega un parche (la salida de `git diff`).
4. Pulsa **Proponer el cambio**.

[![Formulario de una propuesta nueva](/ayuda/img/proponer.jpg)](/ayuda/img/proponer.jpg)

Para un cambio grande, [deriva el proyecto](/ayuda/derivados): trabajas en tu copia y propones desde ella.

## Unir una propuesta

Quien puede escribir en el proyecto (contribuidor o más; un lector no) abre la propuesta y mira **Archivos**, donde puede comentar por línea. Después pulsa **Unir al tronco**. El botón está apagado mientras no hayas visto los cambios de la última versión o si la propuesta es un borrador. El cambio queda a nombre de quien lo propuso. Si toca una zona protegida, espera la aprobación de quien corresponda.

[![Propuesta abierta, lista para unir](/ayuda/img/propuesta.jpg)](/ayuda/img/propuesta.jpg)

## Deshacer un cambio

Un cambio no se borra: se revierte, y queda otro cambio que lo deshace.

El botón **Revertir** solo sale a quien puede escribir en el proyecto (contribuidor o más), en el tronco principal y con el proyecto sin archivar. El primer cambio (`@1`) no se revierte.

1. En **Tronco**, abre el cambio que quieres deshacer.
2. Pulsa **Revertir**. Antes de hacer nada, la página te enseña qué archivos van a volver a como estaban.
3. Escribe el motivo y pulsa **Revertir**.

Si un cambio posterior tocó las mismas líneas, la página señala los choques archivo por archivo.
