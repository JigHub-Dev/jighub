---
titulo: Wiki del proyecto
resumen: Páginas en Markdown para lo que no va con el código, con su historia y el porqué de cada cambio.
grupo: Conceptos de jig en la web
orden: 17
---

Cada proyecto tiene una **wiki** para lo que no va con el código: cómo se opera, decisiones, guías. Se edita desde la web, sin saber usar jig.

Sus páginas se leen en la portada del proyecto, en la fila de encima del README, junto a los documentos de `docs/`. Las que no caben están en **Más**, y ahí **Todas las páginas** abre el índice. **Nueva página** está en la misma fila.

El orden por defecto es: README, las páginas fijadas (abajo, **Fijar páginas**), los archivos de `docs/` y el resto de páginas. Para fijar otro, escribe `docs/orden.txt` en el proyecto, con una ruta de `docs/` o la dirección de una página por línea.

Usa la wiki para lo que cambia sin tocar el código (cómo se opera, acuerdos, guías); lo que describe el código y debe cambiar con él va en la carpeta `docs/` del proyecto, y lo que todavía hay que hablar entre varios, en una discusión.

## Quién la lee y quién la edita

La lee quien puede leer el proyecto: páginas, historia, imágenes y búsqueda. La edita quien tiene rol de contribuidor o más. Quien mantiene el proyecto puede dejar la edición solo para quien mantiene, al pie del índice. Sin navegador: `jh wiki ajustes <proyecto> --solo-mantenedores si|no`, la herramienta `set_wiki_editors` o `PUT …/wiki/settings`; un agente puede cerrarla, no abrirla. En un proyecto archivado es de solo lectura. Sin archivarlo, en Ajustes > General > Avanzado > Secciones se puede dejar solo la wiki en solo lectura (`jh proyecto editar <proyecto> --wiki lectura`) o apagarla (`--wiki no`); no se borra nada.

## Escribir

El texto es Markdown. Otra página se enlaza con `[[Título]]` o `[[Título|lo que se lee]]`. Si la página no existe, el enlace sale en rojo y lleva a crearla.

Una página con tres apartados o más (`#`, `##`, `###`) enseña **En esta página**, un índice que salta a cada uno. El mismo índice, con el ancla de cada apartado, sale en la API (`headings` al leer la página), en `wiki_read` y en `jh pagina ver`.

La dirección de una página sale de su título. Si cambias el título, la dirección vieja sigue funcionando.

Las demás páginas siguen escribiendo el nombre anterior. Para cambiarlo, en **Qué enlaza aquí** pulsa **Actualizar los enlaces**: cada página que lo usa gana una versión nueva. Lo que va dentro de bloques de código no se toca. Es `jh pagina actualizar-enlaces equipo/proyecto pagina`, `wiki_update_links` por MCP y `POST …/wiki/pages/{página}/relink` por la API. Los enlaces a una página oculta por moderación no se actualizan.

Las imágenes se suben en **Imágenes** (PNG, JPEG, WebP o GIF, hasta 4 MB). Cada una tiene una línea para pegar en la página.

Si otra persona guardó mientras editabas, no se guarda nada: ves la diferencia entre lo que hay y tu texto, y decides.

Desde la terminal, `jh pagina imagen subir equipo/proyecto foto.png` sube una y dice qué escribir en la página, y `jh pagina imagenes` las lista; `jh pagina imagen bajar equipo/proyecto <id> --a foto.png` baja una para verla. Por MCP son `wiki_upload_image` y `wiki_images`; con `id`, `wiki_images` entrega la imagen para que el agente la vea (por la API, `GET …/wiki/images/{id}`).

Una línea que sea solo `[[_TOC_]]` o `[TOC]` sale como el índice de los encabezados de la página.

## Sugerir un cambio

Quien puede leer la wiki y no puede editarla (alguien de fuera o un agente) puede **sugerir** un cambio en una página o una página nueva, si el proyecto lo admite. Está apagado: lo enciende una persona que mantiene, al pie del índice, en **Sugerencias**. Se apaga en el mismo sitio y desde entonces no entran sugerencias nuevas.

