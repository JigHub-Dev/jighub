---
titulo: Wiki del proyecto
resumen: Páginas en Markdown para lo que no va con el código, con su historia y el porqué de cada cambio.
grupo: Conceptos de jig en la web
orden: 17
---

Cada proyecto tiene una **wiki** (pestaña **Wiki**) para lo que no va con el código: cómo se opera, decisiones, guías. Se edita desde la web, sin saber usar jig.

Usa la wiki para lo que cambia sin tocar el código (cómo se opera, acuerdos, guías); lo que describe el código y debe cambiar con él va en la carpeta `docs/` del proyecto, y lo que todavía hay que hablar entre varios, en una discusión.

## Quién la lee y quién la edita

La lee quien puede leer el proyecto: páginas, historia, imágenes y búsqueda. La edita quien tiene rol de contribuidor o más. Quien mantiene el proyecto puede dejar la edición solo para quien mantiene, al pie del índice. En un proyecto archivado es de solo lectura.

## Escribir

El texto es Markdown. Otra página se enlaza con `[[Título]]` o `[[Título|lo que se lee]]`. Si la página no existe, el enlace sale en rojo y lleva a crearla.

La dirección de una página sale de su título. Si cambias el título, la dirección vieja sigue funcionando.

Las imágenes se suben en **Imágenes** (PNG, JPEG, WebP o GIF, hasta 4 MB). Cada una tiene una línea para pegar en la página.

Si otra persona guardó mientras editabas, no se guarda nada: ves la diferencia entre lo que hay y tu texto, y decides.

## La wiki que se trae al migrar

Al migrar de GitHub, GitLab, Gitea o Forgejo llegan las páginas en Markdown y las imágenes (PNG, JPEG, WebP o GIF) que están dentro de la propia wiki y que alguna página muestra, con los mismos topes que una subida. Las imágenes de otras webs no se descargan: la página sigue apuntando a ellas. Los enlaces `[[texto|Página]]` se reescriben como los de aquí, `[[Página|texto]]`; lo que va en bloques de código no se toca. El resumen de la migración dice qué archivos no entraron y por qué (los SVG no se admiten). Se traen como mucho 300 imágenes o 100 MiB.

## Historia

Cada guardado queda con quién, cuándo y, si lo escribiste, por qué. Puedes comparar una versión con la vigente y volver a una anterior: se guarda como versión nueva.

## Si se guardó algo que no debía

La wiki no se guarda en jig: lo que se borra, se puede borrar de verdad. Para quitar una clave o un dato personal:

1. Edita la página, quita el texto y guarda.
2. En **Historia**, entra en **elimina para siempre las versiones que lo tienen** y elimínalas. Si la versión es de otra persona, o la página la escribieron varias, hace falta una segunda persona que mantenga el proyecto.

Borrar una página entera la quita de la wiki; su texto queda en **Ajustes, Borrado** hasta que quien mantiene lo elimine allí (si lo escribió otra persona o la página la escribieron varias, con una segunda que también mantenga). Una imagen la borra de verdad quien la subió, mientras pueda editar la wiki, o quien mantiene.

Si era una clave, cámbiala: alguien pudo leerla.

## Topes

Una página mide hasta 256 KiB y cada proyecto tiene hasta 500 páginas y 500 imágenes (200 MiB). El texto y las imágenes cuentan en el espacio y el ritmo del dueño del proyecto, como el resto. No hay propuestas de gente de fuera, avisos ni comentarios en las páginas.
