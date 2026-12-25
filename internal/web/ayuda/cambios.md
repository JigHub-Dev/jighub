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

Si prefieres que lo miren antes, pulsa **Proponer para revisión**: no entra nada todavía y sale una propuesta con ese motivo como título. También está al eliminar, mover, restaurar, subir archivos y cambiar varios a la vez; una propuesta admite menos tamaño que entrar directo.

Si mientras escribías alguien cambió lo mismo, no se pisa: la pantalla te lo dice y conserva lo que escribiste. Si se cierra la sesión o falla el envío, lo escrito se guarda en tu navegador; los archivos que ibas a subir hay que elegirlos otra vez.

[![Editor de un archivo con su vista previa](/ayuda/img/editar.jpg)](/ayuda/img/editar.jpg)

En la página de un archivo también tienes **Renombrar o mover** y **Eliminar**. Cada acción es un cambio más en el tronco. Antes de confirmar un renombre, **Ver qué cambia** enseña cada ruta como está y como quedaría, con las mismas comprobaciones que al hacerlo, y no escribe nada.

**Permiso de ejecución** (en la página de un archivo) enseña si es ejecutable y cómo quedaría; guardarlo es un cambio más, sin tocar el contenido. Si no puedes entrar directo, va como propuesta y en ella se lee que solo cambia el permiso.

**Duplicar** (en un archivo o en una carpeta) deja una copia con otro nombre, como un cambio más: el original no se toca y el permiso de ejecución se conserva. No reemplaza lo que ya exista. Admite hasta 200 archivos en propuesta y los topes de una subida si entras directo, con 32 MiB de contenido como mucho.

Sin navegador, y sin bajar ni volver a mandar el contenido (vale para binarios): `jh archivo mover org/proyecto ruta ruta-nueva`, `jh archivo duplicar org/proyecto ruta copia`, `jh archivo ejecutable org/proyecto ruta [--quitar]` y `jh archivo eliminar org/proyecto carpeta`, con `--ver` para mirar sin escribir; por MCP, `move_files` (con `copy` para duplicar y `executable` para el permiso); por la API, `POST …/move` (con `copy` o `executable`). Admiten hasta 200 archivos (mover cuenta dos por cada uno) y 8 MiB al mover.

Para cambiar unas líneas de un archivo sin mandarlo entero: `jh archivo cambiar org/proyecto ruta --buscar "texto" --por "otro"`; por MCP, `edits` en `write_files`; por la API, `edits` en `POST …/commits`. El texto buscado tiene que aparecer una sola vez, o pide cambiarlas todas.

## Escribir en el editor

En un `.md` puedes **pegar o soltar una imagen** en el cuadro (PNG, JPEG, GIF o WebP, hasta 2 MB cada una y 8 a la vez): se escribe su enlace y, al guardar o proponer, la imagen entra en la carpeta `imagenes/` junto al texto, en el mismo cambio. Hasta entonces solo está en esa pestaña, y **Ver cambios** no está disponible.

Al crear un `LICENSE` o un `.gitignore` vacío, encima del cuadro puedes empezar con una plantilla (en las licencias, pon tu nombre donde dice `[nombre del titular]`).