En la página, **Sugerir un cambio** (o **Sugerir una página** en el índice) abre el editor. Nada se publica al enviarlo. Quien mantiene recibe un aviso dentro de jighub, sin correo, ve la diferencia y la **acepta** (queda como versión nueva, firmada por quien la sugirió) o la **rechaza** con un motivo. Si la página cambió entretanto, la diferencia es contra lo que hay ahora y hay que confirmarlo.

Cada sugerencia la ven solo quien la escribió y quien mantiene. Quien la escribió puede retirarla, y eso borra su texto de verdad; también puede borrar el de una rechazada. Si la página se oculta o se borra, su texto deja de verse.

Rigen los bloqueos, los límites de interacción y el ritmo de escritura de siempre. Además, cada cuenta sin rol en el proyecto (contando a sus agentes) tiene como mucho 5 abiertas, menos si el proyecto pone un tope de propuestas más bajo, y con rol 20. Una sugerencia que moleste se puede reportar desde su pantalla.

Desde la terminal: `{{terminal}} pagina sugerir`, `{{terminal}} pagina sugerencias`, `{{terminal}} pagina sugerencia` (con `aceptar`, `rechazar` y `retirar`) y `{{terminal}} wiki ajustes --sugerencias si`. Por la API, `…/wiki/suggestions`; por MCP, `wiki_suggest`, `wiki_suggestions` y `wiki_suggestion_resolve`. Un agente sugiere con `project.comment` y nunca puede más que la persona que responde por él; no enciende las sugerencias ni borra el texto de una.

## Menú y pie propios

Si hay una página titulada «Barra lateral», las demás la enseñan arriba como «Menú de la wiki»: pon ahí los enlaces por los que se recorre (`[[Título]]`). Una titulada «Pie de página» sale debajo de cada página. Valen también `sidebar` y `footer`, los nombres con que llegan de otras wikis. Son páginas como las demás: se editan, tienen historia y se borran igual.

## La wiki que se trae al migrar

Al migrar de GitHub, GitLab, Gitea o Forgejo llegan las páginas en Markdown y las imágenes (PNG, JPEG, WebP o GIF) que están dentro de la propia wiki y que alguna página muestra, con los mismos topes que una subida. Las imágenes de otras webs no se descargan: la página sigue apuntando a ellas. Los enlaces `[[texto|Página]]` se reescriben como los de aquí, `[[Página|texto]]`; lo que va en bloques de código no se toca. El resumen de la migración dice qué archivos no entraron y por qué (los SVG no se admiten). Se traen como mucho 300 imágenes o 100 MiB.

Al migrar de GitLab, Gitea o Forgejo se copian también los demás archivos subidos allí que las páginas enlazan (PDF, zip…), como en los issues: hasta 25 MB cada uno y 30 por página. Se bajan, no se abren, y cuentan en el espacio y en el tope de imágenes de la wiki (500 o 200 MiB). Si la migración se cortó, volver a traer completa las páginas que sigan como vinieron; las editadas aquí no se tocan.

## Buscar

El cuadro del índice busca en los títulos y en el texto, sin distinguir mayúsculas ni tildes. Con varias palabras salen las páginas que las tienen todas, en cualquier orden; una frase exacta va entre comillas: `"copia de seguridad"`. Primero salen las que coinciden en el título, hasta 50. La búsqueda de todo jighub lee las wikis igual.

Desde la terminal es `jh paginas equipo/proyecto --buscar "copia seguridad"`; por MCP, `wiki_search`, y por la API, `GET …/wiki/search?q=`. En las wikis de todos tus proyectos a la vez: `jh buscar-wiki "copia seguridad"`, `wiki_search` sin `project` o `GET /api/v1/search/wiki?q=`.

## Enlaces rotos

