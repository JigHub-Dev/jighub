---
titulo: Troncos, marcadores y versiones
resumen: Nombres para puntos del tronco, publicar versiones y los troncos de un proyecto.
grupo: Conceptos de jig en la web
orden: 15
---

## Marcadores

Un **marcador** es un nombre que apunta a un `@N`. jig pone dos: `@verde` y `@verde-completo`. Un proyecto puede crear los suyos, por ejemplo `@produccion`. Hay dos tipos: **fijos**, que no se mueven (como una etiqueta de git), y **móviles**, que se mueven a mano. En la web se ven en el tronco, en cada cambio y en los rangos (`@produccion..@verde`). Se crean y se mueven desde la pestaña Troncos de cada proyecto, con permiso de land. Para ver el código en un marcador, escribe su nombre en «Ir a otro cambio» o ponlo donde va el número en la dirección (`/arbol/@produccion`); `/descargar/produccion.zip` baja ese código. En «Comparar» vale escribir dos marcadores (`@v1.0` y `@v2.0`). También vale donde va un número al leer y comparar desde fuera: `ref=produccion` en `tree`, `file`, `blame`, `line-history` y `text-history` de la API (`from` y `to` en `compare`), y `jh archivo ver … --cambio produccion` o `jh comparar o/p @produccion @verde`.

Desde la terminal: `jh marcadores organización/proyecto`, y `jh marcador crear|mover|borrar organización/proyecto nombre --motivo "…"` (crear y mover piden `--cambio @N`; `--movil` crea uno móvil y `--tronco` trabaja en el tronco de una versión). Un agente tiene además `list_markers` y `manage_marker` por MCP, con el mismo permiso `project.land` y las mismas protecciones. Con `action` «protect», `manage_marker` suma un patrón (como `v*`) a los marcadores protegidos; pide `project.settings` y por ahí no se quita ninguno. Cambiando la lista por la API, un agente solo puede añadir patrones o ensancharlos; quitar o estrechar lo hace una persona. **Borrar un marcador lo hace una persona:** no vuelve y el nombre queda gastado, así que a un agente se le responde 403.

La **historia** de un marcador dice cuándo se creó y cada vez que se movió: desde qué `@N`, quién y por qué. En la pestaña Troncos, en la fila de un móvil que ya se movió; con `jh marcador historia organización/proyecto produccion`; por MCP, `list_markers` con `history`; y en la API, `GET …/markers/{nombre}/history`. La ve quien ve los marcadores.

¿Está en verde una versión antes de publicarla? Cada tronco tiene su verificador: `jh verificacion org/proyecto --tronco v1`, `trunk_status` con `trunk` en MCP y `GET …/verification?trunk=v1`.

## Marcadores protegidos

En la pestaña Troncos, quien mantiene el proyecto escribe patrones de nombre, uno por línea (hasta 20). El asterisco vale por cualquier tramo: `v*` protege `v1.0` y `v2.0-rc1`. Un nombre que case solo lo crea, mueve o borra quien mantiene, también al publicar una versión o borrar su borrador, en la web, en la API y con `jh`. En una versión ya publicada con un nombre que case, solo quien mantiene cambia el título, las notas y si es preliminar, y sube, borra o reemplaza sus adjuntos; una subida que ya iba en camino cuando se publicó o se protegió el nombre no se guarda. Con un token, además tiene que llevar el permiso `project.settings`. Los demás pueden guardar borradores con ese nombre, con sus notas y adjuntos, pero no publicarlos. Cada cambio de la lista y cada intento negado quedan en la auditoría. Por la API: `…/protected-markers`.

La regla la aplica jighub. Los tokens que jighub entrega a `jig` no permiten tocar marcadores, pero quien administra el servidor de jig puede hacerlo directamente allí, y las reglas `[markers]` de `jig.toml` mueven marcadores móviles sin pasar por jighub. No pongas en esas reglas un nombre que quieras reservar a quien mantiene.

## Versiones