**Tab** usa la sangría que pide el `.editorconfig` del proyecto y, si no dice nada, la que ya tiene el archivo; **Intro** la conserva. Debajo del cuadro puedes elegir otra para esta vez y activar **Ajustar líneas** para no desplazarte de lado (eso se recuerda en este navegador). Con el cursor dentro del cuadro, **Ctrl+/** (o **⌘+/**) comenta y descomenta las líneas, y **Ctrl+F** (o **⌘+F**) busca y reemplaza. Los números de línea van a la izquierda (con las líneas ajustadas no se muestran). Debajo ves en qué línea y columna estás y puedes ir a una línea. Si al mirar el archivo marcas una línea, **Editar** abre en ella. **Ctrl+Intro** guarda. Si tu instalación tiene encendido el color de los cambios, el texto se colorea por sintaxis mientras escribes (hasta 64 KiB y sin ajuste de líneas). Para salir del cuadro con el teclado: **Esc** y después **Tab**.

## Ver cómo queda antes de guardar

Al editar un archivo Markdown, reStructuredText (`.rst`), AsciiDoc (`.adoc`), Org (`.org`), `.csv`, `.tsv`, `.geojson`, `.topojson` o `.ipynb`, la vista previa sale al lado del texto (en un teléfono, en la pestaña **Vista previa**) y se actualiza cuando dejas de escribir. Llega hasta 512 KiB. **Cambios** enseña lo que cambiaste línea a línea y, en tablas y cuadernos, también por filas o celdas.

## Editar un cuaderno por celdas

Al abrir un `.ipynb` con **Editar** salen sus celdas. Puedes cambiar su texto, añadir celdas de **Código** o de **Texto**, **Subir**, **Bajar** y **Quitar** (con **Deshacer**). Aquí no se ejecuta nada: las salidas quedan como estaban. Lo que no tocas queda igual en el archivo, metadatos incluidos. **Guardar** es el mismo de siempre: un solo cambio.

Con **JSON** ves y cambias el archivo tal cual. Se editan así los cuadernos de nbformat 4 de hasta 500 celdas y 1 MiB; los más grandes se cambian desde tu máquina.

## Cambiar varios archivos en un solo cambio

En **Código**, pulsa **Cambiar varios** (o **Editar con otros** en un archivo). Escribe una ruta y pulsa **Editar**, **Crear** o **Eliminar**; repite con cada archivo. Cambiar la ruta en **Se guarda en** lo mueve. **Ver cambios** enseña las diferencias, y todo entra con un solo motivo, o no entra nada. Si no escribes en el tronco, sale una sola propuesta. Si no eres miembro, haz lo mismo en [tu derivado](/ayuda/derivados) y luego pulsa **Proponer a**.

Lo que aún no guardaste se queda en ese navegador hasta 7 días, aunque cierres la pestaña, y se borra al cerrar sesión. Si mientras tanto alguien cambió uno de esos archivos, la pantalla lo dice antes de guardar y tú decides con cuál te quedas. Caben 50 archivos de texto y 2 MiB.

## Aplicar un parche

En **Código**, el botón **Aplicar parche** recibe un diff unificado (el de `git diff`, o el que se descarga de un cambio), pegado o como archivo de hasta 4 MiB. **Ver qué cambia** enseña cada archivo como quedaría, y las zonas protegidas que toca, sin escribir nada. Después entra al tronco como un solo cambio o queda como propuesta, con las mismas reglas que cualquier otra escritura: permisos, revisión obligatoria, horarios, zonas protegidas, reglas `[scan]` de claves si el proyecto las tiene (solo por las que el parche trae de nuevo) y, si alguien cambió esos archivos mientras mirabas la vista previa, no se escribe nada.

Cada tramo se busca cerca del sitio que dice. Si no encaja, o el parche lleva archivos binarios o una ruta que se sale del proyecto, no se aplica ninguna parte.

En la pestaña **Archivos** de un cambio, **Deshacer archivo** abre esa misma vista previa con el parche que devuelve el archivo a como estaba antes del cambio. Si antes elegiste una línea, **Deshacer tramo** deshace solo el bloque que la contiene. En un cambio de otro tronco los botones son **Traer archivo a principal** y **Traer tramo**. Para llevar un solo archivo o tramo de principal a otro tronco, descarga su parche y aplícalo en una carpeta de jig de ese tronco.

## Dejar un archivo o una carpeta como estaba

En la **Historia** de un archivo, pulsa **Restaurar** en la versión que quieres recuperar. También sirve **Restaurar esta versión** al ver el archivo en un `@N` antiguo. Vale para un archivo que ya borraste. También vuelven imágenes, PDF y otros binarios de hasta 1 MiB, sin diferencias que enseñar.

La página enseña lo que cambia respecto de lo de ahora. Nada cambia hasta que confirmas: esa versión entra tal cual como un cambio nuevo, o como propuesta si no escribes en el tronco. La historia no se reescribe. Pasa por las mismas comprobaciones que revertir (permisos, zonas protegidas, aprobaciones y claves retenidas) y, si el archivo cambió entretanto, no se pisa.

Desde la web, un archivo suelto tiene que ser de texto y pesar hasta 1 MiB.

### Una carpeta entera

En la **Historia** de una carpeta pulsa **Restaurar**, o **Restaurar esta carpeta** al mirarla en un `@N` antiguo. La página lista cada archivo: cuál cambia, cuál vuelve y cuál se borra porque entonces no estaba. Lo que se movió fuera de la carpeta se queda donde está. Todo entra en **un solo cambio**, o no entra nada: si algo de la carpeta cambió desde que miraste la página, se te pide mirar otra vez.

Admite hasta 200 archivos y 8 MiB (en una propuesta, 1 MiB por archivo); los binarios entran. No restaura enlaces simbólicos ni `jig.toml`, y el proyecto entero no se restaura de una vez. Desde la terminal: `jh restaurar org/proyecto carpeta @N`, con `--ver` para mirar sin escribir.

### Desde otro tronco

En la historia de un archivo de otro tronco, cada versión ofrece **Traer a principal**, y en la de una carpeta puedes traerla como está en ese punto. Lo que se escribe va siempre a principal; en el otro tronco no se escribe desde jighub. Desde la terminal, `jh restaurar org/proyecto ruta v1@3`.

Sin navegador, también de principal: un agente usa `restore_file` (con `dry_run` para mirar antes, y `trunk` si viene de otro tronco) y por la API es `POST …/restore`.

Para deshacer un cambio entero, usa **Revertir** en la página del cambio.

## Comparar dos versiones de un archivo

En la **Historia** del archivo, marca **desde** en una versión y **hasta** en otra, y pulsa **Comparar las elegidas**. Si las dos están en páginas distintas de la historia, escribe sus números al pie de la página del archivo.

## Resumen para revisar

Marca **Resumen** en la barra del archivo (en un cambio, en una comparación dentro de un tronco o en una propuesta) y sobre el diff salen sus señales de riesgo (zona protegida, código cambiado sin tocar pruebas, caracteres ocultos y otras) y las funciones y tipos que el cambio quita, mueve, cambia o añade; cada nombre lleva a su línea. Debajo, las señales del cambio entero: pulsa una para quedarte con esos archivos, o escribe `riesgo:sin-pruebas`, `riesgo:zona` en el filtro. Se calcula al pedirlo y «sin pruebas» se decide por nombres y carpetas: orienta dónde mirar, no mide cobertura.

Si vuelves a revisar una propuesta, en **Ver solo lo que cambió** el **Resumen** habla solo de ese tramo: las funciones que se añadieron, quitaron o cambiaron desde aquella versión, con las mismas señales calculadas sobre lo cambiado («sin pruebas» quiere decir que desde entonces no se tocó ninguna). Si el tronco también cambió un archivo entre las dos versiones, se avisa en él: puede traer funciones que no son de quien propone. Sin abrir la web: `propuesta resumen equipo/proyecto 4 --desde revision` (o `--desde 2`); por la API, `GET …/proposals/{n}/review-summary?since=review`; un agente, `get_review` con `summary` y `since`.

## Código que solo cambió de sitio

Tres o más líneas seguidas que se quitan en un punto del archivo y aparecen en otro (aunque cambie la sangría) se pintan con otro fondo y una barra en el margen, con su `+` o su `−`. Es solo dentro de un archivo; para saber que una función pasó a otro, mira el **Resumen**.

## Filtrar los archivos

**Filtrar archivos**, encima de la lista, busca en la ruta y además entiende `ext:go` (o `*.go`), `es:nuevo`, `es:modificado`, `es:renombrado`, `es:borrado`, `es:prueba`, `es:generado`, `es:binario`, `es:visto` y `es:sin-ver`. Con `dueño:@equipo` quedan los archivos que CODEOWNERS da a esa persona o equipo, y **Primero lo delicado** pone arriba las zonas protegidas, el código sin pruebas y lo que quita o cambia firmas. **Por carpetas** pone la lista en árbol: cada carpeta se pliega y se despliega (pulsando su nombre; con el teclado, flechas izquierda y derecha, `Intro` o espacio), y el navegador recuerda las que dejaste plegadas en ese proyecto. Mientras filtras salen todas desplegadas, y `-vendor/` quita una carpeta de la lista. Se combinan, y un `-` delante da lo contrario: `ext:go -es:prueba es:sin-ver` deja el código Go que te falta por mirar.

## Qué cambió dentro de una línea

Cuando una línea quitada y la añadida que la sustituye se parecen, las palabras que cambiaron van con un fondo más fuerte, en el diff unificado y en dos columnas. Se empareja por orden dentro de cada bloque; dos líneas muy distintas o muy largas se quedan sin marcas.

## Ver el diff en dos columnas

Donde hay un diff (un cambio, la pestaña **Archivos** de una propuesta y las comparaciones), la barra del archivo ofrece **Unificado** y **Dos columnas**. También se cambia con la tecla `d`, y el navegador recuerda lo que elegiste.

En dos columnas, a la izquierda está como era y a la derecha como queda. Las líneas quitadas y añadidas de un mismo bloque van una frente a otra; donde a un lado no le corresponde ninguna queda un hueco, y las líneas sin cambios salen en los dos lados con su número. Comentas lo quitado en la columna izquierda y lo añadido o sin cambios en la derecha, y cada hilo queda bajo su columna. Si una línea no cabe, desplaza en horizontal: las dos columnas se mueven a la vez.

Un archivo nuevo o eliminado se ve unificado, porque una de las dos columnas iría vacía. En una ventana de menos de 900 píxeles de ancho se ve unificado y no sale el conmutador; tu elección se conserva para cuando vuelvas a una ancha.

## Ver el archivo entero

En los **Archivos** de un cambio, de una comparación o de una propuesta, marca **Archivo entero** en la barra del archivo: cada tramo sin cambios se despliega donde está, sin salir del diff.

## Solo los archivos de los que respondes

Si el proyecto tiene `CODEOWNERS` y el cambio o la propuesta toca archivos tuyos y otros que no, la lista de archivos ofrece **Solo los tuyos**. Sin la web: `{{terminal}} cambio mios org/proyecto @N`, `{{terminal}} propuesta mios org/proyecto 12` o `list_viewed_files` con `mine` en MCP.

## Archivos que escribe una herramienta

En los **Archivos** de un cambio, de una propuesta o de una comparación, los candados de dependencias (`package-lock.json`, `yarn.lock`, `go.sum`, `Cargo.lock` y parecidos), el código generado (`_templ.go`, `.sql.go`, `.pb.go`) y lo minificado llegan plegados si cambian más de 50 líneas. Siguen en la lista con sus cuentas, y **Mostrar el diff** los abre. No se pliegan si tienen comentarios o si el enlace señala sus líneas. Va solo por el nombre: que esté plegado no dice que nadie lo haya revisado.

## Abrir el archivo desde el diff

En un cambio y al comparar dos `@N`, **Ver archivo**, junto al nombre, abre el archivo como queda en ese `@N`.

## Ocultar los cambios de espacios

Cuando un cambio vuelve a sangrar un bloque, marca **Ocultar espacios** en la barra del archivo: las líneas que solo cambiaron en espacios o sangría se ven como sin cambios, y encima se dice cuántas son. El navegador recuerda la elección.

Un agente puede leer el diff igual: `ignore_space=true` en la API (el de un cambio, `compare` y el de una propuesta), `ignore_space` en `get_review` y `compare_changes` por MCP, o `--sin-espacios` en `cambio ver`, `comparar`, `propuesta ver --diff` `propuesta diff` y `proyecto comparar --ruta` de la terminal (al comparar proyectos, `compare_projects` con `path`). La respuesta dice cuántas líneas ocultó, y un archivo que solo cambió en espacios sale sin diff, diciéndolo. Para gastar menos también se puede pedir menos contexto (`context`, o `--contexto`, de 0 a 3). Lo recortado es para leer, no para aplicar, y no cambia lo que se marca como visto ni lo que se aprueba.

Solo cambia lo que ves. Los contadores, lo que se une y lo que se descarga siguen siendo el cambio entero. En lenguajes donde la sangría tiene efecto, como Python o YAML, desmárcala antes de dar el cambio por revisado.

## Enlazar una línea

Junto al nombre del archivo, el botón de copiar deja su ruta en el portapapeles.

Pulsa el número de una línea del diff y la dirección de la barra pasa a apuntar a ella: quien la abra llega a ese archivo, con la línea elegida. Para un tramo, elige varias (arrastrando o con `Mayús` y las flechas) y pulsa **Copiar enlace** en la barra del archivo, o la tecla `y`. En dos columnas, la columna que pulses dice si es la línea de antes o la de después. En el teléfono, tocar el número abre quién escribió la línea; el botón **Copiar enlace** queda en la barra.

El enlace de un cambio `@N` señala siempre lo mismo. En una propuesta, si suben otra versión, los números pueden haberse movido.

## Comentar una línea o varias

En el diff de un cambio o de una propuesta, para comentar una línea pulsa el botón que sale al pasar sobre ella, o elígela con las flechas y pulsa `c` o `Intro`.

Para comentar varias líneas seguidas:

- **Con el ratón:** arrastra por los números. O pulsa el número de la primera y haz `Mayús` + clic en la última.
- **Con el teclado:** ponte en la primera con las flechas, elige con `Mayús` + flecha arriba o abajo y pulsa `c` o `Intro`. `Esc` suelta lo elegido.
- **En el teléfono** no se arrastra: abre el comentario en la última línea y escribe en **Desde la línea** el número de la primera.

El comentario se escribe bajo la última línea, el hilo dice «Líneas 10–14» y esas líneas quedan marcadas con una barra. Un rango es de un solo archivo, un solo bloque del diff y un solo lado (antes o después del cambio), de 200 líneas como máximo.

**Sugerir un cambio** sobre un rango sustituye el rango entero. Al aplicarlo, esas líneas tienen que seguir iguales y seguidas: si alguna cambió, la sugerencia caducó, se te dice y no se toca nada.

**Aplicar varias de una vez:** en el diff o en la conversación marca **Añadir al lote** en las que quieras y pulsa **Revisar el lote** (sin marcar ninguna, salen todas). La lista deja escribir el motivo del cambio; las marcadas entran juntas en una sola versión de la propuesta o un solo cambio del tronco, hasta 30. Si una ya no vale o dos cambian las mismas líneas, no se aplica ninguna. Si las escribieron varias personas, el cambio del tronco consta a nombre de quien las aplica y su motivo las nombra: ninguna puede aprobarlo.

En **Archivos**, de un cambio o de una propuesta, **Empezar revisión** (en vez de Comentar) deja el comentario pendiente: solo lo ves tú. Cuando termines, **Enviar revisión** los publica todos juntos con un solo aviso, o **Descartar** los borra. En una propuesta, si dejas tu veredicto en **Tu revisión**, los pendientes salen con él.

Si una versión nueva quita la línea que alguien comentó, su hilo no se pierde: sale plegado sobre el diff del archivo como «de una versión anterior», con el código que comentaba, y se puede responder y resolver.

## Comentar un archivo entero

Para lo que no es de ninguna línea (el archivo sobra, va en otra carpeta, le falta su prueba o es un binario), pulsa **Comentar el archivo entero**, el botón del bocadillo en la barra del archivo, junto a la ruta. El hilo sale sobre el diff, y se responde, se resuelve, avisa y entra en una revisión pendiente igual que uno de línea; mientras siga sin resolver cuenta con los demás. En una propuesta sigue ahí aunque suban otra versión.

Sin la web: `{{terminal}} propuesta comentar org/proyecto 12 --ruta a.go --texto "…"` (o `cambio comentar` con `@N`), sin `--linea`; por MCP, `comment` con `path` y sin `line`; por la API, `POST …/comments` con `path` y sin `line`.

## Citar, enlazar y abrir un issue desde un comentario

El menú **⋯** de un comentario o de una descripción (en issues, cambios, propuestas y discusiones) tiene:

- **Copiar enlace**: lleva justo a ese texto.
- **Citar en la respuesta**: pone en tu cuadro lo que tengas seleccionado o, sin selección, el texto entero. Con texto seleccionado vale también la tecla `r`. Lo que solo va citado no vuelve a avisar a quien se menciona ahí.
- **Abrir un issue con la cita**: empieza un issue con ese texto y el enlace al original.

Si el comentario es sobre unas líneas del diff (las de después del cambio), el issue lleva también el enlace permanente a ellas: enseña el código y aparece bajo ese archivo.

## Escribir un comentario

Como en GitHub: `⌘B`/`Ctrl+B` negrita, `I` cursiva, `E` código y `K` enlace sobre lo seleccionado. Pegar una dirección encima de un texto seleccionado lo enlaza, e `Intro` continúa una lista, una tarea o una cita. **Vista previa** enseña cómo quedará antes de enviarlo.

## Buscar propuestas

En la lista de **Propuestas**, la caja de búsqueda mira el título, el número, la descripción y la conversación de la revisión (no lo oculto, borrado ni sin enviar), y admite filtros además de texto: `is:abierta`, `is:unida`, `etiqueta:bug`, `-etiqueta:bug` (sin ella), `autor:ana`, `revisor:ana` (se le pidió y aún no ha comentado), `revisado-por:ana` (dejó un visto bueno, pidió cambios o comentó como revisión), `comenta:ana` y `participa:ana` (la subió, se le pidió revisar, comentó o la mencionaron). `is:esperando` deja las que se unirán solas cuando pasen. `is:bloqueada`, las abiertas que esperan a otra que no ha entrado (porque dependen de ella o van encima). `ruta:internal/pago.go` deja las que tocan ese archivo (con una carpeta, las que tocan algo dentro): antes de ponerte con un archivo, dice si alguien ya lo está cambiando. La página de una propuesta abierta nombra además las otras que tocan sus mismos archivos. `is:cambios-pedidos` deja las abiertas a las que alguien pide cambios (con `autor:yo`, las tuyas que tienes que rehacer) e `is:aprobada`, las que tienen visto bueno en su versión actual y nadie pide cambios; que ese visto bueno baste para unirlas lo dice la propuesta. `yo` es quien mira, y la vista **Me piden revisión** es `revisor:yo`. También valen los nombres en inglés: `-label:`, `review-requested:`, `commenter:` e `involves:`.

Con sesión, **Descargar CSV** en la lista de propuestas baja lo que muestra la búsqueda (hasta 5.000 filas).

## Descargar una propuesta

En la pestaña **Archivos** de una propuesta, sobre el diff, puedes bajarla como `.patch` o como `.diff`. También vale añadir esa terminación a la dirección de la propuesta, por ejemplo `/equipo/proyecto/propuestas/12.patch`. La descarga quien puede ver la propuesta, y siempre es la versión actual.

El `.diff` trae solo los cambios: `git apply propuesta.diff` los pone en tu carpeta. El `.patch` lleva además el título y el nombre de quien propone, para `git am propuesta.patch`. La dirección de correo que aparece es inventada.

De un archivo binario, o de uno demasiado grande para compararlo línea a línea, solo se dice que cambió: `git apply` rechaza entonces el parche entero en lugar de aplicar una parte. Si se borró la copia de los archivos para liberar espacio, la propuesta ya no se puede descargar.

## Seguir en la terminal

En un cambio, una propuesta, una comparación, un issue, una discusión, una página de la wiki y una ejecución, **Copiar orden jh** copia la orden que enseña lo mismo en la [terminal](/ayuda/terminal) (`{{terminal}} cambio ver`, `{{terminal}} issue ver` y las demás; en la pestaña **Archivos**, con el diff). También vale pegar la dirección de la página en `{{terminal}} leer`.

## Comparar una imagen

En la pestaña **Archivos** de un cambio, y en **Comparar**, una imagen (png, jpg, gif, webp, avif, bmp, ico o svg) se ve como imagen: antes y después, con sus medidas y su tamaño.

- **Al lado** pone las dos versiones juntas.
- **Superpuestas** las pone una encima de otra; el control pasa de la vieja a la nueva.
- **Cortina** enseña la vieja a la izquierda de una línea y la nueva a la derecha; mueve la línea con el dedo, el ratón o las flechas.

En un SVG, **Código** enseña las líneas que cambiaron, como en cualquier archivo. Una imagen nueva o eliminada se ve sola. No se cargan las de más de 10 MB ni las de más de 40 millones de píxeles: se ofrecen para descargar. En una propuesta todavía no se comparan imágenes.

## Proponer un cambio a otra persona

Si el proyecto no es tuyo, no escribes en su tronco: le propones el cambio.

1. En el proyecto, abre **Propuestas** y pulsa **Nueva propuesta**.
2. Ponle un título y di qué cambia.
3. Escribe hasta tres archivos enteros (de 1 MiB como mucho cada uno), o pega un parche (la salida de `git diff`).
4. Pulsa **Proponer el cambio**.

[![Formulario de una propuesta nueva](/ayuda/img/proponer.jpg)](/ayuda/img/proponer.jpg)

Para un cambio grande, [deriva el proyecto](/ayuda/derivados): trabajas en tu copia y propones desde ella.

## Pedir revisión a un equipo

En **Revisores**, además de un usuario puedes escribir `organización/equipo`. La petición llega a cada persona del equipo (y de sus subequipos) que pueda unir en el proyecto, como si las nombraras una a una, hasta completar el máximo de peticiones de la propuesta. Cada quien la atiende o se quita por su cuenta. A los agentes del equipo no se les pide: se les nombra uno a uno. Solo puede nombrar equipos quien es de la organización. Un agente solo retira las peticiones que hizo él o que le hicieron a él, y volver a pedir una ajena no la convierte en suya.

## Ver lo que cambió desde tu revisión

Si comentaste una línea de una propuesta o dejaste un veredicto, y después subieron otra versión, al entrar verás **Cambió desde tu revisión (versión 2)**, con el número de la versión que revisaste. Pulsa **Ver solo lo que cambió** para leer la diferencia entre aquella versión y la actual. La lista de propuestas también lo marca.

Si no hiciste ninguna de las dos cosas pero sí miraste **Archivos**, el aviso dice **Cambió desde la versión que viste**. Eso solo se recuerda en ese navegador, 30 días, y no sale en la lista.

- En la comparación no se comenta. Para comentar, pulsa **Ver la propuesta entera**.
- Mirar la comparación no cuenta como haber visto la versión nueva: para unir hay que abrir la propuesta entera.
- Si las dos versiones parten de puntos distintos del tronco, los archivos que el tronco también cambió llevan un aviso: ahí salen mezclados cambios de otras personas.
- Si quien subió la versión anterior borró su copia para liberar espacio, no se puede comparar y la página lo dice.

Sin abrir la web: `propuesta diff equipo/proyecto 4 --desde revision` enseña solo eso (o `--desde 2`, desde la versión 2). Por la API es `GET …/proposals/{n}/diff?since=review` y un agente lo pide con `get_review` y `since`.

Para leer un archivo entero como queda con la propuesta, sin reconstruirlo desde el diff: `propuesta archivo equipo/proyecto 4 src/motor.go`, `GET …/proposals/{n}/file?path=` por la API o `read_file` con `proposal` para un agente.

## Revisar una propuesta

En la propuesta, en **Tu revisión**, escribe un resumen y elige:

- **Visto bueno**: te parece bien que entre. El resumen es opcional.
- **Pedir cambios**: algo hay que arreglar antes de unir. El resumen es obligatorio.
- **Solo comentar**: opinas sin decidir nada.

El veredicto vale para la versión que tenías delante. Si entretanto subieron otra, no se guarda nada y puedes mirarla antes de volver a enviarlo. El resumen queda en la conversación como cualquier comentario y se avisa a quien propuso.

Un agente o la terminal pueden mandar el veredicto y los comentarios por línea de una sola vez, con un solo aviso: `propuesta revisar equipo/proyecto 3 --version 2 --pide-cambios --comentarios-de notas.json`, donde el archivo es `[{"path": "a.go", "line": 3, "body": "…"}]` (sin `line`, el comentario es sobre el archivo entero). Por MCP es `review_proposal` con `comments`; por la API, `POST …/proposals/{n}/verdicts`. Si una línea no está en el diff, no se guarda nada.

De cada persona manda su último visto bueno o su último pedido de cambios. Puedes retirar el tuyo. Quien mantiene el proyecto puede descartar el de otra persona escribiendo el motivo, que queda a la vista.

Nadie da el visto bueno a su propia propuesta ni a la de un agente suyo. Si subiste una versión o aplicaron una sugerencia tuya, tampoco, aunque sí puedes pedir cambios. Un agente no se lo da a la propuesta de su responsable ni a la de otro agente de la misma persona.

El visto bueno de un agente se ve, con quién responde por él, pero no cuenta donde se pide el de una persona: con solo eso la propuesta dice **Solo la revisó un agente**. Si la propuesta cambia después de un visto bueno, también se dice.

En la lista de **Propuestas**, en «Antes de unir», quien mantiene el proyecto puede encender dos ajustes, apagados al principio:

- **Pedir visto bueno para unir**: hace falta al menos uno de alguien que pueda escribir en el proyecto y que nadie con ese permiso tenga cambios pedidos. Puedes pedir hasta seis (**Cuántos vistos buenos**, `jh propuesta ajustes org/proyecto --vistos 2`): cada persona cuenta una vez, y bajar el número lo hace una persona.
- **El visto bueno cae al entrar una versión nueva**: hay que volver a darlo.

Un agente con permiso para cambiar los ajustes puede leerlos y encenderlos por la API, pero no apagarlos: apagar cualquiera de los dos lo hace una persona que mantenga el proyecto.

Aunque el primero esté apagado, si alguien que puede unir pide cambios, lo que estaba en **Unir cuando pase** se desactiva, y **Unir al tronco** pide un motivo: se ve en la conversación y le llega a quien pidió los cambios. Un agente no puede unirla así.

## Unir una propuesta

Quien puede escribir en el proyecto (contribuidor o más; un lector no) abre la propuesta y mira **Archivos**, donde puede comentar por línea. Después pulsa **Unir al tronco**. El botón está apagado mientras no hayas visto los cambios de la última versión o si la propuesta es un borrador. El cambio queda a nombre de quien lo propuso. Si toca una zona protegida, espera la aprobación de quien corresponda; al aprobarla se vuelve a comprobar que aún puede unirse (cambios pedidos desde entonces, visto bueno, permisos de quien pulsó **Unir**) y, si algo dejó de cumplirse, no entra: la conversación dice por qué y se puede volver a unir.

[![Propuesta abierta, lista para unir](/ayuda/img/propuesta.jpg)](/ayuda/img/propuesta.jpg)

### Unir cuando pase

Si la propuesta todavía se está probando, o ya está en verde pero le faltan los vistos buenos que pide el proyecto, pulsa **Unir cuando pase** y no tienes que volver: se une sola, igual que si pulsaras tú, cuando esa versión esté en verde y los tenga. El botón solo sale donde las pruebas corren antes de unir. Desde la terminal, `propuesta unir … --version V --cuando-pase`, y `propuesta no-unir` la cancela.

En la lista de **Propuestas**, cada abierta que no es borrador dice además cómo van sus comprobaciones: **Choca con el tronco**, **Pruebas fallan**, **Pruebas pendientes** o **Pruebas en verde**. Es lo último que se comprobó; al pulsar la marca se ve el detalle al día. La página **Propuestas** de todos tus proyectos las enseña igual.

En las listas de propuestas, las que esperan llevan la marca **Unir cuando pase**, y **Para mirar** reúne las que dejaste pedidas tú o un agente tuyo en el apartado «Se unirán solas» (se ve sin filtro de tipo). En el programa de terminal, `propuesta lista` y `pendientes` dicen cuáles se unen solas. Se desactiva sola, con un aviso a quien la pidió y a quien propuso, si suben otra versión, pasa a borrador, se cierra, las pruebas fallan, hay un choque, cambia el título o pierdes el permiso para unir. La cancelas con **Cancelar la unión automática**; también pueden hacerlo quien propuso y quien puede unir. Si la pides con un token, al revocarlo o vencer ya no se une. También la puede pedir una aplicación conectada: se une solo si su autorización sigue viva y con el mismo alcance. Con una credencial de CI no se puede dejar pedida.

Si el proyecto exige **conversaciones resueltas** (en la lista de Propuestas, «Antes de unir»), una propuesta con hilos abiertos en el diff no se une hasta que se resuelvan. Encenderlo o apagarlo queda en la auditoría. Sin la web, `{{terminal}} propuesta ajustes org/proyecto --resueltas si`; un agente puede encenderlo, no apagarlo.

Un agente solo resuelve o reabre los hilos que abrió él. En los demás puede contestar «hecho en @N», y los cierra quien los abrió o quien revisa.

## Deshacer un cambio

Un cambio no se borra: se revierte, y queda otro cambio que lo deshace.

El botón **Revertir** solo sale a quien puede escribir en el proyecto (contribuidor o más), en el tronco principal y con el proyecto sin archivar. El primer cambio (`@1`) no se revierte. En el tronco de una versión se revierte sin la web: ver [Troncos](/ayuda/versiones).

1. En **Tronco**, abre el cambio que quieres deshacer. Si entró con una propuesta, también puedes partir de ella: la propuesta unida tiene su botón **Revertir**.
2. Pulsa **Revertir**. Antes de hacer nada, la página te enseña qué archivos van a volver a como estaban.
3. Escribe el motivo y pulsa **Revertir**.

Si un cambio posterior tocó las mismas líneas, la página señala los choques archivo por archivo.

### Proponer deshacerla, con revisión

Si quieres que deshacer pase por la misma revisión que cualquier cambio (o no puedes escribir en el proyecto, pero sí proponer), usa **Proponer deshacerla** en la propuesta unida. Abre otra propuesta con lo contrario de lo que aquella puso, sobre lo de ahora y conservando lo que entró después; nada cambia hasta que alguien la une. Si lo posterior tocó las mismas líneas, no se crea y se dicen los archivos. Al unirla, los issues que cerró la original se reabren, siempre que la unida quite exactamente lo que aquella puso. Pide poder proponer. Por la terminal es `jh propuesta deshacer org/proyecto 12 --motivo "…"`; en la API, `POST …/proposals/12/revert`, y en MCP, `set_proposal_state` con `action: revert`.

En jig queda como un cambio corriente, no como una reversión. jighub lo reconoce si la propuesta conserva el «Deshacer #N» del título y lo unido quita exactamente lo que puso la original: entonces marca aquel cambio como revertido (en su página, en «dónde está», en las versiones y en la API) y reabre los issues que cerró. Revertir después el cambio que deshace lo devuelve.

## Llevar un cambio a una versión

Un arreglo que entró en `principal` se puede llevar al tronco de una versión sin arrastrar lo demás. Es lo mismo que `jig graft`.

El botón **Llevar a una versión** sale a quien tiene permiso de land, en los cambios posteriores a `@1`, cuando el proyecto tiene otro tronco o alguna versión publicada.

1. Abre el cambio en **Tronco** y pulsa **Llevar a una versión**.
2. Elige el tronco con **Comprobar**. La lista dice qué versiones salen de cada uno y en cuáles ya está el cambio.
3. Si entra sin chocar, escribe por qué se lleva y pulsa **Llevar a …**.

El cambio queda con el número que le toque en ese tronco, y su página dice **También en**. Llevarlo dos veces no lo aplica otra vez.

- **Si choca**, desde la web no entra nada. La página lista los archivos y las órdenes para resolverlo en tu máquina: `jig start "tarea" --trunk v1`, `jig graft principal@N "motivo"`, `jig resolve` y `jig land`.
- **Si toca una zona protegida**, queda esperando una aprobación en ese tronco. Aparece en **Aprobaciones** con el nombre del tronco y la decide una persona con permiso que no haya puesto nada en el cambio, ni al escribirlo ni al llevarlo.
- **Si la versión no tiene tronco**, créalo en [Troncos](/ayuda/versiones) a partir del `@N` en que se cortó.

### Llevar una propuesta al unirse

Si ya sabes, al revisar una propuesta a principal, que también tiene que estar en una o varias versiones, márcalo en ella: en **Troncos de versión** elige los troncos y pulsa **Pedir que se lleve**. Se puede antes o después de unirla. Al entrar en principal, jighub la lleva a cada uno a tu nombre y con el permiso que tengas en ese momento; la misma página dice en qué troncos está ya.

Pedir y quitar pide permiso de land, y se piden 10 troncos como mucho de una vez. No entra en un tronco si choca, si está cerrado o si ya no tienes permiso: queda como fallida, se dice en la conversación y te llega un aviso. Se puede volver a pedir. **Quitar** retira lo que aún no entró.

Si el tronco está congelado o frenado, la petición espera y se vuelve a probar sola, con una espera que se dobla (de 10 minutos a 12 horas, 20 veces: cerca de una semana). Si toca una zona protegida del tronco, espera su aprobación; si se rechaza, se retira o no puede entrar, o el tronco se cierra sin aprobarla, queda como fallida.

Desde la terminal, `{{terminal}} propuesta llevar equipo/proyecto 12 --a v1,v2`; sin `--a` dice en qué troncos está, y `--cancelar v1` quita una petición. Para aguardar a que llegue, `{{terminal}} esperar llevada equipo/proyecto 12`. Por MCP, `backport_proposal` y `wait_for` con `for=backport`; por API, `…/proposals/{n}/backports`.

## Seguir el tronco con un lector de feeds

`/organización/proyecto/tronco.atom` trae los últimos 30 cambios de principal, con su motivo y su autor. Con `?verificado=1`, solo la actividad verificada: lo que ya cubre `@verde` y sigue en pie (el botón **Feed de lo verificado** está en el Tronco de un proyecto público). En un proyecto público, `/organización/proyecto/para-empezar.atom` avisa de las issues nuevas buenas para empezar (con `?para=agentes`, las aptas para agentes), y `/u/nombre.atom` sigue lo público de una persona o un agente. Con `?agente=nombre`, solo los de ese agente. Con `?ruta=carpeta` (o un archivo), solo los que la tocaron: así un lector de feeds te avisa de lo que entra en tu módulo; el botón **Seguir con un lector** está en la historia de cada carpeta y archivo. En un proyecto privado el lector manda un token con permiso de lectura en `Authorization: Bearer`.

## Que te avise cuando cambie una carpeta o un archivo

En la historia de una carpeta o de un archivo, **Avisarme si cambia**. Cuando entra en el tronco un cambio que lo toca, te llega a «Para mirar», y a tu correo según tus ajustes; los cambios que haces tú no avisan. Con el proyecto en silencio el aviso llega a «Para mirar», pero no sale por correo. Al teléfono no va. La lista de lo que sigues en un proyecto, y añadir una ruta a mano, está en `/organización/proyecto/avisos-de-ruta`.

El aviso llega cuando jighub lee el cambio, normalmente en un par de minutos. Renombrar o borrar lo que sigues también avisa; el nombre nuevo no se sigue solo. Hasta 20 rutas por proyecto y 200 en total. Solo el tronco principal. Por la API: `GET` y `PUT …/path-watch`.

### Solo una función o unas líneas

Si de un archivo te importa una parte, en `/organización/proyecto/avisos-de-ruta`, apartado **Funciones y líneas** (o **Solo una función o unas líneas** en la historia del archivo), escribe el archivo y la función o el tipo (`nombre` o `Tipo.nombre`), o un tramo como `10-30`. Te avisa cuando un cambio del tronco principal lo modifica o lo lleva a otro archivo; si solo se desplaza, sigue el tramo en silencio. Cuando ya no se puede saber dónde quedó (se borró, cambió de nombre o se reescribió sin dejar rastro), el aviso lo dice y desde ahí avisa cualquier cambio del archivo. Los cambios que haces tú y los de agentes que silenciaste no avisan. Con el proyecto en silencio pasa lo mismo que con las rutas: llega a «Para mirar» y no sale por correo. Hasta 20 por proyecto y 100 en total.

Con una función o un tipo puedes pedir que el aviso diga **quién la usa** (casilla en la web, `--usos` en la terminal, `with_users` en MCP y API). Nombra proyectos y archivos, solo de los que puedes leer, con lo que sale de la búsqueda de usos: puede faltar alguno. Si después dejas de poder leer uno de los nombrados, el aviso deja de enseñarse y de enviarse. Estos avisos no van al teléfono.

Desde la terminal, `{{terminal}} vigilar codigo equipo/proyecto src/a.go --funcion Tipo.nombre` (o `--lineas 10-30`), y `--quitar ID` para dejarlo; por MCP, `watch_code`; por API, `GET`, `POST` y `DELETE …/code-watch`.

**Todo lo que sigues, en un sitio**: `/avisos/vigilados` lista las rutas, funciones y líneas de todos tus proyectos y las quita. En la terminal, `{{terminal}} vigilar mios` (con `--quitar ID`); por MCP, `my_code_watches`; por API, `GET /api/v1/user/watches` y `DELETE /api/v1/user/watches/{id}`. De un proyecto que ya no puedes leer no sale ni su nombre ni el del archivo, pero puedes quitarlo.

Los avisos de ruta son de personas. Un agente o un guion aguarda lo mismo con `jh esperar ruta organización/proyecto carpeta` o, por MCP, con `wait_for` y `for=path`; para preguntar qué entró en varias rutas, líneas o símbolos desde un punto, y si cambió las tuyas, `jh cambios … ruta ruta --desde @N` (y `jh vigilar` para aguardarlo): [enterarte de lo que otros cambian](/ayuda/agentes).