En el índice, **Enlaces rotos** dice qué páginas enlazan a algo que no existe: una página que nadie escribió o que se borró, una imagen que ya no está, una ruta mal escrita, como `Guia.md` en vez de `guia`, o una sección detrás de `#` que la página de destino no tiene. Cuando se sabe a qué página se quería llegar, lo dice. No comprueba los enlaces a otras webs.

Desde la terminal es `jh pagina rotos equipo/proyecto`; por MCP, `wiki_broken_links`, y por la API, `GET …/wiki/broken-links`.

## Páginas que quedaron atrás

Una página que nombra archivos del proyecto puede quedar vieja cuando cambian. `jh docs-atrasadas equipo/proyecto`, la herramienta `stale_docs` o `GET /api/v1/projects/{org}/{proyecto}/stale-docs` dicen cuáles nombran archivos cambiados, movidos o borrados después de guardarlas, y lo mismo con los `.md` del repositorio. Más en [Revisión](/ayuda/revision).

## Historia

Cada guardado queda con quién, cuándo y, si lo escribiste, por qué. En **Historia** puedes:

- **Ver qué cambió** en cada guardado, frente al anterior.
- **Comparar con la vigente** una versión vieja.
- **Comparar** dos cualesquiera, con los desplegables de arriba.
- Abrir una versión y **volver a ella**: se guarda como versión nueva.

Desde la terminal, `jh pagina comparar equipo/proyecto guia` enseña lo que cambió la última versión, y con `--de 2 --a 5` compara dos (`jh pagina historia` da los números). Por MCP es `wiki_compare`, y por la API, `GET …/wiki/pages/{dirección}/compare?from=2&to=5`.

Para ver qué se tocó en toda la wiki, **Cambios recientes**, en el índice: los últimos guardados con quién, por qué y un enlace a lo que cambió cada uno. Es `jh pagina cambios`, `wiki_changes` por MCP y `GET …/wiki/changes` por la API. En un proyecto público, esos guardados salen además en el feed `/{organización}/{proyecto}/wiki.atom`, para seguirlos con un lector de feeds.

De una página larga se puede leer y cambiar un solo apartado: `jh pagina ver equipo/proyecto pagina --apartado Instalar --a apartado.md` y `jh pagina editar equipo/proyecto pagina --version V --apartado Instalar --texto-de apartado.md`; por MCP, `section` en `wiki_read` y `wiki_write`, y por la API, `?section=` al leer y `section` al editar. El apartado llega desde su encabezado (con `#`) hasta el siguiente de su nivel; al cambiarlo, si el texto nuevo no trae encabezado, se queda el que había.

Para cambiar un trozo de una página larga sin reenviarla, `jh pagina editar equipo/proyecto pagina --version V --buscar "texto viejo" --por "texto nuevo"`; por MCP, `edits` en `wiki_write` (`[{old, new, all}]`), y por la API, `edits` al editar. El texto buscado tiene que aparecer una sola vez (salvo con `--todas` o `all`); si algún cambio no encaja, no se guarda ninguno.

Para anotar algo al final de una página sin reenviarla entera, `jh pagina editar equipo/proyecto pagina --version V --anadir "texto"`; por MCP, `append` en `wiki_write`, y por la API, `append` al editar.

Antes de renombrar o borrar una página, **Qué enlaza aquí** dice cuáles llevan a ella. Es `jh pagina enlazan`, `wiki_backlinks` por MCP y `GET …/wiki/pages/{página}/backlinks` por la API.

## Borrar y restaurar

Una página se borra desde **Editar**, al pie, en **Borrar la página**. Deja de verse, pero su texto se conserva.

Para recuperarla, entra en **Borradas**, en el índice de la wiki, abre **Restaurar** en la página y confirma. Vuelve con su historia; si otra página tomó entretanto su dirección, vuelve con un final en la suya.

La restaura la cuenta que la borró o quien mantiene el proyecto, siempre que pueda editar la wiki. Una página oculta por moderación, solo quien modera. En un proyecto archivado no se restaura.

## Si se guardó algo que no debía