Una **versión** (`/{org}/{proyecto}/versiones`) se apoya en un marcador fijo con la etiqueta de la versión (`v1.4`). Al publicarla se congela su resumen de cambios: por tarea y por etiqueta, con los agentes y las personas que participaron. Las notas escritas se pueden editar (con un [nombre protegido](#marcadores-protegidos), solo quien mantiene); el `@N` y la etiqueta, no. Cada versión ofrece archivos `tar.gz` y `zip` reproducibles con su suma SHA-256. Los borradores solo los ven quienes pueden hacer land.

Cuando principal ya va por delante de una versión publicada, su página dice cuántos cambios han entrado desde entonces y lleva a verlos y, si puedes hacer land, a publicar la siguiente. La lista lo dice en la última versión.

### Antes de publicar

La ficha de un borrador dice, a quien puede publicarlo, si su `@N` está en verde, si hay un incidente abierto en su tronco, si lleva algún cambio que se revirtió después, qué queda abierto en su hito y si no tiene notas. **El hito de una versión es el que se llama como su etiqueta**, con o sin la «v» (`v1.4` o `1.4`). Son avisos: ninguno impide publicar.

Si la versión sale del tronco de una versión (no de `principal`), la ficha dice además, también ya publicada, lo que hace falta para **mantenerla**: si lleva cambios que no están en el tronco del que salió (un arreglo hecho solo allí se pierde en la siguiente; llévalo con `jh cambio llevar`), si en ese tronco hay cambios posteriores que no han salido en ninguna versión, y si jig lo cerrará por inactividad (o ya está cerrado). Un tronco cerrado no se reabre: para seguir arreglando la versión, crea antes un tronco que se conserve nacido de su `@N` (por ejemplo `v1@7`). Cuando del mismo tronco sale otra versión, la anterior deja de decirlo.

Al publicar puedes marcar **Cerrar el hito** (viene marcada si no le queda nada abierto); sus issues abiertas se quedan en él, y para pasarlas a otro está la página del hito. Si la versión se publica sin cerrarlo, la ficha recuerda que sigue abierto.

Con `jh`: `jh version publicar organización/proyecto v1.4 --ensayo` enseña la lista sin publicar, y `--cerrar-hito` publica y lo cierra. Por MCP, `get_release` con `readiness` y `publish_release` con `close_milestone`; por la API, `GET …/releases/{etiqueta}/readiness` y `POST …/publish?close_milestone=true`.

### Retirar una versión

Si una versión publicada tiene un fallo grave, en su ficha abre **Retirar esta versión** y di por qué. No se borra: quien la pida por su etiqueta la baja igual, con el aviso y el motivo en la ficha, la lista, el canal Atom, la API, MCP y `jh`; deja de ser [la última](#orden-entre-versiones) y no cuenta como la versión en la que salió un cambio. Un entorno con despliegue automático por versión no retrocede solo. **Volver a ofrecerla** lo deshace. Con `jh`: `jh version retirar organización/proyecto v1.4 --motivo "…"` y `jh version restaurar`; por MCP, `update_release` con `withdraw` o `restore`; por la API, `PUT` y `DELETE …/releases/{etiqueta}/withdrawn`. Pide lo mismo que publicar, y con un nombre protegido solo puede quien mantiene. Un agente puede retirar, pero volver a ofrecerla lo hace una persona: tampoco puede publicar otra versión en el mismo `@N`, ni pedir ese `@N` en un entorno que solo admite versiones publicadas.

### A quien reportó lo que arregla

Al publicar, quien abrió un issue que corrigen los cambios que estrena la versión (desde la anterior) recibe un aviso con el número y la etiqueta; si lo abrió un agente, lo recibe quien responde por él. Basta con poder leer el proyecto, así que también le llega a quien reportó sin ser del equipo. No se avisa de la primera versión, ni de las que salen del tronco de una versión, ni de lo que se revirtió antes del corte.

### Publicar a una hora

Un borrador puede publicarse solo: en su ficha, pon la fecha y la hora (UTC) y pulsa **Programar**; volver a hacerlo la cambia y **Quitar la hora** la cancela. Con `jh`: `jh version programar organización/proyecto v1.4 --hora 2027-01-02T15:00:00Z` o `--quitar`. Por MCP, `update_release` con `publish_at` o `unschedule`; por la API, `PUT` y `DELETE …/releases/{etiqueta}/schedule`.

La casilla de cerrar el hito vale también al programar (`--cerrar-hito` en `jh`, `close_milestone` en MCP y en la API): el hito que se llama como la etiqueta se cierra cuando la versión sale, no antes. Si no se pudo cerrar, la versión sale igual y le llega un aviso a quien la programó. Volver a programar sin la casilla, o quitar la hora, la olvida.

A esa hora se comprueba otra vez que quien lo programó, con el mismo token si lo pidió con uno, todavía puede publicar: la cuenta sigue activa, conserva el permiso, el proyecto no está archivado y el nombre no quedó protegido fuera de su alcance. Si no, no se publica, la ficha dice por qué y le llega un aviso (de un agente, a quien responde por él). No se programa con una aplicación conectada ni con una credencial de CI.

### Qué trae actualizar

Para saber qué ganas al pasar de una versión a otra: **Comparar dos versiones** en la web; `jh version ver organización/proyecto v1.2 --desde v1.0` (con `--cambios`, desde la anterior); `get_release` con `since` o `changes` por MCP; o `…/releases/v1.2/changes?since=v1.0` por la API. Salen los cambios, las propuestas unidas y los issues que se cerraron, y lo que hay que mirar antes de actualizar: migraciones, variables nuevas de los `.env.example`, cómo se levanta y lo marcado como incompatible ([qué se mira](/ayuda/despliegues)). En la API es `upgrade`; en la web sale al mirar [qué sale en una subida](/ayuda/despliegues).

### Un arreglo de una versión anterior

Una versión también sale del tronco de una versión: `v1.0.1` desde el tronco `v1`, después de [llevarle el arreglo](#troncos). En **Nueva versión** elige el tronco; el `@N` es de ese tronco (se escribe `v1@3`) y su marcador fijo se crea allí. La etiqueta no puede ser ya un marcador de `principal`. De un tronco ya cerrado también se publica: sale en la lista como «cerrado». Con `jh`: `jh version crear organización/proyecto v1.0.1 --tronco v1`; por la API y MCP, `trunk`.

El resumen y las notas cuentan lo que entró desde la versión anterior de esa línea: lo llevado desde `principal` aparece con su número, sus propuestas y sus issues de `principal`; lo que solo se hizo en el tronco, como `v1@3`. Los archivos descargables salen de ese corte, y la ficha y la API dicen de qué tronco es.

Publicarla después que una versión más nueva no la convierte en [la última](#orden-entre-versiones). Quien puede hacer land fija como última la que quiera al editarla, con `jh version editar … --ultima` o con `latest` en la API y MCP; se quita con `--no-ultima`, y sola al publicar una con un número mayor que todas.

### Notas escritas solas

En **Nueva versión** las notas ya vienen escritas con lo que entró desde la versión publicada anterior: las propuestas unidas con su título y número, los issues que se cerraron, los demás cambios con su motivo y los autores, con una línea aparte que da las gracias a quien contribuye por primera vez, también si lo suyo entró como propuesta. Puedes cambiarlas o borrarlas, y nada se guarda ni se publica hasta que tú lo pidas. Si cambias el `@N` sin haber tocado el borrador, se vuelve a escribir y lo ves antes de guardar.

Para empezar desde otra versión, o en «Editar las notas», elige cuál y pulsa **Generar notas**: el borrador se añade debajo de lo que ya tenías escrito.

Desde la API, un borrador creado sin `notes` las trae escritas. Al publicar de una vez, sin borrador, no se escribe nada solo. También con `jh version notas` (con `--a notas.md` quedan en un archivo, para corregirlas y crear la versión con `--notas-de notas.md`) y en la API (`…/releases/generate-notes`). `jh version crear … --generar-notas` las escribe al crear la versión, detrás de las que des (`--desde ETIQUETA` elige desde cuál).

Para que dos no se pisen las notas de un borrador, `jh version editar` admite `--visto` con la marca que enseña `jh version ver`; en la API y MCP es `text_version` en `update_release`. Si el título o las notas ya son otros, no se escribe nada.

## El número de la siguiente versión

Al crear una versión, la etiqueta llega escrita con el número que toca y debajo dice por qué y qué cambios lo deciden. Es una propuesta: cámbiala si quieres. No se crea nada hasta que lo pidas.

Se cuenta desde la versión publicada anterior de la línea, sin lo revertido. Sube el primer número lo que lleve una etiqueta `incompatible` (o `breaking`), el segundo lo que lleve `mejora` o `novedad`, y el tercero lo demás. También valen las secciones de las notas cuyo título diga «novedades», «mejoras» o «rompe compatibilidad». Lo que una etiqueta deja fuera de las notas no decide. Si el proyecto numera con uno o dos números, o por año y mes, el número sale así.

También con `jh version siguiente` (`--tronco`, `--cambio`, `--json`) y en la API (`…/next-release`).

### Agrupar por etiqueta

Cada cambio cuenta con las etiquetas puestas al cambio, a su propuesta y a los issues que cerró. Las notas se reparten en secciones, en orden, y un cambio entra en la primera que le toque; lo que no encaja en ninguna va a **Otros**. Si no hay nada que repartir, se agrupan en propuestas, issues cerrados y cambios por tarea.

De partida hay tres secciones: Novedades (`mejora`), Errores corregidos (`bug`) y Documentación (`documentación`). Quien mantiene elige otras en **Ajustes > Publicar > Notas de versión**, una por línea, así:

```
Lo nuevo = mejora, idea
Arreglado = bug
```

Ahí también se nombran las etiquetas que dejan un cambio fuera de las notas. Admite 20 secciones, 20 etiquetas por sección y 20 de exclusión. Sin la web, `jh version ajustes-notas organización/proyecto`, la herramienta `release_note_settings` o `…/release-note-settings`; cambiarlo pide `project.settings`. Para no pisar lo que otro cambió desde que los leíste, repite su marca al cambiarlos (`--visto` en `jh`, `etag` en MCP, `If-Match` en la API): si ya son otros, no se guarda nada. Lo mismo vale en `jh proyecto marcadores-protegidos` y `jh analisis ajustes`.

Como las notas las lee cualquiera que vea el proyecto, no nombran nada de otros proyectos ni lo que la moderación ocultó, y de eso tampoco se leen las etiquetas. Los cambios revertidos no salen entre los cambios: lo que entró y se revirtió o deshizo antes del corte se nombra aparte, en «Deshecho antes de esta versión». Entran como mucho los 300 cambios más nuevos y 60.000 caracteres; si no cabe todo, se avisa.

No confundir con `jig release`: ese comando solo libera la carpeta de un agente y no tiene relación con las versiones.

Los archivos de una versión y las direcciones para bajarlos salen en `jh version ver`, en `get_release` (MCP) y en `assets[].downloads` de la API.

Para seguirlas con un lector de feeds, `/organización/proyecto/versiones.atom` trae las versiones publicadas. En un proyecto privado el lector manda un token con permiso de lectura en `Authorization: Bearer`. `/organización/proyecto/versiones/ultima` lleva a la última publicada que no es preliminar.

**Insignias para el README** (solo de un proyecto público): además de la del estado del tronco, `/organización/proyecto/insignia/version.svg` dice la última versión y `/organización/proyecto/insignia/tareas.svg` cuántas issues hay abiertas para empezar (con `?para=agentes`, las aptas para agentes). El texto para copiar de las tres está en **Ajustes** del proyecto, en «Insignia para tu README». Sin navegador, `jh proyecto insignias <organización>/<proyecto>`, la herramienta MCP `project_badges` o `GET /api/v1/projects/{org}/{proyecto}/badges` dan las direcciones, el texto para copiar y los feeds Atom del proyecto.

### Orden entre versiones

«La última» es la publicada no preliminar de número de versión mayor, no la que se publicó después: un `v1.0.1` sacado cuando ya existe `v2.0` no le quita el sitio. Entre etiquetas sin un número que comparar manda la fecha. La que se haya fijado a mano pasa por delante.

Para un guion de instalación, `/organización/proyecto/versiones/ultima/descargar/codigo.tar.gz` (o `codigo.zip`) baja siempre el código de esa versión, y con el nombre de un adjunto baja ese adjunto. Añade `.sha256` para su suma, o pide `SHA256SUMS`: un archivo con las sumas de todo lo que se baja de la versión (también en `…/versiones/v1.4/descargar/SHA256SUMS`), para `sha256sum --ignore-missing -c SHA256SUMS`. La ficha de la versión enlaza `SHA256SUMS` y dice de qué `@N` es cada archivo, quién lo subió y cuándo; lo mismo dan la API (`tx`, `uploaded_by`, `built_at`, `sha256sums_url`), `get_release` y `jh version ver`. `jh version bajar organizacion/proyecto v1.4` baja los archivos y comprueba cada suma: si una no coincide, lo dice y no deja el archivo. Las sumas detectan una descarga rota o cambiada por el camino, no quién hizo el archivo: no llevan firma. Con `curl`, usa `-L`; en un proyecto privado, manda además el token en `Authorization: Bearer`. El tronco tiene [su propio feed](/ayuda/cambios).

## Reacciones y discusión de una versión

La ficha de una versión publicada admite **reacciones**, las mismas de la conversación: reacciona quien puede comentar en el proyecto, con los mismos bloqueos y límites de interacción, y se quita pulsando otra vez. Un borrador no las tiene.

Quien mantiene el proyecto puede **abrir la discusión de la versión** en los anuncios: con la casilla al publicar («Abrir discusión de esta versión al publicarla») o después, desde la ficha. Hace falta tener las discusiones encendidas y una categoría de anuncios sin archivar. Cada versión tiene una sola discusión, y un borrador ninguna. La ficha enlaza la discusión y la discusión enlaza la versión. Si la discusión se oculta, la ficha solo la enseña a quien modera. No manda avisos ni correos aparte de los de cualquier discusión.

Si la versión se publica pero la discusión no se puede abrir, se dice por qué y se puede abrir después.

También por la API (`…/releases/{etiqueta}/reactions` y `…/releases/{etiqueta}/discussion`) y por MCP (`get_release`, `react_release`, `open_release_discussion`). La discusión la abre una persona que mantiene, o un agente si él y quien responde por él pueden publicar versiones; queda señalado que la abrió un agente. En `jh`: `version ver` las enseña, `version reaccionar` reacciona y `version discusion` abre la discusión.

## Si un adjunto no se guarda

El aviso nombra el archivo y dice qué hacer. Los que iban antes en el mismo envío sí quedan guardados; revisa la lista antes de repetir.

- **Ya hay uno con ese nombre**: bórralo antes, o súbelo desde la terminal con `--reemplazar`.
- **Pasa el tope por archivo o por versión** (los dos se dicen encima del botón): borra alguno, junta varios en un zip o enlaza en las notas lo que no quepa.
- **Está vacío**: comprueba que se generó bien.
- **El nombre no vale**: sin caracteres invisibles, hasta 200 caracteres y sin terminar en `.sha256`.

## Subir adjuntos desde un guion

Para publicar los binarios que compilas sin pasar por el navegador: `jh version subir organización/proyecto v1.4 dist/app-linux`. Se pueden dar varios a la vez. El archivo se llama como en tu disco, o como diga `--nombre`, y `--reemplazar` cambia el que ya tenga ese nombre (el viejo se sigue bajando hasta que el nuevo está entero). Para bajar solo algunos, `jh version bajar organización/proyecto v1.4 --archivo '*.deb'`. `jh version quitar-archivo` lo borra. Un borrador se cambia con `jh version editar` y se borra con `jh version borrar`; si los archivos generados fallaron o se perdieron, `jh version rehacer` los vuelve a preparar. Por MCP, `create_release`, `publish_release`, `rebuild_release` y `upload_release_file`, que adjunta un archivo de hasta unos 9 MB. Por la API es `POST …/releases/{etiqueta}/assets/{nombre}` con el archivo como cuerpo. Los topes y los permisos son los de la web. Por MCP, `upload_release_file` con `replace` sustituye el que ya tenga ese nombre.

**Lo que quita un agente va a la papelera del proyecto:** un adjunto que borra o sustituye, y un borrador que borra, con sus adjuntos. Se lista y se restaura con `jh quitado` (`project_trash` en MCP), con permiso de land y, si el nombre está protegido, siendo quien mantiene. Sigue contando en el espacio mientras esté allí; un borrador restaurado vuelve sin hora programada. Eliminarlo para siempre lo hace una persona. Lo que borra una persona no pasa por la papelera.

## Que te avisen

En **Versiones**, **Avisarme**: marca las versiones nuevas o cualquier marcador móvil (por ejemplo `@produccion`). En la lista de marcadores de **Troncos** está el botón **Seguir**, y `jh marcador seguir <org/proyecto> <nombre>` hace lo mismo. Para una familia usa un patrón (`entorno-*`): también avisa cuando se crea o se borra uno que encaje. El aviso llega a «Avisos», y a tu correo según tus ajustes, con el `@N` de antes y el de después, quién lo movió y los primeros 10 cambios que entran o salen; lo que mueves tú no te avisa. Cuando lo mueven con `jig`, se nota en un minuto o poco más; varios movimientos en una hora son un solo aviso. Si borran un marcador que sigues por su nombre, te llega un último aviso y se deja de vigilar. Puedes vigilar 20 marcadores por proyecto y 200 cosas en total. También por la API (`…/release-watch`) y por MCP (`release_watch`, `set_release_watch`). Elegir qué vigilas es cosa de una persona: un agente puede leerlo, no cambiarlo, y aguarda con `jh esperar marcador organización/proyecto produccion` o `jh esperar version organización/proyecto v1.4` (`wait_for` con `for=marker` o `for=release`). Lo que vigilas en todos tus proyectos está al final de [Proyectos que observas](/avisos/suscripciones/proyectos), en `jh vigilar lista`, en `GET /api/v1/user/release-watches` y en MCP `list_release_watches`.

## Troncos

Un proyecto tiene un tronco `principal`. Además puedes crear otros, con nombre y propósito, por ejemplo para mantener una versión anterior o aislar una obra grande. Se crean y se cierran en la pantalla Troncos (`/{org}/{proyecto}/troncos`), con permiso de land; uno cerrado no se vuelve a abrir. Para trabajar en uno desde tu máquina: `jig start "tarea" --trunk v1`. Para copiarle un arreglo de `principal` sin usar la máquina, abre el cambio y pulsa [Llevar a una versión](/ayuda/cambios).

Si el verificador deja en rojo un tronco que se conserva (`--conservar`, o la casilla al crearlo), sale el aviso del incidente en «Avisos», con enlace a ese tronco, y se cierra solo cuando vuelve a estar en orden. Si el verificador revierte algo ahí, se avisa a quien responde por el agente autor, como en `principal`. Cómo tomarlo y anotarlo: [incidentes de un tronco de versión](/ayuda/tronco).

Para leer lo que hay en el tronco de una versión sin carpeta: su historia con `jh cambios organización/proyecto --tronco v1` (`changes?trunk=v1`, `list_changes` con `trunk`), y además `jh archivos`, `jh archivo ver`, `jh autoria` y `jh cambio ver` admiten `--tronco v1`; por MCP, `trunk` en `list_files`, `read_file` y `trunk_status`; por la API, `?trunk=v1`. Comparar dos `@N` de ese tronco y sacar su parche: `jh comparar … --tronco v1` y `jh cambio parche … --tronco v1` (`compare_changes` con `trunk`). Buscar quién puso un texto: `jh quien-puso … --tronco v1`. Su código se baja entero con `jh proyecto descargar organización/proyecto --tronco v1`.

Para bajar su código, el menú **Descargar** mientras lo miras, o `jh proyecto descargar organización/proyecto --tronco v1` desde la terminal.

Desde la terminal: `jh troncos organización/proyecto`, `jh tronco ver|crear|cerrar organización/proyecto v1` (crear pide `--proposito`) y `jh cambio llevar organización/proyecto @120 --a v1 --motivo "…"` (sin `--a` dice a qué troncos puede ir; con `--ensayo` no escribe nada; con `@120,@123` los lleva uno a uno, en orden, y se para en el primero que no entre; con `--otra-vez` repite uno que entró en ese tronco y allí se deshizo). Para revertir en un tronco de versión, `jh revertir organización/proyecto @7 --tronco v1` (sin `--confirmar` no escribe nada). Por MCP, `list_trunks`, `manage_trunk` y `graft_change`; por la API, `…/trunks`, `…/trunks/{nombre}` y `…/changes/{N}/graft`. Los permisos son los de la web; con un token, crear o cerrar un tronco pide además **Crear, cerrar y ajustar troncos** (`project.trunks`), que se marca aparte y los tokens de antes no tienen.

### Avisar a tu CI de lo que pasa en un tronco de versión

Los webhooks `trunk.land` (entra un cambio), `trunk.green` y `trunk.red` (corrida del verificador, en un tronco que se conserva) sirven para armar y probar el parche de una versión sin mirar. Van aparte de `land.created` y `verify.*`, que son solo de `principal`.

### Comparar versiones de troncos distintos

«Comparar versiones» da el resumen y «Ver el diff completo» también cuando cada versión se cortó en su tronco: son los archivos tal como quedan en cada punto. Debajo salen los cambios que solo tiene cada lado desde donde se separan, y el diff se descarga como `.patch` o `.diff` (`jh cambio parche organización/proyecto v2@3 --desde v1@12`). Sin abrir la web: `jh comparar organización/proyecto v1@12 v2@3 --diff`, `compare_changes` con `from_trunk` y `to_trunk` por MCP, o `…/compare?from=12&from_trunk=v1&to=3&to_trunk=v2` en la API. El [resumen de revisión](/ayuda/revision) de la diferencia: la casilla del diff, `jh cambio resumen organización/proyecto v2@3 --desde v1@12`, `summary` en `compare_changes` o `…/compare/review-summary` con los mismos parámetros.

### Qué le falta a una versión

La página del tronco (y `jh tronco ver`, `list_trunks` con `trunk` y `GET …/trunks/{nombre}`, en `last_release`) dice cuál es la **última versión publicada** cortada en él y cuántos cambios han entrado después sin publicar.

La página del tronco (Troncos, y su nombre) lista los cambios de `principal` que no tiene, con un enlace a cada uno para llevarlo. `jh tronco ver` y `list_trunks` con `trunk` dan además lo que ya se le ha llevado y, en `jh`, la orden para ver lo de `principal` que le falta. `jh cambios organización/proyecto --sin-llevar v1` lista los `@N` de `principal` que el tronco `v1` no tiene: los que entraron después de que naciera y no se le han llevado (ni directamente ni pasando por otro tronco, como de `v0.9` a `v1`) ni llegaron desde él. Lo que un tronco revirtió después cuenta como que no lo tiene. Con `--etiqueta bug`, solo los arreglos. Por la API es `…/changes?missing_in=v1` y por MCP, `list_changes` con `missing_in`. Mira como mucho los 5.000 cambios más recientes.

Cada uno dice además **qué toca**: el programa, solo pruebas o solo documentación, para saber cuáles hay que mirar antes de publicar un arreglo. La página cuenta cuántos tocan el programa y tiene un botón para ver solo esos; con `jh`, `--area program` (o `tests`, `docs`), y en la API y MCP, `area` en `list_changes`. Se decide por los nombres de los archivos (carpetas y sufijos de prueba, Markdown, `LICENSE`, lo que no es código dentro de `docs/`) y ante la duda es programa. El que todavía no está en el índice de rutas cuenta como programa.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [API](/ayuda/api).

## En qué versión salió un cambio

La página de un cambio `@N` dice **Desde** qué versión publicada lo incluye: la primera cortada en ese `@N` o después, o en un tronco que nació de él. En una versión cortada en el tronco de una versión cuenta lo que había allí en el corte: entra lo que se le llevó después de nacer y no entra lo que allí se revirtió antes de cortar. Si esa es preliminar, dice además desde cuál es estable. Una versión que ya tenía el cambio revertido no cuenta. Si ninguna lo incluye todavía, lo dice.

## ¿Ya está puesto el arreglo?

Sin abrir la web: `jh cambio donde organización/proyecto @120`, la herramienta `where_is_change` de MCP o `…/changes/120/releases` en la API dicen desde qué versión publicada va incluido, qué troncos de versión lo tienen y, a quien pertenece al proyecto, en qué entornos está.

No hace falta abrir el cambio. Un issue que cerró un `@N` de este proyecto, y una propuesta unida al tronco principal, dicen en la misma ficha desde qué versión publicada va incluido. A quien pertenece al proyecto le dicen además en qué [entornos](/ayuda/despliegues) está.