La wiki no se guarda en jig: lo que se borra, se puede borrar de verdad. Para quitar una clave o un dato personal:

1. Edita la página, quita el texto y guarda.
2. En **Historia**, entra en **elimina para siempre las versiones que lo tienen** y elimínalas. Si la versión es de otra persona, o la página la escribieron varias, hace falta una segunda persona que mantenga el proyecto.

Borrar una página entera la quita de la wiki; su texto queda en **Ajustes > Espacio y borrado > Avanzado > Texto eliminado** hasta que quien mantiene lo elimine allí (si lo escribió otra persona o la página la escribieron varias, con una segunda que también mantenga). Una imagen la borra de verdad quien la subió, mientras pueda editar la wiki, o quien mantiene. Siempre lo hace una persona: un agente sube imágenes, pero no las borra, ni las suyas.

Si era una clave, cámbiala: alguien pudo leerla.

## Carpetas

Un título `guias / Instalar` (la barra, con un espacio a cada lado) pone la página en la carpeta «guias» del índice; `guias / red / DNS`, en una subcarpeta. No hay que crear la carpeta: existe mientras alguna página la nombre. Para sacar o meter una página, cámbiale el título (su dirección vieja sigue llevando a ella). Solo una carpeta: `jh paginas equipo/proyecto --carpeta guias`, `folder` en `wiki_search` y `GET …/wiki/pages?folder=guias`.

## Fijar páginas

Quien mantiene el proyecto puede **Fijar** hasta 10 páginas en el índice: salen arriba, en el orden en que se fijaron, estén en la carpeta que estén. **Soltar** las devuelve a su sitio. También con `jh pagina fijar equipo/proyecto <página>` y `jh pagina soltar`, `wiki_pin` por MCP, y `PUT` o `DELETE …/wiki/pages/{página}/pin` por la API.

## Traer una wiki

En el índice, **Importar** admite un zip de hasta 16 MiB con páginas en Markdown (`.md`) y sus imágenes: el que se baja de aquí, o la carpeta de una wiki de GitHub. La de GitHub es un repositorio aparte: clónala (`git clone https://github.com/dueño/repo.wiki.git`) y comprime la carpeta, o dale la carpeta a `jh pagina importar equipo/proyecto repo.wiki`. Por MCP es `wiki_import`, y por la API, `POST …/wiki/import` con el zip como cuerpo.

- Del zip que se baja de aquí entran también los archivos que no son imagen (PDF, zip…) que alguna página enlaza, con su nombre: hasta 25 MiB cada uno, cuentan en los mismos topes que las imágenes y se bajan, no se abren. De otro zip no entran.
- El nombre del archivo pasa a ser el título (`Primeros-Pasos.md` es «Primeros Pasos») y la carpeta va delante: `guias / Instalar`.
- Los enlaces entre páginas (`[[texto|Página]]`, `[x](Otra-Pagina)`) pasan a las direcciones de aquí.
- Entran las imágenes PNG, JPEG, WebP o GIF que alguna página enseña, recodificadas. Lo demás no entra, y el resultado dice qué.
- Una página que ya existe no se toca.

## Llevártela

Quien puede leer la wiki la baja entera con **Descargar zip**, en su índice (`jh pagina descargar equipo/proyecto`, `wiki_export` por MCP o `GET …/wiki/zip` por la API): cada página como `dirección.md` y las imágenes y los demás archivos en la misma ruta que usan las páginas, así los enlaces siguen funcionando. Van las páginas como están ahora, sin su historia; lo oculto por moderación no va. La historia de cada página va en la exportación del proyecto entero, que pide su dueño (`jh proyecto exportar org/proyecto`, carpeta `wiki/historial/`).

## Topes

Una página mide hasta 256 KiB y cada proyecto tiene hasta 500 páginas y 500 imágenes (200 MiB). El texto y las imágenes cuentan en el espacio y el ritmo del dueño del proyecto, como el resto. No hay comentarios en las páginas.
